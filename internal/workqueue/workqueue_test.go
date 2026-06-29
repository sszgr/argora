package workqueue

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestQueueCreateSaveLoad(t *testing.T) {
	now := time.Date(2026, 5, 22, 10, 0, 0, 0, time.UTC)
	queue := New("run-1", []Item{validItem("work-001")}, now)
	if queue.Status != QueueReady {
		t.Fatalf("status = %s, want %s", queue.Status, QueueReady)
	}
	path := filepath.Join(t.TempDir(), FileName)
	if err := Save(path, queue); err != nil {
		t.Fatal(err)
	}
	loaded, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if loaded.RunID != "run-1" || loaded.Items[0].CreatedAt != "2026-05-22T10:00:00Z" {
		t.Fatalf("unexpected loaded queue: %+v", loaded)
	}
}

func TestQueueValidationRejectsBadShape(t *testing.T) {
	tests := map[string]func(Queue) Queue{
		"missing run": func(q Queue) Queue {
			q.RunID = ""
			return q
		},
		"bad version": func(q Queue) Queue {
			q.Version = 2
			return q
		},
		"duplicate id": func(q Queue) Queue {
			q.Items = append(q.Items, q.Items[0])
			return q
		},
		"unknown dependency": func(q Queue) Queue {
			q.Items[0].DependsOn = []string{"missing"}
			return q
		},
		"bad status": func(q Queue) Queue {
			q.Items[0].Status = "maybe"
			return q
		},
		"bad risk": func(q Queue) Queue {
			q.Items[0].RiskLevel = "extreme"
			return q
		},
		"skipped without reason": func(q Queue) Queue {
			q.Items[0].Status = StatusSkipped
			return q
		},
		"completed without evidence": func(q Queue) Queue {
			q.Items[0].Status = StatusCompleted
			return q
		},
		"blocked without blocker": func(q Queue) Queue {
			q.Items[0].Status = StatusBlocked
			return q
		},
	}
	for name, mutate := range tests {
		t.Run(name, func(t *testing.T) {
			queue := New("run-1", []Item{validItem("work-001")}, time.Time{})
			if err := Validate(mutate(queue)); err == nil {
				t.Fatalf("expected validation error")
			}
		})
	}
}

func TestWorkItemTransitionLifecycle(t *testing.T) {
	now := time.Date(2026, 5, 22, 10, 0, 0, 0, time.UTC)
	queue := New("run-1", []Item{validItem("work-001")}, now)
	var item Item
	var err error
	queue, item, err = ApplyTransition(queue, "work-001", Transition{Status: StatusClaimed, ClaimedBy: "worker-1", Now: now})
	if err != nil {
		t.Fatal(err)
	}
	if item.ClaimedBy != "worker-1" || queue.Status != QueueRunning {
		t.Fatalf("unexpected claimed state: %+v queue=%+v", item, queue)
	}
	queue, _, err = ApplyTransition(queue, "work-001", Transition{Status: StatusInProgress, Now: now})
	if err != nil {
		t.Fatal(err)
	}
	queue, _, err = ApplyTransition(queue, "work-001", Transition{Status: StatusCompleted, Evidence: []Evidence{{Type: "artifact", Path: "results/work-001.md"}}, Now: now})
	if err != nil {
		t.Fatal(err)
	}
	queue, _, err = ApplyTransition(queue, "work-001", Transition{Status: StatusNeedsReview, Now: now})
	if err != nil {
		t.Fatal(err)
	}
	queue, item, err = ApplyTransition(queue, "work-001", Transition{Status: StatusAccepted, Evidence: []Evidence{{Type: "review", Path: "reviews/work-001.json"}}, Now: now})
	if err != nil {
		t.Fatal(err)
	}
	if item.Status != StatusAccepted || queue.Status != QueueCompleted {
		t.Fatalf("unexpected accepted state: item=%+v queue=%+v", item, queue)
	}
	_, _, err = ApplyTransition(queue, "work-001", Transition{Status: StatusQueued, Now: now})
	if err == nil || !strings.Contains(err.Error(), "terminal") {
		t.Fatalf("expected terminal transition rejection, got %v", err)
	}
}

