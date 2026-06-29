package scheduler

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"argora/internal/decisions"
	argoragit "argora/internal/git"
	"argora/internal/registry"
	runpkg "argora/internal/run"
	"argora/internal/runner"
	"argora/internal/taskgraph"
	"argora/internal/tester"
	"argora/internal/workqueue"
)

func TestRunRespectsMaxParallel(t *testing.T) {
	var running int32
	var maxRunning int32
	executor := func(ctx context.Context, opts runner.Options) (runner.Result, error) {
		current := atomic.AddInt32(&running, 1)
		for {
			max := atomic.LoadInt32(&maxRunning)
			if current <= max || atomic.CompareAndSwapInt32(&maxRunning, max, current) {
				break
			}
		}
		time.Sleep(20 * time.Millisecond)
		atomic.AddInt32(&running, -1)
		return runner.Result{}, nil
	}

	status, err := Run(context.Background(), testOptions(t, graphWithTasks(
		task("task-001"),
		task("task-002"),
		task("task-003"),
	), executor))
	if err != nil {
		t.Fatalf("run failed: %v", err)
	}
	if status.Status != RunCompleted {
		t.Fatalf("expected completed, got %s", status.Status)
	}
	if got := atomic.LoadInt32(&maxRunning); got > 2 {
		t.Fatalf("expected max parallel <= 2, got %d", got)
	}
}

func TestRunWaitsForDependencies(t *testing.T) {
	var mu sync.Mutex
	var order []string
	executor := func(ctx context.Context, opts runner.Options) (runner.Result, error) {
		mu.Lock()
		order = append(order, opts.Task.ID)
		mu.Unlock()
		return runner.Result{}, nil
	}

	_, err := Run(context.Background(), testOptions(t, graphWithTasks(
		task("task-001"),
		taskWithDeps("task-002", "task-001"),
	), executor))
	if err != nil {
		t.Fatalf("run failed: %v", err)
	}
	if len(order) != 2 || order[0] != "task-001" || order[1] != "task-002" {
		t.Fatalf("unexpected order: %v", order)
	}
}

func TestRunBuildsDependentTaskOnAcceptedDependencyBranch(t *testing.T) {
	repo := makeSchedulerRepo(t)
	runDir := filepath.Join(t.TempDir(), "run")
	if err := os.MkdirAll(runDir, 0o755); err != nil {
		t.Fatal(err)
	}
	graph := graphWithTasks(
		task("task-001"),
		taskWithDeps("task-002", "task-001"),
	)
	opts := testOptions(t, graph, func(ctx context.Context, opts runner.Options) (runner.Result, error) {
		worktree := argoragit.WorktreePath(opts.WorktreesDir, opts.Project.ID, opts.Run.ID, opts.Task.ID)
		branch := argoragit.BranchName(opts.BranchPrefix, opts.Run.ID, opts.Task.ID)
		if err := argoragit.EnsureWorktreeFromRef(ctx, opts.Project.RepoPath, worktree, branch, opts.BaseRef); err != nil {
			return runner.Result{}, err
		}
		if opts.Task.ID == "task-001" {
			if err := os.WriteFile(filepath.Join(worktree, "upstream.txt"), []byte("ready\n"), 0o644); err != nil {
				return runner.Result{}, err
			}
		}
		if opts.Task.ID == "task-002" {
			if opts.BaseRef == "HEAD" {
				return runner.Result{}, errors.New("dependent task did not receive dependency base")
			}
			if out, err := schedulerGitOutput(worktree, "show", opts.BaseRef+":upstream.txt"); err != nil || !strings.Contains(out, "ready") {
				return runner.Result{}, fmt.Errorf("dependent base missing upstream output: %v %s", err, out)
			}
		}
		committed, err := argoragit.CommitAll(ctx, worktree, "argora: complete "+opts.Task.ID+" attempt 1")
		if err != nil {
			return runner.Result{}, err
		}
		if !committed && opts.Task.ID == "task-001" {
			return runner.Result{}, errors.New("expected upstream commit")
		}
		commit, _ := argoragit.HeadCommit(ctx, worktree)
		return runner.Result{LatestCommit: commit}, nil
	})
	opts.Project.RepoPath = repo
	opts.Run.Path = runDir
	opts.WorktreesDir = filepath.Join(t.TempDir(), "worktrees")
	opts.StatusPath = filepath.Join(runDir, "run-status.json")
	opts.ControlPath = filepath.Join(runDir, "run-control.json")
	opts.RetryCount = 0
	opts.Reviewer = func(context.Context, ReviewOptions) (ReviewResult, error) {
		return ReviewResult{Verdict: "pass", Summary: "ok"}, nil
	}

	status, err := Run(context.Background(), opts)
	if err != nil {
		t.Fatalf("run failed: %v", err)
	}
	if status.Status != RunCompleted || status.Tasks[1].Status != TaskAccepted {
		t.Fatalf("unexpected status: %+v", status)
	}
}

func TestRunBlocksDependentAfterFailure(t *testing.T) {
	executor := func(ctx context.Context, opts runner.Options) (runner.Result, error) {
		if opts.Task.ID == "task-001" {
			return runner.Result{}, errors.New("boom")
		}
		return runner.Result{}, nil
	}
	opts := testOptions(t, graphWithTasks(
		task("task-001"),
		taskWithDeps("task-002", "task-001"),
	), executor)
	opts.RetryCount = 0

	status, err := Run(context.Background(), opts)
	if err == nil {
		t.Fatal("expected failed run")
	}
	if status.Status != RunFailed {
		t.Fatalf("expected failed run, got %s", status.Status)
	}
	if status.Tasks[0].Status != TaskFailed || status.Tasks[1].Status != TaskBlocked {
		t.Fatalf("unexpected task statuses: %+v", status.Tasks)
	}
}

func TestRunRecordsBlockedTaskStatus(t *testing.T) {
	executor := func(ctx context.Context, opts runner.Options) (runner.Result, error) {
		return runner.Result{}, runner.BlockedError(errors.New("boundary blocked"))
	}
	opts := testOptions(t, graphWithTasks(task("task-001")), executor)
	opts.RetryCount = 0

	status, err := Run(context.Background(), opts)
	if err == nil {
		t.Fatal("expected blocked run")
	}
	if status.Status != RunBlocked {
		t.Fatalf("expected blocked run, got %s", status.Status)
	}
	if status.Tasks[0].Status != TaskBlocked {
		t.Fatalf("expected blocked task, got %+v", status.Tasks[0])
	}
}

