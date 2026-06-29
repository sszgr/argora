package workqueue

import (
	"fmt"
	"strings"
	"time"

	"argora/internal/taskgraph"
)

type Health struct {
	Status                 string   `json:"status"`
	ClaimableCount         int      `json:"claimable_count"`
	BlockedCount           int      `json:"blocked_count"`
	FailedCount            int      `json:"failed_count"`
	WaitingOnDependencies  int      `json:"waiting_on_dependencies"`
	StaleClaimedCount      int      `json:"stale_claimed_count"`
	HighRiskWaitingCount   int      `json:"high_risk_waiting_count"`
	OwnerDecisionCount     int      `json:"owner_decision_count"`
	ValidationWarningCount int      `json:"validation_warning_count"`
	ValidationErrorCount   int      `json:"validation_error_count"`
	LatestActivityAt       string   `json:"latest_activity_at,omitempty"`
	RecommendedNextAction  string   `json:"recommended_next_action"`
	BlockedItems           []string `json:"blocked_items,omitempty"`
	FailedItems            []string `json:"failed_items,omitempty"`
	WaitingItems           []string `json:"waiting_items,omitempty"`
	StaleClaimedItems      []string `json:"stale_claimed_items,omitempty"`
	HighRiskWaitingItems   []string `json:"high_risk_waiting_items,omitempty"`
	ClaimableItems         []string `json:"claimable_items,omitempty"`
	RecoveryCandidateItems []string `json:"recovery_candidate_items,omitempty"`
	ValidationWarnings     []string `json:"validation_warnings,omitempty"`
	ValidationErrors       []string `json:"validation_errors,omitempty"`
	Blockers               []string `json:"blockers,omitempty"`
}

type RecoveryResult struct {
	ChangedItems []string `json:"changed_items"`
}

func Inspect(queue Queue, activeJobID string) Health {
	activeJobID = strings.TrimSpace(activeJobID)
	health := Health{
		Status:                DeriveQueueStatus(queue),
		RecommendedNextAction: "plan_work",
	}
	accepted := acceptedSet(queue)
	for _, item := range queue.Items {
		if isLater(item.UpdatedAt, health.LatestActivityAt) {
			health.LatestActivityAt = item.UpdatedAt
		}
		if isLater(item.CreatedAt, health.LatestActivityAt) {
			health.LatestActivityAt = item.CreatedAt
		}
		inspectValidationCommands(&health, item)
		switch item.Status {
		case StatusQueued:
			if item.RiskLevel == "high" && !hasOwnerApprovalEvidence(item) {
				health.HighRiskWaitingCount++
				health.OwnerDecisionCount++
				health.HighRiskWaitingItems = append(health.HighRiskWaitingItems, item.ID)
			} else if dependenciesSatisfied(item, accepted) {
				health.ClaimableCount++
				health.ClaimableItems = append(health.ClaimableItems, item.ID)
			} else {
				health.WaitingOnDependencies++
				health.WaitingItems = append(health.WaitingItems, item.ID)
			}
		case StatusBlocked:
			health.BlockedCount++
			health.BlockedItems = append(health.BlockedItems, item.ID)
			health.Blockers = append(health.Blockers, fmt.Sprintf("work item %s is blocked", item.ID))
		case StatusClaimed, StatusInProgress:
			if activeJobID == "" {
				health.StaleClaimedCount++
				health.StaleClaimedItems = append(health.StaleClaimedItems, item.ID)
				health.RecoveryCandidateItems = append(health.RecoveryCandidateItems, item.ID)
				health.Blockers = append(health.Blockers, fmt.Sprintf("work item %s is %s but no active job owns the queue", item.ID, item.Status))
			}
		case StatusFailed:
			health.FailedCount++
			health.FailedItems = append(health.FailedItems, item.ID)
			health.RecoveryCandidateItems = append(health.RecoveryCandidateItems, item.ID)
			health.Blockers = append(health.Blockers, fmt.Sprintf("work item %s failed", item.ID))
		}
	}
	health.RecommendedNextAction = recommendedAction(queue, health)
	return health
}

