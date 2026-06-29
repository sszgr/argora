package decisionflow

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"time"

	"argora/internal/decisions"
	runpkg "argora/internal/run"
	"argora/internal/scheduler"
	"argora/internal/trace"
	"argora/internal/workqueue"
)

type ResolveInput struct {
	Record            runpkg.Record
	ProjectMemoryPath string
	DecisionID        string
	Choice            string
	Note              string
	Now               time.Time
}

type ResolveResult struct {
	Decision      decisions.Decision `json:"decision"`
	Path          string             `json:"path"`
	Artifacts     map[string]string  `json:"artifacts,omitempty"`
	AppliedEffect string             `json:"applied_effect,omitempty"`
}

func Resolve(input ResolveInput) (ResolveResult, error) {
	now := input.Now
	if now.IsZero() {
		now = time.Now()
	}
	choice := strings.TrimSpace(input.Choice)
	decision, path, err := decisions.Resolve(input.Record.Path, input.DecisionID, choice, input.Note, now)
	if err != nil {
		return ResolveResult{}, err
	}
	result := ResolveResult{
		Decision:  decision,
		Path:      path,
		Artifacts: map[string]string{"decision": path},
	}
	if decision.Type == decisions.TypeTaskGraphRisk && choice == "approve" {
		if _, err := runpkg.WriteTaskApproval(input.ProjectMemoryPath, input.Record.ID, now); err != nil {
			return ResolveResult{}, err
		}
		result.Artifacts["tasks_approval"] = input.Record.TasksApprovedPath
		if updated, err := workqueue.RecordTaskGraphApproval(workqueue.Path(input.Record.Path), path, now); err != nil {
			return ResolveResult{}, err
		} else if updated {
			result.Artifacts["work_queue"] = workqueue.Path(input.Record.Path)
		}
		result.AppliedEffect = "tasks_approved"
	}
	if decision.Type == decisions.TypeHighRiskWork {
		effect, err := applyHighRiskWorkChoice(input.Record.Path, decision, path, choice, now)
		if err != nil {
			return ResolveResult{}, err
		}
		if effect != "" {
			result.Artifacts["work_queue"] = workqueue.Path(input.Record.Path)
			result.AppliedEffect = effect
		}
	}
	_ = trace.AppendEvent(input.Record.Path, trace.Event{
		Type:          "decision_resolved",
		RunID:         input.Record.ID,
		Status:        decisions.StatusResolved,
		Message:       path,
		ArtifactPaths: result.Artifacts,
		Data: map[string]string{
			"choice":      choice,
			"decision_id": decision.ID,
			"decision":    decision.Type,
		},
	})
	RefreshRunStatusDecisions(input.Record.Path)
	return result, nil
}

func applyHighRiskWorkChoice(runPath string, decision decisions.Decision, decisionPath, choice string, now time.Time) (string, error) {
	if strings.TrimSpace(decision.TaskID) == "" {
		return "", nil
	}
	queuePath := workqueue.Path(runPath)
	queue, err := workqueue.Load(queuePath)
	if err != nil {
		if os.IsNotExist(err) {
			return "", nil
		}
		return "", err
	}
	switch choice {
	case "approve":
		changed := addOwnerDecisionEvidence(&queue, decision.TaskID, decisionPath, "owner approved high-risk queued work", now)
		if !changed {
			return "", nil
		}
		if err := workqueue.Save(queuePath, queue); err != nil {
			return "", err
		}
		return "high_risk_work_approved", nil
	case "skip":
		next, _, err := workqueue.ApplyTransition(queue, decision.TaskID, workqueue.Transition{
			Status: workqueue.StatusNotNeeded,
			Reason: "owner skipped high-risk queued work",
			Now:    now,
		})
		if err != nil {
			return "", err
		}
		if err := workqueue.Save(queuePath, next); err != nil {
			return "", err
		}
		return "high_risk_work_skipped", nil
	default:
		return "", nil
	}
}

func addOwnerDecisionEvidence(queue *workqueue.Queue, itemID, decisionPath, summary string, now time.Time) bool {
	if queue == nil {
		return false
	}
	for i := range queue.Items {
		if queue.Items[i].ID != itemID {
			continue
		}
		for _, evidence := range queue.Items[i].Evidence {
			if evidence.Type == "owner_decision" && evidence.Path == decisionPath {
				return false
			}
		}
		queue.Items[i].Evidence = append(queue.Items[i].Evidence, workqueue.Evidence{
			Type:      "owner_decision",
			Path:      decisionPath,
			Summary:   summary,
			CreatedAt: now.Format(time.RFC3339),
		})
		queue.Items[i].UpdatedAt = now.Format(time.RFC3339)
		return true
	}
	return false
}

func RefreshRunStatusDecisions(runPath string) {
	statusPath := filepath.Join(runPath, "run-status.json")
	data, err := os.ReadFile(statusPath)
	if err != nil {
		return
	}
	var status scheduler.Status
	if err := json.Unmarshal(data, &status); err != nil {
		return
	}
	pending, err := decisions.PendingList(runPath)
	if err != nil {
		return
	}
	status.PendingDecisions = pending
	_ = scheduler.WriteStatus(statusPath, status)
}
