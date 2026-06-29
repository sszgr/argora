package workqueue

import (
	"testing"
	"time"
)

func TestExtractFollowUpItems(t *testing.T) {
	queue := New("run-1", []Item{acceptedItem("task-001")}, time.Date(2026, 5, 22, 10, 0, 0, 0, time.UTC))
	data := []byte(`{
	  "verdict": "needs_changes",
	  "summary": "Add missing tests.",
	  "follow_up_work": [
	    {
	      "type": "validation_task",
	      "title": "Add focused validation",
	      "description": "Add a focused validation command.",
	      "assigned_role": "tester",
	      "risk_level": "low",
	      "allowed_files": ["internal/tester/**"],
	      "acceptance_criteria": ["validation is focused"],
	      "validation_commands": ["go test ./internal/tester"]
	    }
	  ]
	}`)
	items, err := ExtractFollowUpItems(queue, "task-001", "reviewer-agent", data, time.Date(2026, 5, 22, 11, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 1 {
		t.Fatalf("items = %+v", items)
	}
	item := items[0]
	if item.ID != "task-001-validation-task-001" || item.SourceWorkID != "task-001" || item.DependsOn[0] != "task-001" || item.AssignedRole != "tester" {
		t.Fatalf("item = %+v", item)
	}
}

func TestExtractFollowUpItemsValidatesShape(t *testing.T) {
	queue := New("run-1", []Item{validItem("task-001")}, time.Time{})
	_, err := ExtractFollowUpItems(queue, "task-001", "reviewer-agent", []byte(`{"follow_up_work":[{"title":"Missing required fields"}]}`), time.Time{})
	if err == nil {
		t.Fatalf("expected validation error")
	}
}

func TestExtractFollowUpItemsIgnoresMissingSection(t *testing.T) {
	queue := New("run-1", []Item{validItem("task-001")}, time.Time{})
	items, err := ExtractFollowUpItems(queue, "task-001", "reviewer-agent", []byte(`{"summary":"ok"}`), time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 0 {
		t.Fatalf("items = %+v", items)
	}
}

func TestExtractFollowUpItemsFromText(t *testing.T) {
	queue := New("run-1", []Item{acceptedItem("task-001")}, time.Time{})
	text := `Worker summary.

` + "```json" + `
{
  "follow_up_work": [
    {
      "type": "rework_task",
      "title": "Follow up",
      "description": "Do another bounded step.",
      "assigned_role": "worker",
      "risk_level": "medium",
      "allowed_files": ["internal/**"],
      "acceptance_criteria": ["done"],
      "validation_commands": ["go test ./internal/workqueue"]
    }
  ]
}
` + "```"
	items, warnings := ExtractFollowUpItemsFromText(queue, "task-001", "worker-agent", text, time.Time{})
	if len(warnings) != 0 {
		t.Fatalf("warnings = %v", warnings)
	}
	if len(items) != 1 || items[0].ID != "task-001-rework-task-001" || items[0].CreatedBy != "worker-agent" {
		t.Fatalf("items = %+v", items)
	}
}
