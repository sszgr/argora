package ui

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"argora/internal/trace"
)

type Printer struct {
	stdout io.Writer
	stderr io.Writer
}

func New(stdout, stderr io.Writer) Printer {
	return Printer{stdout: stdout, stderr: stderr}
}

func (p Printer) Stdout() io.Writer {
	return p.stdout
}

func (p Printer) Success(format string, args ...any) {
	fmt.Fprintf(p.stdout, format+"\n", args...)
}

func (p Printer) Info(format string, args ...any) {
	fmt.Fprintf(p.stdout, format+"\n", args...)
}

func (p Printer) Warn(format string, args ...any) {
	fmt.Fprintf(p.stderr, format+"\n", args...)
}

func (p Printer) Stderr() io.Writer {
	return p.stderr
}

type ProgressOptions struct {
	Phase             string
	RunID             string
	Adapter           string
	OutputPath        string
	EventsPath        string
	AgentLogsPath     string
	HeartbeatInterval time.Duration
	Snapshot          func() string
	Now               func() time.Time
}

type Progress struct {
	writer      io.Writer
	opts        ProgressOptions
	started     time.Time
	done        chan struct{}
	doneOnce    sync.Once
	writeMu     sync.Mutex
	eventOffset int64
}

func NewProgress(writer io.Writer, opts ProgressOptions) *Progress {
	if opts.HeartbeatInterval <= 0 {
		opts.HeartbeatInterval = defaultHeartbeatInterval()
	}
	if opts.Now == nil {
		opts.Now = time.Now
	}
	return &Progress{
		writer:  writer,
		opts:    opts,
		started: opts.Now(),
		done:    make(chan struct{}),
	}
}

func defaultHeartbeatInterval() time.Duration {
	if raw := os.Getenv("ARGORA_PROGRESS_INTERVAL_MS"); raw != "" {
		ms, err := strconv.Atoi(raw)
		if err == nil && ms > 0 {
			return time.Duration(ms) * time.Millisecond
		}
	}
	return 15 * time.Second
}

func (p *Progress) Start() {
	if p == nil {
		return
	}
	p.eventOffset = fileSize(p.opts.EventsPath)
	p.write("started", "")
	go p.heartbeat()
	go p.agentEvents()
}

func (p *Progress) Done(status string) {
	if p == nil {
		return
	}
	p.doneOnce.Do(func() {
		close(p.done)
		p.emitNewAgentEvents()
		p.write(status, fmt.Sprintf("elapsed=%s", p.elapsed()))
	})
}

func (p *Progress) heartbeat() {
	ticker := time.NewTicker(p.opts.HeartbeatInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ticker.C:
			detail := fmt.Sprintf("elapsed=%s", p.elapsed())
			if p.opts.Snapshot != nil {
				if snapshot := p.opts.Snapshot(); snapshot != "" {
					detail += " " + snapshot
				}
			}
			p.write("running", detail)
		case <-p.done:
			return
		}
	}
}

func (p *Progress) write(status, detail string) {
	if p == nil || p.writer == nil {
		return
	}
	p.writeMu.Lock()
	defer p.writeMu.Unlock()
	fmt.Fprintf(p.writer, "progress: phase=%s status=%s", p.opts.Phase, status)
	if p.opts.RunID != "" {
		fmt.Fprintf(p.writer, " run=%s", p.opts.RunID)
	}
	if p.opts.Adapter != "" {
		fmt.Fprintf(p.writer, " adapter=%s", p.opts.Adapter)
	}
	if detail != "" {
		fmt.Fprintf(p.writer, " %s", detail)
	}
	fmt.Fprintln(p.writer)
	for _, item := range []struct {
		label string
		value string
	}{
		{"output", p.opts.OutputPath},
		{"events", p.opts.EventsPath},
		{"agent_logs", p.opts.AgentLogsPath},
	} {
		if item.value != "" {
			fmt.Fprintf(p.writer, "progress: %s=%s\n", item.label, item.value)
		}
	}
}

