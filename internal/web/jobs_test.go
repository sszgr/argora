package web

import (
	"context"
	"path/filepath"
	"testing"
	"time"
)

func TestJobStoreOutlivesRequestContext(t *testing.T) {
	store := NewJobStore()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	job := store.Start(ctx, "test", "", "", func(ctx context.Context) (string, map[string]string, error) {
		if err := ctx.Err(); err != nil {
			t.Fatalf("job context should not inherit request cancellation: %v", err)
		}
		return "done", map[string]string{"ok": "true"}, nil
	})

	deadline := time.After(2 * time.Second)
	for {
		current, ok := store.Get(job.ID)
		if !ok {
			t.Fatalf("job %q was not recorded", job.ID)
		}
		if current.Status == JobCompleted {
			return
		}
		if current.Status == JobFailed {
			t.Fatalf("job failed: %s", current.Error)
		}
		select {
		case <-deadline:
			t.Fatalf("job did not complete: %+v", current)
		case <-time.After(10 * time.Millisecond):
		}
	}
}

func TestJobStorePersistsCompletedJobs(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "jobs")
	store := NewJobStore(dir)
	job := store.Start(context.Background(), "persist", "run-001", "", func(ctx context.Context) (string, map[string]string, error) {
		return "done", map[string]string{"run_status": "ok"}, nil
	})

	deadline := time.After(2 * time.Second)
	for {
		current, _ := store.Get(job.ID)
		if current.Status == JobCompleted {
			break
		}
		select {
		case <-deadline:
			t.Fatalf("job did not complete: %+v", current)
		case <-time.After(10 * time.Millisecond):
		}
	}

	reloaded := NewJobStore(dir)
	current, ok := reloaded.Get(job.ID)
	if !ok {
		t.Fatalf("persisted job %q was not loaded", job.ID)
	}
	if current.Status != JobCompleted || current.Artifacts["run_status"] != "ok" {
		t.Fatalf("unexpected reloaded job: %+v", current)
	}
}
