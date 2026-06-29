package runsummary

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"argora/internal/decisions"
	runpkg "argora/internal/run"
	"argora/internal/scheduler"
	"argora/internal/trace"
	"argora/internal/workqueue"
)

func TestSummarizeEmptyRunStartsWithPropose(t *testing.T) {
	record := testRecord(t)
	runtime := Summarize(Input{Record: record})
	if runtime.NextAction != "propose" {
		t.Fatalf("next action = %q", runtime.NextAction)
	}
}

func TestSummarizeApprovedProposalAwaitsPRD(t *testing.T) {
	record := testRecord(t)
	writeFile(t, record.ProposalPath, "# Proposals\n")
	writeFile(t, record.ApprovedPath, "# Approved\n")
	record.HasProposals = true
	record.HasApprovedPlan = true
	runtime := Summarize(Input{Record: record})
	if runtime.NextAction != "generate_prd" {
		t.Fatalf("next action = %q", runtime.NextAction)
	}
}

func TestSummarizeApprovedPRDAwaitsPlan(t *testing.T) {
	record := testRecord(t)
	writeFile(t, record.ProposalPath, "# Proposals\n")
	writeFile(t, record.ApprovedPath, "# Approved\n")
	writeFile(t, record.PRDPath, "# PRD\n")
	writeFile(t, record.ApprovedPRDPath, "# PRD\n")
	record.HasProposals = true
	record.HasApprovedPlan = true
	runtime := Summarize(Input{Record: record})
	if runtime.NextAction != "plan" {
		t.Fatalf("next action = %q", runtime.NextAction)
	}
}

func TestSummarizeDetectsStaleRunning(t *testing.T) {
	record := testReadyRecord(t)
	status := scheduler.Status{RunID: record.ID, Status: scheduler.RunRunning, Tasks: []scheduler.TaskStatus{{ID: "task-001", Status: scheduler.TaskRunning}}}
	runtime := Summarize(Input{Record: record, Status: status})
	if !runtime.StaleRunning || !runtime.Recoverable || runtime.NextAction != "recover" {
		t.Fatalf("runtime = %+v", runtime)
	}
}

func TestSummarizeActiveJobIsNotStale(t *testing.T) {
	record := testReadyRecord(t)
	status := scheduler.Status{RunID: record.ID, Status: scheduler.RunRunning}
	runtime := Summarize(Input{Record: record, Status: status, ActiveJobID: "job-1"})
	if runtime.StaleRunning || runtime.Recoverable || runtime.ActiveJobID != "job-1" {
		t.Fatalf("runtime = %+v", runtime)
	}
	if runtime.NextAction != "run" {
		t.Fatalf("next action = %q", runtime.NextAction)
	}
}

func TestSummarizePrioritizesFinalSubmitDecision(t *testing.T) {
	record := testReadyRecord(t)
	writeFile(t, filepath.Join(record.Path, "integration-report.md"), "# Integration Report\n")
	status := scheduler.Status{RunID: record.ID, Status: scheduler.RunCompleted}
	if _, _, err := decisions.Request(record.Path, decisions.Decision{
		ID:      "final-submit",
		Type:    decisions.TypeFinalSubmit,
		Title:   "Submit final branch",
		Reason:  "Owner must approve final submit.",
		Status:  decisions.StatusPending,
		Choices: []decisions.Choice{{ID: "submit", Label: "Submit"}},
	}, testTime()); err != nil {
		t.Fatal(err)
	}
	runtime := Summarize(Input{Record: record, Status: status})
	if runtime.NextAction != "resolve_final_submit" {
		t.Fatalf("runtime = %+v", runtime)
	}
	if runtime.OwnerNextAction != "resolve_final_submit" || runtime.OwnerActionLabel != "Resolve final submit" || runtime.RecommendedChoice != "submit" {
		t.Fatalf("owner recommendation = %+v", runtime)
	}
	if len(runtime.AllowedActions) != 1 || runtime.AllowedActions[0] != "resolve_decision:final-submit:submit" {
		t.Fatalf("allowed actions = %+v", runtime.AllowedActions)
	}
}

