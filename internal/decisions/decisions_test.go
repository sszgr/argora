package decisions

import (
	"path/filepath"
	"testing"
	"time"
)

func TestRequestListAndResolveDecision(t *testing.T) {
	runPath := t.TempDir()
	now := time.Date(2026, 5, 12, 10, 0, 0, 0, time.UTC)
	created, path, err := Request(runPath, Decision{
		ID:                "task-graph-risk",
		Type:              TypeTaskGraphRisk,
		Title:             "Approve high-risk task graph",
		Reason:            "Task graph contains high-risk work.",
		RecommendedChoice: "approve",
		Confidence:        0.83,
		Choices:           []Choice{{ID: "approve", Label: "Approve"}, {ID: "revise", Label: "Revise"}},
		ImpactByChoice: map[string]string{
			"approve": "Execution may change architecture.",
			"revise":  "Execution stays paused for revision.",
		},
		EvidenceArtifacts:   []string{"task-graph.json"},
		AfterChoiceBehavior: "approve allows execution",
		CreatedBy:           "planner-agent",
		BlocksRun:           true,
	}, now)
	if err != nil {
		t.Fatal(err)
	}
	if created.Status != StatusPending || path != filepath.Join(runPath, "decisions", "task-graph-risk.json") {
		t.Fatalf("unexpected created decision: %+v path=%s", created, path)
	}
	pending, err := PendingList(runPath)
	if err != nil {
		t.Fatal(err)
	}
	if len(pending) != 1 || !pending[0].BlocksRun {
		t.Fatalf("pending = %+v", pending)
	}
	if pending[0].Confidence != 0.83 || pending[0].ImpactByChoice["approve"] == "" || pending[0].EvidenceArtifacts[0] != "task-graph.json" || pending[0].CreatedBy != "planner-agent" {
		t.Fatalf("pending missing enriched fields: %+v", pending[0])
	}
	blocking, _, err := HasBlockingPending(runPath)
	if err != nil {
		t.Fatal(err)
	}
	if !blocking {
		t.Fatalf("expected blocking pending decision")
	}
	resolved, _, err := Resolve(runPath, "task-graph-risk", "approve", "ok", now.Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if resolved.Status != StatusResolved || resolved.ResolvedChoice != "approve" {
		t.Fatalf("unexpected resolved decision: %+v", resolved)
	}
	blocking, pending, err = HasBlockingPending(runPath)
	if err != nil {
		t.Fatal(err)
	}
	if blocking || len(pending) != 0 {
		t.Fatalf("expected no pending decisions, blocking=%t pending=%+v", blocking, pending)
	}
}

func TestReResolveDecision(t *testing.T) {
	runPath := t.TempDir()
	now := time.Date(2026, 5, 12, 10, 0, 0, 0, time.UTC)
	_, _, err := Request(runPath, Decision{
		ID:       "reconsider-me",
		Type:     "final_submit",
		Title:    "Submit decision",
		Reason:   "Owner changes mind.",
		Choices:  []Choice{{ID: "submit", Label: "Submit"}, {ID: "review", Label: "Review"}},
		Status:   StatusPending,
	}, now)
	if err != nil {
		t.Fatal(err)
	}
	// First resolution
	resolved, _, err := Resolve(runPath, "reconsider-me", "review", "first choice", now.Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if resolved.ResolvedChoice != "review" {
		t.Fatalf("expected review, got %s", resolved.ResolvedChoice)
	}
	// Re-resolution: owner changes from "review" to "submit"
	changed, _, err := Resolve(runPath, "reconsider-me", "submit", "changed my mind", now.Add(2*time.Minute))
	if err != nil {
		t.Fatalf("re-resolution should be allowed: %v", err)
	}
	if changed.ResolvedChoice != "submit" {
		t.Fatalf("expected submit after re-resolution, got %s", changed.ResolvedChoice)
	}
	if changed.ResolutionNote != "changed my mind" {
		t.Fatalf("expected updated note, got %s", changed.ResolutionNote)
	}
}