func TestRunSynchronizesExistingWorkQueue(t *testing.T) {
	graph := graphWithTasks(task("task-001"))
	opts := testOptions(t, graph, func(ctx context.Context, opts runner.Options) (runner.Result, error) {
		return runner.Result{LatestCommit: "abc123"}, nil
	})
	opts.Reviewer = func(context.Context, ReviewOptions) (ReviewResult, error) {
		return ReviewResult{Verdict: "pass", Summary: "ok"}, nil
	}
	queue, err := workqueue.FromTaskGraph(graph, workqueue.MaterializeOptions{SourceArtifact: "approved-prd.md"})
	if err != nil {
		t.Fatal(err)
	}
	if err := workqueue.Save(workqueue.Path(opts.Run.Path), queue); err != nil {
		t.Fatal(err)
	}

	status, err := Run(context.Background(), opts)
	if err != nil {
		t.Fatalf("run failed: %v", err)
	}
	if status.Status != RunCompleted || status.Tasks[0].Status != TaskAccepted {
		t.Fatalf("status = %+v", status)
	}
	loaded, err := workqueue.Load(workqueue.Path(opts.Run.Path))
	if err != nil {
		t.Fatal(err)
	}
	if loaded.Status != workqueue.QueueCompleted || loaded.Items[0].Status != workqueue.StatusAccepted {
		t.Fatalf("queue = %+v", loaded)
	}
	if loaded.Items[0].ClaimedBy != "scheduler" || len(loaded.Items[0].Evidence) == 0 {
		t.Fatalf("queue item missing claim/evidence: %+v", loaded.Items[0])
	}
}

func TestRunRespectsPausedAndStoppedWorkQueue(t *testing.T) {
	tests := map[string]struct {
		mutate func(workqueue.Queue) (workqueue.Queue, error)
		want   string
		phase  string
		err    string
	}{
		"paused": {
			mutate: workqueue.Pause,
			want:   RunPaused,
			phase:  "work_queue_paused",
			err:    "paused",
		},
		"stopped": {
			mutate: workqueue.Stop,
			want:   RunStopped,
			phase:  "work_queue_stopped",
			err:    "stopped",
		},
	}
	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			ran := false
			graph := graphWithTasks(task("task-001"))
			opts := testOptions(t, graph, func(ctx context.Context, opts runner.Options) (runner.Result, error) {
				ran = true
				return runner.Result{LatestCommit: "abc123"}, nil
			})
			queue, err := workqueue.FromTaskGraph(graph, workqueue.MaterializeOptions{SourceArtifact: "approved-prd.md"})
			if err != nil {
				t.Fatal(err)
			}
			queue, err = tc.mutate(queue)
			if err != nil {
				t.Fatal(err)
			}
			if err := workqueue.Save(workqueue.Path(opts.Run.Path), queue); err != nil {
				t.Fatal(err)
			}
			status, err := Run(context.Background(), opts)
			if err == nil || !strings.Contains(err.Error(), tc.err) {
				t.Fatalf("expected %q error, got %v", tc.err, err)
			}
			if ran {
				t.Fatalf("executor should not run when queue is %s", name)
			}
			if status.Status != tc.want || status.Phase != tc.phase {
				t.Fatalf("status = %+v", status)
			}
			loaded, err := workqueue.Load(workqueue.Path(opts.Run.Path))
			if err != nil {
				t.Fatal(err)
			}
			if loaded.Items[0].Status != workqueue.StatusQueued {
				t.Fatalf("queue item should remain queued: %+v", loaded.Items[0])
			}
		})
	}
}

func TestRunSynchronizesBlockedWorkQueueItem(t *testing.T) {
	graph := graphWithTasks(task("task-001"))
	opts := testOptions(t, graph, func(ctx context.Context, opts runner.Options) (runner.Result, error) {
		return runner.Result{}, runner.BlockedError(errors.New("agent unavailable"))
	})
	opts.RetryCount = 0
	queue, err := workqueue.FromTaskGraph(graph, workqueue.MaterializeOptions{SourceArtifact: "approved-prd.md"})
	if err != nil {
		t.Fatal(err)
	}
	if err := workqueue.Save(workqueue.Path(opts.Run.Path), queue); err != nil {
		t.Fatal(err)
	}

	status, err := Run(context.Background(), opts)
	if err == nil {
		t.Fatalf("expected blocked run")
	}
	if status.Status != RunBlocked {
		t.Fatalf("status = %+v", status)
	}
	loaded, err := workqueue.Load(workqueue.Path(opts.Run.Path))
	if err != nil {
		t.Fatal(err)
	}
	if loaded.Status != workqueue.QueueBlocked || loaded.Items[0].Status != workqueue.StatusBlocked || !strings.Contains(loaded.Items[0].Blocker, "agent unavailable") {
		t.Fatalf("queue = %+v", loaded)
	}
}

func TestExplicitTaskRetrySynchronizesBlockedWorkQueueItem(t *testing.T) {
	graph := graphWithTasks(task("task-001"))
	opts := testOptions(t, graph, func(context.Context, runner.Options) (runner.Result, error) {
		return runner.Result{}, nil
	})
	queue, err := workqueue.FromTaskGraph(graph, workqueue.MaterializeOptions{SourceArtifact: "approved-prd.md"})
	if err != nil {
		t.Fatal(err)
	}
	queue.Items[0].Status = workqueue.StatusBlocked
	queue.Items[0].Blocker = "repository has no commits"
	queue.Status = workqueue.QueueBlocked
	if err := workqueue.Save(workqueue.Path(opts.Run.Path), queue); err != nil {
		t.Fatal(err)
	}

	SyncQueueTaskStarted(opts.Run, "task-001")
	loaded, err := workqueue.Load(workqueue.Path(opts.Run.Path))
	if err != nil {
		t.Fatal(err)
	}
	if loaded.Items[0].Status != workqueue.StatusInProgress || loaded.Items[0].Blocker != "" || loaded.Items[0].ClaimedBy != "scheduler" {
		t.Fatalf("queue item was not restarted cleanly: %+v", loaded.Items[0])
	}

	SyncQueueTaskFinished(opts.Run, &TaskStatus{
		ID:            "task-001",
		Status:        TaskAccepted,
		ReviewVerdict: "pass",
		ArtifactPaths: map[string]string{"review_json": "reviews/task-001-review.json"},
	})
	loaded, err = workqueue.Load(workqueue.Path(opts.Run.Path))
	if err != nil {
		t.Fatal(err)
	}
	if loaded.Status != workqueue.QueueCompleted || loaded.Items[0].Status != workqueue.StatusAccepted || len(loaded.Items[0].Evidence) == 0 {
		t.Fatalf("queue item was not accepted: %+v", loaded)
	}
}

