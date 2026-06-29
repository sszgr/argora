package workqueue

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

type FollowUpSpec struct {
	Type               string   `json:"type"`
	Title              string   `json:"title"`
	Description        string   `json:"description"`
	AssignedRole       string   `json:"assigned_role"`
	DependsOn          []string `json:"depends_on"`
	RiskLevel          string   `json:"risk_level"`
	AllowedFiles       []string `json:"allowed_files"`
	ForbiddenFiles     []string `json:"forbidden_files"`
	AcceptanceCriteria []string `json:"acceptance_criteria"`
	ValidationCommands []string `json:"validation_commands"`
}

func ExtractFollowUpItems(queue Queue, sourceWorkID, createdBy string, data []byte, now time.Time) ([]Item, error) {
	return extractFollowUpItemsFromObject(queue, sourceWorkID, createdBy, data, now)
}

func ExtractFollowUpItemsFromText(queue Queue, sourceWorkID, createdBy, text string, now time.Time) ([]Item, []string) {
	var out []Item
	var warnings []string
	tempQueue := queue
	for _, object := range findJSONObjectsContaining(text, "follow_up_work") {
		items, err := extractFollowUpItemsFromObject(tempQueue, sourceWorkID, createdBy, []byte(object), now)
		if err != nil {
			warnings = append(warnings, fmt.Sprintf("skipped malformed follow_up_work JSON: %v", err))
			continue
		}
		out = append(out, items...)
		tempQueue.Items = append(tempQueue.Items, items...)
	}
	return out, warnings
}

func extractFollowUpItemsFromObject(queue Queue, sourceWorkID, createdBy string, data []byte, now time.Time) ([]Item, error) {
	var payload struct {
		FollowUpWork []FollowUpSpec `json:"follow_up_work"`
	}
	if err := json.Unmarshal(data, &payload); err != nil {
		return nil, fmt.Errorf("parse follow_up_work: %w", err)
	}
	if len(payload.FollowUpWork) == 0 {
		return nil, nil
	}
	if strings.TrimSpace(createdBy) == "" {
		createdBy = "agent"
	}
	items := make([]Item, 0, len(payload.FollowUpWork))
	tempQueue := queue
	for _, spec := range payload.FollowUpWork {
		itemType := strings.TrimSpace(spec.Type)
		if itemType == "" {
			itemType = "rework_task"
		}
		item := Item{
			ID:                 NextFollowUpID(tempQueue, sourceWorkID, itemType),
			Type:               itemType,
			Title:              strings.TrimSpace(spec.Title),
			Description:        strings.TrimSpace(spec.Description),
			AssignedRole:       strings.TrimSpace(spec.AssignedRole),
			Status:             StatusQueued,
			DependsOn:          spec.DependsOn,
			SourceArtifact:     "agent-follow-up",
			SourceWorkID:       strings.TrimSpace(sourceWorkID),
			CreatedBy:          createdBy,
			RiskLevel:          strings.TrimSpace(spec.RiskLevel),
			AllowedFiles:       spec.AllowedFiles,
			ForbiddenFiles:     spec.ForbiddenFiles,
			AcceptanceCriteria: spec.AcceptanceCriteria,
			ValidationCommands: spec.ValidationCommands,
		}
		if item.AssignedRole == "" {
			item.AssignedRole = "worker"
		}
		if item.SourceWorkID != "" && len(item.DependsOn) == 0 {
			item.DependsOn = []string{item.SourceWorkID}
		}
		if item.RiskLevel == "" {
			item.RiskLevel = "medium"
		}
		items = append(items, item)
		tempQueue.Items = append(tempQueue.Items, item)
	}
	if _, err := AppendItems(queue, items, AppendOptions{Now: now}); err != nil {
		return nil, err
	}
	return items, nil
}

func findJSONObjectsContaining(text, marker string) []string {
	var objects []string
	searchFrom := 0
	for {
		idx := strings.Index(text[searchFrom:], marker)
		if idx == -1 {
			break
		}
		idx += searchFrom
		start := strings.LastIndex(text[:idx], "{")
		if start == -1 {
			searchFrom = idx + len(marker)
			continue
		}
		if end := matchingBrace(text, start); end != -1 {
			if end > idx {
				objects = append(objects, text[start:end+1])
				searchFrom = end + 1
			} else {
				searchFrom = idx + len(marker)
			}
			continue
		}
		searchFrom = idx + len(marker)
	}
	return objects
}

func matchingBrace(text string, start int) int {
	depth := 0
	inString := false
	escaped := false
	for i := start; i < len(text); i++ {
		ch := text[i]
		if inString {
			if escaped {
				escaped = false
				continue
			}
			if ch == '\\' {
				escaped = true
				continue
			}
			if ch == '"' {
				inString = false
			}
			continue
		}
		switch ch {
		case '"':
			inString = true
		case '{':
			depth++
		case '}':
			depth--
			if depth == 0 {
				return i
			}
		}
	}
	return -1
}
