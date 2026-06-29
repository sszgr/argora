package runintegration

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	argoragit "argora/internal/git"
	"argora/internal/registry"
	runpkg "argora/internal/run"
	"argora/internal/taskgraph"
)

func TestSyncAcceptedBuildsDurableIntegrationBranchAndBaseRef(t *testing.T) {
	opts := testOptions(t)
	task := taskgraph.Task{ID: "task-001", Title: "Add file"}
	writeTaskCommit(t, opts, task.ID, "task-one.txt", "one\n")

	state, err := SyncAccepted(context.Background(), opts, task)
	if err != nil {
		t.Fatal(err)
	}
	if state.HeadCommit == state.BaseCommit || state.IntegratedTasks[task.ID].HeadCommit == "" {
		t.Fatalf("state = %+v", state)
	}
	ref, err := BaseRef(context.Background(), opts)
	if err != nil {
		t.Fatal(err)
	}
	if ref != state.Branch {
		t.Fatalf("base ref = %q, want %q", ref, state.Branch)
	}
	loaded, err := Load(opts.Run.Path)
	if err != nil || !AllIntegrated(loaded, []taskgraph.Task{task}) {
		t.Fatalf("loaded state = %+v err=%v", loaded, err)
	}
}

func TestSyncAcceptedBlocksOnConflictAndPreservesState(t *testing.T) {
	opts := testOptions(t)
	first := taskgraph.Task{ID: "task-001", Title: "First"}
	second := taskgraph.Task{ID: "task-002", Title: "Second"}
	writeTaskCommit(t, opts, first.ID, "shared.txt", "first\n")
	writeTaskCommit(t, opts, second.ID, "shared.txt", "second\n")
	if _, err := SyncAccepted(context.Background(), opts, first); err != nil {
		t.Fatal(err)
	}
	state, err := SyncAccepted(context.Background(), opts, second)
	if err == nil || !strings.Contains(err.Error(), "cherry-pick") {
		t.Fatalf("expected conflict, state=%+v err=%v", state, err)
	}
	if state.Blocker == "" || len(state.PendingSync) != 1 || state.PendingSync[0] != second.ID {
		t.Fatalf("state = %+v", state)
	}
}

func TestSyncAcceptedRollsBackFailedRepairValidation(t *testing.T) {
	opts := testOptions(t)
	first := taskgraph.Task{ID: "task-001", Title: "First"}
	second := taskgraph.Task{ID: "task-002", Title: "Second"}
	writeTaskCommit(t, opts, first.ID, "shared.txt", "first\n")
	writeTaskCommit(t, opts, second.ID, "shared.txt", "second\n")
	state, err := SyncAccepted(context.Background(), opts, first)
	if err != nil {
		t.Fatal(err)
	}
	previousHead := state.HeadCommit
	repairs := 0
	opts.Repairer = func(_ context.Context, req RepairRequest) error {
		repairs++
		return os.WriteFile(filepath.Join(req.IntegrationWorktree, "shared.txt"), []byte(fmt.Sprintf("resolved-%d\n", repairs)), 0o644)
	}
	opts.Validator = func(context.Context, string, taskgraph.Task) error {
		return os.ErrInvalid
	}
	opts.Reviewer = func(context.Context, string, taskgraph.Task) error {
		return nil
	}
	if _, err := SyncAccepted(context.Background(), opts, second); err == nil || !strings.Contains(err.Error(), "validate integration repair") {
		t.Fatalf("expected repair validation failure, got %v", err)
	}
	head, err := argoragit.HeadCommit(context.Background(), state.Worktree)
	if err != nil {
		t.Fatal(err)
	}
	if head != previousHead {
		t.Fatalf("integration head = %s, want rollback to %s", head, previousHead)
	}
	clean, err := argoragit.WorktreeClean(context.Background(), state.Worktree)
	if err != nil || !clean {
		t.Fatalf("integration worktree clean = %v err=%v", clean, err)
	}
}

func TestSyncAcceptedReworksFailedRepairValidation(t *testing.T) {
	opts := testOptions(t)
	first := taskgraph.Task{ID: "task-001", Title: "First"}
	second := taskgraph.Task{ID: "task-002", Title: "Second"}
	writeTaskCommit(t, opts, first.ID, "shared.txt", "first\n")
	writeTaskCommit(t, opts, second.ID, "shared.txt", "second\n")
	if _, err := SyncAccepted(context.Background(), opts, first); err != nil {
		t.Fatal(err)
	}
	repairs := 0
	opts.Repairer = func(_ context.Context, req RepairRequest) error {
		repairs++
		if repairs == 1 {
			return os.WriteFile(filepath.Join(req.IntegrationWorktree, "shared.txt"), []byte("resolved\n"), 0o644)
		}
		if !strings.Contains(req.Error, "validate integration repair") {
			t.Fatalf("repair feedback = %q", req.Error)
		}
		return os.WriteFile(filepath.Join(req.IntegrationWorktree, "follow-up.txt"), []byte("fixed\n"), 0o644)
	}
	validations := 0
	opts.Validator = func(context.Context, string, taskgraph.Task) error {
		validations++
		if validations == 1 {
			return os.ErrInvalid
		}
		return nil
	}
	opts.Reviewer = func(context.Context, string, taskgraph.Task) error {
		return nil
	}
	state, err := SyncAccepted(context.Background(), opts, second)
	if err != nil {
		t.Fatal(err)
	}
	if repairs != 2 || validations != 2 || len(state.IntegratedTasks[second.ID].Commits) != 2 {
		t.Fatalf("repairs=%d validations=%d state=%+v", repairs, validations, state)
	}
}

func testOptions(t *testing.T) Options {
	t.Helper()
	repo := t.TempDir()
	run(t, repo, "git", "init")
	run(t, repo, "git", "config", "user.email", "test@example.com")
	run(t, repo, "git", "config", "user.name", "Test User")
	if err := os.WriteFile(filepath.Join(repo, "README.md"), []byte("# Test\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	run(t, repo, "git", "add", ".")
	run(t, repo, "git", "commit", "-m", "init")
	return Options{
		Project:      registry.Project{ID: "project", RepoPath: repo},
		Run:          runpkg.Record{ID: "run-1", Path: filepath.Join(repo, ".argora", "runs", "run-1")},
		BranchPrefix: "argora",
		WorktreesDir: filepath.Join(repo, ".argora", "worktrees"),
	}
}

func writeTaskCommit(t *testing.T, opts Options, taskID, name, content string) {
	t.Helper()
	branch := argoragit.BranchName(opts.BranchPrefix, opts.Run.ID, taskID)
	worktree := filepath.Join(t.TempDir(), taskID)
	if err := argoragit.EnsureWorktree(context.Background(), opts.Project.RepoPath, worktree, branch); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(worktree, name), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	run(t, worktree, "git", "add", ".")
	run(t, worktree, "git", "commit", "-m", "feat(test): "+taskID+"\n\nArgora-Task-ID: "+taskID)
}

func run(t *testing.T, dir, name string, args ...string) {
	t.Helper()
	cmd := exec.Command(name, args...)
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%s %v failed: %v\n%s", name, args, err, out)
	}
}