func inspectValidationCommands(health *Health, item Item) {
	for _, command := range item.ValidationCommands {
		lint := taskgraph.LintValidationCommand(command)
		switch lint.Severity {
		case "error":
			health.ValidationErrorCount++
			message := fmt.Sprintf("work item %s validation command %q: %s", item.ID, lint.Command, lint.Message)
			health.ValidationErrors = append(health.ValidationErrors, message)
			health.Blockers = append(health.Blockers, message)
		case "warning":
			health.ValidationWarningCount++
			health.ValidationWarnings = append(health.ValidationWarnings, fmt.Sprintf("work item %s validation command %q: %s", item.ID, lint.Command, lint.Message))
		}
	}
}

func hasOwnerApprovalEvidence(item Item) bool {
	for _, evidence := range item.Evidence {
		if evidence.Type == "owner_decision" {
			return true
		}
	}
	return false
}

func RecoverStaleClaims(queue Queue, activeJobID string, now time.Time) (Queue, RecoveryResult, error) {
	if err := Validate(queue); err != nil {
		return queue, RecoveryResult{}, err
	}
	if strings.TrimSpace(activeJobID) != "" {
		return queue, RecoveryResult{}, fmt.Errorf("cannot recover stale claims while active job %s owns the queue", activeJobID)
	}
	if now.IsZero() {
		now = time.Now()
	}
	ts := now.Format(time.RFC3339)
	var result RecoveryResult
	for i, item := range queue.Items {
		switch item.Status {
		case StatusClaimed:
			queue.Items[i].Status = StatusQueued
			queue.Items[i].ClaimedBy = ""
			queue.Items[i].UpdatedAt = ts
			result.ChangedItems = append(result.ChangedItems, item.ID)
		case StatusInProgress:
			queue.Items[i].Status = StatusBlocked
			queue.Items[i].Blocker = "work was in progress but no active job owns the queue; retry or inspect artifacts before continuing"
			queue.Items[i].UpdatedAt = ts
			result.ChangedItems = append(result.ChangedItems, item.ID)
		}
	}
	queue.Status = DeriveQueueStatus(queue)
	return queue, result, nil
}

func acceptedSet(queue Queue) map[string]struct{} {
	out := map[string]struct{}{}
	for _, item := range queue.Items {
		if item.Status == StatusAccepted || item.Status == StatusSkipped || item.Status == StatusNotNeeded {
			out[item.ID] = struct{}{}
		}
	}
	return out
}

func dependenciesSatisfied(item Item, accepted map[string]struct{}) bool {
	for _, dep := range item.DependsOn {
		dep = strings.TrimSpace(dep)
		if dep == "" {
			continue
		}
		if _, ok := accepted[dep]; !ok {
			return false
		}
	}
	return true
}

func recommendedAction(queue Queue, health Health) string {
	if queue.Stopped {
		return "queue_stopped"
	}
	if queue.Paused {
		return "resume_queue"
	}
	if health.StaleClaimedCount > 0 {
		return "recover_queue"
	}
	if health.FailedCount > 0 {
		return "retry_failed_work"
	}
	if health.BlockedCount > 0 {
		return "resolve_queue_blockers"
	}
	if health.ValidationErrorCount > 0 {
		return "resolve_queue_blockers"
	}
	if health.HighRiskWaitingCount > 0 {
		return "approve_high_risk_work"
	}
	if health.ClaimableCount > 0 {
		return "run_queue"
	}
	if health.Status == QueueCompleted {
		return "queue_done"
	}
	if health.Status == QueueRunning {
		return "monitor_queue"
	}
	return "plan_work"
}

func isLater(candidate, current string) bool {
	if strings.TrimSpace(candidate) == "" {
		return false
	}
	if strings.TrimSpace(current) == "" {
		return true
	}
	candidateTime, err := time.Parse(time.RFC3339, candidate)
	if err != nil {
		return candidate > current
	}
	currentTime, err := time.Parse(time.RFC3339, current)
	if err != nil {
		return candidate > current
	}
	return candidateTime.After(currentTime)
}
