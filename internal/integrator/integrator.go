package integrator

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	argoragit "argora/internal/git"
	"argora/internal/registry"
	"argora/internal/reviewer"
	runpkg "argora/internal/run"
	"argora/internal/runintegration"
	"argora/internal/scheduler"
	"argora/internal/taskgraph"
	"argora/internal/tester"
)

const (
	ReadinessReady   = "ready"
	ReadinessBlocked = "blocked"
)

type Options struct {
	Project      registry.Project
	Run          runpkg.Record
	BranchPrefix string
	WorktreesDir string
	Repairer     Repairer
}

type Repairer func(context.Context, RepairRequest) error

type RepairRequest struct {
	Run           runpkg.Record
	TaskID        string
	TaskTitle     string
	FinalBranch   string
	FinalWorktree string
	TaskBranch    string
	Commit        string
	Error         string
}

type Result struct {
	Path          string
	Readiness     string
	FinalBranch   string
	FinalWorktree string
	Blockers      []string
	Tasks         []TaskIntegration
	MergeOrder    []string
	Integration   *runintegration.State
}

type TaskIntegration struct {
	ID                 string
	Title              string
	Branch             string
	BranchExists       bool
	TaskStatus         string
	ValidationStatus   string
	ReviewVerdict      string
	ChangedFiles       []string
	AppliedCommits     []string
	Blockers           []string
	RecommendedOrderNo int
}

func Prepare(ctx context.Context, opts Options) (Result, error) {
	graph, err := taskgraph.Load(opts.Run.TaskGraphPath)
	if err != nil {
		return Result{}, err
	}
	if err := taskgraph.Validate(graph, opts.Run.ID); err != nil {
		return Result{}, fmt.Errorf("invalid task graph: %w", err)
	}
	finalBranch := argoragit.FinalBranchName(opts.BranchPrefix, opts.Run.ID)

	runStatus, _ := loadRunStatus(filepath.Join(opts.Run.Path, "run-status.json"))
	statusByID := map[string]scheduler.TaskStatus{}
	for _, status := range runStatus.Tasks {
		statusByID[status.ID] = status
	}

	order := MergeOrder(graph)
	taskByID := map[string]taskgraph.Task{}
	for _, task := range graph.Tasks {
		taskByID[task.ID] = task
	}
	var result Result
	result.FinalBranch = finalBranch
	if strings.TrimSpace(opts.WorktreesDir) != "" {
		result.FinalWorktree = argoragit.FinalWorktreePath(opts.WorktreesDir, opts.Project.ID, opts.Run.ID)
	}
	result.MergeOrder = order
	if state, err := runintegration.Load(opts.Run.Path); err == nil {
		result.Integration = &state
		if !runintegration.AllIntegrated(state, graph.Tasks) {
			result.Blockers = append(result.Blockers, "continuous integration state is not clean or does not include every task")
		}
	}
	for i, id := range order {
		task := taskByID[id]
		taskResult := inspectTask(ctx, opts, task, statusByID[task.ID], i+1)
		result.Blockers = append(result.Blockers, taskResult.Blockers...)
		result.Tasks = append(result.Tasks, taskResult)
	}
	if len(result.Blockers) == 0 {
		if err := materializeFinalWorktree(ctx, opts, &result); err != nil {
			result.Blockers = append(result.Blockers, err.Error())
		}
	} else if err := argoragit.CreateOrResetBranch(ctx, opts.Project.RepoPath, finalBranch); err != nil {
		result.Blockers = append(result.Blockers, fmt.Sprintf("prepare final branch %s: %v", finalBranch, err))
	}
	result.Readiness = ReadinessReady
	if len(result.Blockers) > 0 {
		result.Readiness = ReadinessBlocked
	}
	result.Path = filepath.Join(opts.Run.Path, "integration-report.md")
	if err := os.WriteFile(result.Path, []byte(Render(result)), 0o644); err != nil {
		return Result{}, fmt.Errorf("write integration report: %w", err)
	}
	return result, nil
}

func MergeOrder(graph taskgraph.Graph) []string {
	remaining := make(map[string]taskgraph.Task, len(graph.Tasks))
	for _, task := range graph.Tasks {
		remaining[task.ID] = task
	}
	var order []string
	for len(remaining) > 0 {
		progress := false
		for _, task := range graph.Tasks {
			if _, ok := remaining[task.ID]; !ok {
				continue
			}
			ready := true
			for _, dep := range task.Dependencies {
				if contains(order, dep) {
					continue
				}
				ready = false
				break
			}
			if ready {
				order = append(order, task.ID)
				delete(remaining, task.ID)
				progress = true
			}
		}
		if !progress {
			for _, task := range graph.Tasks {
				if _, ok := remaining[task.ID]; ok {
					order = append(order, task.ID)
					delete(remaining, task.ID)
				}
			}
		}
	}
	return order
}

