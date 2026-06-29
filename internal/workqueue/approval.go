package workqueue

import (
	"fmt"
	"os"
	"strings"
	"time"
)

// RecordTaskGraphApproval records the owner's graph-level approval on the
// initial high-risk tasks. Follow-up work keeps its own decision gate.
func RecordTaskGraphApproval(queuePath, decisionPath string, now time.Time) (bool, error) {
	if strings.TrimSpace(decisionPath) == "" {
		return false, fmt.Errorf("task graph approval decision path is required")
	}
	queue, err := Load(queuePath)
	if err != nil {
		if os.IsNotExist(err) {
			return false, nil
		}
		return false, err
	}
	if now.IsZero() {
		now = time.Now()
	}
	ts := now.Format(time.RFC3339)
	changed := false
	for i := range queue.Items {
		item := &queue.Items[i]
		if item.Status != StatusQueued ||
			!strings.EqualFold(strings.TrimSpace(item.RiskLevel), "high") ||
			strings.TrimSpace(item.SourceWorkID) != "" {
			continue
		}
		if hasDecisionEvidence(*item, decisionPath) {
			continue
		}
		item.Evidence = append(item.Evidence, Evidence{
			Type:      "owner_decision",
			Path:      decisionPath,
			Summary:   "owner approved high-risk task graph",
			CreatedAt: ts,
		})
		item.UpdatedAt = ts
		changed = true
	}
	if !changed {
		return false, nil
	}
	if err := Save(queuePath, queue); err != nil {
		return false, err
	}
	return true, nil
}

func hasDecisionEvidence(item Item, decisionPath string) bool {
	for _, evidence := range item.Evidence {
		if evidence.Type == "owner_decision" && evidence.Path == decisionPath {
			return true
		}
	}
	return false
}
