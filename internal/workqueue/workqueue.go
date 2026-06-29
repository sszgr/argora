package workqueue

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"argora/internal/taskgraph"
)

const (
	FileName = "work-queue.json"

	QueueDraft           = "draft"
	QueueWaitingForOwner = "waiting_for_owner"
	QueueReady           = "ready"
	QueueRunning         = "running"
	QueuePaused          = "paused"
	QueueBlocked         = "blocked"
	QueueCompleted       = "completed"
	QueueStopped         = "stopped"
	QueueFailed          = "failed"

	StatusQueued      = "queued"
	StatusClaimed     = "claimed"
	StatusInProgress  = "in_progress"
	StatusCompleted   = "completed"
	StatusNeedsReview = "needs_review"
	StatusAccepted    = "accepted"
	StatusNeedsRework = "needs_rework"
	StatusBlocked     = "blocked"
	StatusSkipped     = "skipped"
	StatusNotNeeded   = "not_needed"
	StatusCancelled   = "cancelled"
	StatusFailed      = "failed"
)

type Queue struct {
	RunID   string `json:"run_id"`
	Status  string `json:"status"`
	Paused  bool   `json:"paused"`
	Stopped bool   `json:"stopped"`
	Version int    `json:"version"`
	Items   []Item `json:"items"`
}

type Item struct {
	ID                 string     `json:"id"`
	Type               string     `json:"type"`
	Title              string     `json:"title"`
	Description        string     `json:"description"`
	AssignedRole       string     `json:"assigned_role"`
	ClaimedBy          string     `json:"claimed_by,omitempty"`
	Status             string     `json:"status"`
	Priority           int        `json:"priority"`
	DependsOn          []string   `json:"depends_on"`
	SourceArtifact     string     `json:"source_artifact"`
	SourceWorkID       string     `json:"source_work_id,omitempty"`
	CreatedBy          string     `json:"created_by"`
	CreatedAt          string     `json:"created_at"`
	UpdatedAt          string     `json:"updated_at"`
	RiskLevel          string     `json:"risk_level"`
	AllowedFiles       []string   `json:"allowed_files"`
	ForbiddenFiles     []string   `json:"forbidden_files"`
	AcceptanceCriteria []string   `json:"acceptance_criteria"`
	ValidationCommands []string   `json:"validation_commands"`
	Evidence           []Evidence `json:"evidence"`
	Blocker            string     `json:"blocker,omitempty"`
	SkipReason         string     `json:"skip_reason,omitempty"`
}

type Evidence struct {
	Type      string `json:"type"`
	Path      string `json:"path,omitempty"`
	Summary   string `json:"summary,omitempty"`
	CreatedAt string `json:"created_at,omitempty"`
}

type Transition struct {
	Status    string
	Actor     string
	ClaimedBy string
	Evidence  []Evidence
	Blocker   string
	Reason    string
	Now       time.Time
}

func Path(runPath string) string {
	return filepath.Join(runPath, FileName)
}

func New(runID string, items []Item, now time.Time) Queue {
	if now.IsZero() {
		now = time.Now()
	}
	ts := now.Format(time.RFC3339)
	for i := range items {
		if strings.TrimSpace(items[i].Status) == "" {
			items[i].Status = StatusQueued
		}
		if strings.TrimSpace(items[i].CreatedAt) == "" {
			items[i].CreatedAt = ts
		}
		if strings.TrimSpace(items[i].UpdatedAt) == "" {
			items[i].UpdatedAt = ts
		}
	}
	queue := Queue{
		RunID:   strings.TrimSpace(runID),
		Status:  QueueDraft,
		Version: 1,
		Items:   items,
	}
	queue.Status = DeriveQueueStatus(queue)
	return queue
}

func Load(path string) (Queue, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return Queue{}, fmt.Errorf("read work queue: %w", err)
	}
	var queue Queue
	if err := json.Unmarshal(data, &queue); err != nil {
		return Queue{}, fmt.Errorf("parse work queue: %w", err)
	}
	if err := Validate(queue); err != nil {
		return Queue{}, err
	}
	return queue, nil
}

func Save(path string, queue Queue) error {
	if queue.Version == 0 {
		queue.Version = 1
	}
	queue.Status = DeriveQueueStatus(queue)
	if err := Validate(queue); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fmt.Errorf("create work queue directory: %w", err)
	}
	data, err := json.MarshalIndent(queue, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal work queue: %w", err)
	}
	data = append(data, '\n')
	if err := os.WriteFile(path, data, 0o644); err != nil {
		return fmt.Errorf("write work queue: %w", err)
	}
	return nil
}

