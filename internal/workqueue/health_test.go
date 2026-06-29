package workqueue

import (
	"strings"
	"testing"
	"time"
)

func TestInspectEmptyQueueHealth(t *testing.T) {
	queue := New("run-1", nil, time.Time{})
	health := Inspect(queue, "")
	if health.Status != QueueDraft || health.RecommendedNextAction != "plan_work" {
		t.Fatalf("health = %+v", health)
	}
}

func TestInspectClaimableAndBlockedQueueHealth(t *testing.T) {
	queue := New("run-1", []Item{
		itemWithStatus(StatusAccepted),
		blockedItem("work-002"),
		dependentQueuedItem("work-003", "work-001"),
	}, time.Date(2026, 5, 22, 10, 0, 0, 0, time.UTC))
	queue.Items[0].ID = "work-001"
	health := Inspect(queue, "")
	if health.BlockedCount != 1 || health.ClaimableCount != 1 || health.RecommendedNextAction != "resolve_queue_blockers" {
		t.Fatalf("health = %+v", health)
	}
	if len(health.Blockers) == 0 || !strings.Contains(health.Blockers[0], "work-002") {
		t.Fatalf("missing blocker detail: %+v", health)
	}
}

func TestInspectStaleClaimedQueueHealth(t *testing.T) {
	claimed := itemWithStatus(StatusClaimed)
	inProgress := itemWithStatus(StatusInProgress)
	inProgress.ID = "work-002"
	queue := New("run-1", []Item{claimed, inProgress}, time.Time{})
	health := Inspect(queue, "")
	if health.StaleClaimedCount != 2 || health.RecommendedNextAction != "recover_queue" {
		t.Fatalf("health = %+v", health)
	}
	healthy := Inspect(queue, "job-1")
	if healthy.StaleClaimedCount != 0 || healthy.RecommendedNextAction != "monitor_queue" {
		t.Fatalf("healthy = %+v", healthy)
	}
}

func TestInspectHighRiskWaitingQueueHealth(t *testing.T) {
	item := validItem("work-001")
	item.RiskLevel = "high"
	queue := New("run-1", []Item{item}, time.Time{})
	health := Inspect(queue, "")
	if health.HighRiskWaitingCount != 1 || health.OwnerDecisionCount != 1 || health.RecommendedNextAction != "approve_high_risk_work" {
		t.Fatalf("health = %+v", health)
	}
}

func TestInspectApprovedHighRiskQueueHealth(t *testing.T) {
	item := validItem("work-001")
	item.RiskLevel = "high"
	item.Evidence = []Evidence{{Type: "owner_decision", Path: "decisions/high-risk-work-work-001.json"}}
	queue := New("run-1", []Item{item}, time.Time{})
	health := Inspect(queue, "")
	if health.HighRiskWaitingCount != 0 || health.OwnerDecisionCount != 0 || health.ClaimableCount != 1 || health.RecommendedNextAction != "run_queue" {
		t.Fatalf("health = %+v", health)
	}
}

func TestInspectValidationCommandWarnings(t *testing.T) {
	queue := New("run-1", []Item{validItem("work-001")}, time.Time{})
	queue.Items[0].ValidationCommands = []string{"! grep secret README.md"}
	health := Inspect(queue, "")
	if health.ValidationWarningCount != 1 || len(health.ValidationWarnings) != 1 {
		t.Fatalf("health = %+v", health)
	}
	if health.RecommendedNextAction != "run_queue" {
		t.Fatalf("warning should not block queue: %+v", health)
	}
}

func TestInspectValidationCommandErrorsBlockUnsafeInMemoryQueue(t *testing.T) {
	queue := New("run-1", []Item{validItem("work-001")}, time.Time{})
	queue.Items[0].ValidationCommands = []string{"git reset --hard HEAD"}
	health := Inspect(queue, "")
	if health.ValidationErrorCount != 1 || len(health.ValidationErrors) != 1 || len(health.Blockers) != 1 {
		t.Fatalf("health = %+v", health)
	}
	if health.RecommendedNextAction != "resolve_queue_blockers" {
		t.Fatalf("error should block queue: %+v", health)
	}
}

func TestInspectFailedQueueSeparatesRootFailureFromWaitingDependencies(t *testing.T) {
	failed := itemWithStatus(StatusFailed)
	failed.ID = "task-002"
	waiting := dependentQueuedItem("task-003", "task-002")
	queue := New("run-1", []Item{failed, waiting}, time.Time{})
	health := Inspect(queue, "")
	if health.FailedCount != 1 || health.WaitingOnDependencies != 1 || health.RecommendedNextAction != "retry_failed_work" {
		t.Fatalf("health = %+v", health)
	}
	if len(health.FailedItems) != 1 || health.FailedItems[0] != "task-002" || len(health.WaitingItems) != 1 || health.WaitingItems[0] != "task-003" {
		t.Fatalf("health = %+v", health)
	}
}

func TestRecoverStaleClaimsPreservesAcceptedWork(t *testing.T) {
	now := time.Date(2026, 5, 22, 12, 0, 0, 0, time.UTC)
	accepted := itemWithStatus(StatusAccepted)
	accepted.ID = "work-accepted"
	claimed := itemWithStatus(StatusClaimed)
	claimed.ID = "work-claimed"
	inProgress := itemWithStatus(StatusInProgress)
	inProgress.ID = "work-running"
	queue := New("run-1", []Item{accepted, claimed, inProgress}, now)
	recovered, result, err := RecoverStaleClaims(queue, "", now.Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if len(result.ChangedItems) != 2 {
		t.Fatalf("changed = %+v", result)
	}
	items := map[string]Item{}
	for _, item := range recovered.Items {
		items[item.ID] = item
	}
	if items["work-accepted"].Status != StatusAccepted {
		t.Fatalf("accepted item changed: %+v", items["work-accepted"])
	}
	if items["work-claimed"].Status != StatusQueued || items["work-claimed"].ClaimedBy != "" {
		t.Fatalf("claimed item not returned to queue: %+v", items["work-claimed"])
	}
	if items["work-running"].Status != StatusBlocked || items["work-running"].Blocker == "" {
		t.Fatalf("running item not blocked: %+v", items["work-running"])
	}
}

func TestRecoverStaleClaimsRejectsActiveJob(t *testing.T) {
	queue := New("run-1", []Item{itemWithStatus(StatusClaimed)}, time.Time{})
	if _, _, err := RecoverStaleClaims(queue, "job-1", time.Time{}); err == nil {
		t.Fatalf("expected active job rejection")
	}
}

func blockedItem(id string) Item {
	item := validItem(id)
	item.Status = StatusBlocked
	item.Blocker = "waiting on owner"
	return item
}

func dependentQueuedItem(id, dep string) Item {
	item := validItem(id)
	item.DependsOn = []string{dep}
	return item
}
