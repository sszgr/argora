package workqueue

import (
	"path/filepath"
	"testing"
	"time"
)

func TestRecordTaskGraphApprovalOnlyApprovesInitialHighRiskItems(t *testing.T) {
	runPath := t.TempDir()
	now := time.Date(2026, 5, 31, 8, 0, 0, 0, time.UTC)
	queue := New("run-1", []Item{
		{
			ID:                 "task-001",
			Type:               "implementation_task",
			Title:              "Risky initial task",
			Description:        "Do risky initial work.",
			AssignedRole:       "worker",
			Priority:           80,
			SourceArtifact:     "approved-prd.md",
			CreatedBy:          "planner-agent",
			RiskLevel:          "high",
			AcceptanceCriteria: []string{"done"},
			ValidationCommands: []string{"go test ./..."},
		},
		{
			ID:                 "task-001-risky-001",
			Type:               "rework_task",
			Title:              "Risky follow-up",
			Description:        "Do risky follow-up work.",
			AssignedRole:       "worker",
			Priority:           80,
			SourceArtifact:     "approved-prd.md",
			SourceWorkID:       "task-001",
			CreatedBy:          "reviewer-agent",
			RiskLevel:          "high",
			AcceptanceCriteria: []string{"done"},
			ValidationCommands: []string{"go test ./..."},
		},
	}, now)
	queuePath := Path(runPath)
	if err := Save(queuePath, queue); err != nil {
		t.Fatal(err)
	}
	decisionPath := filepath.Join(runPath, "decisions", "task-graph-risk.json")

	changed, err := RecordTaskGraphApproval(queuePath, decisionPath, now)
	if err != nil {
		t.Fatal(err)
	}
	if !changed {
		t.Fatal("expected graph approval evidence to be recorded")
	}
	loaded, err := Load(queuePath)
	if err != nil {
		t.Fatal(err)
	}
	if len(loaded.Items[0].Evidence) != 1 || loaded.Items[0].Evidence[0].Type != "owner_decision" {
		t.Fatalf("initial task evidence = %+v", loaded.Items[0].Evidence)
	}
	if len(loaded.Items[1].Evidence) != 0 {
		t.Fatalf("follow-up evidence = %+v", loaded.Items[1].Evidence)
	}

	changed, err = RecordTaskGraphApproval(queuePath, decisionPath, now)
	if err != nil {
		t.Fatal(err)
	}
	if changed {
		t.Fatal("expected graph approval recording to be idempotent")
	}
}