func TestWorkItemTransitionRequirements(t *testing.T) {
	tests := map[string]struct {
		item       Item
		transition Transition
		want       string
	}{
		"claim needs claimant": {
			item:       validItem("work-001"),
			transition: Transition{Status: StatusClaimed},
			want:       "claimed_by",
		},
		"complete needs evidence": {
			item:       itemWithStatus(StatusInProgress),
			transition: Transition{Status: StatusCompleted},
			want:       "evidence",
		},
		"block needs reason": {
			item:       itemWithStatus(StatusInProgress),
			transition: Transition{Status: StatusBlocked},
			want:       "blocker",
		},
		"skip needs reason": {
			item:       validItem("work-001"),
			transition: Transition{Status: StatusSkipped},
			want:       "reason",
		},
		"not needed needs reason": {
			item:       validItem("work-001"),
			transition: Transition{Status: StatusNotNeeded},
			want:       "reason",
		},
		"needs rework needs review evidence": {
			item:       itemWithStatus(StatusNeedsReview),
			transition: Transition{Status: StatusNeedsRework},
			want:       "evidence",
		},
		"invalid transition": {
			item:       validItem("work-001"),
			transition: Transition{Status: StatusCompleted, Evidence: []Evidence{{Type: "artifact"}}},
			want:       "invalid",
		},
	}
	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			_, err := TransitionItem(tc.item, tc.transition)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("expected %q error, got %v", tc.want, err)
			}
		})
	}
}

func TestFailedWorkItemCanBeRetried(t *testing.T) {
	queue := Queue{RunID: "run-1", Status: QueueFailed, Version: 1, Items: []Item{itemWithStatus(StatusFailed)}}
	queue, item, err := ApplyTransition(queue, "work-001", Transition{Status: StatusQueued})
	if err != nil {
		t.Fatal(err)
	}
	if item.Status != StatusQueued || queue.Status != QueueReady {
		t.Fatalf("unexpected retry state: item=%+v queue=%+v", item, queue)
	}
}

func TestApplyTransitionTreatsSameStatusAsIdempotent(t *testing.T) {
	queue := Queue{RunID: "run-1", Status: QueueReady, Version: 1, Items: []Item{validItem("work-001")}}
	original := queue.Items[0]
	gotQueue, gotItem, err := ApplyTransition(queue, original.ID, Transition{Status: original.Status})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(gotItem, original) || !reflect.DeepEqual(gotQueue.Items[0], original) {
		t.Fatalf("same-status transition changed item: got=%+v want=%+v", gotItem, original)
	}
}

func TestQueueStatusDerivation(t *testing.T) {
	tests := map[string]struct {
		queue Queue
		want  string
	}{
		"empty draft": {
			queue: Queue{RunID: "run-1", Version: 1},
			want:  QueueDraft,
		},
		"paused wins": {
			queue: Queue{RunID: "run-1", Version: 1, Paused: true, Items: []Item{validItem("work-001")}},
			want:  QueuePaused,
		},
		"stopped wins": {
			queue: Queue{RunID: "run-1", Version: 1, Stopped: true, Items: []Item{validItem("work-001")}},
			want:  QueueStopped,
		},
		"blocked wins": {
			queue: Queue{RunID: "run-1", Version: 1, Items: []Item{itemWithStatus(StatusBlocked)}},
			want:  QueueBlocked,
		},
		"failed wins": {
			queue: Queue{RunID: "run-1", Version: 1, Items: []Item{itemWithStatus(StatusFailed)}},
			want:  QueueFailed,
		},
		"running": {
			queue: Queue{RunID: "run-1", Version: 1, Items: []Item{itemWithStatus(StatusInProgress)}},
			want:  QueueRunning,
		},
		"completed": {
			queue: Queue{RunID: "run-1", Version: 1, Items: []Item{itemWithStatus(StatusAccepted), itemWithStatus(StatusSkipped)}},
			want:  QueueCompleted,
		},
	}
	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			if got := DeriveQueueStatus(tc.queue); got != tc.want {
				t.Fatalf("status = %s, want %s", got, tc.want)
			}
		})
	}
}

