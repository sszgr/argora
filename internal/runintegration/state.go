package runintegration

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	argoragit "argora/internal/git"
	"argora/internal/registry"
	runpkg "argora/internal/run"
	"argora/internal/taskgraph"
	"argora/internal/trace"
)

const (
	StateFile                   = "integration-state.json"
	integrationRepairRetryLimit = 3
	syncRetryLimit            = 3
)

type State struct {
	RunID           string                    `json:"run_id"`
	BaseCommit      string                    `json:"base_commit"`
	Branch          string                    `json:"branch"`
	Worktree        string                    `json:"worktree,omitempty"`
	HeadCommit      string                    `json:"head_commit,omitempty"`
	IntegratedTasks map[string]IntegratedTask `json:"integrated_tasks"`
	PendingSync     []string                  `json:"pending_sync,omitempty"`
	RepairAttempts  int                       `json:"repair_attempts,omitempty"`
	Blocker         string                    `json:"blocker,omitempty"`
	UpdatedAt       string                    `json:"updated_at"`
}

type IntegratedTask struct {
	TaskID       string   `json:"task_id"`
	TaskBranch   string   `json:"task_branch"`
	Commits      []string `json:"commits,omitempty"`
	HeadCommit   string   `json:"head_commit,omitempty"`
	IntegratedAt string   `json:"integrated_at"`
}

type Options struct {
	Project      registry.Project
	Run          runpkg.Record
	BranchPrefix string
	WorktreesDir string
	Repairer     Repairer
	Validator    Validator
	Reviewer     Reviewer
}

type RepairRequest struct {
	Run                 runpkg.Record
	Task                taskgraph.Task
	IntegrationBranch   string
	IntegrationWorktree string
	TaskBranch          string
	Commit              string
	Error               string
}

type Repairer func(context.Context, RepairRequest) error
type Validator func(context.Context, string, taskgraph.Task) error
type Reviewer func(context.Context, string, taskgraph.Task) error

var runLocks sync.Map

func Path(runPath string) string {
	return filepath.Join(runPath, StateFile)
}

func Load(runPath string) (State, error) {
	data, err := os.ReadFile(Path(runPath))
	if err != nil {
		return State{}, err
	}
	var state State
	if err := json.Unmarshal(data, &state); err != nil {
		return State{}, fmt.Errorf("parse integration state: %w", err)
	}
	if state.IntegratedTasks == nil {
		state.IntegratedTasks = map[string]IntegratedTask{}
	}
	return state, nil
}

func Ensure(ctx context.Context, opts Options) (State, error) {
	unlock := lockRun(opts.Run.ID)
	defer unlock()
	return ensureUnlocked(ctx, opts)
}