func TestSummarizeIncludesQueueHealthAndBlockers(t *testing.T) {
	record := testReadyRecord(t)
	queue := workqueue.New(record.ID, []workqueue.Item{{
		ID:                 "work-001",
		Type:               "implementation_task",
		Title:              "Implement feature",
		Description:        "Do the work.",
		AssignedRole:       "worker",
		ClaimedBy:          "worker-1",
		Status:             workqueue.StatusInProgress,
		Priority:           50,
		SourceArtifact:     "approved-prd.md",
		CreatedBy:          "planner-agent",
		RiskLevel:          "medium",
		AcceptanceCriteria: []string{"done"},
		ValidationCommands: []string{"go test ./..."},
	}}, time.Date(2026, 5, 22, 10, 0, 0, 0, time.UTC))
	if err := workqueue.Save(workqueue.Path(record.Path), queue); err != nil {
		t.Fatal(err)
	}
	runtime := Summarize(Input{Record: record})
	if runtime.Queue == nil || runtime.Queue.StaleClaimedCount != 1 || runtime.NextAction != "recover_queue" || !runtime.Recoverable {
		t.Fatalf("runtime = %+v", runtime)
	}
	if len(runtime.Blockers) == 0 {
		t.Fatalf("expected queue blocker: %+v", runtime)
	}
}

func TestSummarizeRecommendsHighRiskWorkDecision(t *testing.T) {
	record := testReadyRecord(t)
	queue := workqueue.New(record.ID, []workqueue.Item{{
		ID:                 "task-001-rework-001",
		Type:               "rework_task",
		Title:              "Risky rework",
		Description:        "Do risky work.",
		AssignedRole:       "worker",
		Status:             workqueue.StatusQueued,
		Priority:           80,
		SourceArtifact:     "approved-prd.md",
		SourceWorkID:       "task-001",
		CreatedBy:          "reviewer-agent",
		RiskLevel:          "high",
		AcceptanceCriteria: []string{"done"},
		ValidationCommands: []string{"go test ./..."},
	}}, time.Date(2026, 5, 22, 10, 0, 0, 0, time.UTC))
	if err := workqueue.Save(workqueue.Path(record.Path), queue); err != nil {
		t.Fatal(err)
	}
	if _, _, err := decisions.Request(record.Path, decisions.Decision{
		ID:                "high-risk-work-task-001-rework-001",
		Type:              decisions.TypeHighRiskWork,
		Title:             "Approve high-risk queued work",
		Reason:            "Queued work is high risk.",
		RecommendedChoice: "approve",
		Status:            decisions.StatusPending,
		Choices:           []decisions.Choice{{ID: "approve", Label: "Approve"}, {ID: "skip", Label: "Skip"}},
		BlocksRun:         true,
	}, testTime()); err != nil {
		t.Fatal(err)
	}
	runtime := Summarize(Input{Record: record})
	if runtime.NextAction != "approve_high_risk_work" || runtime.OwnerActionLabel != "Approve high-risk work" || runtime.RecommendedChoice != "approve" {
		t.Fatalf("runtime = %+v", runtime)
	}
	if len(runtime.AllowedActions) != 2 || runtime.AllowedActions[0] != "resolve_decision:high-risk-work-task-001-rework-001:approve" {
		t.Fatalf("allowed actions = %+v", runtime.AllowedActions)
	}
	if runtime.EvidenceLinks["work_queue"] == "" || runtime.EvidenceLinks["pending_decision"] == "" {
		t.Fatalf("evidence links = %+v", runtime.EvidenceLinks)
	}
}

