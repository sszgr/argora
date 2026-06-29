package scheduler

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"argora/internal/agents"
	"argora/internal/decisions"
	argoragit "argora/internal/git"
	"argora/internal/registry"
	runpkg "argora/internal/run"
	"argora/internal/runintegration"
	"argora/internal/runner"
	"argora/internal/taskgraph"
	"argora/internal/tester"
	"argora/internal/trace"
	"argora/internal/workqueue"
)

const (
	TaskPending     = "pending"
	TaskRunning     = "running"
	TaskCompleted   = "completed"
	TaskFailed      = "failed"
	TaskBlocked     = "blocked"
	TaskInterrupted = "interrupted"
	TaskAccepted    = "accepted"

	RunRunning            = "running"
	RunCompleted          = "completed"
	RunFailed             = "failed"
	RunBlocked            = "blocked"
	RunNeedsHumanDecision = "needs_human_decision"
	RunPaused             = "paused"
	RunStopped            = "stopped"
)

type Executor func(context.Context, runner.Options) (runner.Result, error)
type ReviewExecutor func(context.Context, ReviewOptions) (ReviewResult, error)

type WorktreeRemover func(context.Context, string, string) error

type Options struct {
	Project               registry.Project
	Run                   runpkg.Record
	Graph                 taskgraph.Graph
	WorktreesDir          string
	BranchPrefix          string
	AgentConfig           agents.WorkerConfig
	MaxParallel           int
	RetryCount            int
	TaskTimeout           time.Duration
	StatusPath            string
	ControlPath           string
	Executor              Executor
	Reviewer              ReviewExecutor
	ReworkLimit           int
	RemoveWorktree        WorktreeRemover
	ContinuousIntegration bool
	IntegrationRepairer   runintegration.Repairer
	IntegrationValidator  runintegration.Validator
	IntegrationReviewer   runintegration.Reviewer
}

type Status struct {
	RunID            string              `json:"run_id"`
	Status           string              `json:"status"`
	Phase            string              `json:"phase,omitempty"`
	StartedAt        string              `json:"started_at,omitempty"`
	FinishedAt       string              `json:"finished_at,omitempty"`
	LastEventAt      string              `json:"last_event_at,omitempty"`
	DurationMS       int64               `json:"duration_ms,omitempty"`
	ActiveTasks      []string            `json:"active_tasks,omitempty"`
	PendingDecisions []decisions.Pending `json:"pending_decisions,omitempty"`
	Tasks            []TaskStatus        `json:"tasks"`
}

type TaskStatus struct {
	ID            string            `json:"id"`
	Status        string            `json:"status"`
	Phase         string            `json:"phase,omitempty"`
	Attempts      int               `json:"attempts"`
	Error         string            `json:"error"`
	LatestCommit  string            `json:"latest_commit,omitempty"`
	ReviewVerdict string            `json:"review_verdict,omitempty"`
	StartedAt     string            `json:"started_at"`
	FinishedAt    string            `json:"finished_at"`
	LastEventAt   string            `json:"last_event_at"`
	DurationMS    int64             `json:"duration_ms"`
	ArtifactPaths map[string]string `json:"artifact_paths,omitempty"`
}

type Control struct {
	Status    string `json:"status"`
	Reason    string `json:"reason,omitempty"`
	UpdatedAt string `json:"updated_at"`
}

type ReviewOptions struct {
	Project      registry.Project
	Run          runpkg.Record
	Task         taskgraph.Task
	WorktreesDir string
	BranchPrefix string
	Attempt      int
	WorkerResult runner.Result
}

type ReviewResult struct {
	Verdict string
	Summary string
	Path    string
}

type taskResult struct {
	id            string
	status        string
	err           error
	reviewVerdict string
	reviewSummary string
	workerResult  runner.Result
}

const reviewerRetryLimit = 1