func SyncAccepted(ctx context.Context, opts Options, task taskgraph.Task) (State, error) {
	unlock := lockRun(opts.Run.ID)
	defer unlock()

	state, err := ensureUnlocked(ctx, opts)
	if err != nil {
		return state, err
	}
	if _, ok := state.IntegratedTasks[task.ID]; ok {
		return state, nil
	}
	state.PendingSync = appendUnique(state.PendingSync, task.ID)
	state.Blocker = ""
	_ = save(opts.Run.Path, state)
	_ = trace.AppendEvent(opts.Run.Path, trace.Event{
		Type:    "integration_sync_started",
		RunID:   opts.Run.ID,
		TaskID:  task.ID,
		Status:  "running",
		Message: state.Branch,
		ArtifactPaths: map[string]string{
			"integration_state":    Path(opts.Run.Path),
			"integration_worktree": state.Worktree,
		},
	})

	taskBranch := argoragit.BranchName(opts.BranchPrefix, opts.Run.ID, task.ID)
	var applied []string
	var conflict *argoragit.CherryPickConflict
	for attempt := 0; attempt <= syncRetryLimit; attempt++ {
		if attempt > 0 {
			time.Sleep(30 * time.Second)
			_ = trace.AppendEvent(opts.Run.Path, trace.Event{Type: "integration_sync_retry", RunID: opts.Run.ID, TaskID: task.ID, Status: "running", Message: fmt.Sprintf("retry %d/%d", attempt, syncRetryLimit)})
		}
		applied, conflict, err = argoragit.CherryPickTaskBranchCommitsAllowConflict(ctx, state.Worktree, taskBranch, task.ID)
		if err == nil && conflict != nil {
			applied, err = repairConflict(ctx, opts, state, task, taskBranch, applied, conflict.Commit, conflict.Err)
		}
		if err == nil {
			break
		}
		state.RepairAttempts++
	}
	if err != nil {
		state.Blocker = fmt.Sprintf("sync %s into %s: %v", task.ID, state.Branch, err)
		state.UpdatedAt = time.Now().Format(time.RFC3339Nano)
		_ = save(opts.Run.Path, state)
		_ = trace.AppendEvent(opts.Run.Path, trace.Event{Type: "integration_sync_blocked", RunID: opts.Run.ID, TaskID: task.ID, Status: "blocked", Message: trace.Summarize(state.Blocker), ArtifactPaths: map[string]string{"integration_state": Path(opts.Run.Path), "integration_worktree": state.Worktree}})
		return state, fmt.Errorf("%s", state.Blocker)
	}
	head, err := argoragit.HeadCommit(ctx, state.Worktree)
	if err != nil {
		return state, err
	}
	state.HeadCommit = head
	state.Blocker = ""
	state.PendingSync = remove(state.PendingSync, task.ID)
	state.IntegratedTasks[task.ID] = IntegratedTask{TaskID: task.ID, TaskBranch: taskBranch, Commits: applied, HeadCommit: head, IntegratedAt: time.Now().Format(time.RFC3339Nano)}
	state.UpdatedAt = time.Now().Format(time.RFC3339Nano)
	if err := save(opts.Run.Path, state); err != nil {
		return state, err
	}
	_ = trace.AppendEvent(opts.Run.Path, trace.Event{Type: "integration_sync_finished", RunID: opts.Run.ID, TaskID: task.ID, Status: "completed", Message: head, ArtifactPaths: map[string]string{"integration_state": Path(opts.Run.Path), "integration_worktree": state.Worktree}})
	return state, nil
}

func BaseRef(ctx context.Context, opts Options) (string, error) {
	state, err := Ensure(ctx, opts)
	if err != nil {
		return "", err
	}
	if strings.TrimSpace(state.Blocker) != "" {
		return "", fmt.Errorf("integration is blocked: %s", state.Blocker)
	}
	return state.Branch, nil
}

func AllIntegrated(state State, tasks []taskgraph.Task) bool {
	if strings.TrimSpace(state.Blocker) != "" || len(state.PendingSync) > 0 {
		return false
	}
	for _, task := range tasks {
		if _, ok := state.IntegratedTasks[task.ID]; !ok {
			return false
		}
	}
	return true
}

func ensureUnlocked(ctx context.Context, opts Options) (State, error) {
	if state, err := Load(opts.Run.Path); err == nil {
		if strings.TrimSpace(state.Worktree) != "" {
			if err := argoragit.EnsureWorktreeFromRef(ctx, opts.Project.RepoPath, state.Worktree, state.Branch, state.BaseCommit); err != nil {
				return state, err
			}
		}
		return state, nil
	} else if !os.IsNotExist(err) {
		return State{}, err
	}
	base, err := argoragit.HeadCommit(ctx, opts.Project.RepoPath)
	if err != nil {
		return State{}, err
	}
	state := State{
		RunID:           opts.Run.ID,
		BaseCommit:      base,
		Branch:          argoragit.IntegrationBranchName(opts.BranchPrefix, opts.Run.ID),
		Worktree:        argoragit.IntegrationWorktreePath(opts.WorktreesDir, opts.Project.ID, opts.Run.ID),
		HeadCommit:      base,
		IntegratedTasks: map[string]IntegratedTask{},
		UpdatedAt:       time.Now().Format(time.RFC3339Nano),
	}
	if strings.TrimSpace(state.Worktree) == "" {
		if err := argoragit.CreateOrResetBranchFromRef(ctx, opts.Project.RepoPath, state.Branch, base); err != nil {
			return State{}, err
		}
	} else if err := argoragit.EnsureWorktreeFromRef(ctx, opts.Project.RepoPath, state.Worktree, state.Branch, base); err != nil {
		return State{}, err
	}
	if err := save(opts.Run.Path, state); err != nil {
		return State{}, err
	}
	_ = trace.AppendEvent(opts.Run.Path, trace.Event{Type: "integration_state_initialized", RunID: opts.Run.ID, Status: "completed", Message: state.Branch, ArtifactPaths: map[string]string{"integration_state": Path(opts.Run.Path), "integration_worktree": state.Worktree}})
	return state, nil
}

