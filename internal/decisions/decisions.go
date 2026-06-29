package decisions

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

const (
	StatusPending    = "pending"
	StatusResolved   = "resolved"
	StatusSuperseded = "superseded"

	TypeTaskGraphRisk = "task_graph_risk"
	TypeHighRiskWork  = "high_risk_work"
	TypeFinalSubmit   = "final_submit"
	TypeBlocker       = "blocker"
	TypeScopeChange   = "scope_change"
	TypeMemoryPolicy  = "memory_policy"
)

type Decision struct {
	ID                  string            `json:"id"`
	Type                string            `json:"type"`
	Status              string            `json:"status"`
	Title               string            `json:"title"`
	Reason              string            `json:"reason"`
	RecommendedChoice   string            `json:"recommended_choice,omitempty"`
	Confidence          float64           `json:"confidence,omitempty"`
	Choices             []Choice          `json:"choices"`
	Impact              string            `json:"impact,omitempty"`
	ImpactByChoice      map[string]string `json:"impact_by_choice,omitempty"`
	EvidenceArtifacts   []string          `json:"evidence_artifacts,omitempty"`
	AfterChoiceBehavior string            `json:"after_choice_behavior,omitempty"`
	CreatedBy           string            `json:"created_by,omitempty"`
	Phase               string            `json:"phase,omitempty"`
	TaskID              string            `json:"task_id,omitempty"`
	BlocksRun           bool              `json:"blocks_run"`
	CreatedAt           string            `json:"created_at"`
	ResolvedAt          string            `json:"resolved_at,omitempty"`
	ResolvedChoice      string            `json:"resolved_choice,omitempty"`
	ResolutionNote      string            `json:"resolution_note,omitempty"`
}

type Choice struct {
	ID          string `json:"id"`
	Label       string `json:"label"`
	Description string `json:"description"`
}

type Pending struct {
	ID                  string            `json:"id"`
	Type                string            `json:"type"`
	Title               string            `json:"title"`
	Reason              string            `json:"reason"`
	RecommendedChoice   string            `json:"recommended_choice,omitempty"`
	Confidence          float64           `json:"confidence,omitempty"`
	Impact              string            `json:"impact,omitempty"`
	ImpactByChoice      map[string]string `json:"impact_by_choice,omitempty"`
	EvidenceArtifacts   []string          `json:"evidence_artifacts,omitempty"`
	AfterChoiceBehavior string            `json:"after_choice_behavior,omitempty"`
	CreatedBy           string            `json:"created_by,omitempty"`
	Phase               string            `json:"phase,omitempty"`
	TaskID              string            `json:"task_id,omitempty"`
	BlocksRun           bool              `json:"blocks_run"`
	CreatedAt           string            `json:"created_at"`
	Path                string            `json:"path,omitempty"`
}

func Request(runPath string, decision Decision, now time.Time) (Decision, string, error) {
	if strings.TrimSpace(decision.ID) == "" {
		decision.ID = fmt.Sprintf("%s-%s", sanitize(decision.Type), now.Format("20060102T150405"))
	}
	if strings.TrimSpace(decision.Type) == "" {
		return Decision{}, "", fmt.Errorf("decision type is required")
	}
	if strings.TrimSpace(decision.Title) == "" {
		return Decision{}, "", fmt.Errorf("decision title is required")
	}
	if strings.TrimSpace(decision.Reason) == "" {
		return Decision{}, "", fmt.Errorf("decision reason is required")
	}
	if len(decision.Choices) == 0 {
		return Decision{}, "", fmt.Errorf("decision choices are required")
	}
	if decision.Status == "" {
		decision.Status = StatusPending
	}
	if decision.CreatedAt == "" {
		decision.CreatedAt = now.Format(time.RFC3339Nano)
	}
	path := Path(runPath, decision.ID)
	if err := Save(path, decision); err != nil {
		return Decision{}, "", err
	}
	return decision, path, nil
}