func Run(ctx context.Context, opts Options) (Status, error) {
	if err := taskgraph.Validate(opts.Graph, opts.Run.ID); err != nil {
		return Status{}, fmt.Errorf("invalid task graph: %w", err)
	}
	if queue, ok, err := loadWorkQueueStrict(opts); err != nil {
		return Status{}, err
	} else if ok {
		opts.Graph.Tasks = effectiveTasksFromQueue(opts.Graph.Tasks, queue)
	}
	if opts.MaxParallel < 1 {
		opts.MaxParallel = 1
	}
	if opts.RetryCount < 0 {
		opts.RetryCount = 0
	}
	if opts.Executor == nil {
		opts.Executor = runner.RunTask
	}
	if opts.RemoveWorktree == nil {
		opts.RemoveWorktree = argoragit.RemoveWorktree
	}
	if opts.StatusPath == "" {
		opts.StatusPath = filepath.Join(opts.Run.Path, "run-status.json")
	}
	if opts.ControlPath == "" {
		opts.ControlPath = filepath.Join(opts.Run.Path, "run-control.json")
	}
	if opts.ReworkLimit < 0 {
		opts.ReworkLimit = 0
	}

	started := time.Now()
	status, resumed := loadOrInitialStatus(opts)
	if status.Status == RunCompleted && completedStatusIsFinal(status) {
		attachPendingDecisions(opts.Run.Path, &status)
		_ = WriteStatus(opts.StatusPath, status)
		return status, nil
	}
	if status.StartedAt == "" {
		status.StartedAt = started.Format(time.RFC3339Nano)
	}
	records := taskStatusMap(status.Tasks)
	taskByID := taskMap(opts.Graph.Tasks)
	if queue, ok := loadWorkQueue(opts); ok {
		syncRecordsFromQueue(queue, records)
	}
	if opts.ContinuousIntegration {
		for _, task := range opts.Graph.Tasks {
			record := records[task.ID]
			if record == nil || record.Status != TaskAccepted {
				continue
			}
			if _, err := runintegration.SyncAccepted(ctx, integrationOptions(opts), task); err != nil {
				record.Status = TaskBlocked
				record.Phase = "integration"
				record.Error = err.Error()
			}
		}
	}
	if resumed {
		_ = trace.AppendEvent(opts.Run.Path, trace.Event{
			Type:    "run_resumed",
			RunID:   opts.Run.ID,
			Status:  RunRunning,
			Message: opts.StatusPath,
		})
		requeueRecoverableTasks(opts, records)
	} else {
		for _, task := range opts.Graph.Tasks {
			emitTaskEvent(opts, records[task.ID], task.ID, 0, "task_queued", TaskPending, "")
		}
	}
	_ = WriteStatus(opts.StatusPath, statusFromRecordsWithDecisions(opts.Run.ID, opts.Run.Path, opts.Graph.Tasks, records))

	for {
		if err := ensureHighRiskWorkDecisions(opts); err != nil {
			status = statusFromRecordsWithDecisions(opts.Run.ID, opts.Run.Path, opts.Graph.Tasks, records)
			status.Status = RunBlocked
			status.Phase = "work_queue"
			_ = WriteStatus(opts.StatusPath, status)
			return status, err
		}
		if blocked, pending, _ := decisions.HasBlockingPending(opts.Run.Path); blocked {
			status = statusFromRecords(opts.Run.ID, opts.Graph.Tasks, records)
			status.Status = RunNeedsHumanDecision
			status.Phase = RunNeedsHumanDecision
			status.StartedAt = started.Format(time.RFC3339Nano)
			status.PendingDecisions = pending
			_ = WriteStatus(opts.StatusPath, status)
			return status, fmt.Errorf("run %s needs human decision", opts.Run.ID)
		}
		control, _ := LoadControl(opts.ControlPath)
		if control.Status == RunStopped {
			for _, record := range records {
				if record.Status == TaskPending {
					record.Status = TaskBlocked
					record.Phase = "stopped"
					record.Error = "run was stopped"
					record.FinishedAt = time.Now().Format(time.RFC3339)
				}
			}
			status = statusFromRecords(opts.Run.ID, opts.Graph.Tasks, records)
			status.Status = RunStopped
			status.Phase = "stopped"
			status.StartedAt = started.Format(time.RFC3339Nano)
			status.FinishedAt = time.Now().Format(time.RFC3339Nano)
			status.DurationMS = time.Since(started).Milliseconds()
			attachPendingDecisions(opts.Run.Path, &status)
			_ = WriteStatus(opts.StatusPath, status)
			return status, fmt.Errorf("run %s was stopped", opts.Run.ID)
		}
		if control.Status == RunPaused {
			status = statusFromRecords(opts.Run.ID, opts.Graph.Tasks, records)
			status.Status = RunPaused
			status.Phase = "paused"
			status.StartedAt = started.Format(time.RFC3339Nano)
			attachPendingDecisions(opts.Run.Path, &status)
			_ = WriteStatus(opts.StatusPath, status)
			return status, fmt.Errorf("run %s is paused", opts.Run.ID)
		}
		queue, hasQueue := loadWorkQueue(opts)
		if hasQueue {
			syncRecordsFromQueue(queue, records)
			if queue.Stopped {
				status = statusFromRecordsWithDecisions(opts.Run.ID, opts.Run.Path, opts.Graph.Tasks, records)
				status.Status = RunStopped
				status.Phase = "work_queue_stopped"
				status.StartedAt = started.Format(time.RFC3339Nano)
				status.FinishedAt = time.Now().Format(time.RFC3339Nano)
				status.DurationMS = time.Since(started).Milliseconds()
				_ = WriteStatus(opts.StatusPath, status)
				return status, fmt.Errorf("work queue for run %s is stopped", opts.Run.ID)
			}
			if queue.Paused {
				status = statusFromRecordsWithDecisions(opts.Run.ID, opts.Run.Path, opts.Graph.Tasks, records)
				status.Status = RunPaused
				status.Phase = "work_queue_paused"
				status.StartedAt = started.Format(time.RFC3339Nano)
				_ = WriteStatus(opts.StatusPath, status)
				return status, fmt.Errorf("work queue for run %s is paused", opts.Run.ID)
			}
			markBlockedFromQueue(records, opts.Graph.Tasks, queue)
		} else {
			markBlocked(records, opts.Graph.Tasks)
		}
		runnable := runnableTasks(records, opts.Graph.Tasks)
		if hasQueue {
			runnable = runnableQueueTasks(records, opts.Graph.Tasks, queue)
		}
		if len(runnable) == 0 {
			if hasQueue && queueNeedsRecovery(queue) {
				break
			}
			if pending := pendingTasks(records); len(pending) > 0 {
				for _, id := range pending {
					records[id].Status = TaskBlocked
					records[id].Error = "task could not run because dependencies never completed"
					if records[id].FinishedAt == "" {
						records[id].FinishedAt = time.Now().Format(time.RFC3339)
					}
					updateDuration(records[id])
					emitTaskEvent(opts, records[id], id, records[id].Attempts, "task_blocked", TaskBlocked, records[id].Error)
					markQueueTaskFinished(opts, records[id])
					_ = WriteStatus(opts.StatusPath, statusFromRecordsWithDecisions(opts.Run.ID, opts.Run.Path, opts.Graph.Tasks, records))
				}
			}
			break
		}
		emitBatchEvent(opts, "scheduler_batch_started", runnable)
		results := runBatch(ctx, opts, runnable, taskByID, records)
		emitBatchEvent(opts, "scheduler_batch_finished", runnable)
		for _, result := range results {
			record := records[result.id]
			record.Status = result.status
			if result.err != nil {
				fullError := result.err.Error()
				record.Error = trace.Summarize(fullError)
				if record.ArtifactPaths == nil {
					record.ArtifactPaths = artifactPaths(opts.Run.Path, opts.WorktreesDir, opts.Project.ID, result.id)
				}
				if logPath, err := trace.WriteTaskLog(opts.Run.Path, result.id, record.Attempts, "scheduler-error", fullError); err == nil {
					record.ArtifactPaths["error_log"] = logPath
				}
			} else {
				record.Error = ""
			}
			record.FinishedAt = time.Now().Format(time.RFC3339)
			record.ReviewVerdict = result.reviewVerdict
			updateDuration(record)
			emitType := "task_completed"
			if result.status == TaskFailed {
				emitType = "task_failed"
			}
			if result.status == TaskBlocked {
				emitType = "task_blocked"
			}
			emitTaskEvent(opts, record, result.id, record.Attempts, emitType, result.status, record.Error)
			markQueueTaskFinished(opts, record)
			_ = WriteStatus(opts.StatusPath, statusFromRecordsWithDecisions(opts.Run.ID, opts.Run.Path, opts.Graph.Tasks, records))
		}
	}

	status = statusFromRecordsWithDecisions(opts.Run.ID, opts.Run.Path, opts.Graph.Tasks, records)
	status.Status = Aggregate(status.Tasks)
	status.Phase = status.Status
	status.ActiveTasks = nil
	status.StartedAt = started.Format(time.RFC3339Nano)
	status.FinishedAt = time.Now().Format(time.RFC3339Nano)
	status.DurationMS = time.Since(started).Milliseconds()
	attachPendingDecisions(opts.Run.Path, &status)
	if err := WriteStatus(opts.StatusPath, status); err != nil {
		return status, err
	}
	if status.Status != RunCompleted {
		return status, fmt.Errorf("run %s finished with status %s", opts.Run.ID, status.Status)
	}
	return status, nil
}

func Aggregate(tasks []TaskStatus) string {
	hasFailed := false
	hasBlocked := false
	hasPending := false
	for _, task := range tasks {
		switch task.Status {
		case TaskFailed:
			hasFailed = true
		case TaskBlocked, TaskInterrupted:
			hasBlocked = true
		case TaskPending, TaskRunning:
			hasPending = true
		}
	}
	if hasFailed {
		return RunFailed
	}
	if hasBlocked {
		return RunBlocked
	}
	if hasPending {
		return RunRunning
	}
	return RunCompleted
}