func TestExplicitTaskRetrySynchronizesFailedWorkQueueItem(t *testing.T) {
	graph := graphWithTasks(task("task-001"))
	opts := testOptions(t, graph, func(context.Context, runner.Options) (runner.Result, error) {
		return runner.Result{}, nil
	})
	queue, err := workqueue.FromTaskGraph(graph, workqueue.MaterializeOptions{SourceArtifact: "approved-prd.md"})
	if err != nil {
		t.Fatal(err)
	}
	queue.Items[0].Status = workqueue.StatusFailed
	queue.Status = workqueue.QueueFailed
	if err := workqueue.Save(workqueue.Path(opts.Run.Path), queue); err != nil {
		t.Fatal(err)
	}

	SyncQueueTaskStarted(opts.Run, "task-001")
	loaded, err := workqueue.Load(workqueue.Path(opts.Run.Path))
	if err != nil {
		t.Fatal(err)
	}
	if loaded.Items[0].Status != workqueue.StatusInProgress {
		t.Fatalf("queue item = %+v", loaded.Items[0])
	}
}

func TestQueueTaskFinishedIsIdempotentForFailedItem(t *testing.T) {
	graph := graphWithTasks(task("task-001"))
	opts := testOptions(t, graph, func(context.Context, runner.Options) (runner.Result, error) {
		return runner.Result{}, nil
	})
	queue, err := workqueue.FromTaskGraph(graph, workqueue.MaterializeOptions{SourceArtifact: "approved-prd.md"})
	if err != nil {
		t.Fatal(err)
	}
	queue.Items[0].Status = workqueue.StatusFailed
	queue.Status = workqueue.QueueFailed
	if err := workqueue.Save(workqueue.Path(opts.Run.Path), queue); err != nil {
		t.Fatal(err)
	}
	SyncQueueTaskFinished(opts.Run, &TaskStatus{ID: "task-001", Status: TaskFailed, Error: "still failed"})
	events, _ := os.ReadFile(filepath.Join(opts.Run.Path, "events.ndjson"))
	if strings.Contains(string(events), "work_queue_sync_failed") {
		t.Fatalf("duplicate terminal sync should be idempotent:\n%s", events)
	}
}

