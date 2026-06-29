package ui

import (
	"bytes"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"argora/internal/trace"
)

func TestProgressStartDoneFormatting(t *testing.T) {
	var stderr bytes.Buffer
	now := time.Date(2026, 5, 11, 12, 0, 0, 0, time.UTC)
	progress := NewProgress(&stderr, ProgressOptions{
		Phase:             "task_graph",
		RunID:             "run-1",
		Adapter:           "codex",
		OutputPath:        "/tmp/task-graph.json",
		EventsPath:        "/tmp/events.ndjson",
		AgentLogsPath:     "/tmp/agent-logs",
		HeartbeatInterval: time.Hour,
		Now: func() time.Time {
			return now
		},
	})

	progress.Start()
	now = now.Add(2 * time.Second)
	progress.Done("pass")

	out := stderr.String()
	for _, want := range []string{
		"progress: phase=task_graph status=started run=run-1 adapter=codex",
		"progress: output=/tmp/task-graph.json",
		"progress: events=/tmp/events.ndjson",
		"progress: agent_logs=/tmp/agent-logs",
		"progress: phase=task_graph status=pass run=run-1 adapter=codex elapsed=2s",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("progress output missing %q:\n%s", want, out)
		}
	}
}

func TestProgressEmitsAgentProcessEvents(t *testing.T) {
	var stderr bytes.Buffer
	runPath := t.TempDir()
	eventsPath := trace.EventsPath(runPath)
	progress := NewProgress(&stderr, ProgressOptions{
		Phase:             "task_graph",
		RunID:             "run-1",
		EventsPath:        eventsPath,
		HeartbeatInterval: time.Hour,
	})
	progress.Start()
	if err := trace.AppendEvent(runPath, trace.Event{
		Type:   "agent_process_started",
		RunID:  "run-1",
		Status: "running",
		ArtifactPaths: map[string]string{
			"output": filepath.Join(runPath, "task-graph.json"),
		},
		Data: map[string]string{
			"role":    "planner_taskgraph",
			"adapter": "claude",
			"command": "claude",
		},
	}); err != nil {
		t.Fatal(err)
	}
	progress.emitNewAgentEvents()
	progress.Done("pass")

	out := stderr.String()
	for _, want := range []string{
		"progress: agent status=started role=planner_taskgraph adapter=claude command=claude",
		"output=" + filepath.Join(runPath, "task-graph.json"),
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("progress output missing %q:\n%s", want, out)
		}
	}
}