func WriteControl(path string, control Control) error {
	if control.UpdatedAt == "" {
		control.UpdatedAt = time.Now().Format(time.RFC3339Nano)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(control, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	return os.WriteFile(path, data, 0o644)
}

func LoadControl(path string) (Control, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return Control{}, err
	}
	var control Control
	if err := json.Unmarshal(data, &control); err != nil {
		return Control{}, err
	}
	return control, nil
}

func WriteStatus(path string, status Status) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fmt.Errorf("create status dir: %w", err)
	}
	status = summarizeStatus(status)
	data, err := json.MarshalIndent(status, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal run status: %w", err)
	}
	data = append(data, '\n')
	if err := os.WriteFile(path, data, 0o644); err != nil {
		return fmt.Errorf("write run status: %w", err)
	}
	return nil
}

func LoadStatus(path string) (Status, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return Status{}, err
	}
	var status Status
	if err := json.Unmarshal(data, &status); err != nil {
		return Status{}, err
	}
	return status, nil
}

func completedStatusIsFinal(status Status) bool {
	for _, task := range status.Tasks {
		switch task.Status {
		case TaskPending, TaskRunning, TaskFailed, TaskBlocked, TaskInterrupted:
			return false
		}
	}
	return true
}

func loadOrInitialStatus(opts Options) (Status, bool) {
	existing, err := LoadStatus(opts.StatusPath)
	if err != nil || existing.RunID != opts.Run.ID || len(existing.Tasks) == 0 {
		return initialStatus(opts.Run.ID, opts.Graph.Tasks), false
	}
	records := taskStatusMap(existing.Tasks)
	for _, task := range opts.Graph.Tasks {
		if _, ok := records[task.ID]; !ok {
			existing.Tasks = append(existing.Tasks, TaskStatus{
				ID:            task.ID,
				Status:        TaskPending,
				Phase:         "queued",
				ArtifactPaths: artifactPaths(opts.Run.Path, opts.WorktreesDir, opts.Project.ID, task.ID),
			})
		}
	}
	existing.Tasks = orderedStatuses(opts.Graph.Tasks, taskStatusMap(existing.Tasks))
	return existing, true
}

func requeueRecoverableTasks(opts Options, records map[string]*TaskStatus) {
	for _, task := range opts.Graph.Tasks {
		record := records[task.ID]
		if record == nil {
			continue
		}
		previousStatus := record.Status
		previousError := record.Error
		switch record.Status {
		case TaskRunning:
			record.Status = TaskPending
		case TaskFailed, TaskInterrupted:
			record.Status = TaskPending
		case TaskBlocked:
			if strings.HasPrefix(strings.TrimSpace(record.Error), "dependency ") {
				record.Status = TaskPending
			}
		}
		if record.Status != TaskPending || previousStatus == TaskPending {
			continue
		}
		record.Phase = "queued"
		record.Error = ""
		record.FinishedAt = ""
		record.DurationMS = 0
		emitTaskEvent(opts, record, task.ID, record.Attempts, "task_requeued", TaskPending, fmt.Sprintf("previous status %s: %s", previousStatus, previousError))
	}
}

func summarizeStatus(status Status) Status {
	for i := range status.Tasks {
		status.Tasks[i].Error = trace.Summarize(status.Tasks[i].Error)
	}
	return status
}

func runBatch(ctx context.Context, opts Options, tasks []taskgraph.Task, taskByID map[string]taskgraph.Task, records map[string]*TaskStatus) []taskResult {
	sem := make(chan struct{}, opts.MaxParallel)
	results := make(chan taskResult, len(tasks))
	var wg sync.WaitGroup
	var mu sync.Mutex

	for _, task := range tasks {
		task := task
		wg.Add(1)
		go func() {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()

			mu.Lock()
			record := records[task.ID]
			record.Status = TaskRunning
			record.Phase = "worker"
			if record.StartedAt == "" {
				record.StartedAt = time.Now().Format(time.RFC3339)
			}
			emitTaskEvent(opts, record, task.ID, record.Attempts, "scheduler_task_started", TaskRunning, "")
			markQueueTaskStarted(opts, task.ID)
			_ = WriteStatus(opts.StatusPath, statusFromRecordsWithDecisions(opts.Run.ID, opts.Run.Path, opts.Graph.Tasks, records))
			mu.Unlock()

			workerResult, err := runWithRetry(ctx, opts, taskByID[task.ID], record, records)
			if err != nil {
				status := TaskFailed
				if runner.ErrorStatus(err) == runner.ErrorStatusBlocked {
					status = TaskBlocked
				}
				results <- taskResult{id: task.ID, status: status, err: err, workerResult: workerResult}
				return
			}
			results <- taskResult{id: task.ID, status: record.Status, reviewVerdict: record.ReviewVerdict, workerResult: workerResult}
		}()
	}
	wg.Wait()
	close(results)

	out := make([]taskResult, 0, len(tasks))
	for result := range results {
		out = append(out, result)
	}
	return out
}

