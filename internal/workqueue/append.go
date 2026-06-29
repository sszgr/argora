package workqueue

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
)

type AppendOptions struct {
	Now time.Time
}

func AppendItems(queue Queue, items []Item, opts AppendOptions) (Queue, error) {
	if err := Validate(queue); err != nil {
		return queue, err
	}
	if opts.Now.IsZero() {
		opts.Now = time.Now()
	}
	existing := make(map[string]struct{}, len(queue.Items)+len(items))
	for _, item := range queue.Items {
		existing[item.ID] = struct{}{}
	}
	for i := range items {
		item := normalizeAppendedItem(items[i], opts.Now)
		if _, ok := existing[item.ID]; ok {
			return queue, fmt.Errorf("duplicate work item id %q", item.ID)
		}
		existing[item.ID] = struct{}{}
		queue.Items = append(queue.Items, item)
	}
	queue.Status = DeriveQueueStatus(queue)
	if err := Validate(queue); err != nil {
		return queue, err
	}
	return queue, nil
}

func NextFollowUpID(queue Queue, sourceID, typ string) string {
	sourceID = sanitizeID(sourceID)
	if sourceID == "" {
		sourceID = "work"
	}
	typ = sanitizeID(typ)
	if typ == "" {
		typ = "followup"
	}
	prefix := sourceID + "-" + typ + "-"
	maxN := 0
	re := regexp.MustCompile("^" + regexp.QuoteMeta(prefix) + `(\d+)$`)
	for _, item := range queue.Items {
		matches := re.FindStringSubmatch(item.ID)
		if len(matches) != 2 {
			continue
		}
		n, err := strconv.Atoi(matches[1])
		if err == nil && n > maxN {
			maxN = n
		}
	}
	return fmt.Sprintf("%s%03d", prefix, maxN+1)
}

func normalizeAppendedItem(item Item, now time.Time) Item {
	ts := now.Format(time.RFC3339)
	item.ID = strings.TrimSpace(item.ID)
	item.Type = strings.TrimSpace(item.Type)
	item.Title = strings.TrimSpace(item.Title)
	item.Description = strings.TrimSpace(item.Description)
	item.AssignedRole = strings.TrimSpace(item.AssignedRole)
	item.Status = strings.TrimSpace(item.Status)
	if item.Status == "" {
		item.Status = StatusQueued
	}
	if item.Priority == 0 {
		item.Priority = priorityForItem(item)
	}
	if strings.TrimSpace(item.CreatedBy) == "" {
		item.CreatedBy = "argora"
	}
	if strings.TrimSpace(item.CreatedAt) == "" {
		item.CreatedAt = ts
	}
	if strings.TrimSpace(item.UpdatedAt) == "" {
		item.UpdatedAt = ts
	}
	if strings.TrimSpace(item.RiskLevel) == "" {
		item.RiskLevel = "medium"
	}
	return item
}

func priorityForItem(item Item) int {
	switch strings.ToLower(strings.TrimSpace(item.RiskLevel)) {
	case "high":
		return 80
	case "low":
		return 40
	default:
		return 50
	}
}

func sanitizeID(value string) string {
	value = strings.ToLower(strings.TrimSpace(value))
	var b strings.Builder
	lastDash := false
	for _, r := range value {
		ok := (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9')
		if ok {
			b.WriteRune(r)
			lastDash = false
			continue
		}
		if !lastDash {
			b.WriteByte('-')
			lastDash = true
		}
	}
	return strings.Trim(b.String(), "-")
}
