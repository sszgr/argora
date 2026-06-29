package trace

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
	EventsFileName = "events.ndjson"
	AgentLogsDir   = "agent-logs"
	LogsDir        = "logs"
	SummaryLimit   = 1000
)

type Event struct {
	Time          string            `json:"time"`
	Type          string            `json:"type"`
	RunID         string            `json:"run_id,omitempty"`
	TaskID        string            `json:"task_id,omitempty"`
	Attempt       int               `json:"attempt,omitempty"`
	Status        string            `json:"status,omitempty"`
	Message       string            `json:"message,omitempty"`
	ArtifactPaths map[string]string `json:"artifact_paths,omitempty"`
	Data          map[string]string `json:"data,omitempty"`
}

type Invocation struct {
	ID             string      `json:"id"`
	Role           string      `json:"role"`
	TaskID         string      `json:"task_id,omitempty"`
	Adapter        string      `json:"adapter"`
	RepoRoot       string      `json:"repo_root"`
	Command        string      `json:"command,omitempty"`
	Args           []string    `json:"args,omitempty"`
	Sandbox        string      `json:"sandbox,omitempty"`
	PermissionMode string      `json:"permission_mode,omitempty"`
	PromptPath     string      `json:"prompt_path,omitempty"`
	OutputPath     string      `json:"output_path"`
	StdoutLogPath  string      `json:"stdout_log_path,omitempty"`
	StderrLogPath  string      `json:"stderr_log_path,omitempty"`
	StartedAt      string      `json:"started_at"`
	FinishedAt     string      `json:"finished_at"`
	DurationMS     int64       `json:"duration_ms"`
	Status         string      `json:"status"`
	ExitCode       int         `json:"exit_code,omitempty"`
	FailureKind    string      `json:"failure_kind,omitempty"`
	ErrorSummary   string      `json:"error_summary,omitempty"`
	ErrorLogPath   string      `json:"error_log_path,omitempty"`
	TokenUsage     *TokenUsage `json:"token_usage,omitempty"`
}

type TokenUsage struct {
	InputTokens  int    `json:"input_tokens,omitempty"`
	OutputTokens int    `json:"output_tokens,omitempty"`
	TotalTokens  int    `json:"total_tokens,omitempty"`
	Estimated    bool   `json:"estimated"`
	Source       string `json:"source,omitempty"`
}

type TokenUsageSummary struct {
	Invocations  int                   `json:"invocations"`
	InputTokens  int                   `json:"input_tokens"`
	OutputTokens int                   `json:"output_tokens"`
	TotalTokens  int                   `json:"total_tokens"`
	Estimated    bool                  `json:"estimated"`
	ByRole       map[string]TokenUsage `json:"by_role,omitempty"`
}

func EventsPath(runPath string) string {
	return filepath.Join(runPath, EventsFileName)
}

func AgentLogsPath(runPath string) string {
	return filepath.Join(runPath, AgentLogsDir)
}

func AggregateTokenUsage(runPath string) TokenUsageSummary {
	summary := TokenUsageSummary{ByRole: map[string]TokenUsage{}}
	matches, _ := filepath.Glob(filepath.Join(AgentLogsPath(runPath), "*.json"))
	sort.Strings(matches)
	for _, path := range matches {
		data, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		var invocation Invocation
		if err := json.Unmarshal(data, &invocation); err != nil || invocation.TokenUsage == nil {
			continue
		}
		usage := invocation.TokenUsage
		summary.Invocations++
		summary.InputTokens += usage.InputTokens
		summary.OutputTokens += usage.OutputTokens
		summary.TotalTokens += usage.TotalTokens
		summary.Estimated = summary.Estimated || usage.Estimated
		role := strings.TrimSpace(invocation.Role)
		if role == "" {
			role = "unknown"
		}
		roleUsage := summary.ByRole[role]
		roleUsage.InputTokens += usage.InputTokens
		roleUsage.OutputTokens += usage.OutputTokens
		roleUsage.TotalTokens += usage.TotalTokens
		roleUsage.Estimated = roleUsage.Estimated || usage.Estimated
		if roleUsage.Source == "" {
			roleUsage.Source = usage.Source
		}
		summary.ByRole[role] = roleUsage
	}
	return summary
}

func LogsPath(runPath string) string {
	return filepath.Join(runPath, LogsDir)
}

