package workqueue

import (
	"testing"
	"time"

	"argora/internal/taskgraph"
)

func TestFromTaskGraphMaterializesQueue(t *testing.T) {
	graph := taskgraph.Graph{
		RunID: "run-1",
		Tasks: []taskgraph.Task{
			{
				ID:                 "task-001",
				Title:              "Add backend model",
				Description:        "Implement data model.",
				AssignedAgent:      "backend-engineer",
				Dependencies:       nil,
				AllowedFiles:       []string{"internal/model/**"},
				ForbiddenFiles:     []string{"secrets/**"},
				AcceptanceCriteria: []string{"model exists"},
				ValidationCommands: []string{"go test ./..."},
				RiskLevel:          "medium",
			},
			{
				ID:                 "task-002",
				Title:              "Build frontend view",
				Description:        "Implement UI.",
				AssignedAgent:      "frontend-engineer",
				Dependencies:       []string{"task-001"},
				AllowedFiles:       []string{"web/src/**"},
				ForbiddenFiles:     []string{"internal/**"},
				AcceptanceCriteria: []string{"view renders"},
				ValidationCommands: []string{"npm --prefix web run test"},
				RiskLevel:          "high",
			},
		},
	}
	queue, err := FromTaskGraph(graph, MaterializeOptions{
		SourceArtifact: "approved-prd.md",
		CreatedBy:      "planner-agent",
		Now:            time.Date(2026, 5, 22, 10, 0, 0, 0, time.UTC),
	})
	if err != nil {
		t.Fatal(err)
	}
	if queue.RunID != "run-1" || queue.Status != QueueReady || len(queue.Items) != 2 {
		t.Fatalf("queue = %+v", queue)
	}
	first := queue.Items[0]
	if first.ID != "task-001" || first.SourceArtifact != "approved-prd.md" || first.AllowedFiles[0] != "internal/model/**" || first.ValidationCommands[0] != "go test ./..." {
		t.Fatalf("first item = %+v", first)
	}
	second := queue.Items[1]
	if second.Type != "frontend_task" || second.DependsOn[0] != "task-001" || second.Priority != 80 {
		t.Fatalf("second item = %+v", second)
	}
}

func TestFromTaskGraphRejectsInvalidGraph(t *testing.T) {
	_, err := FromTaskGraph(taskgraph.Graph{RunID: "run-1"}, MaterializeOptions{})
	if err == nil {
		t.Fatalf("expected invalid graph error")
	}
}