func runWithRetry(ctx context.Context, opts Options, task taskgraph.Task, record *TaskStatus, records map[string]*TaskStatus) (runner.Result, error) {
	startAttempt := record.Attempts + 1
	if startAttempt < 1 {
		startAttempt = 1
	}
	maxAttempts := record.Attempts + opts.RetryCount + opts.ReworkLimit + 1
	var lastErr error
	reviewFeedback := previousTaskFeedback(opts.Run.Path, task.ID)
	var lastResult runner.Result
	for attempt := startAttempt; attempt <= maxAttempts; attempt++ {
		record.Attempts = attempt
		record.Phase = "worker"
		emitTaskEvent(opts, record, task.ID, attempt, "task_attempt_started", TaskRunning, "")
		_ = WriteStatus(opts.StatusPath, statusFromRecordsWithDecisions(opts.Run.ID, opts.Run.Path, opts.Graph.Tasks, records))
		if attempt > startAttempt {
			worktreePath := argoragit.WorktreePath(opts.WorktreesDir, opts.Project.ID, opts.Run.ID, task.ID)
			if strings.TrimSpace(reviewFeedback) != "" {
				emitTaskEvent(opts, record, task.ID, attempt, "scheduler_rework_scheduled", TaskRunning, "reworking task after prior attempt feedback")
			} else {
				emitTaskEvent(opts, record, task.ID, attempt, "scheduler_retry_scheduled", TaskRunning, "retrying task after failed attempt")
				if err := opts.RemoveWorktree(ctx, opts.Project.RepoPath, worktreePath); err != nil {
					return lastResult, fmt.Errorf("prepare retry for %s: %w", task.ID, err)
				}
			}
		}
		baseRef, err := prepareDependencyBase(ctx, opts, task)
		if err != nil {
			return lastResult, runner.BlockedError(err)
		}
		workerResult, err := opts.Executor(ctx, runner.Options{
			Project:        opts.Project,
			Run:            opts.Run,
			Task:           task,
			WorktreesDir:   opts.WorktreesDir,
			BranchPrefix:   opts.BranchPrefix,
			BaseRef:        baseRef,
			AgentConfig:    opts.AgentConfig,
			TaskTimeout:    opts.TaskTimeout,
			Attempt:        attempt,
			ReviewFeedback: reviewFeedback,
		})
		lastResult = workerResult
		if workerResult.LatestCommit != "" {
			record.LatestCommit = workerResult.LatestCommit
		}
		if err == nil {
			appendFollowUpsFromWorkerResult(opts, task.ID, workerResult)
			if opts.Reviewer == nil {
				record.Status = TaskCompleted
				record.Phase = "completed"
				_ = WriteStatus(opts.StatusPath, statusFromRecordsWithDecisions(opts.Run.ID, opts.Run.Path, opts.Graph.Tasks, records))
				return workerResult, nil
			}
			record.Phase = "review"
			emitTaskEvent(opts, record, task.ID, attempt, "review_started", TaskRunning, "")
			_ = WriteStatus(opts.StatusPath, statusFromRecordsWithDecisions(opts.Run.ID, opts.Run.Path, opts.Graph.Tasks, records))
			reviewOpts := ReviewOptions{
				Project:      opts.Project,
				Run:          opts.Run,
				Task:         task,
				WorktreesDir: opts.WorktreesDir,
				BranchPrefix: opts.BranchPrefix,
				Attempt:      attempt,
				WorkerResult: workerResult,
			}
			reviewResult, reviewErr := runReviewerWithRetry(ctx, opts, record, reviewOpts)
			if reviewErr != nil {
				emitTaskEvent(opts, record, task.ID, attempt, "review_finished", TaskFailed, reviewErr.Error())
				writeAttemptError(opts.Run.Path, task.ID, attempt, "review-error.txt", reviewErr.Error())
				lastErr = reviewErr
			} else {
				record.ReviewVerdict = reviewResult.Verdict
				emitTaskEvent(opts, record, task.ID, attempt, "review_finished", reviewResult.Verdict, reviewResult.Summary)
				copyAttemptReview(opts.Run.Path, task.ID, attempt, reviewResult.Path)
				appendFollowUpsFromReview(opts, task.ID, reviewResult.Path)
				if reviewPasses(reviewResult.Verdict) {
					if opts.ContinuousIntegration {
						if _, err := runintegration.SyncAccepted(ctx, integrationOptions(opts), task); err != nil {
							return workerResult, runner.BlockedError(err)
						}
					}
					record.Status = TaskAccepted
					record.Phase = "accepted"
					_ = WriteStatus(opts.StatusPath, statusFromRecordsWithDecisions(opts.Run.ID, opts.Run.Path, opts.Graph.Tasks, records))
					return workerResult, nil
				}
				lastErr = fmt.Errorf("review verdict is %s: %s", reviewResult.Verdict, reviewResult.Summary)
				reviewFeedback = lastErr.Error()
				writeAttemptError(opts.Run.Path, task.ID, attempt, "review-feedback.txt", reviewFeedback)
			}
		}
		if err != nil {
			lastErr = err
			if runner.ErrorStatus(err) == runner.ErrorStatusBlocked {
				return lastResult, err
			}
			reviewFeedback = lastErr.Error()
		}
	}
	return lastResult, lastErr
}

func runReviewerWithRetry(ctx context.Context, opts Options, record *TaskStatus, reviewOpts ReviewOptions) (ReviewResult, error) {
	var lastErr error
	for reviewAttempt := 0; reviewAttempt <= reviewerRetryLimit; reviewAttempt++ {
		if reviewAttempt > 0 {
			emitTaskEvent(opts, record, reviewOpts.Task.ID, reviewOpts.Attempt, "review_retry_scheduled", TaskRunning, "retrying reviewer after reviewer execution failure")
		}
		result, err := opts.Reviewer(ctx, reviewOpts)
		if err == nil {
			return result, nil
		}
		lastErr = err
		writeAttemptError(opts.Run.Path, reviewOpts.Task.ID, reviewOpts.Attempt, fmt.Sprintf("review-error-%03d.txt", reviewAttempt+1), err.Error())
	}
	return ReviewResult{}, lastErr
}

func previousValidationFeedback(runPath, taskID string) string {
	data, err := os.ReadFile(filepath.Join(runPath, "tests", taskID+"-test.json"))
	if err != nil {
		return ""
	}
	var result tester.Result
	if err := json.Unmarshal(data, &result); err != nil || result.Status == "pass" {
		return ""
	}
	return tester.ValidationFeedback(result)
}

func previousTaskFeedback(runPath, taskID string) string {
	parts := make([]string, 0, 2)
	if feedback := strings.TrimSpace(previousValidationFeedback(runPath, taskID)); feedback != "" {
		parts = append(parts, "Previous validation feedback:\n"+feedback)
	}
	if feedback := strings.TrimSpace(previousReviewFeedback(runPath, taskID)); feedback != "" {
		parts = append(parts, "Previous reviewer feedback:\n"+feedback)
	}
	return strings.Join(parts, "\n\n")
}

func previousReviewFeedback(runPath, taskID string) string {
	data, err := os.ReadFile(filepath.Join(runPath, "reviews", taskID+"-review.json"))
	if err != nil {
		return ""
	}
	var result struct {
		Verdict string `json:"verdict"`
		Summary string `json:"summary"`
	}
	if err := json.Unmarshal(data, &result); err != nil || reviewPasses(result.Verdict) {
		return ""
	}
	return fmt.Sprintf("review verdict is %s: %s", result.Verdict, result.Summary)
}

func prepareDependencyBase(ctx context.Context, opts Options, task taskgraph.Task) (string, error) {
	if _, err := os.Stat(filepath.Join(opts.Project.RepoPath, ".git")); err != nil {
		return "HEAD", nil
	}
	startRef := "HEAD"
	if opts.ContinuousIntegration {
		ref, err := runintegration.BaseRef(ctx, integrationOptions(opts))
		if err != nil {
			return "", err
		}
		startRef = ref
		state, err := runintegration.Load(opts.Run.Path)
		if err != nil {
			return "", err
		}
		for _, dep := range task.Dependencies {
			if _, ok := state.IntegratedTasks[dep]; !ok {
				return "", fmt.Errorf("dependency %s has not been synced into %s", dep, state.Branch)
			}
		}
		return startRef, nil
	}
	if len(task.Dependencies) == 0 {
		return startRef, nil
	}
	baseBranch := fmt.Sprintf("%s-base", argoragit.BranchName(opts.BranchPrefix, opts.Run.ID, task.ID))
	baseWorktree := argoragit.WorktreePath(opts.WorktreesDir, opts.Project.ID, opts.Run.ID, task.ID+"-base")
	if err := argoragit.ResetWorktreeFromRef(ctx, opts.Project.RepoPath, baseWorktree, baseBranch, startRef); err != nil {
		return "", fmt.Errorf("prepare dependency base for %s: %w", task.ID, err)
	}
	for _, dep := range task.Dependencies {
		depBranch := argoragit.BranchName(opts.BranchPrefix, opts.Run.ID, dep)
		if _, err := argoragit.CherryPickBranchCommits(ctx, baseWorktree, depBranch); err != nil {
			return "", fmt.Errorf("apply dependency %s for %s: %w", dep, task.ID, err)
		}
	}
	return baseBranch, nil
}

