package workqueue

import (
	"fmt"
	"strings"
	"time"
)

type ClearResult struct {
	RemovedItems []string `json:"removed_items"`
}

func Pause(queue Queue) (Queue, error) {
	if err := Validate(queue); err != nil {
		return queue, err
	}
	if queue.Stopped {
		return queue, fmt.Errorf("cannot pause stopped work queue")
	}
	queue.Paused = true
	queue.Status = DeriveQueueStatus(queue)
	return queue, nil
}

func Resume(queue Queue) (Queue, error) {
	if err := Validate(queue); err != nil {
		return queue, err
	}
	if queue.Stopped {
		return queue, fmt.Errorf("cannot resume stopped work queue")
	}
	queue.Paused = false
	queue.Status = DeriveQueueStatus(queue)
	return queue, nil
}

func Stop(queue Queue) (Queue, error) {
	if err := Validate(queue); err != nil {
		return queue, err
	}
	queue.Stopped = true
	queue.Paused = false
	queue.Status = DeriveQueueStatus(queue)
	return queue, nil
}

func CancelItem(queue Queue, itemID, reason string, now time.Time) (Queue, Item, error) {
	reason = strings.TrimSpace(reason)
	if reason == "" {
		return queue, Item{}, fmt.Errorf("cancel reason is required")
	}
	return ApplyTransition(queue, strings.TrimSpace(itemID), Transition{
		Status: StatusCancelled,
		Reason: reason,
		Now:    now,
	})
}

func ClearTerminalItems(queue Queue, statuses []string) (Queue, ClearResult, error) {
	if err := Validate(queue); err != nil {
		return queue, ClearResult{}, err
	}
	statusSet, err := clearStatusSet(statuses)
	if err != nil {
		return queue, ClearResult{}, err
	}
	removing := map[string]struct{}{}
	for _, item := range queue.Items {
		if _, ok := statusSet[item.Status]; ok {
			removing[item.ID] = struct{}{}
		}
	}
	for _, item := range queue.Items {
		if _, removingItem := removing[item.ID]; removingItem {
			continue
		}
		for _, dep := range item.DependsOn {
			if _, ok := removing[strings.TrimSpace(dep)]; ok {
				return queue, ClearResult{}, fmt.Errorf("cannot clear work item %q because %q depends on it", dep, item.ID)
			}
		}
	}
	var result ClearResult
	kept := queue.Items[:0]
	for _, item := range queue.Items {
		if _, ok := statusSet[item.Status]; ok {
			result.RemovedItems = append(result.RemovedItems, item.ID)
			continue
		}
		kept = append(kept, item)
	}
	queue.Items = kept
	queue.Status = DeriveQueueStatus(queue)
	if err := Validate(queue); err != nil {
		return queue, ClearResult{}, err
	}
	return queue, result, nil
}

func clearStatusSet(statuses []string) (map[string]struct{}, error) {
	if len(statuses) == 0 {
		statuses = []string{StatusSkipped, StatusCancelled, StatusNotNeeded}
	}
	out := map[string]struct{}{}
	for _, status := range statuses {
		status = strings.TrimSpace(status)
		switch status {
		case StatusSkipped, StatusCancelled, StatusNotNeeded:
			out[status] = struct{}{}
		default:
			return nil, fmt.Errorf("cannot clear status %q; allowed statuses are skipped, cancelled, and not_needed", status)
		}
	}
	return out, nil
}