func Save(path string, decision Decision) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fmt.Errorf("create decisions dir: %w", err)
	}
	data, err := json.MarshalIndent(decision, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal decision: %w", err)
	}
	data = append(data, '\n')
	return os.WriteFile(path, data, 0o644)
}

func Load(path string) (Decision, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return Decision{}, err
	}
	var decision Decision
	if err := json.Unmarshal(data, &decision); err != nil {
		return Decision{}, fmt.Errorf("parse decision: %w", err)
	}
	return decision, nil
}

func LoadByID(runPath, id string) (Decision, string, error) {
	path := Path(runPath, id)
	decision, err := Load(path)
	return decision, path, err
}

func List(runPath string) ([]Decision, error) {
	paths, err := filepath.Glob(filepath.Join(runPath, "decisions", "*.json"))
	if err != nil {
		return nil, err
	}
	sort.Strings(paths)
	out := make([]Decision, 0, len(paths))
	for _, path := range paths {
		decision, err := Load(path)
		if err != nil {
			return nil, err
		}
		out = append(out, decision)
	}
	return out, nil
}

func PendingList(runPath string) ([]Pending, error) {
	items, err := List(runPath)
	if err != nil {
		return nil, err
	}
	var out []Pending
	for _, item := range items {
		if item.Status != StatusPending {
			continue
		}
		out = append(out, Pending{
			ID:                  item.ID,
			Type:                item.Type,
			Title:               item.Title,
			Reason:              item.Reason,
			RecommendedChoice:   item.RecommendedChoice,
			Confidence:          item.Confidence,
			Impact:              item.Impact,
			ImpactByChoice:      item.ImpactByChoice,
			EvidenceArtifacts:   item.EvidenceArtifacts,
			AfterChoiceBehavior: item.AfterChoiceBehavior,
			CreatedBy:           item.CreatedBy,
			Phase:               item.Phase,
			TaskID:              item.TaskID,
			BlocksRun:           item.BlocksRun,
			CreatedAt:           item.CreatedAt,
			Path:                Path(runPath, item.ID),
		})
	}
	return out, nil
}

func HasBlockingPending(runPath string) (bool, []Pending, error) {
	pending, err := PendingList(runPath)
	if err != nil {
		return false, nil, err
	}
	for _, item := range pending {
		if item.BlocksRun {
			return true, pending, nil
		}
	}
	return false, pending, nil
}

func Resolve(runPath, id, choiceID, note string, now time.Time) (Decision, string, error) {
	decision, path, err := LoadByID(runPath, id)
	if err != nil {
		return Decision{}, "", err
	}
	if decision.Status != StatusPending && decision.Status != StatusResolved {
		return Decision{}, "", fmt.Errorf("decision %q is %s", id, decision.Status)
	}
	if !hasChoice(decision.Choices, choiceID) {
		return Decision{}, "", fmt.Errorf("decision %q has no choice %q", id, choiceID)
	}
	decision.Status = StatusResolved
	decision.ResolvedChoice = choiceID
	decision.ResolutionNote = note
	decision.ResolvedAt = now.Format(time.RFC3339Nano)
	if err := Save(path, decision); err != nil {
		return Decision{}, "", err
	}
	return decision, path, nil
}

func FindResolvedChoice(runPath, decisionType string) (Decision, bool, error) {
	items, err := List(runPath)
	if err != nil {
		return Decision{}, false, err
	}
	for i := len(items) - 1; i >= 0; i-- {
		if items[i].Type == decisionType && items[i].Status == StatusResolved {
			return items[i], true, nil
		}
	}
	return Decision{}, false, nil
}

func Path(runPath, id string) string {
	return filepath.Join(runPath, "decisions", id+".json")
}

func hasChoice(choices []Choice, id string) bool {
	for _, choice := range choices {
		if choice.ID == id {
			return true
		}
	}
	return false
}

func sanitize(value string) string {
	value = strings.ToLower(strings.TrimSpace(value))
	value = strings.ReplaceAll(value, "_", "-")
	if value == "" {
		return "decision"
	}
	return value
}