func integrationOptions(opts Options) runintegration.Options {
	return runintegration.Options{
		Project:      opts.Project,
		Run:          opts.Run,
		BranchPrefix: opts.BranchPrefix,
		WorktreesDir: opts.WorktreesDir,
		Repairer:     opts.IntegrationRepairer,
		Validator:    opts.IntegrationValidator,
		Reviewer:     opts.IntegrationReviewer,
	}
}

func writeAttemptError(runPath, taskID string, attempt int, name, content string) {
	dir := filepath.Join(runPath, "attempts", taskID, fmt.Sprintf("%03d", attempt))
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return
	}
	_ = os.WriteFile(filepath.Join(dir, name), []byte(content+"\n"), 0o644)
}

func copyAttemptReview(runPath, taskID string, attempt int, source string) {
	if strings.TrimSpace(source) == "" {
		return
	}
	data, err := os.ReadFile(source)
	if err != nil {
		return
	}
	dir := filepath.Join(runPath, "attempts", taskID, fmt.Sprintf("%03d", attempt))
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return
	}
	_ = os.WriteFile(filepath.Join(dir, "review.json"), data, 0o644)
}

func initialStatus(runID string, tasks []taskgraph.Task) Status {
	status := Status{RunID: runID, Status: RunRunning, Phase: "queued"}
	for _, task := range tasks {
		status.Tasks = append(status.Tasks, TaskStatus{
			ID:            task.ID,
			Status:        TaskPending,
			Phase:         "queued",
			ArtifactPaths: artifactPaths("", "", "", ""),
		})
	}
	return status
}

func taskStatusMap(tasks []TaskStatus) map[string]*TaskStatus {
	out := make(map[string]*TaskStatus, len(tasks))
	for i := range tasks {
		out[tasks[i].ID] = &tasks[i]
	}
	return out
}

func taskMap(tasks []taskgraph.Task) map[string]taskgraph.Task {
	out := make(map[string]taskgraph.Task, len(tasks))
	for _, task := range tasks {
		out[task.ID] = task
	}
	return out
}

func markBlocked(records map[string]*TaskStatus, tasks []taskgraph.Task) {
	for _, task := range tasks {
		record := records[task.ID]
		if record.Status != TaskPending {
			continue
		}
		for _, dep := range task.Dependencies {
			depStatus := records[dep].Status
			if depStatus == TaskFailed || depStatus == TaskBlocked {
				record.Status = TaskBlocked
				record.Error = fmt.Sprintf("dependency %s is %s", dep, depStatus)
				record.FinishedAt = time.Now().Format(time.RFC3339)
				updateDuration(record)
				break
			}
		}
	}
}

func loadWorkQueue(opts Options) (workqueue.Queue, bool) {
	queue, err := workqueue.Load(workqueue.Path(opts.Run.Path))
	return queue, err == nil
}

func loadWorkQueueStrict(opts Options) (workqueue.Queue, bool, error) {
	path := workqueue.Path(opts.Run.Path)
	if _, err := os.Stat(path); err != nil {
		if os.IsNotExist(err) {
			return workqueue.Queue{}, false, nil
		}
		return workqueue.Queue{}, false, err
	}
	queue, err := workqueue.Load(path)
	if err != nil {
		return workqueue.Queue{}, false, err
	}
	return queue, true, nil
}

func effectiveTasksFromQueue(graphTasks []taskgraph.Task, queue workqueue.Queue) []taskgraph.Task {
	byID := taskMap(graphTasks)
	out := make([]taskgraph.Task, 0, len(queue.Items))
	seen := map[string]struct{}{}
	for _, item := range queue.Items {
		task, ok := byID[item.ID]
		if !ok {
			task = taskFromWorkItem(item)
		}
		out = append(out, task)
		seen[task.ID] = struct{}{}
	}
	for _, task := range graphTasks {
		if _, ok := seen[task.ID]; !ok {
			out = append(out, task)
		}
	}
	return out
}

func taskFromWorkItem(item workqueue.Item) taskgraph.Task {
	return taskgraph.Task{
		ID:                 item.ID,
		Title:              item.Title,
		Description:        item.Description,
		AssignedAgent:      item.AssignedRole,
		Dependencies:       append([]string(nil), item.DependsOn...),
		AllowedFiles:       append([]string(nil), item.AllowedFiles...),
		ForbiddenFiles:     append([]string(nil), item.ForbiddenFiles...),
		AcceptanceCriteria: append([]string(nil), item.AcceptanceCriteria...),
		ValidationCommands: append([]string(nil), item.ValidationCommands...),
		RiskLevel:          item.RiskLevel,
	}
}

func syncRecordsFromQueue(queue workqueue.Queue, records map[string]*TaskStatus) {
	items := queueItemMap(queue)
	for id, item := range items {
		record := records[id]
		if record == nil {
			continue
		}
		switch item.Status {
		case workqueue.StatusQueued, workqueue.StatusNeedsRework:
			if record.Status != TaskRunning {
				record.Status = TaskPending
				record.Phase = "queued"
				record.Error = ""
			}
		case workqueue.StatusClaimed, workqueue.StatusInProgress:
			record.Status = TaskBlocked
			record.Phase = "recover"
			record.Error = fmt.Sprintf("work item %s is %s; run argora work recover %s before continuing", id, item.Status, queue.RunID)
		case workqueue.StatusCompleted, workqueue.StatusNeedsReview:
			record.Status = TaskCompleted
			record.Phase = "completed"
			record.Error = ""
		case workqueue.StatusAccepted, workqueue.StatusSkipped, workqueue.StatusNotNeeded:
			record.Status = TaskAccepted
			record.Phase = "accepted"
			record.Error = ""
		case workqueue.StatusBlocked:
			record.Status = TaskBlocked
			record.Phase = "blocked"
			record.Error = item.Blocker
		case workqueue.StatusFailed, workqueue.StatusCancelled:
			record.Status = TaskFailed
			record.Phase = "failed"
			record.Error = item.Blocker
			if record.Error == "" {
				record.Error = item.SkipReason
			}
			if record.Error == "" {
				record.Error = "work item is " + item.Status
			}
		}
	}
}

func queueNeedsRecovery(queue workqueue.Queue) bool {
	for _, item := range queue.Items {
		if item.Status == workqueue.StatusClaimed || item.Status == workqueue.StatusInProgress {
			return true
		}
	}
	return false
}