func Validate(queue Queue) error {
	if strings.TrimSpace(queue.RunID) == "" {
		return fmt.Errorf("work queue run_id is required")
	}
	if queue.Version != 1 {
		return fmt.Errorf("unsupported work queue version %d", queue.Version)
	}
	if !validQueueStatus(queue.Status) {
		return fmt.Errorf("invalid work queue status %q", queue.Status)
	}
	ids := make(map[string]struct{}, len(queue.Items))
	for i, item := range queue.Items {
		if err := validateItem(item, i); err != nil {
			return err
		}
		if _, exists := ids[item.ID]; exists {
			return fmt.Errorf("duplicate work item id %q", item.ID)
		}
		ids[item.ID] = struct{}{}
	}
	for _, item := range queue.Items {
		for _, dep := range item.DependsOn {
			dep = strings.TrimSpace(dep)
			if dep == "" {
				continue
			}
			if dep == item.ID {
				return fmt.Errorf("work item %q depends on itself", item.ID)
			}
			if _, exists := ids[dep]; !exists {
				return fmt.Errorf("work item %q depends on unknown item %q", item.ID, dep)
			}
		}
	}
	return nil
}

func ApplyTransition(queue Queue, itemID string, transition Transition) (Queue, Item, error) {
	if err := Validate(queue); err != nil {
		return queue, Item{}, err
	}
	for i, item := range queue.Items {
		if item.ID != itemID {
			continue
		}
		next, err := TransitionItem(item, transition)
		if err != nil {
			return queue, Item{}, err
		}
		queue.Items[i] = next
		queue.Status = DeriveQueueStatus(queue)
		return queue, next, nil
	}
	return queue, Item{}, fmt.Errorf("work item %q not found", itemID)
}

func TransitionItem(item Item, transition Transition) (Item, error) {
	to := strings.TrimSpace(transition.Status)
	if to == "" {
		return item, fmt.Errorf("target status is required")
	}
	if !validItemStatus(to) {
		return item, fmt.Errorf("invalid target status %q", to)
	}
	if item.Status == to {
		return item, nil
	}
	if isTerminal(item.Status) && !(item.Status == StatusFailed && to == StatusQueued) {
		return item, fmt.Errorf("terminal work item %q cannot transition from %s to %s", item.ID, item.Status, to)
	}
	if err := validateTransition(item, transition); err != nil {
		return item, err
	}
	now := transition.Now
	if now.IsZero() {
		now = time.Now()
	}
	next := item
	next.Status = to
	next.UpdatedAt = now.Format(time.RFC3339)
	if strings.TrimSpace(transition.ClaimedBy) != "" {
		next.ClaimedBy = strings.TrimSpace(transition.ClaimedBy)
	}
	if len(transition.Evidence) > 0 {
		for _, evidence := range transition.Evidence {
			if strings.TrimSpace(evidence.CreatedAt) == "" {
				evidence.CreatedAt = next.UpdatedAt
			}
			next.Evidence = append(next.Evidence, evidence)
		}
	}
	if strings.TrimSpace(transition.Blocker) != "" {
		next.Blocker = strings.TrimSpace(transition.Blocker)
	}
	if strings.TrimSpace(transition.Reason) != "" && (to == StatusSkipped || to == StatusNotNeeded || to == StatusCancelled) {
		next.SkipReason = strings.TrimSpace(transition.Reason)
	}
	if to == StatusQueued {
		next.ClaimedBy = ""
		next.Blocker = ""
	}
	return next, nil
}

func DeriveQueueStatus(queue Queue) string {
	if queue.Stopped {
		return QueueStopped
	}
	if queue.Paused {
		return QueuePaused
	}
	if len(queue.Items) == 0 {
		return QueueDraft
	}
	allTerminal := true
	for _, item := range queue.Items {
		switch item.Status {
		case StatusFailed:
			return QueueFailed
		case StatusBlocked:
			return QueueBlocked
		case StatusClaimed, StatusInProgress, StatusCompleted, StatusNeedsReview, StatusNeedsRework:
			allTerminal = false
		case StatusQueued:
			allTerminal = false
		}
	}
	if allTerminal {
		return QueueCompleted
	}
	for _, item := range queue.Items {
		switch item.Status {
		case StatusClaimed, StatusInProgress, StatusCompleted, StatusNeedsReview, StatusNeedsRework:
			return QueueRunning
		}
	}
	return QueueReady
}