func TestPreviousValidationFeedbackReturnsFailedReason(t *testing.T) {
	runPath := t.TempDir()
	testsPath := filepath.Join(runPath, "tests")
	if err := os.MkdirAll(testsPath, 0o755); err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(tester.Result{
		Status:        "fail",
		FailureReason: "build failed in prior job",
		Commands: []tester.CommandResult{{
			Command:       "npm test",
			ExitCode:      1,
			StdoutSummary: "assertion detail from stdout",
			StderrSummary: "warning detail from stderr",
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(testsPath, "task-001-test.json"), data, 0o644); err != nil {
		t.Fatal(err)
	}
	got := previousValidationFeedback(runPath, "task-001")
	for _, want := range []string{"build failed in prior job", "Failed command stdout:\nassertion detail from stdout", "Failed command stderr:\nwarning detail from stderr"} {
		if !strings.Contains(got, want) {
			t.Fatalf("feedback missing %q:\n%s", want, got)
		}
	}
}

func TestPreviousTaskFeedbackIncludesValidationAndReview(t *testing.T) {
	runPath := t.TempDir()
	for _, dir := range []string{"tests", "reviews"} {
		if err := os.MkdirAll(filepath.Join(runPath, dir), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	validation, err := json.Marshal(tester.Result{Status: "fail", FailureReason: "build failed in prior job"})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(runPath, "tests", "task-001-test.json"), validation, 0o644); err != nil {
		t.Fatal(err)
	}
	review := []byte(`{"verdict":"needs_changes","summary":"preserve variants when restoring products"}`)
	if err := os.WriteFile(filepath.Join(runPath, "reviews", "task-001-review.json"), review, 0o644); err != nil {
		t.Fatal(err)
	}
	got := previousTaskFeedback(runPath, "task-001")
	for _, want := range []string{"Previous validation feedback:", "build failed in prior job", "Previous reviewer feedback:", "preserve variants when restoring products"} {
		if !strings.Contains(got, want) {
			t.Fatalf("feedback missing %q:\n%s", want, got)
		}
	}
}

func TestRunLeavesUnstartedDependentQueueItemQueued(t *testing.T) {
	graph := graphWithTasks(task("task-001"), taskWithDeps("task-002", "task-001"))
	opts := testOptions(t, graph, func(ctx context.Context, opts runner.Options) (runner.Result, error) {
		return runner.Result{}, runner.BlockedError(errors.New("agent unavailable"))
	})
	opts.RetryCount = 0
	queue, err := workqueue.FromTaskGraph(graph, workqueue.MaterializeOptions{SourceArtifact: "approved-prd.md"})
	if err != nil {
		t.Fatal(err)
	}
	if err := workqueue.Save(workqueue.Path(opts.Run.Path), queue); err != nil {
		t.Fatal(err)
	}

	if _, err := Run(context.Background(), opts); err == nil {
		t.Fatalf("expected blocked run")
	}
	loaded, err := workqueue.Load(workqueue.Path(opts.Run.Path))
	if err != nil {
		t.Fatal(err)
	}
	if loaded.Items[0].Status != workqueue.StatusBlocked || loaded.Items[1].Status != workqueue.StatusQueued {
		t.Fatalf("queue = %+v", loaded)
	}
	events, err := os.ReadFile(filepath.Join(opts.Run.Path, "events.ndjson"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(events), "work_queue_sync_failed") {
		t.Fatalf("dependency propagation should not fail queue sync:\n%s", events)
	}
}

func TestRunUsesWorkQueueDependenciesAsSourceOfTruth(t *testing.T) {
	var ran []string
	graph := graphWithTasks(task("task-001"), taskWithDeps("task-002", "task-001"))
	opts := testOptions(t, graph, func(ctx context.Context, opts runner.Options) (runner.Result, error) {
		ran = append(ran, opts.Task.ID)
		return runner.Result{LatestCommit: opts.Task.ID + "-commit"}, nil
	})
	queue, err := workqueue.FromTaskGraph(graph, workqueue.MaterializeOptions{SourceArtifact: "approved-prd.md"})
	if err != nil {
		t.Fatal(err)
	}
	queue.Items[0].Status = workqueue.StatusAccepted
	queue.Items[0].Evidence = []workqueue.Evidence{{Type: "review", Path: "reviews/task-001-review.json"}}
	if err := workqueue.Save(workqueue.Path(opts.Run.Path), queue); err != nil {
		t.Fatal(err)
	}

	status, err := Run(context.Background(), opts)
	if err != nil {
		t.Fatalf("run failed: %v", err)
	}
	if len(ran) != 1 || ran[0] != "task-002" {
		t.Fatalf("scheduler should run only queue-claimable task-002, ran %v", ran)
	}
	if status.Status != RunCompleted || status.Tasks[0].Status != TaskAccepted || status.Tasks[1].Status != TaskCompleted {
		t.Fatalf("status = %+v", status)
	}
}

func TestRunBlocksOnStaleInProgressWorkQueueItem(t *testing.T) {
	graph := graphWithTasks(task("task-001"))
	opts := testOptions(t, graph, func(ctx context.Context, opts runner.Options) (runner.Result, error) {
		t.Fatalf("executor should not run stale queue item")
		return runner.Result{}, nil
	})
	queue, err := workqueue.FromTaskGraph(graph, workqueue.MaterializeOptions{SourceArtifact: "approved-prd.md"})
	if err != nil {
		t.Fatal(err)
	}
	queue, _, err = workqueue.ApplyTransition(queue, "task-001", workqueue.Transition{Status: workqueue.StatusClaimed, ClaimedBy: "worker-1"})
	if err != nil {
		t.Fatal(err)
	}
	queue, _, err = workqueue.ApplyTransition(queue, "task-001", workqueue.Transition{Status: workqueue.StatusInProgress})
	if err != nil {
		t.Fatal(err)
	}
	if err := workqueue.Save(workqueue.Path(opts.Run.Path), queue); err != nil {
		t.Fatal(err)
	}

	status, err := Run(context.Background(), opts)
	if err == nil {
		t.Fatalf("expected stale queue item to block run")
	}
	if status.Status != RunBlocked || !strings.Contains(status.Tasks[0].Error, "work recover") {
		t.Fatalf("status = %+v", status)
	}
}

func TestRunPreservesQueuedDependentsWhenWorkQueueNeedsRecovery(t *testing.T) {
	graph := graphWithTasks(task("task-001"), taskWithDeps("task-002", "task-001"))
	opts := testOptions(t, graph, func(ctx context.Context, opts runner.Options) (runner.Result, error) {
		t.Fatalf("executor should not run while queue recovery is required")
		return runner.Result{}, nil
	})
	queue, err := workqueue.FromTaskGraph(graph, workqueue.MaterializeOptions{SourceArtifact: "approved-prd.md"})
	if err != nil {
		t.Fatal(err)
	}
	queue, _, err = workqueue.ApplyTransition(queue, "task-001", workqueue.Transition{Status: workqueue.StatusClaimed, ClaimedBy: "worker-1"})
	if err != nil {
		t.Fatal(err)
	}
	queue, _, err = workqueue.ApplyTransition(queue, "task-001", workqueue.Transition{Status: workqueue.StatusInProgress})
	if err != nil {
		t.Fatal(err)
	}
	if err := workqueue.Save(workqueue.Path(opts.Run.Path), queue); err != nil {
		t.Fatal(err)
	}

	status, err := Run(context.Background(), opts)
	if err == nil {
		t.Fatalf("expected stale queue item to block run")
	}
	if status.Status != RunBlocked || !strings.Contains(status.Tasks[0].Error, "work recover") {
		t.Fatalf("status = %+v", status)
	}
	if status.Tasks[1].Status != TaskPending || status.Tasks[1].Error != "" {
		t.Fatalf("dependent task should remain queued, status = %+v", status.Tasks[1])
	}
	loaded, err := workqueue.Load(workqueue.Path(opts.Run.Path))
	if err != nil {
		t.Fatal(err)
	}
	if loaded.Items[1].Status != workqueue.StatusQueued || loaded.Items[1].Blocker != "" {
		t.Fatalf("dependent work item should remain queued, item = %+v", loaded.Items[1])
	}
}

func TestRunExecutesFollowUpWorkOnlyInQueue(t *testing.T) {
	var ran []string
	graph := graphWithTasks(task("task-001"))
	opts := testOptions(t, graph, func(ctx context.Context, opts runner.Options) (runner.Result, error) {
		ran = append(ran, opts.Task.ID)
		return runner.Result{LatestCommit: opts.Task.ID + "-commit"}, nil
	})
	queue, err := workqueue.FromTaskGraph(graph, workqueue.MaterializeOptions{SourceArtifact: "approved-prd.md"})
	if err != nil {
		t.Fatal(err)
	}
	queue.Items[0].Status = workqueue.StatusAccepted
	queue.Items[0].Evidence = []workqueue.Evidence{{Type: "review", Path: "reviews/task-001-review.json"}}
	followUp := validQueueItem("task-001-rework-001")
	followUp.Type = "rework_task"
	followUp.SourceWorkID = "task-001"
	followUp.DependsOn = []string{"task-001"}
	queue, err = workqueue.AppendItems(queue, []workqueue.Item{followUp}, workqueue.AppendOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if err := workqueue.Save(workqueue.Path(opts.Run.Path), queue); err != nil {
		t.Fatal(err)
	}

	status, err := Run(context.Background(), opts)
	if err != nil {
		t.Fatalf("run failed: %v", err)
	}
	if len(ran) != 1 || ran[0] != "task-001-rework-001" {
		t.Fatalf("scheduler should run only queue-only follow-up work, ran %v", ran)
	}
	if len(status.Tasks) != 2 || status.Tasks[1].ID != "task-001-rework-001" || status.Tasks[1].Status != TaskCompleted {
		t.Fatalf("status = %+v", status)
	}
}

func TestRunRequiresOwnerDecisionForHighRiskQueueWork(t *testing.T) {
	var ran []string
	graph := graphWithTasks(task("task-001"))
	opts := testOptions(t, graph, func(ctx context.Context, opts runner.Options) (runner.Result, error) {
		ran = append(ran, opts.Task.ID)
		return runner.Result{LatestCommit: opts.Task.ID + "-commit"}, nil
	})
	queue, err := workqueue.FromTaskGraph(graph, workqueue.MaterializeOptions{SourceArtifact: "approved-prd.md"})
	if err != nil {
		t.Fatal(err)
	}
	queue.Items[0].Status = workqueue.StatusAccepted
	queue.Items[0].Evidence = []workqueue.Evidence{{Type: "review", Path: "reviews/task-001-review.json"}}
	followUp := validQueueItem("task-001-architecture-change-001")
	followUp.Type = "rework_task"
	followUp.Title = "Change architecture"
	followUp.RiskLevel = "high"
	followUp.SourceWorkID = "task-001"
	followUp.DependsOn = []string{"task-001"}
	queue, err = workqueue.AppendItems(queue, []workqueue.Item{followUp}, workqueue.AppendOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if err := workqueue.Save(workqueue.Path(opts.Run.Path), queue); err != nil {
		t.Fatal(err)
	}

	status, err := Run(context.Background(), opts)
	if err == nil {
		t.Fatalf("expected high-risk queue work to require owner decision")
	}
	if status.Status != RunNeedsHumanDecision || len(status.PendingDecisions) != 1 {
		t.Fatalf("status = %+v", status)
	}
	if len(ran) != 0 {
		t.Fatalf("high-risk work should not run before approval: %v", ran)
	}
	decision, _, err := decisions.LoadByID(opts.Run.Path, "high-risk-work-task-001-architecture-change-001")
	if err != nil {
		t.Fatal(err)
	}
	if decision.Type != decisions.TypeHighRiskWork || decision.TaskID != "task-001-architecture-change-001" || !decision.BlocksRun {
		t.Fatalf("decision = %+v", decision)
	}

	if _, _, err := decisions.Resolve(opts.Run.Path, decision.ID, "approve", "ok", time.Now()); err != nil {
		t.Fatal(err)
	}
	status, err = Run(context.Background(), opts)
	if err != nil {
		t.Fatalf("approved high-risk work should run: %v", err)
	}
	if len(ran) != 1 || ran[0] != "task-001-architecture-change-001" {
		t.Fatalf("approved high-risk work should run exactly once, status=%+v ran=%v", status, ran)
	}
}

func TestRunQueuesReviewerFollowUpAndExecutesOnNextRun(t *testing.T) {
	var ran []string
	graph := graphWithTasks(task("task-001"))
	opts := testOptions(t, graph, func(ctx context.Context, opts runner.Options) (runner.Result, error) {
		ran = append(ran, opts.Task.ID)
		return runner.Result{LatestCommit: opts.Task.ID + "-commit"}, nil
	})
	queue, err := workqueue.FromTaskGraph(graph, workqueue.MaterializeOptions{SourceArtifact: "approved-prd.md"})
	if err != nil {
		t.Fatal(err)
	}
	if err := workqueue.Save(workqueue.Path(opts.Run.Path), queue); err != nil {
		t.Fatal(err)
	}
	opts.Reviewer = func(ctx context.Context, reviewOpts ReviewOptions) (ReviewResult, error) {
		reviewPath := filepath.Join(opts.Run.Path, "reviews", reviewOpts.Task.ID+"-review.json")
		if err := os.MkdirAll(filepath.Dir(reviewPath), 0o755); err != nil {
			return ReviewResult{}, err
		}
		body := `{"verdict":"pass","summary":"ok","blocking_issues":[],"non_blocking_issues":[],"security_concerns":[],"test_concerns":[],"confidence":0.9}`
		if reviewOpts.Task.ID == "task-001" {
			body = `{
				"verdict":"pass",
				"summary":"ok",
				"blocking_issues":[],
				"non_blocking_issues":[],
				"security_concerns":[],
				"test_concerns":[],
				"follow_up_work":[{
					"type":"validation_task",
					"title":"Add focused validation",
					"description":"Add a focused validation command.",
					"assigned_role":"tester",
					"risk_level":"low",
					"allowed_files":["internal/tester/**"],
					"acceptance_criteria":["validation is focused"],
					"validation_commands":["go test ./internal/tester"]
				}],
				"confidence":0.9
			}`
		}
		if err := os.WriteFile(reviewPath, []byte(body), 0o644); err != nil {
			return ReviewResult{}, err
		}
		return ReviewResult{Verdict: "pass", Summary: "ok", Path: reviewPath}, nil
	}

	status, err := Run(context.Background(), opts)
	if err != nil {
		t.Fatalf("first run failed: %v", err)
	}
	if status.Status != RunCompleted || len(ran) != 1 || ran[0] != "task-001" {
		t.Fatalf("first run status=%+v ran=%v", status, ran)
	}
	queue, err = workqueue.Load(workqueue.Path(opts.Run.Path))
	if err != nil {
		t.Fatal(err)
	}
	if len(queue.Items) != 2 || queue.Items[1].ID != "task-001-validation-task-001" || queue.Items[1].Status != workqueue.StatusQueued {
		t.Fatalf("queue after first run = %+v", queue)
	}

	ran = nil
	status, err = Run(context.Background(), opts)
	if err != nil {
		t.Fatalf("second run failed: %v", err)
	}
	if len(ran) != 1 || ran[0] != "task-001-validation-task-001" {
		t.Fatalf("second run should execute follow-up only, status=%+v ran=%v", status, ran)
	}
	queue, err = workqueue.Load(workqueue.Path(opts.Run.Path))
	if err != nil {
		t.Fatal(err)
	}
	if queue.Items[1].Status != workqueue.StatusAccepted {
		t.Fatalf("follow-up not accepted: %+v", queue.Items[1])
	}
	assertSchedulerFileContains(t, filepath.Join(opts.Run.Path, "events.ndjson"), "follow_up_work_queued")
}

func TestRunQueuesWorkerFollowUpAndExecutesOnNextRun(t *testing.T) {
	var ran []string
	graph := graphWithTasks(task("task-001"))
	opts := testOptions(t, graph, func(ctx context.Context, opts runner.Options) (runner.Result, error) {
		ran = append(ran, opts.Task.ID)
		resultPath := filepath.Join(opts.Run.Path, "results", opts.Task.ID+"-result.md")
		if err := os.MkdirAll(filepath.Dir(resultPath), 0o755); err != nil {
			return runner.Result{}, err
		}
		body := "worker completed\n"
		if opts.Task.ID == "task-001" {
			body += `{
				"follow_up_work": [{
					"type":"validation_task",
					"title":"Check edge case",
					"description":"Validate the edge case.",
					"assigned_role":"tester",
					"risk_level":"low",
					"allowed_files":["internal/tester/**"],
					"acceptance_criteria":["edge case is validated"],
					"validation_commands":["go test ./internal/tester"]
				}]
			}`
		}
		if err := os.WriteFile(resultPath, []byte(body), 0o644); err != nil {
			return runner.Result{}, err
		}
		return runner.Result{LatestCommit: opts.Task.ID + "-commit"}, nil
	})
	queue, err := workqueue.FromTaskGraph(graph, workqueue.MaterializeOptions{SourceArtifact: "approved-prd.md"})
	if err != nil {
		t.Fatal(err)
	}
	if err := workqueue.Save(workqueue.Path(opts.Run.Path), queue); err != nil {
		t.Fatal(err)
	}
	opts.Reviewer = func(ctx context.Context, reviewOpts ReviewOptions) (ReviewResult, error) {
		return ReviewResult{Verdict: "pass", Summary: "ok"}, nil
	}

	status, err := Run(context.Background(), opts)
	if err != nil {
		t.Fatalf("first run failed: %v", err)
	}
	if status.Status != RunCompleted || len(ran) != 1 || ran[0] != "task-001" {
		t.Fatalf("first run status=%+v ran=%v", status, ran)
	}
	queue, err = workqueue.Load(workqueue.Path(opts.Run.Path))
	if err != nil {
		t.Fatal(err)
	}
	if len(queue.Items) != 2 || queue.Items[1].ID != "task-001-validation-task-001" || queue.Items[1].CreatedBy != "worker-agent" {
		t.Fatalf("queue after first run = %+v", queue)
	}

	ran = nil
	status, err = Run(context.Background(), opts)
	if err != nil {
		t.Fatalf("second run failed: %v", err)
	}
	if len(ran) != 1 || ran[0] != "task-001-validation-task-001" {
		t.Fatalf("second run should execute worker follow-up only, status=%+v ran=%v", status, ran)
	}
}

func TestRunRetriesWholeTask(t *testing.T) {
	attempts := 0
	removes := 0
	secondFeedback := ""
	executor := func(ctx context.Context, opts runner.Options) (runner.Result, error) {
		attempts++
		if attempts == 1 {
			return runner.Result{}, errors.New("first attempt failed")
		}
		secondFeedback = opts.ReviewFeedback
		return runner.Result{}, nil
	}
	opts := testOptions(t, graphWithTasks(task("task-001")), executor)
	opts.RemoveWorktree = func(ctx context.Context, repoRoot, worktreePath string) error {
		removes++
		return nil
	}

	status, err := Run(context.Background(), opts)
	if err != nil {
		t.Fatalf("run failed: %v", err)
	}
	if attempts != 2 || removes != 0 || !strings.Contains(secondFeedback, "first attempt failed") {
		t.Fatalf("expected one feedback-driven retry preserving worktree, attempts=%d removes=%d feedback=%q", attempts, removes, secondFeedback)
	}
	if status.Tasks[0].Attempts != 2 || status.Tasks[0].Status != TaskCompleted {
		t.Fatalf("unexpected status: %+v", status.Tasks[0])
	}
	if status.Tasks[0].LastEventAt == "" || status.Tasks[0].DurationMS < 0 {
		t.Fatalf("missing observability fields: %+v", status.Tasks[0])
	}
	if status.Tasks[0].ArtifactPaths["test_json"] == "" {
		t.Fatalf("missing artifact paths: %+v", status.Tasks[0].ArtifactPaths)
	}
	assertSchedulerFileContains(t, opts.StatusPath, "artifact_paths")
	assertSchedulerFileContains(t, filepath.Join(filepath.Dir(opts.StatusPath), "events.ndjson"), "scheduler_rework_scheduled")
}

func TestRunExplicitRetryPreservesExistingWorktree(t *testing.T) {
	removes := 0
	opts := testOptions(t, graphWithTasks(task("task-001")), func(ctx context.Context, opts runner.Options) (runner.Result, error) {
		return runner.Result{}, nil
	})
	opts.RetryCount = 0
	opts.RemoveWorktree = func(ctx context.Context, repoRoot, worktreePath string) error {
		removes++
		return nil
	}
	if err := WriteStatus(opts.StatusPath, Status{
		RunID:  opts.Run.ID,
		Status: RunFailed,
		Tasks: []TaskStatus{{
			ID:       "task-001",
			Status:   TaskFailed,
			Attempts: 1,
			Error:    "validation failed",
		}},
	}); err != nil {
		t.Fatal(err)
	}

	status, err := Run(context.Background(), opts)
	if err != nil {
		t.Fatalf("run failed: %v", err)
	}
	if removes != 0 {
		t.Fatalf("explicit retry should preserve existing worktree, removes=%d", removes)
	}
	if status.Tasks[0].Attempts != 2 || status.Tasks[0].Status != TaskCompleted {
		t.Fatalf("unexpected status: %+v", status.Tasks[0])
	}
}

func TestRunReworksAfterReviewNeedsChanges(t *testing.T) {
	workerAttempts := 0
	reviewAttempts := 0
	removes := 0
	executor := func(ctx context.Context, opts runner.Options) (runner.Result, error) {
		workerAttempts++
		if opts.Attempt == 2 && !strings.Contains(opts.ReviewFeedback, "needs_changes") {
			t.Fatalf("rework prompt missing review feedback: %q", opts.ReviewFeedback)
		}
		return runner.Result{LatestCommit: "commit"}, nil
	}
	opts := testOptions(t, graphWithTasks(task("task-001")), executor)
	opts.RetryCount = 0
	opts.ReworkLimit = 1
	opts.RemoveWorktree = func(ctx context.Context, repoRoot, worktreePath string) error {
		removes++
		return nil
	}
	opts.Reviewer = func(ctx context.Context, opts ReviewOptions) (ReviewResult, error) {
		reviewAttempts++
		if reviewAttempts == 1 {
			return ReviewResult{Verdict: "needs_changes", Summary: "Please tighten the implementation."}, nil
		}
		return ReviewResult{Verdict: "pass", Summary: "Looks good."}, nil
	}

	status, err := Run(context.Background(), opts)
	if err != nil {
		t.Fatalf("run failed: %v", err)
	}
	if workerAttempts != 2 || reviewAttempts != 2 {
		t.Fatalf("expected worker/review rework, worker=%d review=%d", workerAttempts, reviewAttempts)
	}
	if removes != 0 {
		t.Fatalf("review-driven rework should reuse task worktree, removes=%d", removes)
	}
	if status.Tasks[0].Attempts != 2 || status.Tasks[0].Status != TaskAccepted || status.Tasks[0].ReviewVerdict != "pass" {
		t.Fatalf("unexpected status: %+v", status.Tasks[0])
	}
	if status.Tasks[0].LatestCommit != "commit" {
		t.Fatalf("missing latest commit: %+v", status.Tasks[0])
	}
	assertSchedulerFileContains(t, filepath.Join(filepath.Dir(opts.StatusPath), "attempts", "task-001", "001", "review-feedback.txt"), "needs_changes")
	assertSchedulerFileContains(t, filepath.Join(filepath.Dir(opts.StatusPath), "events.ndjson"), "scheduler_rework_scheduled")
}

func TestRunRetriesReviewerFailureWithoutReworkingWorker(t *testing.T) {
	workerAttempts := 0
	reviewAttempts := 0
	opts := testOptions(t, graphWithTasks(task("task-001")), func(ctx context.Context, opts runner.Options) (runner.Result, error) {
		workerAttempts++
		return runner.Result{LatestCommit: "commit"}, nil
	})
	opts.RetryCount = 0
	opts.ReworkLimit = 0
	opts.Reviewer = func(ctx context.Context, opts ReviewOptions) (ReviewResult, error) {
		reviewAttempts++
		if reviewAttempts == 1 {
			return ReviewResult{}, errors.New("reviewer output was not valid JSON")
		}
		return ReviewResult{Verdict: "pass", Summary: "Looks good."}, nil
	}

	status, err := Run(context.Background(), opts)
	if err != nil {
		t.Fatalf("run failed: %v", err)
	}
	if workerAttempts != 1 || reviewAttempts != 2 {
		t.Fatalf("review retry should not rework worker, worker=%d review=%d", workerAttempts, reviewAttempts)
	}
	if status.Tasks[0].Attempts != 1 || status.Tasks[0].Status != TaskAccepted {
		t.Fatalf("unexpected status: %+v", status.Tasks[0])
	}
	assertSchedulerFileContains(t, filepath.Join(filepath.Dir(opts.StatusPath), "events.ndjson"), "review_retry_scheduled")
	assertSchedulerFileContains(t, filepath.Join(filepath.Dir(opts.StatusPath), "attempts", "task-001", "001", "review-error-001.txt"), "not valid JSON")
}

func TestRunFailsAfterReviewReworkExhausted(t *testing.T) {
	workerAttempts := 0
	opts := testOptions(t, graphWithTasks(task("task-001")), func(ctx context.Context, opts runner.Options) (runner.Result, error) {
		workerAttempts++
		return runner.Result{}, nil
	})
	opts.RetryCount = 0
	opts.ReworkLimit = 1
	opts.Reviewer = func(ctx context.Context, opts ReviewOptions) (ReviewResult, error) {
		return ReviewResult{Verdict: "needs_changes", Summary: "Still not right."}, nil
	}

	status, err := Run(context.Background(), opts)
	if err == nil {
		t.Fatalf("expected exhausted review failure, got %v", err)
	}
	if workerAttempts != 2 || status.Status != RunFailed || status.Tasks[0].Status != TaskFailed {
		t.Fatalf("unexpected exhausted status: attempts=%d status=%+v", workerAttempts, status)
	}
	assertSchedulerFileContains(t, filepath.Join(filepath.Dir(opts.StatusPath), "attempts", "task-001", "002", "review-feedback.txt"), "needs_changes")
}

func TestRunResumesFailedTaskWithNextAttempt(t *testing.T) {
	calls := 0
	opts := testOptions(t, graphWithTasks(task("task-001")), func(ctx context.Context, opts runner.Options) (runner.Result, error) {
		calls++
		return runner.Result{}, errors.New("temporary quota failure")
	})
	opts.RetryCount = 0

	status, err := Run(context.Background(), opts)
	if err == nil || status.Tasks[0].Attempts != 1 || status.Tasks[0].Status != TaskFailed {
		t.Fatalf("expected initial failed attempt, status=%+v err=%v", status, err)
	}

	opts.Executor = func(ctx context.Context, opts runner.Options) (runner.Result, error) {
		calls++
		if opts.Attempt != 2 {
			t.Fatalf("resume attempt = %d, want 2", opts.Attempt)
		}
		return runner.Result{}, nil
	}
	status, err = Run(context.Background(), opts)
	if err != nil {
		t.Fatalf("resume failed: %v", err)
	}
	if calls != 2 || status.Status != RunCompleted || status.Tasks[0].Attempts != 2 || status.Tasks[0].Status != TaskCompleted {
		t.Fatalf("unexpected resumed status calls=%d status=%+v", calls, status)
	}
	assertSchedulerFileContains(t, filepath.Join(filepath.Dir(opts.StatusPath), "events.ndjson"), "run_resumed")
	assertSchedulerFileContains(t, filepath.Join(filepath.Dir(opts.StatusPath), "events.ndjson"), "task_requeued")
}

func TestRunResumeSkipsAcceptedTask(t *testing.T) {
	opts := testOptions(t, graphWithTasks(task("task-001")), func(context.Context, runner.Options) (runner.Result, error) {
		t.Fatalf("executor should not be called for completed run")
		return runner.Result{}, nil
	})
	if err := WriteStatus(opts.StatusPath, Status{
		RunID:  opts.Run.ID,
		Status: RunCompleted,
		Phase:  RunCompleted,
		Tasks: []TaskStatus{{
			ID:       "task-001",
			Status:   TaskAccepted,
			Phase:    "accepted",
			Attempts: 1,
		}},
	}); err != nil {
		t.Fatal(err)
	}
	status, err := Run(context.Background(), opts)
	if err != nil {
		t.Fatalf("completed resume should be no-op: %v", err)
	}
	if status.Status != RunCompleted || status.Tasks[0].Attempts != 1 {
		t.Fatalf("unexpected completed no-op status: %+v", status)
	}
}

func TestRunResumeRequeuesDependencyBlockedTask(t *testing.T) {
	var order []string
	opts := testOptions(t, graphWithTasks(
		task("task-001"),
		taskWithDeps("task-002", "task-001"),
	), func(ctx context.Context, opts runner.Options) (runner.Result, error) {
		order = append(order, opts.Task.ID)
		if opts.Task.ID == "task-001" {
			return runner.Result{}, errors.New("temporary quota failure")
		}
		return runner.Result{}, nil
	})
	opts.RetryCount = 0

	status, err := Run(context.Background(), opts)
	if err == nil || status.Tasks[0].Status != TaskFailed || status.Tasks[1].Status != TaskBlocked {
		t.Fatalf("expected dependency block, status=%+v err=%v", status, err)
	}

	opts.Executor = func(ctx context.Context, opts runner.Options) (runner.Result, error) {
		order = append(order, opts.Task.ID)
		return runner.Result{}, nil
	}
	status, err = Run(context.Background(), opts)
	if err != nil {
		t.Fatalf("resume failed: %v", err)
	}
	if status.Status != RunCompleted || status.Tasks[0].Status != TaskCompleted || status.Tasks[1].Status != TaskCompleted {
		t.Fatalf("unexpected resumed dependency status: %+v", status)
	}
	if got := strings.Join(order, ","); got != "task-001,task-001,task-002" {
		t.Fatalf("unexpected execution order: %s", got)
	}
}

func TestRunStopsBeforeDispatch(t *testing.T) {
	called := false
	opts := testOptions(t, graphWithTasks(task("task-001")), func(context.Context, runner.Options) (runner.Result, error) {
		called = true
		return runner.Result{}, nil
	})
	if err := WriteControl(opts.ControlPath, Control{Status: RunStopped}); err != nil {
		t.Fatal(err)
	}

	status, err := Run(context.Background(), opts)
	if err == nil || !strings.Contains(err.Error(), "stopped") {
		t.Fatalf("expected stopped error, got %v", err)
	}
	if called {
		t.Fatalf("executor should not be called after stop")
	}
	if status.Status != RunStopped {
		t.Fatalf("status = %+v", status)
	}
}

func TestRunStopsForBlockingHumanDecision(t *testing.T) {
	called := false
	opts := testOptions(t, graphWithTasks(task("task-001")), func(context.Context, runner.Options) (runner.Result, error) {
		called = true
		return runner.Result{}, nil
	})
	if _, _, err := decisions.Request(opts.Run.Path, decisions.Decision{
		ID:        "task-graph-risk",
		Type:      decisions.TypeTaskGraphRisk,
		Title:     "Approve high risk",
		Reason:    "High-risk task graph.",
		Choices:   []decisions.Choice{{ID: "approve", Label: "Approve"}},
		BlocksRun: true,
	}, time.Now()); err != nil {
		t.Fatal(err)
	}

	status, err := Run(context.Background(), opts)
	if err == nil || !strings.Contains(err.Error(), "needs human decision") {
		t.Fatalf("expected human decision error, got %v", err)
	}
	if called {
		t.Fatalf("executor should not run while human decision is pending")
	}
	if status.Status != RunNeedsHumanDecision || len(status.PendingDecisions) != 1 {
		t.Fatalf("unexpected status: %+v", status)
	}
}

func TestAggregateStatuses(t *testing.T) {
	if got := Aggregate([]TaskStatus{{Status: TaskCompleted}}); got != RunCompleted {
		t.Fatalf("expected completed, got %s", got)
	}
	if got := Aggregate([]TaskStatus{{Status: TaskCompleted}, {Status: TaskBlocked}}); got != RunBlocked {
		t.Fatalf("expected blocked, got %s", got)
	}
	if got := Aggregate([]TaskStatus{{Status: TaskFailed}, {Status: TaskBlocked}}); got != RunFailed {
		t.Fatalf("expected failed, got %s", got)
	}
}

func TestWriteStatusSummarizesLongTaskErrors(t *testing.T) {
	path := filepath.Join(t.TempDir(), "run-status.json")
	longError := "quota-page-" + strings.Repeat("x", 2000)
	if err := WriteStatus(path, Status{
		RunID:  "run-1",
		Status: RunFailed,
		Tasks: []TaskStatus{{
			ID:     "task-001",
			Status: TaskFailed,
			Error:  longError,
			ArtifactPaths: map[string]string{
				"error_log": filepath.Join("logs", "task-001", "001", "worker-error.log"),
			},
		}},
	}); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	text := string(data)
	if strings.Contains(text, longError) {
		t.Fatalf("status should not contain full long error")
	}
	if !strings.Contains(text, "truncated") || !strings.Contains(text, "error_log") {
		t.Fatalf("status missing summary/log path:\n%s", text)
	}
}

func testOptions(t *testing.T, graph taskgraph.Graph, executor Executor) Options {
	t.Helper()
	temp := t.TempDir()
	return Options{
		Project: registry.Project{
			ID:       "argora",
			RepoPath: temp,
		},
		Run: runpkg.Record{
			ID:   graph.RunID,
			Path: temp,
		},
		Graph:          graph,
		WorktreesDir:   filepath.Join(temp, "worktrees"),
		BranchPrefix:   "argora",
		MaxParallel:    2,
		RetryCount:     1,
		StatusPath:     filepath.Join(temp, "run-status.json"),
		ControlPath:    filepath.Join(temp, "run-control.json"),
		Executor:       executor,
		RemoveWorktree: func(context.Context, string, string) error { return nil },
	}
}

func graphWithTasks(tasks ...taskgraph.Task) taskgraph.Graph {
	return taskgraph.Graph{RunID: "2026-05-09-1000-test", Tasks: tasks}
}

func task(id string) taskgraph.Task {
	return taskWithDeps(id)
}

func taskWithDeps(id string, deps ...string) taskgraph.Task {
	return taskgraph.Task{
		ID:                 id,
		Title:              "Task " + id,
		Description:        "Do work.",
		AssignedAgent:      "backend-engineer",
		Dependencies:       deps,
		AcceptanceCriteria: []string{"Done"},
		ValidationCommands: []string{"go test ./..."},
		RiskLevel:          "low",
	}
}

func validQueueItem(id string) workqueue.Item {
	return workqueue.Item{
		ID:                 id,
		Type:               "implementation_task",
		Title:              "Task " + id,
		Description:        "Do follow-up work.",
		AssignedRole:       "backend-engineer",
		Status:             workqueue.StatusQueued,
		SourceArtifact:     "approved-prd.md",
		CreatedBy:          "tester",
		RiskLevel:          "low",
		AcceptanceCriteria: []string{"Done"},
		ValidationCommands: []string{"go test ./..."},
	}
}

func assertSchedulerFileContains(t *testing.T, path, want string) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), want) {
		t.Fatalf("%s missing %q:\n%s", path, want, string(data))
	}
}

func makeSchedulerRepo(t *testing.T) string {
	t.Helper()
	repo := t.TempDir()
	schedulerRun(t, repo, "git", "init")
	schedulerRun(t, repo, "git", "config", "user.email", "test@example.com")
	schedulerRun(t, repo, "git", "config", "user.name", "Test User")
	if err := os.WriteFile(filepath.Join(repo, "README.md"), []byte("# Test\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	schedulerRun(t, repo, "git", "add", ".")
	schedulerRun(t, repo, "git", "commit", "-m", "init")
	return repo
}

func schedulerRun(t *testing.T, dir, name string, args ...string) {
	t.Helper()
	cmd := exec.Command(name, args...)
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%s %v failed: %v\n%s", name, args, err, string(out))
	}
}

func schedulerGitOutput(dir string, args ...string) (string, error) {
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	return string(out), err
}