func markBlockedFromQueue(records map[string]*TaskStatus, tasks []taskgraph.Task, queue workqueue.Queue) {
	items := queueItemMap(queue)
	for _, task := range tasks {
		record := records[task.ID]
		if record == nil || record.Status != TaskPending {
			continue
		}
		for _, dep := range task.Dependencies {
			depItem, ok := items[dep]
			if !ok {
				continue
			}
			if depItem.Status == workqueue.StatusFailed || depItem.Status == workqueue.StatusBlocked || depItem.Status == workqueue.StatusCancelled {
				record.Status = TaskBlocked
				record.Error = fmt.Sprintf("dependency %s is %s", dep, depItem.Status)
				record.FinishedAt = time.Now().Format(time.RFC3339)
				updateDuration(record)
				break
			}
		}
	}
}

func runnableQueueTasks(records map[string]*TaskStatus, tasks []taskgraph.Task, queue workqueue.Queue) []taskgraph.Task {
	items := queueItemMap(queue)
	accepted := map[string]struct{}{}
	for id, item := range items {
		if item.Status == workqueue.StatusAccepted || item.Status == workqueue.StatusSkipped || item.Status == workqueue.StatusNotNeeded {
			accepted[id] = struct{}{}
		}
	}
	var out []taskgraph.Task
	for _, task := range tasks {
		record := records[task.ID]
		item, ok := items[task.ID]
		if !ok || record == nil || record.Status != TaskPending || item.Status != workqueue.StatusQueued {
			continue
		}
		ready := true
		for _, dep := range item.DependsOn {
			if _, ok := accepted[dep]; !ok {
				ready = false
				break
			}
		}
		if ready {
			out = append(out, task)
		}
	}
	return out
}

func queueItemMap(queue workqueue.Queue) map[string]workqueue.Item {
	out := make(map[string]workqueue.Item, len(queue.Items))
	for _, item := range queue.Items {
		out[item.ID] = item
	}
	return out
}

func runnableTasks(records map[string]*TaskStatus, tasks []taskgraph.Task) []taskgraph.Task {
	var out []taskgraph.Task
	for _, task := range tasks {
		record := records[task.ID]
		if record.Status != TaskPending {
			continue
		}
		ready := true
		for _, dep := range task.Dependencies {
			if !taskAccepted(records[dep].Status) {
				ready = false
				break
			}
		}
		if ready {
			out = append(out, task)
		}
	}
	return out
}

func pendingTasks(records map[string]*TaskStatus) []string {
	var out []string
	for id, record := range records {
		if record.Status == TaskPending {
			out = append(out, id)
		}
	}
	return out
}

func orderedStatuses(tasks []taskgraph.Task, records map[string]*TaskStatus) []TaskStatus {
	out := make([]TaskStatus, 0, len(tasks))
	for _, task := range tasks {
		out = append(out, *records[task.ID])
	}
	return out
}

func statusFromRecords(runID string, tasks []taskgraph.Task, records map[string]*TaskStatus) Status {
	ordered := orderedStatuses(tasks, records)
	status := Status{
		RunID:  runID,
		Tasks:  ordered,
		Status: Aggregate(ordered),
		Phase:  "running",
	}
	for _, task := range status.Tasks {
		if task.Status == TaskPending || task.Status == TaskRunning {
			status.Status = RunRunning
			break
		}
	}
	status.Phase = status.Status
	if status.Status == RunRunning {
		status.Phase = "running"
	}
	for _, task := range status.Tasks {
		if task.Status == TaskRunning {
			status.ActiveTasks = append(status.ActiveTasks, task.ID)
		}
		if task.LastEventAt > status.LastEventAt {
			status.LastEventAt = task.LastEventAt
		}
	}
	return status
}

func statusFromRecordsWithDecisions(runID, runPath string, tasks []taskgraph.Task, records map[string]*TaskStatus) Status {
	status := statusFromRecords(runID, tasks, records)
	attachPendingDecisions(runPath, &status)
	return status
}

func attachPendingDecisions(runPath string, status *Status) {
	if status == nil || strings.TrimSpace(runPath) == "" {
		return
	}
	pending, err := decisions.PendingList(runPath)
	if err == nil {
		status.PendingDecisions = pending
	}
}

func taskAccepted(status string) bool {
	return status == TaskAccepted || status == TaskCompleted
}

func reviewPasses(verdict string) bool {
	return verdict == "" || verdict == "pass" || verdict == "pass_with_notes"
}

func emitBatchEvent(opts Options, typ string, tasks []taskgraph.Task) {
	ids := make([]string, 0, len(tasks))
	for _, task := range tasks {
		ids = append(ids, task.ID)
	}
	_ = trace.AppendEvent(opts.Run.Path, trace.Event{
		Type:    typ,
		RunID:   opts.Run.ID,
		Status:  RunRunning,
		Message: strings.Join(ids, ","),
		Data: map[string]string{
			"task_ids":     strings.Join(ids, ","),
			"max_parallel": fmt.Sprintf("%d", opts.MaxParallel),
		},
	})
}

func emitTaskEvent(opts Options, record *TaskStatus, taskID string, attempt int, eventType, status, message string) {
	artifacts := artifactPaths(opts.Run.Path, opts.WorktreesDir, opts.Project.ID, taskID)
	if record != nil {
		record.LastEventAt = time.Now().Format(time.RFC3339Nano)
		for key, value := range record.ArtifactPaths {
			if strings.TrimSpace(value) != "" {
				artifacts[key] = value
			}
		}
		record.ArtifactPaths = artifacts
	}
	_ = trace.AppendEvent(opts.Run.Path, trace.Event{
		Type:          eventType,
		RunID:         opts.Run.ID,
		TaskID:        taskID,
		Attempt:       attempt,
		Status:        status,
		Message:       trace.Summarize(message),
		ArtifactPaths: artifacts,
	})
}

func markQueueTaskStarted(opts Options, taskID string) {
	queue, err := workqueue.Load(workqueue.Path(opts.Run.Path))
	if err != nil {
		return
	}
	item, ok := findQueueItem(queue, taskID)
	if !ok {
		return
	}
	switch item.Status {
	case workqueue.StatusBlocked, workqueue.StatusNeedsRework, workqueue.StatusFailed:
		queue, _, err = workqueue.ApplyTransition(queue, taskID, workqueue.Transition{Status: workqueue.StatusQueued, Now: time.Now()})
		if err != nil {
			emitQueueSyncFailed(opts, taskID, err)
			return
		}
		fallthrough
	case workqueue.StatusQueued:
		queue, _, err = workqueue.ApplyTransition(queue, taskID, workqueue.Transition{Status: workqueue.StatusClaimed, ClaimedBy: "scheduler", Now: time.Now()})
		if err != nil {
			emitQueueSyncFailed(opts, taskID, err)
			return
		}
		fallthrough
	case workqueue.StatusClaimed:
		queue, _, err = workqueue.ApplyTransition(queue, taskID, workqueue.Transition{Status: workqueue.StatusInProgress, Now: time.Now()})
		if err != nil {
			emitQueueSyncFailed(opts, taskID, err)
			return
		}
	}
	if err := workqueue.Save(workqueue.Path(opts.Run.Path), queue); err != nil {
		emitQueueSyncFailed(opts, taskID, err)
	}
}