func Render(result Result) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# Integration Report\n\n")
	fmt.Fprintf(&b, "Readiness: %s\n\n", result.Readiness)
	fmt.Fprintf(&b, "Final branch: `%s`\n\n", result.FinalBranch)
	if strings.TrimSpace(result.FinalWorktree) != "" {
		fmt.Fprintf(&b, "Final worktree: `%s`\n\n", result.FinalWorktree)
	}

	fmt.Fprintf(&b, "## Recommended Merge Order\n\n")
	for i, id := range result.MergeOrder {
		fmt.Fprintf(&b, "%d. %s\n", i+1, id)
	}
	fmt.Fprintln(&b)

	fmt.Fprintf(&b, "## Task Branches\n\n")
	fmt.Fprintf(&b, "| Order | Task | Branch Exists | Task Status | Validation | Review | Applied Commits |\n")
	fmt.Fprintf(&b, "| ---: | --- | --- | --- | --- | --- | ---: |\n")
	for _, task := range result.Tasks {
		fmt.Fprintf(&b, "| %d | %s | %t | %s | %s | %s | %d |\n", task.RecommendedOrderNo, task.ID, task.BranchExists, emptyDefault(task.TaskStatus), emptyDefault(task.ValidationStatus), emptyDefault(task.ReviewVerdict), len(task.AppliedCommits))
	}
	fmt.Fprintln(&b)

	fmt.Fprintf(&b, "## Changed Files\n\n")
	for _, task := range result.Tasks {
		fmt.Fprintf(&b, "### %s\n\n", task.ID)
		if len(task.ChangedFiles) == 0 {
			fmt.Fprintf(&b, "- None detected.\n\n")
			continue
		}
		for _, file := range task.ChangedFiles {
			fmt.Fprintf(&b, "- %s\n", file)
		}
		fmt.Fprintln(&b)
	}

	fmt.Fprintf(&b, "## Blockers\n\n")
	if len(result.Blockers) == 0 {
		fmt.Fprintf(&b, "- None\n\n")
	} else {
		for _, blocker := range result.Blockers {
			fmt.Fprintf(&b, "- %s\n", blocker)
		}
		fmt.Fprintln(&b)
	}

	fmt.Fprintf(&b, "## Recommended Next Action\n\n")
	if len(result.Blockers) == 0 {
		if strings.TrimSpace(result.FinalWorktree) != "" {
			fmt.Fprintf(&b, "Review `%s` at `%s`, then resolve `final-submit` and run `argora submit <run-id>` if the owner approves.\n", result.FinalBranch, result.FinalWorktree)
		} else {
			fmt.Fprintf(&b, "Review `%s`, then resolve `final-submit` and run `argora submit <run-id>` if the owner approves.\n", result.FinalBranch)
		}
	} else {
		fmt.Fprintf(&b, "Resolve blockers before merging task branches into `%s`.\n", result.FinalBranch)
	}
	return b.String()
}

func materializeFinalWorktree(ctx context.Context, opts Options, result *Result) error {
	if result.Integration != nil {
		if strings.TrimSpace(result.FinalWorktree) == "" {
			return argoragit.CreateOrResetBranchFromRef(ctx, opts.Project.RepoPath, result.FinalBranch, result.Integration.Branch)
		}
		return argoragit.ResetWorktreeFromRef(ctx, opts.Project.RepoPath, result.FinalWorktree, result.FinalBranch, result.Integration.Branch)
	}
	if strings.TrimSpace(result.FinalWorktree) == "" {
		return argoragit.CreateOrResetBranch(ctx, opts.Project.RepoPath, result.FinalBranch)
	}
	if err := argoragit.ResetWorktreeFromRef(ctx, opts.Project.RepoPath, result.FinalWorktree, result.FinalBranch, "HEAD"); err != nil {
		return fmt.Errorf("prepare final worktree %s: %w", result.FinalWorktree, err)
	}
	for i := range result.Tasks {
		if !result.Tasks[i].BranchExists {
			continue
		}
		applied, err := applyTaskWithRepair(ctx, opts, result, &result.Tasks[i])
		if err != nil {
			return err
		}
		result.Tasks[i].AppliedCommits = applied
	}
	return nil
}

