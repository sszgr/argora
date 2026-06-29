package workqueue

import (
	"fmt"
	"strings"
	"time"

	"argora/internal/taskgraph"
)

type MaterializeOptions struct {
	SourceArtifact string
	CreatedBy      string
	Now            time.Time
}

func FromTaskGraph(graph taskgraph.Graph, opts MaterializeOptions) (Queue, error) {
	if err := taskgraph.Validate(graph, graph.RunID); err != nil {
		return Queue{}, err
	}
	if opts.Now.IsZero() {
		opts.Now = time.Now()
	}
	source := strings.TrimSpace(opts.SourceArtifact)
	if source == "" {
		source = "approved-prd.md"
	}
	createdBy := strings.TrimSpace(opts.CreatedBy)
	if createdBy == "" {
		createdBy = "planner-agent"
	}
	items := make([]Item, 0, len(graph.Tasks))
	for _, task := range graph.Tasks {
		items = append(items, Item{
			ID:                 task.ID,
			Type:               workTypeForTask(task),
			Title:              task.Title,
			Description:        task.Description,
			AssignedRole:       task.AssignedAgent,
			Status:             StatusQueued,
			Priority:           priorityForRisk(task.RiskLevel),
			DependsOn:          append([]string(nil), task.Dependencies...),
			SourceArtifact:     source,
			CreatedBy:          createdBy,
			RiskLevel:          strings.TrimSpace(task.RiskLevel),
			AllowedFiles:       append([]string(nil), task.AllowedFiles...),
			ForbiddenFiles:     append([]string(nil), task.ForbiddenFiles...),
			AcceptanceCriteria: append([]string(nil), task.AcceptanceCriteria...),
			ValidationCommands: append([]string(nil), task.ValidationCommands...),
		})
	}
	queue := New(graph.RunID, items, opts.Now)
	if err := Validate(queue); err != nil {
		return Queue{}, fmt.Errorf("materialized invalid work queue: %w", err)
	}
	return queue, nil
}

func workTypeForTask(task taskgraph.Task) string {
	role := strings.ToLower(task.AssignedAgent)
	title := strings.ToLower(task.Title)
	if strings.Contains(role, "frontend") || strings.Contains(title, "frontend") || strings.Contains(title, "ui") {
		return "frontend_task"
	}
	return "implementation_task"
}

func priorityForRisk(risk string) int {
	switch strings.ToLower(strings.TrimSpace(risk)) {
	case "high":
		return 80
	case "low":
		return 40
	default:
		return 50
	}
}
