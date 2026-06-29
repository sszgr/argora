package trace

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestAppendEventWritesNDJSON(t *testing.T) {
	runPath := t.TempDir()
	err := AppendEvent(runPath, Event{
		Type:    "task_started",
		RunID:   "run-1",
		TaskID:  "task-001",
		Attempt: 2,
		Status:  "running",
	})
	if err != nil {
		t.Fatal(err)
	}

	data, err := os.ReadFile(EventsPath(runPath))
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(data)), "\n")
	if len(lines) != 1 {
		t.Fatalf("lines = %d, want 1", len(lines))
	}
	var event Event
	if err := json.Unmarshal([]byte(lines[0]), &event); err != nil {
		t.Fatal(err)
	}
	if event.Type != "task_started" || event.RunID != "run-1" || event.Attempt != 2 {
		t.Fatalf("unexpected event: %+v", event)
	}
	if _, err := time.Parse(time.RFC3339Nano, event.Time); err != nil {
		t.Fatalf("invalid event time %q: %v", event.Time, err)
	}
}

func TestAppendEventIsAppendOnly(t *testing.T) {
	runPath := t.TempDir()
	if err := AppendEvent(runPath, Event{Type: "first", RunID: "run-1"}); err != nil {
		t.Fatal(err)
	}
	if err := AppendEvent(runPath, Event{Type: "second", RunID: "run-1"}); err != nil {
		t.Fatal(err)
	}

	data, err := os.ReadFile(EventsPath(runPath))
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(data)), "\n")
	if len(lines) != 2 {
		t.Fatalf("lines = %d, want 2\n%s", len(lines), string(data))
	}
	if !strings.Contains(lines[0], `"type":"first"`) || !strings.Contains(lines[1], `"type":"second"`) {
		t.Fatalf("events not appended in order:\n%s", string(data))
	}
}

func TestWriteInvocationWritesStructuredRecord(t *testing.T) {
	runPath := t.TempDir()
	path, err := WriteInvocation(runPath, Invocation{
		Role:       "worker",
		TaskID:     "task-001",
		Adapter:    "custom",
		RepoRoot:   "/repo",
		OutputPath: "/out.md",
		StartedAt:  "2026-05-10T00:00:00Z",
		FinishedAt: "2026-05-10T00:00:01Z",
		DurationMS: 1000,
		Status:     "pass",
	})
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Dir(path) != AgentLogsPath(runPath) {
		t.Fatalf("path = %s", path)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var invocation Invocation
	if err := json.Unmarshal(data, &invocation); err != nil {
		t.Fatal(err)
	}
	if invocation.ID == "" || invocation.Role != "worker" || invocation.DurationMS != 1000 {
		t.Fatalf("unexpected invocation: %+v", invocation)
	}
}

func TestSummarizeKeepsStatusMessagesShort(t *testing.T) {
	long := strings.Repeat("x", SummaryLimit+500)
	got := Summarize(long)
	if len(got) <= SummaryLimit || len(got) >= len(long) {
		t.Fatalf("unexpected summary length: got=%d long=%d", len(got), len(long))
	}
	if !strings.Contains(got, "truncated") {
		t.Fatalf("summary should mention truncation: %q", got)
	}
}

func TestWriteTaskLogPersistsFullContent(t *testing.T) {
	runPath := t.TempDir()
	content := strings.Repeat("stderr\n", 300)
	path, err := WriteTaskLog(runPath, "task-001", 2, "worker-error", content)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(path, filepath.Join("logs", "task-001", "002", "worker-error.log")) {
		t.Fatalf("unexpected log path: %s", path)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != content {
		t.Fatalf("log content mismatch")
	}
}

func TestWriteAgentProcessLogStaysUnderRunLogs(t *testing.T) {
	runPath := t.TempDir()
	path, err := WriteAgentProcessLog(runPath, "worker/task:001", "stderr", []byte("agent stderr\n"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(path, filepath.Join("logs", "agent", "worker-task-001", "stderr.log")) {
		t.Fatalf("unexpected process log path: %s", path)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "agent stderr\n" {
		t.Fatalf("unexpected process log content: %q", string(data))
	}
}