func AppendEvent(runPath string, event Event) error {
	if strings.TrimSpace(runPath) == "" {
		return fmt.Errorf("run path is empty")
	}
	if event.Time == "" {
		event.Time = time.Now().Format(time.RFC3339Nano)
	}
	path := EventsPath(runPath)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fmt.Errorf("create events dir: %w", err)
	}
	data, err := json.Marshal(event)
	if err != nil {
		return fmt.Errorf("marshal event: %w", err)
	}
	data = append(data, '\n')
	file, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return fmt.Errorf("open events log: %w", err)
	}
	defer file.Close()
	if _, err := file.Write(data); err != nil {
		return fmt.Errorf("write event: %w", err)
	}
	return nil
}

func WriteInvocation(runPath string, invocation Invocation) (string, error) {
	if strings.TrimSpace(runPath) == "" {
		return "", fmt.Errorf("run path is empty")
	}
	if invocation.ID == "" {
		invocation.ID = NewInvocationID(invocation.Role, invocation.TaskID)
	}
	path := filepath.Join(AgentLogsPath(runPath), invocation.ID+".json")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return "", fmt.Errorf("create agent logs dir: %w", err)
	}
	data, err := json.MarshalIndent(invocation, "", "  ")
	if err != nil {
		return "", fmt.Errorf("marshal invocation: %w", err)
	}
	data = append(data, '\n')
	if err := os.WriteFile(path, data, 0o644); err != nil {
		return "", fmt.Errorf("write invocation: %w", err)
	}
	return path, nil
}

func WriteTaskLog(runPath, taskID string, attempt int, phase, content string) (string, error) {
	if strings.TrimSpace(runPath) == "" {
		return "", fmt.Errorf("run path is empty")
	}
	if strings.TrimSpace(taskID) == "" {
		taskID = "run"
	}
	if attempt < 1 {
		attempt = 1
	}
	phase = slug(phase)
	path := filepath.Join(LogsPath(runPath), slug(taskID), fmt.Sprintf("%03d", attempt), phase+".log")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return "", fmt.Errorf("create task log dir: %w", err)
	}
	if !strings.HasSuffix(content, "\n") {
		content += "\n"
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		return "", fmt.Errorf("write task log: %w", err)
	}
	return path, nil
}

func AgentProcessLogPath(runPath, invocationID, stream string) (string, error) {
	if strings.TrimSpace(runPath) == "" {
		return "", fmt.Errorf("run path is empty")
	}
	invocationID = slug(invocationID)
	if invocationID == "" {
		return "", fmt.Errorf("invocation id is empty")
	}
	stream = slug(stream)
	if stream == "" {
		return "", fmt.Errorf("stream is empty")
	}
	return filepath.Join(LogsPath(runPath), "agent", invocationID, stream+".log"), nil
}

func WriteAgentProcessLog(runPath, invocationID, stream string, content []byte) (string, error) {
	path, err := AgentProcessLogPath(runPath, invocationID, stream)
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return "", fmt.Errorf("create agent process log dir: %w", err)
	}
	if err := os.WriteFile(path, content, 0o644); err != nil {
		return "", fmt.Errorf("write agent process log: %w", err)
	}
	return path, nil
}

func NewInvocationID(role, taskID string) string {
	parts := []string{time.Now().Format("20060102T150405.000000000")}
	if role != "" {
		parts = append(parts, slug(role))
	}
	if taskID != "" {
		parts = append(parts, slug(taskID))
	}
	return strings.Join(parts, "-")
}

func Summarize(value string) string {
	value = strings.TrimSpace(value)
	runes := []rune(value)
	if len(runes) <= SummaryLimit {
		return value
	}
	return string(runes[:SummaryLimit]) + "\n... truncated; see artifact log ..."
}

func StatusAndSummary(err error) (string, string) {
	if err == nil {
		return "pass", ""
	}
	return "fail", Summarize(err.Error())
}

func EstimateTokens(text string) int {
	text = strings.TrimSpace(text)
	if text == "" {
		return 0
	}
	runes := []rune(text)
	words := len(strings.Fields(text))
	charEstimate := (len(runes) + 3) / 4
	if words == 0 {
		return charEstimate
	}
	wordEstimate := (words*4 + 2) / 3
	if wordEstimate > charEstimate {
		return wordEstimate
	}
	return charEstimate
}

func slug(value string) string {
	value = strings.ToLower(strings.TrimSpace(value))
	var b strings.Builder
	lastSep := false
	for _, r := range value {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			b.WriteRune(r)
			lastSep = false
		case r == '-' || r == '_' || r == '.':
			if !lastSep {
				b.WriteRune('-')
				lastSep = true
			}
		default:
			if !lastSep {
				b.WriteRune('-')
				lastSep = true
			}
		}
	}
	out := strings.Trim(b.String(), "-")
	if out == "" {
		return "invocation"
	}
	return out
}