func TestSummarizePausedQueueRecommendsResume(t *testing.T) {
	record := testReadyRecord(t)
	queue := workqueue.New(record.ID, []workqueue.Item{{
		ID:                 "work-001",
		Type:               "implementation_task",
		Title:              "Implement feature",
		Description:        "Do the work.",
		AssignedRole:       "worker",
		Status:             workqueue.StatusQueued,
		Priority:           50,
		SourceArtifact:     "approved-prd.md",
		CreatedBy:          "planner-agent",
		RiskLevel:          "medium",
		AcceptanceCriteria: []string{"done"},
		ValidationCommands: []string{"go test ./..."},
	}}, time.Date(2026, 5, 22, 10, 0, 0, 0, time.UTC))
	queue, err := workqueue.Pause(queue)
	if err != nil {
		t.Fatal(err)
	}
	if err := workqueue.Save(workqueue.Path(record.Path), queue); err != nil {
		t.Fatal(err)
	}
	runtime := Summarize(Input{Record: record})
	if runtime.NextAction != "resume_queue" || runtime.RecommendedChoice != "resume_queue" {
		t.Fatalf("runtime = %+v", runtime)
	}
	if runtime.OwnerActionReason == "" || runtime.OwnerActionReason == "Inspect the run artifacts and current status." {
		t.Fatalf("owner reason = %q", runtime.OwnerActionReason)
	}
}

func TestSummarizeStoppedQueueIsExplicit(t *testing.T) {
	record := testReadyRecord(t)
	queue := workqueue.New(record.ID, []workqueue.Item{{
		ID:                 "work-001",
		Type:               "implementation_task",
		Title:              "Implement feature",
		Description:        "Do the work.",
		AssignedRole:       "worker",
		Status:             workqueue.StatusQueued,
		Priority:           50,
		SourceArtifact:     "approved-prd.md",
		CreatedBy:          "planner-agent",
		RiskLevel:          "medium",
		AcceptanceCriteria: []string{"done"},
		ValidationCommands: []string{"go test ./..."},
	}}, time.Date(2026, 5, 22, 10, 0, 0, 0, time.UTC))
	queue, err := workqueue.Stop(queue)
	if err != nil {
		t.Fatal(err)
	}
	if err := workqueue.Save(workqueue.Path(record.Path), queue); err != nil {
		t.Fatal(err)
	}
	runtime := Summarize(Input{Record: record})
	if runtime.NextAction != "queue_stopped" || runtime.OwnerActionLabel != "Queue stopped" {
		t.Fatalf("runtime = %+v", runtime)
	}
	if len(runtime.AllowedActions) != 2 || runtime.AllowedActions[0] != "inspect_queue" {
		t.Fatalf("allowed actions = %+v", runtime.AllowedActions)
	}
}

func TestSummarizeFailedQueueRecommendsRetryWithoutDownstreamNoise(t *testing.T) {
	record := testReadyRecord(t)
	failed := summaryQueueItem("task-002", workqueue.StatusFailed)
	waiting := summaryQueueItem("task-003", workqueue.StatusQueued)
	waiting.DependsOn = []string{"task-002"}
	queue := workqueue.New(record.ID, []workqueue.Item{failed, waiting}, testTime())
	if err := workqueue.Save(workqueue.Path(record.Path), queue); err != nil {
		t.Fatal(err)
	}
	status := scheduler.Status{RunID: record.ID, Status: scheduler.RunFailed, Tasks: []scheduler.TaskStatus{
		{ID: "task-002", Status: scheduler.TaskFailed},
		{ID: "task-003", Status: scheduler.TaskBlocked},
	}}
	runtime := Summarize(Input{Record: record, Status: status})
	if runtime.NextAction != "retry_failed_work" || runtime.OwnerActionLabel != "Retry failed work" {
		t.Fatalf("runtime = %+v", runtime)
	}
	for _, blocker := range runtime.Blockers {
		if blocker == "task task-003 is blocked" {
			t.Fatalf("downstream waiting task should not be a root blocker: %+v", runtime.Blockers)
		}
	}
}

