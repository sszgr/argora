package workqueue

import (
	"testing"
	"time"
)

func TestAppendItemsAddsValidatedFollowUpWork(t *testing.T) {
	now := time.Date(2026, 5, 22, 15, 0, 0, 0, time.UTC)
	queue := New("run-1", []Item{acceptedItem("work-001")}, now)
	followUp := validItem("work-001-rework-001")
	followUp.Type = "rework_task"
	followUp.SourceWorkID = "work-001"
	followUp.DependsOn = []string{"work-001"}
	followUp.CreatedBy = "reviewer-agent"
	followUp.CreatedAt = ""
	followUp.UpdatedAt = ""
	followUp.Status = ""
	followUp.RiskLevel = "low"
	followUp.Priority = 0

	queue, err := AppendItems(queue, []Item{followUp}, AppendOptions{Now: now.Add(time.Hour)})
	if err != nil {
		t.Fatal(err)
	}
	if len(queue.Items) != 2 || queue.Status != QueueReady {
		t.Fatalf("queue = %+v", queue)
	}
	item := queue.Items[1]
	if item.Status != StatusQueued || item.Priority != 40 || item.CreatedAt != "2026-05-22T16:00:00Z" {
		t.Fatalf("follow-up item = %+v", item)
	}
}

func TestAppendItemsRejectsDuplicateAndUnknownDependency(t *testing.T) {
	queue := New("run-1", []Item{validItem("work-001")}, time.Time{})
	duplicate := validItem("work-001")
	if _, err := AppendItems(queue, []Item{duplicate}, AppendOptions{}); err == nil {
		t.Fatalf("expected duplicate id error")
	}
	unknownDep := validItem("work-002")
	unknownDep.DependsOn = []string{"missing"}
	if _, err := AppendItems(queue, []Item{unknownDep}, AppendOptions{}); err == nil {
		t.Fatalf("expected unknown dependency error")
	}
	dangerousValidation := validItem("work-003")
	dangerousValidation.ValidationCommands = []string{"git reset --hard"}
	if _, err := AppendItems(queue, []Item{dangerousValidation}, AppendOptions{}); err == nil {
		t.Fatalf("expected dangerous validation command error")
	}
	missingValidation := validItem("work-004")
	missingValidation.ValidationCommands = nil
	if _, err := AppendItems(queue, []Item{missingValidation}, AppendOptions{}); err == nil {
		t.Fatalf("expected missing validation command error")
	}
}

func TestNextFollowUpID(t *testing.T) {
	queue := New("run-1", []Item{
		validItem("task-001-rework-001"),
		validItem("task-001-rework-002"),
		validItem("task-001-review-001"),
	}, time.Time{})
	if got := NextFollowUpID(queue, "Task 001", "Rework"); got != "task-001-rework-003" {
		t.Fatalf("id = %s", got)
	}
	if got := NextFollowUpID(queue, "", ""); got != "work-followup-001" {
		t.Fatalf("default id = %s", got)
	}
}

func acceptedItem(id string) Item {
	item := validItem(id)
	item.Status = StatusAccepted
	item.Evidence = []Evidence{{Type: "review", Path: "reviews/" + id + ".json"}}
	return item
}