// SyncQueueTaskStarted keeps explicit task retries aligned with scheduler runs.
func SyncQueueTaskStarted(run runpkg.Record, taskID string) {
	markQueueTaskStarted(Options{Run: run}, taskID)
}

func markQueueTaskFinished(opts Options, record *TaskStatus) {
	if record == nil {
		return
	}
	queue, err := workqueue.Load(workqueue.Path(opts.Run.Path))
	if err != nil {
		return
	}
	item, ok := findQueueItem(queue, record.ID)
	if !ok {
		return
	}
	evidence := queueEvidence(record)
	if queueStatusMatchesTask(item.Status, record.Status) {
		return
	}
	switch record.Status {
	case TaskAccepted:
		queue, _, err = workqueue.ApplyTransition(queue, record.ID, workqueue.Transition{Status: workqueue.StatusCompleted, Evidence: evidence, Now: time.Now()})
		if err == nil {
			queue, _, err = workqueue.ApplyTransition(queue, record.ID, workqueue.Transition{Status: workqueue.StatusNeedsReview, Now: time.Now()})
		}
		if err == nil {
			queue, _, err = workqueue.ApplyTransition(queue, record.ID, workqueue.Transition{Status: workqueue.StatusAccepted, Evidence: evidence, Now: time.Now()})
		}
	case TaskCompleted:
		queue, _, err = workqueue.ApplyTransition(queue, record.ID, workqueue.Transition{Status: workqueue.StatusCompleted, Evidence: evidence, Now: time.Now()})
	case TaskBlocked:
		if item.Status == workqueue.StatusQueued {
			return
		}
		queue, _, err = workqueue.ApplyTransition(queue, record.ID, workqueue.Transition{Status: workqueue.StatusBlocked, Blocker: record.Error, Now: time.Now()})
	case TaskFailed:
		queue, _, err = workqueue.ApplyTransition(queue, record.ID, workqueue.Transition{Status: workqueue.StatusFailed, Reason: record.Error, Now: time.Now()})
	}
	if err != nil {
		emitQueueSyncFailed(opts, record.ID, err)
		return
	}
	if err := workqueue.Save(workqueue.Path(opts.Run.Path), queue); err != nil {
		emitQueueSyncFailed(opts, record.ID, err)
	}
}

func queueStatusMatchesTask(itemStatus, taskStatus string) bool {
	switch taskStatus {
	case TaskAccepted:
		return itemStatus == workqueue.StatusAccepted
	case TaskCompleted:
		return itemStatus == workqueue.StatusCompleted
	case TaskBlocked:
		return itemStatus == workqueue.StatusBlocked
	case TaskFailed:
		return itemStatus == workqueue.StatusFailed
	default:
		return false
	}
}

// SyncQueueTaskFinished keeps explicit task retries aligned with scheduler runs.
func SyncQueueTaskFinished(run runpkg.Record, record *TaskStatus) {
	markQueueTaskFinished(Options{Run: run}, record)
}

func queueEvidence(record *TaskStatus) []workqueue.Evidence {
	if record == nil {
		return []workqueue.Evidence{{Type: "status", Summary: "task finished"}}
	}
	var out []workqueue.Evidence
	for _, key := range []string{"worker_result", "test_json", "review_json", "error_log"} {
		if path := strings.TrimSpace(record.ArtifactPaths[key]); path != "" {
			out = append(out, workqueue.Evidence{Type: key, Path: path})
		}
	}
	if len(out) == 0 {
		out = append(out, workqueue.Evidence{Type: "status", Summary: record.Status})
	}
	return out
}

func findQueueItem(queue workqueue.Queue, id string) (workqueue.Item, bool) {
	for _, item := range queue.Items {
		if item.ID == id {
			return item, true
		}
	}
	return workqueue.Item{}, false
}

func emitQueueSyncFailed(opts Options, taskID string, err error) {
	_ = trace.AppendEvent(opts.Run.Path, trace.Event{
		Type:    "work_queue_sync_failed",
		RunID:   opts.Run.ID,
		TaskID:  taskID,
		Status:  TaskBlocked,
		Message: trace.Summarize(err.Error()),
	})
}

func appendFollowUpsFromReview(opts Options, taskID, reviewPath string) {
	if strings.TrimSpace(reviewPath) == "" {
		return
	}
	queue, ok := loadWorkQueue(opts)
	if !ok {
		return
	}
	data, err := os.ReadFile(reviewPath)
	if err != nil {
		emitFollowUpSyncFailed(opts, taskID, err)
		return
	}
	items, err := workqueue.ExtractFollowUpItems(queue, taskID, "reviewer-agent", data, time.Now())
	if err != nil {
		emitFollowUpSyncFailed(opts, taskID, err)
		return
	}
	if len(items) == 0 {
		return
	}
	queue, err = workqueue.AppendItems(queue, items, workqueue.AppendOptions{Now: time.Now()})
	if err != nil {
		emitFollowUpSyncFailed(opts, taskID, err)
		return
	}
	if err := workqueue.Save(workqueue.Path(opts.Run.Path), queue); err != nil {
		emitFollowUpSyncFailed(opts, taskID, err)
		return
	}
	ids := make([]string, 0, len(items))
	for _, item := range items {
		ids = append(ids, item.ID)
	}
	_ = trace.AppendEvent(opts.Run.Path, trace.Event{
		Type:    "follow_up_work_queued",
		RunID:   opts.Run.ID,
		TaskID:  taskID,
		Status:  TaskPending,
		Message: strings.Join(ids, ","),
		Data: map[string]string{
			"work_ids": strings.Join(ids, ","),
		},
	})
}

func appendFollowUpsFromWorkerResult(opts Options, taskID string, result runner.Result) {
	path := filepath.Join(opts.Run.Path, "results", taskID+"-result.md")
	data, err := os.ReadFile(path)
	if err != nil {
		return
	}
	appendFollowUpsFromText(opts, taskID, "worker-agent", string(data))
}