func TestLoadRejectsMalformedQueue(t *testing.T) {
	path := filepath.Join(t.TempDir(), FileName)
	if err := os.WriteFile(path, []byte(`{"run_id":"run-1","version":1,"status":"ready","items":[{"id":""}]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(path); err == nil {
		t.Fatalf("expected malformed queue to fail")
	}
}

func TestQueuePauseResumeCancelAndClear(t *testing.T) {
	now := time.Date(2026, 5, 22, 10, 0, 0, 0, time.UTC)
	queue := New("run-1", []Item{
		validItem("work-001"),
		itemWithStatusWithID("work-002", StatusSkipped),
		itemWithStatusWithID("work-003", StatusNotNeeded),
	}, now)
	var err error
	queue, err = Pause(queue)
	if err != nil {
		t.Fatal(err)
	}
	if !queue.Paused || queue.Status != QueuePaused {
		t.Fatalf("unexpected paused queue: %+v", queue)
	}
	queue, err = Resume(queue)
	if err != nil {
		t.Fatal(err)
	}
	if queue.Paused || queue.Status != QueueReady {
		t.Fatalf("unexpected resumed queue: %+v", queue)
	}
	stopped, err := Stop(queue)
	if err != nil {
		t.Fatal(err)
	}
	if !stopped.Stopped || stopped.Paused || stopped.Status != QueueStopped {
		t.Fatalf("unexpected stopped queue: %+v", stopped)
	}
	if _, err := Resume(stopped); err == nil {
		t.Fatalf("expected stopped queue resume to fail")
	}
	queue, item, err := CancelItem(queue, "work-001", "owner changed direction", now.Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if item.Status != StatusCancelled || item.SkipReason == "" {
		t.Fatalf("unexpected cancelled item: %+v", item)
	}
	queue, result, err := ClearTerminalItems(queue, nil)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(result.RemovedItems, ",") != "work-001,work-002,work-003" {
		t.Fatalf("removed = %+v", result.RemovedItems)
	}
	if len(queue.Items) != 0 || queue.Status != QueueDraft {
		t.Fatalf("unexpected cleared queue: %+v", queue)
	}
	if _, _, err := ClearTerminalItems(New("run-2", []Item{validItem("work-001")}, now), []string{StatusAccepted}); err == nil {
		t.Fatalf("expected unsupported clear status to fail")
	}
	dependent := validItem("work-004")
	dependent.DependsOn = []string{"work-002"}
	if _, _, err := ClearTerminalItems(New("run-3", []Item{itemWithStatusWithID("work-002", StatusSkipped), dependent}, now), nil); err == nil {
		t.Fatalf("expected clear with dependent item to fail")
	}
}

func validItem(id string) Item {
	return Item{
		ID:                 id,
		Type:               "implementation_task",
		Title:              "Implement feature",
		Description:        "Add the requested behavior.",
		AssignedRole:       "worker",
		Status:             StatusQueued,
		Priority:           50,
		SourceArtifact:     "approved-prd.md",
		CreatedBy:          "planner-agent",
		RiskLevel:          "medium",
		AllowedFiles:       []string{"internal/**"},
		ForbiddenFiles:     []string{"secrets/**"},
		AcceptanceCriteria: []string{"behavior is implemented"},
		ValidationCommands: []string{"go test ./..."},
	}
}

func itemWithStatus(status string) Item {
	return itemWithStatusWithID("work-001", status)
}

func itemWithStatusWithID(id, status string) Item {
	item := validItem("work-001")
	item.ID = id
	item.Status = status
	if status == StatusAccepted || status == StatusSkipped || status == StatusCompleted || status == StatusNeedsReview {
		item.Evidence = []Evidence{{Type: "artifact", Path: "results/work-001.md"}}
	}
	if status == StatusBlocked {
		item.Blocker = "external dependency"
	}
	if status == StatusSkipped || status == StatusNotNeeded {
		item.SkipReason = "owner removed this work"
	}
	if status == StatusClaimed || status == StatusInProgress {
		item.ClaimedBy = "worker-1"
	}
	return item
}