func repairConflict(ctx context.Context, opts Options, state State, task taskgraph.Task, taskBranch string, applied []string, commit string, conflictErr error) ([]string, error) {
	if opts.Repairer == nil {
		_ = argoragit.AbortCherryPick(ctx, state.Worktree)
		return applied, fmt.Errorf("cherry-pick %s from %s failed: %w", commit, taskBranch, conflictErr)
	}
	if err := opts.Repairer(ctx, RepairRequest{Run: opts.Run, Task: task, IntegrationBranch: state.Branch, IntegrationWorktree: state.Worktree, TaskBranch: taskBranch, Commit: commit, Error: conflictErr.Error()}); err != nil {
		_ = argoragit.AbortCherryPick(ctx, state.Worktree)
		return applied, err
	}
	repairedCommit, err := argoragit.ContinueCherryPick(ctx, state.Worktree)
	if err != nil {
		_ = argoragit.AbortCherryPick(ctx, state.Worktree)
		return applied, err
	}
	if repairedCommit != "" {
		applied = append(applied, repairedCommit)
	}
	if opts.Validator == nil || opts.Reviewer == nil {
		_ = argoragit.ResetHard(ctx, state.Worktree, state.HeadCommit)
		return applied, fmt.Errorf("integration repair requires validation and review callbacks")
	}
	for retry := 0; ; retry++ {
		validationErr := opts.Validator(ctx, state.Worktree, task)
		cleanupValidationArtifacts(state.Worktree)
		if validationErr == nil {
			if reviewErr := opts.Reviewer(ctx, state.Worktree, task); reviewErr == nil {
				return applied, nil
			} else if retry >= integrationRepairRetryLimit {
				_ = argoragit.ResetHard(ctx, state.Worktree, state.HeadCommit)
				return applied, fmt.Errorf("review integration repair: %w", reviewErr)
			} else {
				conflictErr = fmt.Errorf("review integration repair: %w", reviewErr)
			}
		} else if retry >= integrationRepairRetryLimit {
			_ = argoragit.ResetHard(ctx, state.Worktree, state.HeadCommit)
			return applied, fmt.Errorf("validate integration repair: %w", validationErr)
		} else {
			conflictErr = fmt.Errorf("validate integration repair: %w", validationErr)
		}
		if err := opts.Repairer(ctx, RepairRequest{Run: opts.Run, Task: task, IntegrationBranch: state.Branch, IntegrationWorktree: state.Worktree, TaskBranch: taskBranch, Commit: commit, Error: conflictErr.Error()}); err != nil {
			_ = argoragit.ResetHard(ctx, state.Worktree, state.HeadCommit)
			return applied, err
		}
		committed, err := argoragit.CommitAll(ctx, state.Worktree, fmt.Sprintf("fix(integration): repair %s validation\n\nArgora-Task-ID: %s", task.ID, task.ID))
		if err != nil {
			_ = argoragit.ResetHard(ctx, state.Worktree, state.HeadCommit)
			return applied, fmt.Errorf("commit integration repair rework: %w", err)
		}
		if !committed {
			continue
		}
		head, err := argoragit.HeadCommit(ctx, state.Worktree)
		if err != nil {
			_ = argoragit.ResetHard(ctx, state.Worktree, state.HeadCommit)
			return applied, fmt.Errorf("read integration repair rework commit: %w", err)
		}
		applied = append(applied, head)
	}
}

func cleanupValidationArtifacts(worktree string) {
	for _, name := range []string{"test-results", "playwright-report"} {
		_ = os.RemoveAll(filepath.Join(worktree, name))
	}
}

func save(runPath string, state State) error {
	if err := os.MkdirAll(runPath, 0o755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(state, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	return os.WriteFile(Path(runPath), data, 0o644)
}

func lockRun(runID string) func() {
	value, _ := runLocks.LoadOrStore(runID, &sync.Mutex{})
	mutex := value.(*sync.Mutex)
	mutex.Lock()
	return mutex.Unlock
}

func appendUnique(values []string, value string) []string {
	for _, item := range values {
		if item == value {
			return values
		}
	}
	return append(values, value)
}

func remove(values []string, value string) []string {
	out := values[:0]
	for _, item := range values {
		if item != value {
			out = append(out, item)
		}
	}
	return out
}