func applyTaskWithRepair(ctx context.Context, opts Options, result *Result, task *TaskIntegration) ([]string, error) {
	var applied []string
	repairs := 0
	for {
		commits, conflict, err := argoragit.CherryPickTaskBranchCommitsAllowConflict(ctx, result.FinalWorktree, task.Branch, task.ID)
		applied = append(applied, commits...)
		if err != nil {
			return applied, fmt.Errorf("apply %s into final worktree: %w", task.ID, err)
		}
		if conflict == nil {
			return applied, nil
		}
		if opts.Repairer == nil {
			_ = argoragit.AbortCherryPick(ctx, result.FinalWorktree)
			return applied, fmt.Errorf("apply %s into final worktree: cherry-pick %s from %s failed: %w", task.ID, conflict.Commit, conflict.Branch, conflict.Err)
		}
		repairs++
		if repairs > 3 {
			_ = argoragit.AbortCherryPick(ctx, result.FinalWorktree)
			return applied, fmt.Errorf("apply %s into final worktree: repair limit exceeded", task.ID)
		}
		if err := opts.Repairer(ctx, RepairRequest{
			Run:           opts.Run,
			TaskID:        task.ID,
			TaskTitle:     task.Title,
			FinalBranch:   result.FinalBranch,
			FinalWorktree: result.FinalWorktree,
			TaskBranch:    task.Branch,
			Commit:        conflict.Commit,
			Error:         conflict.Err.Error(),
		}); err != nil {
			_ = argoragit.AbortCherryPick(ctx, result.FinalWorktree)
			return applied, fmt.Errorf("repair %s integration conflict: %w", task.ID, err)
		}
		commit, err := argoragit.ContinueCherryPick(ctx, result.FinalWorktree)
		if err != nil {
			_ = argoragit.AbortCherryPick(ctx, result.FinalWorktree)
			return applied, fmt.Errorf("continue repaired %s cherry-pick: %w", task.ID, err)
		}
		if commit != "" {
			applied = append(applied, commit)
		}
		return applied, nil
	}
}

func inspectTask(ctx context.Context, opts Options, task taskgraph.Task, status scheduler.TaskStatus, order int) TaskIntegration {
	branch := argoragit.BranchName(opts.BranchPrefix, opts.Run.ID, task.ID)
	result := TaskIntegration{
		ID:                 task.ID,
		Title:              task.Title,
		Branch:             branch,
		TaskStatus:         status.Status,
		RecommendedOrderNo: order,
	}
	exists, err := argoragit.BranchExists(ctx, opts.Project.RepoPath, branch)
	if err == nil {
		result.BranchExists = exists
	}
	if !result.BranchExists {
		result.Blockers = append(result.Blockers, fmt.Sprintf("%s is missing task branch %s", task.ID, branch))
	} else if files, err := argoragit.BranchChangedFiles(ctx, opts.Project.RepoPath, branch); err == nil {
		result.ChangedFiles = files
	}
	if status.Status != scheduler.TaskCompleted && status.Status != scheduler.TaskAccepted {
		result.Blockers = append(result.Blockers, fmt.Sprintf("%s task status is %s", task.ID, emptyDefault(status.Status)))
	}
	testResult, err := loadTest(filepath.Join(opts.Run.Path, "tests", task.ID+"-test.json"))
	if err != nil {
		result.ValidationStatus = "missing"
		result.Blockers = append(result.Blockers, fmt.Sprintf("%s is missing validation output", task.ID))
	} else {
		result.ValidationStatus = testResult.Status
		if testResult.Status != "pass" {
			result.Blockers = append(result.Blockers, fmt.Sprintf("%s validation status is %s", task.ID, testResult.Status))
		}
	}
	reviewResult, err := reviewer.Load(filepath.Join(opts.Run.Path, "reviews", task.ID+"-review.json"))
	if err != nil {
		result.ReviewVerdict = "missing"
		result.Blockers = append(result.Blockers, fmt.Sprintf("%s is missing review output", task.ID))
	} else {
		result.ReviewVerdict = reviewResult.Verdict
		if reviewResult.Verdict == "needs_changes" || reviewResult.Verdict == "fail" {
			result.Blockers = append(result.Blockers, fmt.Sprintf("%s review verdict is %s", task.ID, reviewResult.Verdict))
		}
	}
	return result
}

func loadRunStatus(path string) (scheduler.Status, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return scheduler.Status{}, err
	}
	var status scheduler.Status
	if err := json.Unmarshal(data, &status); err != nil {
		return scheduler.Status{}, err
	}
	return status, nil
}

func loadTest(path string) (tester.Result, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return tester.Result{}, err
	}
	var result tester.Result
	if err := json.Unmarshal(data, &result); err != nil {
		return tester.Result{}, err
	}
	return result, nil
}

func contains(values []string, value string) bool {
	for _, item := range values {
		if item == value {
			return true
		}
	}
	return false
}

func emptyDefault(value string) string {
	if strings.TrimSpace(value) == "" {
		return "missing"
	}
	return strings.TrimSpace(value)
}