func validateItem(item Item, index int) error {
	if strings.TrimSpace(item.ID) == "" {
		return fmt.Errorf("work item %d has empty id", index)
	}
	if strings.TrimSpace(item.Type) == "" {
		return fmt.Errorf("work item %q has empty type", item.ID)
	}
	if strings.TrimSpace(item.Title) == "" {
		return fmt.Errorf("work item %q has empty title", item.ID)
	}
	if strings.TrimSpace(item.Description) == "" {
		return fmt.Errorf("work item %q has empty description", item.ID)
	}
	if strings.TrimSpace(item.AssignedRole) == "" {
		return fmt.Errorf("work item %q has empty assigned_role", item.ID)
	}
	if !validItemStatus(item.Status) {
		return fmt.Errorf("work item %q has invalid status %q", item.ID, item.Status)
	}
	switch item.Status {
	case StatusClaimed, StatusInProgress:
		if strings.TrimSpace(item.ClaimedBy) == "" {
			return fmt.Errorf("work item %q status %s requires claimed_by", item.ID, item.Status)
		}
	case StatusCompleted, StatusAccepted:
		if len(item.Evidence) == 0 {
			return fmt.Errorf("work item %q status %s requires evidence", item.ID, item.Status)
		}
	case StatusNeedsRework:
		if len(item.Evidence) == 0 {
			return fmt.Errorf("work item %q status %s requires review evidence", item.ID, item.Status)
		}
	case StatusBlocked:
		if strings.TrimSpace(item.Blocker) == "" {
			return fmt.Errorf("work item %q status blocked requires blocker", item.ID)
		}
	case StatusSkipped, StatusNotNeeded, StatusCancelled:
		if strings.TrimSpace(item.SkipReason) == "" {
			return fmt.Errorf("work item %q status %s requires skip_reason", item.ID, item.Status)
		}
	}
	switch item.RiskLevel {
	case "low", "medium", "high":
	default:
		return fmt.Errorf("work item %q has invalid risk_level %q", item.ID, item.RiskLevel)
	}
	if len(nonEmpty(item.AcceptanceCriteria)) == 0 {
		return fmt.Errorf("work item %q must include acceptance_criteria", item.ID)
	}
	if len(nonEmpty(item.ValidationCommands)) == 0 {
		return fmt.Errorf("work item %q must include validation_commands", item.ID)
	}
	for _, command := range nonEmpty(item.ValidationCommands) {
		if err := taskgraph.ValidateValidationCommand(command); err != nil {
			return fmt.Errorf("work item %q has invalid validation command %q: %w", item.ID, command, err)
		}
	}
	return nil
}

func validateTransition(item Item, transition Transition) error {
	from, to := item.Status, transition.Status
	if !allowedTransition(from, to) {
		return fmt.Errorf("invalid work item transition %s -> %s", from, to)
	}
	switch to {
	case StatusClaimed:
		if strings.TrimSpace(transition.ClaimedBy) == "" && strings.TrimSpace(item.ClaimedBy) == "" {
			return fmt.Errorf("claim requires claimed_by")
		}
	case StatusCompleted:
		if len(transition.Evidence) == 0 {
			return fmt.Errorf("complete requires evidence")
		}
	case StatusNeedsRework:
		if len(transition.Evidence) == 0 {
			return fmt.Errorf("needs_rework requires review evidence")
		}
	case StatusAccepted:
		if len(transition.Evidence) == 0 && len(item.Evidence) == 0 {
			return fmt.Errorf("accepted requires validation or review evidence")
		}
	case StatusBlocked:
		if strings.TrimSpace(transition.Blocker) == "" {
			return fmt.Errorf("block requires blocker reason")
		}
	case StatusSkipped:
		if strings.TrimSpace(transition.Reason) == "" {
			return fmt.Errorf("skip requires reason")
		}
	case StatusNotNeeded:
		if strings.TrimSpace(transition.Reason) == "" {
			return fmt.Errorf("not_needed requires reason")
		}
	case StatusCancelled:
		if strings.TrimSpace(transition.Reason) == "" {
			return fmt.Errorf("cancel requires reason")
		}
	case StatusFailed:
		if strings.TrimSpace(transition.Reason) == "" && strings.TrimSpace(transition.Blocker) == "" {
			return fmt.Errorf("failed requires reason")
		}
	}
	return nil
}

func allowedTransition(from, to string) bool {
	if from == StatusQueued && to == StatusClaimed {
		return true
	}
	if from == StatusClaimed && to == StatusInProgress {
		return true
	}
	if from == StatusInProgress && (to == StatusCompleted || to == StatusBlocked || to == StatusFailed) {
		return true
	}
	if from == StatusCompleted && to == StatusNeedsReview {
		return true
	}
	if from == StatusNeedsReview && (to == StatusAccepted || to == StatusNeedsRework) {
		return true
	}
	if from == StatusNeedsRework && to == StatusQueued {
		return true
	}
	if (from == StatusQueued || from == StatusClaimed) && (to == StatusSkipped || to == StatusNotNeeded) {
		return true
	}
	if from == StatusBlocked && to == StatusQueued {
		return true
	}
	if from == StatusFailed && to == StatusQueued {
		return true
	}
	return !isTerminal(from) && to == StatusCancelled
}

func validQueueStatus(status string) bool {
	switch status {
	case QueueDraft, QueueWaitingForOwner, QueueReady, QueueRunning, QueuePaused, QueueBlocked, QueueCompleted, QueueStopped, QueueFailed:
		return true
	default:
		return false
	}
}

func validItemStatus(status string) bool {
	switch status {
	case StatusQueued, StatusClaimed, StatusInProgress, StatusCompleted, StatusNeedsReview, StatusAccepted, StatusNeedsRework, StatusBlocked, StatusSkipped, StatusNotNeeded, StatusCancelled, StatusFailed:
		return true
	default:
		return false
	}
}

func isTerminal(status string) bool {
	switch status {
	case StatusAccepted, StatusSkipped, StatusNotNeeded, StatusCancelled, StatusFailed:
		return true
	default:
		return false
	}
}

func nonEmpty(values []string) []string {
	var out []string
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			out = append(out, value)
		}
	}
	return out
}