func TestSummarizeSubmittedRunIsDone(t *testing.T) {
	record := testReadyRecord(t)
	writeFile(t, filepath.Join(record.Path, "integration-report.md"), "# Integration Report\n")
	writeFile(t, filepath.Join(record.Path, "final-report.md"), "# Final Report\n")
	status := scheduler.Status{RunID: record.ID, Status: scheduler.RunCompleted}
	if err := trace.AppendEvent(record.Path, trace.Event{Type: "submit_finished", Status: "completed", Message: "abc123"}); err != nil {
		t.Fatal(err)
	}
	runtime := Summarize(Input{Record: record, Status: status})
	if runtime.NextAction != "done" {
		t.Fatalf("runtime = %+v", runtime)
	}
	if runtime.OwnerNextAction != "done" || len(runtime.AllowedActions) != 1 || runtime.AllowedActions[0] != "inspect_report" {
		t.Fatalf("owner recommendation = %+v", runtime)
	}
}

func TestSummarizeLatestEventAndAgentLog(t *testing.T) {
	record := testRecord(t)
	if err := trace.AppendEvent(record.Path, trace.Event{Type: "first", Time: "2026-01-01T00:00:00Z"}); err != nil {
		t.Fatal(err)
	}
	if err := trace.AppendEvent(record.Path, trace.Event{Type: "second", Time: "2026-01-01T00:01:00Z"}); err != nil {
		t.Fatal(err)
	}
	if _, err := trace.WriteInvocation(record.Path, trace.Invocation{ID: "log-001", Role: "planner", Adapter: "codex"}); err != nil {
		t.Fatal(err)
	}
	runtime := Summarize(Input{Record: record})
	if runtime.LatestEventType != "second" || runtime.LastEventAt != "2026-01-01T00:01:00Z" || runtime.LatestAgentLogPath == "" {
		t.Fatalf("runtime = %+v", runtime)
	}
}

func testReadyRecord(t *testing.T) runpkg.Record {
	t.Helper()
	record := testRecord(t)
	writeFile(t, record.ProposalPath, "# Proposals\n")
	writeFile(t, record.ApprovedPath, "# Approved\n")
	writeFile(t, record.PRDPath, "# PRD\n")
	writeFile(t, record.ApprovedPRDPath, "# PRD\n")
	writeFile(t, record.TaskGraphPath, `{"run_id":"run-1","tasks":[]}`+"\n")
	writeFile(t, record.TasksApprovedPath, `{"status":"approved"}`+"\n")
	record.HasProposals = true
	record.HasApprovedPlan = true
	record.HasTaskGraph = true
	return record
}

func summaryQueueItem(id, status string) workqueue.Item {
	return workqueue.Item{
		ID:                 id,
		Type:               "implementation_task",
		Title:              id,
		Description:        "Do work.",
		AssignedRole:       "worker",
		Status:             status,
		Priority:           50,
		SourceArtifact:     "approved-prd.md",
		CreatedBy:          "planner-agent",
		RiskLevel:          "medium",
		AcceptanceCriteria: []string{"done"},
		ValidationCommands: []string{"go test ./..."},
	}
}

func testRecord(t *testing.T) runpkg.Record {
	t.Helper()
	dir := t.TempDir()
	runPath := filepath.Join(dir, "runs", "run-1")
	if err := os.MkdirAll(runPath, 0o755); err != nil {
		t.Fatal(err)
	}
	return runpkg.Record{
		ID:                "run-1",
		Path:              runPath,
		ProposalPath:      filepath.Join(runPath, "proposals.md"),
		ApprovedPath:      filepath.Join(runPath, "approved-plan.md"),
		PRDPath:           filepath.Join(runPath, "prd.md"),
		ApprovedPRDPath:   filepath.Join(runPath, "approved-prd.md"),
		TaskGraphPath:     filepath.Join(runPath, "task-graph.json"),
		TasksApprovedPath: filepath.Join(runPath, "tasks-approved.json"),
	}
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func testTime() time.Time {
	return time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
}