func (p *Progress) agentEvents() {
	if p == nil || p.opts.EventsPath == "" {
		return
	}
	ticker := time.NewTicker(1 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ticker.C:
			p.emitNewAgentEvents()
		case <-p.done:
			return
		}
	}
}

func (p *Progress) emitNewAgentEvents() {
	if p == nil || p.opts.EventsPath == "" {
		return
	}
	file, err := os.Open(p.opts.EventsPath)
	if err != nil {
		return
	}
	defer file.Close()
	if _, err := file.Seek(p.eventOffset, io.SeekStart); err != nil {
		return
	}
	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		line := scanner.Bytes()
		p.eventOffset += int64(len(line)) + 1
		var event trace.Event
		if err := json.Unmarshal(line, &event); err != nil {
			continue
		}
		if msg := formatAgentEvent(event); msg != "" {
			p.writeAgent(msg)
		}
	}
}

func (p *Progress) writeAgent(message string) {
	if p == nil || p.writer == nil || message == "" {
		return
	}
	p.writeMu.Lock()
	defer p.writeMu.Unlock()
	fmt.Fprintf(p.writer, "progress: agent %s\n", message)
}

func formatAgentEvent(event trace.Event) string {
	role := event.Data["role"]
	adapter := event.Data["adapter"]
	task := event.TaskID
	switch event.Type {
	case "agent_process_started":
		command := event.Data["command"]
		return joinAgentFields(
			"status=started",
			"role="+role,
			"adapter="+adapter,
			optionalField("task", task),
			optionalField("command", command),
			optionalField("args", event.Data["args"]),
			optionalField("output", event.ArtifactPaths["output"]),
		)
	case "agent_heartbeat":
		return joinAgentFields(
			"status=running",
			"role="+role,
			"adapter="+adapter,
			optionalField("task", task),
			optionalField("elapsed", event.Data["elapsed"]),
			optionalField("command", event.Data["command"]),
		)
	case "agent_stdout_chunk":
		return joinAgentFields(
			"role="+role,
			"adapter="+adapter,
			optionalField("task", task),
			"stdout="+quoteProgress(event.Message),
			optionalField("log", event.ArtifactPaths["stdout_log"]),
		)
	case "agent_stderr_chunk":
		return joinAgentFields(
			"role="+role,
			"adapter="+adapter,
			optionalField("task", task),
			"stderr="+quoteProgress(event.Message),
			optionalField("log", event.ArtifactPaths["stderr_log"]),
		)
	case "agent_process_finished":
		return joinAgentFields(
			"status="+event.Status,
			"role="+role,
			"adapter="+adapter,
			optionalField("task", task),
			optionalField("exit_code", event.Data["exit_code"]),
			optionalField("failure_kind", event.Data["failure_kind"]),
			optionalField("stdout_log", event.ArtifactPaths["stdout_log"]),
			optionalField("stderr_log", event.ArtifactPaths["stderr_log"]),
		)
	default:
		return ""
	}
}

func joinAgentFields(fields ...string) string {
	out := make([]string, 0, len(fields))
	for _, field := range fields {
		if field != "" && field != "=" {
			out = append(out, field)
		}
	}
	return strings.Join(out, " ")
}

func optionalField(key, value string) string {
	if value == "" {
		return ""
	}
	return key + "=" + quoteProgress(value)
}

func quoteProgress(value string) string {
	if value == "" {
		return ""
	}
	if strings.ContainsAny(value, " \t\r\n") {
		return strconv.Quote(value)
	}
	return value
}

func fileSize(path string) int64 {
	if path == "" {
		return 0
	}
	info, err := os.Stat(path)
	if err != nil {
		return 0
	}
	return info.Size()
}

func (p *Progress) elapsed() time.Duration {
	now := p.opts.Now()
	if now.Before(p.started) {
		return 0
	}
	return now.Sub(p.started).Round(time.Millisecond)
}