func ensureHighRiskWorkDecisions(opts Options) error {
	queue, ok := loadWorkQueue(opts)
	if !ok {
		return nil
	}
	changed := false
	now := time.Now()
	for _, item := range queue.Items {
		if item.Status != workqueue.StatusQueued || item.RiskLevel != "high" || strings.TrimSpace(item.SourceWorkID) == "" {
			continue
		}
		decisionID := highRiskWorkDecisionID(item.ID)
		decision, decisionPath, err := decisions.LoadByID(opts.Run.Path, decisionID)
		if err == nil {
			if decision.Status == decisions.StatusResolved {
				switch decision.ResolvedChoice {
				case "approve":
					if markHighRiskWorkApproved(&queue, item.ID, decisionID, decisionPath, now) {
						changed = true
					}
					continue
				case "skip":
					var transitionErr error
					queue, _, transitionErr = workqueue.ApplyTransition(queue, item.ID, workqueue.Transition{
						Status: workqueue.StatusNotNeeded,
						Reason: "owner skipped high-risk queued work",
						Now:    now,
					})
					if transitionErr != nil {
						return transitionErr
					}
					changed = true
				default:
					return fmt.Errorf("high-risk work decision %q resolved with unsupported choice %q", decisionID, decision.ResolvedChoice)
				}
			}
			continue
		}
		if !os.IsNotExist(err) {
			return err
		}
		request := decisions.Decision{
			ID:                decisionID,
			Type:              decisions.TypeHighRiskWork,
			Title:             "Approve high-risk queued work",
			Reason:            fmt.Sprintf("Queued work item %s is high risk: %s", item.ID, item.Title),
			RecommendedChoice: "approve",
			Confidence:        0.9,
			Choices: []decisions.Choice{
				{ID: "approve", Label: "Approve", Description: "Allow Argora to execute this high-risk queued work item."},
				{ID: "skip", Label: "Skip", Description: "Mark this high-risk queued work item as not needed."},
			},
			Impact: "The item may affect architecture, data, security, product scope, or hard-to-revert behavior.",
			ImpactByChoice: map[string]string{
				"approve": "Argora may execute this high-risk follow-up work on a later scheduler pass.",
				"skip":    "The queued item is marked not needed and will not execute.",
			},
			EvidenceArtifacts:   []string{workqueue.Path(opts.Run.Path), item.SourceArtifact},
			AfterChoiceBehavior: "approve marks the work as owner-approved; skip marks it not needed",
			CreatedBy:           "scheduler",
			Phase:               "work_queue",
			TaskID:              item.ID,
			BlocksRun:           true,
		}
		_, path, err := decisions.Request(opts.Run.Path, request, now)
		if err != nil {
			return err
		}
		_ = trace.AppendEvent(opts.Run.Path, trace.Event{
			Type:    "decision_requested",
			RunID:   opts.Run.ID,
			TaskID:  item.ID,
			Status:  RunNeedsHumanDecision,
			Message: path,
			Data: map[string]string{
				"decision_id": decisionID,
				"decision":    decisions.TypeHighRiskWork,
			},
		})
	}
	if changed {
		return workqueue.Save(workqueue.Path(opts.Run.Path), queue)
	}
	return nil
}

func markHighRiskWorkApproved(queue *workqueue.Queue, itemID, decisionID, decisionPath string, now time.Time) bool {
	if queue == nil {
		return false
	}
	if now.IsZero() {
		now = time.Now()
	}
	for i := range queue.Items {
		if queue.Items[i].ID != itemID {
			continue
		}
		for _, evidence := range queue.Items[i].Evidence {
			if evidence.Type == "owner_decision" && strings.Contains(evidence.Path, decisionID) {
				return false
			}
		}
		queue.Items[i].Evidence = append(queue.Items[i].Evidence, workqueue.Evidence{
			Type:      "owner_decision",
			Path:      decisionPath,
			Summary:   "owner approved high-risk queued work",
			CreatedAt: now.Format(time.RFC3339),
		})
		queue.Items[i].UpdatedAt = now.Format(time.RFC3339)
		return true
	}
	return false
}

func highRiskWorkDecisionID(workID string) string {
	id := sanitizeDecisionID(workID)
	if id == "" {
		id = "work"
	}
	return "high-risk-work-" + id
}

func sanitizeDecisionID(value string) string {
	value = strings.ToLower(strings.TrimSpace(value))
	var b strings.Builder
	lastDash := false
	for _, r := range value {
		ok := (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9')
		if ok {
			b.WriteRune(r)
			lastDash = false
			continue
		}
		if !lastDash {
			b.WriteByte('-')
			lastDash = true
		}
	}
	return strings.Trim(b.String(), "-")
}

func emitFollowUpSyncFailed(opts Options, taskID string, err error) {
	_ = trace.AppendEvent(opts.Run.Path, trace.Event{
		Type:    "follow_up_work_failed",
		RunID:   opts.Run.ID,
		TaskID:  taskID,
		Status:  TaskBlocked,
		Message: trace.Summarize(err.Error()),
	})
}

func appendFollowUpsFromText(opts Options, taskID, createdBy, text string) {
	queue, ok := loadWorkQueue(opts)
	if !ok {
		return
	}
	items, warnings := workqueue.ExtractFollowUpItemsFromText(queue, taskID, createdBy, text, time.Now())
	for _, warning := range warnings {
		emitFollowUpSyncFailed(opts, taskID, fmt.Errorf("%s", warning))
	}
	if len(items) == 0 {
		return
	}
	queue, err := workqueue.AppendItems(queue, items, workqueue.AppendOptions{Now: time.Now()})
	if err != nil {
		emitFollowUpSyncFailed(opts, taskID, err)
		return
	}
	if err := workqueue.Save(workqueue.Path(opts.Run.Path), queue); err != nil {
		emitFollowUpSyncFailed(opts, taskID, err)
		return
	}
	ids := make([]string, 0, len(items))
	for _, item := range items {
		ids = append(ids, item.ID)
	}
	_ = trace.AppendEvent(opts.Run.Path, trace.Event{
		Type:    "follow_up_work_queued",
		RunID:   opts.Run.ID,
		TaskID:  taskID,
		Status:  TaskPending,
		Message: strings.Join(ids, ","),
		Data: map[string]string{
			"work_ids":   strings.Join(ids, ","),
			"created_by": createdBy,
		},
	})
}

func updateDuration(record *TaskStatus) {
	if record == nil || record.StartedAt == "" || record.FinishedAt == "" {
		return
	}
	started, err := time.Parse(time.RFC3339, record.StartedAt)
	if err != nil {
		return
	}
	finished, err := time.Parse(time.RFC3339, record.FinishedAt)
	if err != nil {
		return
	}
	record.DurationMS = finished.Sub(started).Milliseconds()
}

func artifactPaths(runPath, worktreesDir, projectID, taskID string) map[string]string {
	if runPath == "" || taskID == "" {
		return map[string]string{}
	}
	paths := map[string]string{
		"task_prompt":   filepath.Join(runPath, "tasks", taskID+".md"),
		"worker_result": filepath.Join(runPath, "results", taskID+"-result.md"),
		"test_json":     filepath.Join(runPath, "tests", taskID+"-test.json"),
		"test_markdown": filepath.Join(runPath, "tests", taskID+"-test.md"),
		"review_json":   filepath.Join(runPath, "reviews", taskID+"-review.json"),
		"review_md":     filepath.Join(runPath, "reviews", taskID+"-review.md"),
	}
	if worktreesDir != "" && projectID != "" {
		paths["worktree"] = argoragit.WorktreePath(worktreesDir, projectID, filepath.Base(runPath), taskID)
	}
	return paths
}
