package decisionflow

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"argora/internal/decisions"
	runpkg "argora/internal/run"
	"argora/internal/scheduler"
	"argora/internal/workqueue"
)

func TestResolveApprovesTaskGraphAndRefreshesStatus(t *testing.T) {
	projectMemoryPath := t.TempDir()
	runPath := filepath.Join(projectMemoryPath, "runs", "run-1")
	if err := os.MkdirAll(runPath, 0o755); err != nil {
		t.Fatal(err)
	}
	record := runpkg.Record{
		ID:                "run-1",
		Path:              runPath,
		TasksApprovedPath: filepath.Join(runPath, "tasks-approved.json"),
	}
	now := time.Date(2026, 5, 22, 12, 0, 0, 0, time.UTC)
	queue := workqueue.New("run-1", []workqueue.Item{{
		ID:                 "task-001",
		Type:               "implementation_task",
		Title:              "Risky initial task",
		Description:        "Do risky work.",
		AssignedRole:       "worker",
		Status:             workqueue.StatusQueued,
		Priority:           80,
		SourceArtifact:     "approved-prd.md",
		CreatedBy:          "planner-agent",
		RiskLevel:          "high",
		AcceptanceCriteria: []string{"done"},
		ValidationCommands: []string{"go test ./..."},
	}}, now)
	if err := workqueue.Save(workqueue.Path(runPath), queue); err != nil {
		t.Fatal(err)
	}
	if _, _, err := decisions.Request(runPath, decisions.Decision{
		ID:      "task-graph-risk",
		Type:    decisions.TypeTaskGraphRisk,
		Title:   "Approve high-risk task graph",
		Reason:  "Risky.",
		Choices: []decisions.Choice{{ID: "approve", Label: "Approve"}},
		Status:  decisions.StatusPending,
	}, now); err != nil {
		t.Fatal(err)
	}
	if err := scheduler.WriteStatus(filepath.Join(runPath, "run-status.json"), scheduler.Status{
		RunID:            "run-1",
		Status:           scheduler.RunNeedsHumanDecision,
		PendingDecisions: []decisions.Pending{{ID: "task-graph-risk"}},
	}); err != nil {
		t.Fatal(err)
	}

	result, err := Resolve(ResolveInput{
		Record:            record,
		ProjectMemoryPath: projectMemoryPath,
		DecisionID:        "task-graph-risk",
		Choice:            "approve",
		Now:               now,
	})
	if err != nil {
		t.Fatal(err)
	}
	if result.AppliedEffect != "tasks_approved" || result.Artifacts["tasks_approval"] == "" || result.Artifacts["work_queue"] == "" {
		t.Fatalf("result = %+v", result)
	}
	if _, err := os.Stat(record.TasksApprovedPath); err != nil {
		t.Fatalf("tasks approval missing: %v", err)
	}
	statusData, err := os.ReadFile(filepath.Join(runPath, "run-status.json"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(statusData), "task-graph-risk") {
		t.Fatalf("pending decision was not refreshed:\n%s", statusData)
	}
	loaded, err := workqueue.Load(workqueue.Path(runPath))
	if err != nil {
		t.Fatal(err)
	}
	health := workqueue.Inspect(loaded, "")
	if health.HighRiskWaitingCount != 0 || health.ClaimableCount != 1 {
		t.Fatalf("health = %+v", health)
	}
	events, err := os.ReadFile(filepath.Join(runPath, "events.ndjson"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(events), "decision_resolved") || !strings.Contains(string(events), "tasks_approval") {
		t.Fatalf("events missing decision resolution evidence:\n%s", events)
	}
}

func TestResolveHighRiskWorkChoiceUpdatesQueueImmediately(t *testing.T) {
	projectMemoryPath := t.TempDir()
	runPath := filepath.Join(projectMemoryPath, "runs", "run-1")
	if err := os.MkdirAll(runPath, 0o755); err != nil {
		t.Fatal(err)
	}
	record := runpkg.Record{
		ID:   "run-1",
		Path: runPath,
	}
	now := time.Date(2026, 5, 22, 12, 0, 0, 0, time.UTC)
	queue := workqueue.New("run-1", []workqueue.Item{{
		ID:                 "task-001-risky-001",
		Type:               "rework_task",
		Title:              "Risky follow-up",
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
	}}, now)
	if err := workqueue.Save(workqueue.Path(runPath), queue); err != nil {
		t.Fatal(err)
	}
	if _, _, err := decisions.Request(runPath, decisions.Decision{
		ID:      "high-risk-work-task-001-risky-001",
		Type:    decisions.TypeHighRiskWork,
		Title:   "Approve high-risk queued work",
		Reason:  "Risky.",
		TaskID:  "task-001-risky-001",
		Choices: []decisions.Choice{{ID: "approve", Label: "Approve"}, {ID: "skip", Label: "Skip"}},
		Status:  decisions.StatusPending,
	}, now); err != nil {
		t.Fatal(err)
	}

	result, err := Resolve(ResolveInput{
		Record:            record,
		ProjectMemoryPath: projectMemoryPath,
		DecisionID:        "high-risk-work-task-001-risky-001",
		Choice:            "approve",
		Now:               now,
	})
	if err != nil {
		t.Fatal(err)
	}
	if result.AppliedEffect != "high_risk_work_approved" || result.Artifacts["work_queue"] == "" {
		t.Fatalf("result = %+v", result)
	}
	loaded, err := workqueue.Load(workqueue.Path(runPath))
	if err != nil {
		t.Fatal(err)
	}
	if len(loaded.Items[0].Evidence) != 1 || loaded.Items[0].Evidence[0].Type != "owner_decision" {
		t.Fatalf("queue item evidence = %+v", loaded.Items[0].Evidence)
	}
	health := workqueue.Inspect(loaded, "")
	if health.HighRiskWaitingCount != 0 || health.ClaimableCount != 1 {
		t.Fatalf("health = %+v", health)
	}
}

func TestResolveHighRiskWorkSkipMarksNotNeeded(t *testing.T) {
	projectMemoryPath := t.TempDir()
	runPath := filepath.Join(projectMemoryPath, "runs", "run-1")
	if err := os.MkdirAll(runPath, 0o755); err != nil {
		t.Fatal(err)
	}
	record := runpkg.Record{ID: "run-1", Path: runPath}
	now := time.Date(2026, 5, 22, 12, 0, 0, 0, time.UTC)
	queue := workqueue.New("run-1", []workqueue.Item{{
		ID:                 "task-001-risky-001",
		Type:               "rework_task",
		Title:              "Risky follow-up",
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
	}}, now)
	if err := workqueue.Save(workqueue.Path(runPath), queue); err != nil {
		t.Fatal(err)
	}
	if _, _, err := decisions.Request(runPath, decisions.Decision{
		ID:      "high-risk-work-task-001-risky-001",
		Type:    decisions.TypeHighRiskWork,
		Title:   "Approve high-risk queued work",
		Reason:  "Risky.",
		TaskID:  "task-001-risky-001",
		Choices: []decisions.Choice{{ID: "approve", Label: "Approve"}, {ID: "skip", Label: "Skip"}},
		Status:  decisions.StatusPending,
	}, now); err != nil {
		t.Fatal(err)
	}

	result, err := Resolve(ResolveInput{
		Record:            record,
		ProjectMemoryPath: projectMemoryPath,
		DecisionID:        "high-risk-work-task-001-risky-001",
		Choice:            "skip",
		Now:               now,
	})
	if err != nil {
		t.Fatal(err)
	}
	if result.AppliedEffect != "high_risk_work_skipped" {
		t.Fatalf("result = %+v", result)
	}
	loaded, err := workqueue.Load(workqueue.Path(runPath))
	if err != nil {
		t.Fatal(err)
	}
	if loaded.Items[0].Status != workqueue.StatusNotNeeded || loaded.Items[0].SkipReason == "" {
		t.Fatalf("queue item = %+v", loaded.Items[0])
	}
}
