package agents

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"argora/internal/trace"
)

type CodexConfig struct {
	Enabled bool
	Binary  string
	Model   string
}

type ClaudeConfig struct {
	Enabled        bool
	Binary         string
	Model          string
	PermissionMode string
}

type CustomConfig struct {
	Enabled bool
	Command string
}

type WorkerConfig struct {
	DefaultAgent string
	Codex        CodexConfig
	Claude       ClaudeConfig
	Custom       CustomConfig
}

type CodexRequest struct {
	RepoRoot     string
	Prompt       string
	OutputPath   string
	Sandbox      string
	ProcessTrace *ProcessTrace
	StreamPath   string // optional: write incremental agent stdout for SSE streaming
}

type WorkerRequest struct {
	RepoRoot     string
	Prompt       string
	OutputPath   string
	ProcessTrace *ProcessTrace
}

type ProcessTrace struct {
	RunPath           string
	RunID             string
	InvocationID      string
	Role              string
	TaskID            string
	Adapter           string
	Command           string
	Args              []string
	Sandbox           string
	PermissionMode    string
	PromptPath        string
	StartedAt         time.Time
	StdoutLogPath     string
	StderrLogPath     string
	ExitCode          int
	FailureKind       string
	TokenUsage        *trace.TokenUsage
	HeartbeatInterval time.Duration
}

type Worker interface {
	RunWorker(context.Context, WorkerRequest) error
}

type SmartAgent interface {
	Generate(context.Context, CodexRequest) error
	RunWorker(context.Context, CodexRequest) error
}

type CodexAdapter struct {
	Config CodexConfig
	Env    []string
}

func (a CodexAdapter) Generate(ctx context.Context, req CodexRequest) error {
	if req.Sandbox == "" {
		req.Sandbox = "read-only"
	}
	return a.run(ctx, req)
}

func (a CodexAdapter) RunWorker(ctx context.Context, req CodexRequest) error {
	if req.Sandbox == "" {
		req.Sandbox = "workspace-write"
	}
	return a.run(ctx, req)
}

func (a CodexAdapter) RunWorkerRequest(ctx context.Context, req WorkerRequest) error {
	return a.RunWorker(ctx, CodexRequest{
		RepoRoot:     req.RepoRoot,
		Prompt:       req.Prompt,
		OutputPath:   req.OutputPath,
		ProcessTrace: req.ProcessTrace,
	})
}

func (a CodexAdapter) run(ctx context.Context, req CodexRequest) error {
	cfg := a.Config
	if !cfg.Enabled {
		return fmt.Errorf("codex agent is disabled")
	}
	if cfg.Binary == "" {
		cfg.Binary = "codex"
	}
	args := []string{
		"exec",
		"--cd", req.RepoRoot,
		"--sandbox", req.Sandbox,
		"--output-last-message", req.OutputPath,
	}
	if cfg.Model != "" {
		args = append(args, "--model", cfg.Model)
	}
	args = append(args, "-")

	recordPromptTokens(req.ProcessTrace, req.Prompt)
	traceProcessStart(req.ProcessTrace, cfg.Binary, args, req.RepoRoot, req.OutputPath, req.Sandbox, "", "")
	cmd := exec.CommandContext(ctx, cfg.Binary, args...)
	cmd.Stdin = bytes.NewBufferString(req.Prompt)
	cmd.Env = os.Environ()
	if len(a.Env) > 0 {
		cmd.Env = append(cmd.Env, a.Env...)
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	stopHeartbeat := startProcessHeartbeat(ctx, req.ProcessTrace)
	err := cmd.Run()
	stopHeartbeat()
	traceProcessLogs(req.ProcessTrace, nil, stderr.Bytes())
	recordOutputTokens(req.ProcessTrace, req.OutputPath, nil, stderr.Bytes())
	failureKind := classifyFailure(ctx, err, nil, stderr.Bytes(), req.OutputPath)
	if err != nil {
		traceProcessFinish(req.ProcessTrace, err, failureKind)
		if stderr.Len() > 0 {
			return fmt.Errorf("codex agent failed: %w: %s", err, stderr.String())
		}
		return fmt.Errorf("codex agent failed: %w", err)
	}
	if !fileExists(req.OutputPath) {
		if req.ProcessTrace != nil {
			req.ProcessTrace.FailureKind = "output_missing"
		}
		traceProcessFinish(req.ProcessTrace, fmt.Errorf("agent output artifact is missing"), "output_missing")
		return fmt.Errorf("codex agent did not create output artifact: %s", req.OutputPath)
	}
	traceProcessOutputWritten(req.ProcessTrace, req.OutputPath)
	traceProcessFinish(req.ProcessTrace, nil, "")
	return nil
}

type ClaudeAdapter struct {
	Config ClaudeConfig
	Env    []string
}

func (a ClaudeAdapter) Generate(ctx context.Context, req CodexRequest) error {
	mode := permissionMode(a.Config.PermissionMode, "default")
	if mode == "plan" {
		mode = "default"
	}
	return a.run(ctx, req, mode)
}

func (a ClaudeAdapter) RunWorker(ctx context.Context, req CodexRequest) error {
	mode := permissionMode(a.Config.PermissionMode, "bypassPermissions")
	if mode == "plan" || mode == "default" || mode == "acceptEdits" {
		mode = "bypassPermissions"
	}
	// Claude Code refuses bypassPermissions when running as root.
	if os.Getuid() == 0 && mode == "bypassPermissions" {
		mode = "acceptEdits"
	}
	return a.run(ctx, req, mode)
}

func (a ClaudeAdapter) RunWorkerRequest(ctx context.Context, req WorkerRequest) error {
	return a.RunWorker(ctx, CodexRequest{
		RepoRoot:     req.RepoRoot,
		Prompt:       req.Prompt,
		OutputPath:   req.OutputPath,
		ProcessTrace: req.ProcessTrace,
	})
}

func (a ClaudeAdapter) run(ctx context.Context, req CodexRequest, mode string) error {
	cfg := a.Config
	if !cfg.Enabled {
		return fmt.Errorf("claude agent is disabled")
	}
	if cfg.Binary == "" {
		cfg.Binary = "claude"
	}
	promptPath := req.OutputPath + ".prompt.md"
	if err := os.MkdirAll(filepath.Dir(promptPath), 0o755); err != nil {
		return fmt.Errorf("create claude prompt dir: %w", err)
	}
	if err := os.WriteFile(promptPath, []byte(req.Prompt), 0o644); err != nil {
		return fmt.Errorf("write claude prompt: %w", err)
	}
	shortPrompt := claudeShortPrompt(promptPath, req.ProcessTrace)
	args := []string{
		"-p",
		"--no-session-persistence",
		"--input-format", "text",
		"--output-format", "text",
		"--permission-mode", mode,
		"--add-dir", filepath.Dir(promptPath),
	}
	if cfg.Model != "" {
		args = append(args, "--model", cfg.Model)
	}
	recordPromptTokens(req.ProcessTrace, req.Prompt)
	traceProcessStart(req.ProcessTrace, cfg.Binary, args, req.RepoRoot, req.OutputPath, "", mode, promptPath)
	var stdout, stderr bytes.Buffer
	jsonOutput := strings.EqualFold(filepath.Ext(req.OutputPath), ".json")
	var output []byte
	for attempt := 0; attempt < 2; attempt++ {
		attemptPrompt := shortPrompt
		if attempt > 0 {
			attemptPrompt = claudeJSONCorrectionPrompt(promptPath)
			addPromptTokens(req.ProcessTrace, attemptPrompt)
			stdout.WriteString("\n--- argora JSON correction retry ---\n")
			stderr.WriteString("\n--- argora JSON correction retry ---\n")
		}
		cmd := exec.CommandContext(ctx, cfg.Binary, args...)
		cmd.Dir = req.RepoRoot
		cmd.Env = os.Environ()
		if len(a.Env) > 0 {
			cmd.Env = append(cmd.Env, a.Env...)
		}
		var attemptStdout, attemptStderr bytes.Buffer
		var stdoutWriters []io.Writer
		stdoutWriters = append(stdoutWriters, &attemptStdout)
		var streamFile *os.File
		if req.StreamPath != "" {
			if sf, err := os.Create(req.StreamPath); err == nil {
				streamFile = sf
				stdoutWriters = append(stdoutWriters, streamFile)
			}
		}
		cmd.Stdin = bytes.NewBufferString(attemptPrompt)
		cmd.Stdout = io.MultiWriter(stdoutWriters...)
		cmd.Stderr = &attemptStderr
		stopHeartbeat := startProcessHeartbeat(ctx, req.ProcessTrace)
		err := cmd.Run()
		stopHeartbeat()
		stdout.Write(attemptStdout.Bytes())
		stderr.Write(attemptStderr.Bytes())
		if streamFile != nil {
			streamFile.Close()
		}
		if err != nil {
			traceProcessLogs(req.ProcessTrace, stdout.Bytes(), stderr.Bytes())
			recordOutputTokens(req.ProcessTrace, req.OutputPath, stdout.Bytes(), stderr.Bytes())
			failureKind := classifyFailure(ctx, err, stdout.Bytes(), stderr.Bytes(), req.OutputPath)
			traceProcessFinish(req.ProcessTrace, err, failureKind)
			if stderr.Len() > 0 {
				return fmt.Errorf("claude agent failed: %w: %s", err, stderr.String())
			}
			return fmt.Errorf("claude agent failed: %w", err)
		}
		output = normalizeOutputForPath(attemptStdout.Bytes(), req.OutputPath)
		if !jsonOutput || json.Valid(bytes.TrimSpace(output)) {
			break
		}
	}
	traceProcessLogs(req.ProcessTrace, stdout.Bytes(), stderr.Bytes())
	recordOutputTokens(req.ProcessTrace, req.OutputPath, stdout.Bytes(), stderr.Bytes())
	if err := os.MkdirAll(filepath.Dir(req.OutputPath), 0o755); err != nil {
		return fmt.Errorf("create claude output dir: %w", err)
	}
	if jsonOutput && !json.Valid(bytes.TrimSpace(output)) {
		if req.ProcessTrace != nil {
			req.ProcessTrace.FailureKind = "invalid_output"
		}
		traceProcessFinish(req.ProcessTrace, fmt.Errorf("invalid JSON output"), "invalid_output")
		return fmt.Errorf("claude agent output was not valid JSON: %s", req.OutputPath)
	}
	if err := os.WriteFile(req.OutputPath, output, 0o644); err != nil {
		return fmt.Errorf("write claude output: %w", err)
	}
	traceProcessOutputWritten(req.ProcessTrace, req.OutputPath)
	traceProcessFinish(req.ProcessTrace, nil, "")
	return nil
}

func normalizeOutputForPath(output []byte, outputPath string) []byte {
	if strings.ToLower(filepath.Ext(outputPath)) != ".json" || json.Valid(bytes.TrimSpace(output)) {
		return output
	}
	if extracted, ok := extractJSON(output); ok {
		return extracted
	}
	return output
}

func extractJSON(output []byte) ([]byte, bool) {
	text := strings.TrimSpace(string(output))
	for _, marker := range []string{"```json", "```JSON", "```"} {
		if fenced, ok := extractFenced(text, marker); ok && json.Valid(fenced) {
			return append(bytes.TrimSpace(fenced), '\n'), true
		}
	}
	for i, r := range text {
		if r != '{' && r != '[' {
			continue
		}
		if candidate, ok := balancedJSONCandidate(text[i:]); ok && json.Valid(candidate) {
			return append(bytes.TrimSpace(candidate), '\n'), true
		}
	}
	return nil, false
}

func extractFenced(text, marker string) ([]byte, bool) {
	start := strings.Index(text, marker)
	if start == -1 {
		return nil, false
	}
	bodyStart := start + len(marker)
	body := text[bodyStart:]
	if strings.HasPrefix(body, "\r\n") {
		body = body[2:]
	} else if strings.HasPrefix(body, "\n") {
		body = body[1:]
	}
	end := strings.Index(body, "```")
	if end == -1 {
		return nil, false
	}
	return []byte(strings.TrimSpace(body[:end])), true
}

func balancedJSONCandidate(text string) ([]byte, bool) {
	var stack []rune
	inString := false
	escaped := false
	for i, r := range text {
		if inString {
			if escaped {
				escaped = false
				continue
			}
			if r == '\\' {
				escaped = true
				continue
			}
			if r == '"' {
				inString = false
			}
			continue
		}
		switch r {
		case '"':
			inString = true
		case '{', '[':
			stack = append(stack, r)
		case '}', ']':
			if len(stack) == 0 {
				return nil, false
			}
			open := stack[len(stack)-1]
			if (open == '{' && r != '}') || (open == '[' && r != ']') {
				return nil, false
			}
			stack = stack[:len(stack)-1]
			if len(stack) == 0 {
				return []byte(text[:i+1]), true
			}
		}
	}
	return nil, false
}

type CustomCommandAdapter struct {
	Config CustomConfig
	Env    []string
}

func (a CustomCommandAdapter) RunWorker(ctx context.Context, req WorkerRequest) error {
	cfg := a.Config
	if !cfg.Enabled {
		return fmt.Errorf("custom command adapter is disabled")
	}
	if strings.TrimSpace(cfg.Command) == "" {
		return fmt.Errorf("custom command is empty")
	}
	var cmd *exec.Cmd
	if runtime.GOOS == "windows" {
		cmd = exec.CommandContext(ctx, "cmd", "/S", "/C", cfg.Command)
	} else {
		cmd = exec.CommandContext(ctx, "sh", "-c", cfg.Command)
	}
	cmd.Dir = req.RepoRoot
	cmd.Stdin = bytes.NewBufferString(req.Prompt)
	cmd.Env = os.Environ()
	if len(a.Env) > 0 {
		cmd.Env = append(cmd.Env, a.Env...)
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	recordPromptTokens(req.ProcessTrace, req.Prompt)
	traceProcessStart(req.ProcessTrace, commandName(cmd), cmd.Args[1:], req.RepoRoot, req.OutputPath, "workspace-write", "", "")
	stopHeartbeat := startProcessHeartbeat(ctx, req.ProcessTrace)
	err := cmd.Run()
	stopHeartbeat()
	traceProcessLogs(req.ProcessTrace, stdout.Bytes(), stderr.Bytes())
	recordOutputTokens(req.ProcessTrace, req.OutputPath, stdout.Bytes(), stderr.Bytes())
	failureKind := classifyFailure(ctx, err, stdout.Bytes(), stderr.Bytes(), req.OutputPath)
	if err != nil {
		traceProcessFinish(req.ProcessTrace, err, failureKind)
		if stderr.Len() > 0 {
			return fmt.Errorf("custom command worker failed: %w: %s", err, stderr.String())
		}
		return fmt.Errorf("custom command worker failed: %w", err)
	}
	if err := os.WriteFile(req.OutputPath, stdout.Bytes(), 0o644); err != nil {
		return fmt.Errorf("write custom command worker result: %w", err)
	}
	traceProcessOutputWritten(req.ProcessTrace, req.OutputPath)
	traceProcessFinish(req.ProcessTrace, nil, "")
	return nil
}

func SelectWorker(cfg WorkerConfig) (Worker, error) {
	switch strings.ToLower(strings.TrimSpace(cfg.DefaultAgent)) {
	case "", "codex":
		if !cfg.Codex.Enabled {
			return nil, fmt.Errorf("codex agent is disabled")
		}
		return codexWorker{adapter: CodexAdapter{Config: cfg.Codex}}, nil
	case "claude":
		if !cfg.Claude.Enabled {
			return nil, fmt.Errorf("claude agent is disabled")
		}
		return claudeWorker{adapter: ClaudeAdapter{Config: cfg.Claude}}, nil
	case "custom", "custom-command":
		if !cfg.Custom.Enabled {
			return nil, fmt.Errorf("custom command adapter is disabled")
		}
		return CustomCommandAdapter{Config: cfg.Custom}, nil
	default:
		return nil, fmt.Errorf("unknown worker agent %q", cfg.DefaultAgent)
	}
}

func SelectSmartAgent(cfg WorkerConfig) (SmartAgent, string, error) {
	switch strings.ToLower(strings.TrimSpace(cfg.DefaultAgent)) {
	case "claude":
		if !cfg.Claude.Enabled {
			return nil, "", fmt.Errorf("claude agent is disabled")
		}
		return ClaudeAdapter{Config: cfg.Claude}, "claude", nil
	case "", "codex":
		if !cfg.Codex.Enabled {
			return nil, "", fmt.Errorf("codex agent is disabled")
		}
		return CodexAdapter{Config: cfg.Codex}, "codex", nil
	case "custom", "custom-command":
		if cfg.Codex.Enabled {
			return CodexAdapter{Config: cfg.Codex}, "codex", nil
		}
		if cfg.Claude.Enabled {
			return ClaudeAdapter{Config: cfg.Claude}, "claude", nil
		}
		return nil, "", fmt.Errorf("custom command is worker-only and no smart agent is enabled")
	default:
		return nil, "", fmt.Errorf("unknown smart agent %q", cfg.DefaultAgent)
	}
}

func traceProcessStart(pt *ProcessTrace, command string, args []string, repoRoot, outputPath, sandbox, permissionMode, promptPath string) {
	if pt == nil {
		return
	}
	pt.Command = command
	pt.Args = redactArgs(args)
	pt.Sandbox = sandbox
	pt.PermissionMode = permissionMode
	pt.PromptPath = promptPath
	pt.StartedAt = time.Now()
	if pt.HeartbeatInterval <= 0 {
		pt.HeartbeatInterval = 10 * time.Second
	}
	_ = trace.AppendEvent(pt.RunPath, trace.Event{
		Type:    "agent_process_started",
		RunID:   pt.RunID,
		TaskID:  pt.TaskID,
		Status:  "running",
		Message: pt.Adapter,
		ArtifactPaths: map[string]string{
			"output": outputPath,
		},
		Data: map[string]string{
			"invocation_id":   pt.InvocationID,
			"role":            pt.Role,
			"adapter":         pt.Adapter,
			"command":         command,
			"args":            strings.Join(pt.Args, " "),
			"repo_root":       repoRoot,
			"sandbox":         sandbox,
			"permission_mode": permissionMode,
			"prompt_path":     promptPath,
		},
	})
}

func startProcessHeartbeat(ctx context.Context, pt *ProcessTrace) func() {
	if pt == nil || strings.TrimSpace(pt.RunPath) == "" {
		return func() {}
	}
	done := make(chan struct{})
	interval := pt.HeartbeatInterval
	if interval <= 0 {
		interval = 10 * time.Second
	}
	go func() {
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-done:
				return
			case <-ticker.C:
				elapsed := time.Since(pt.StartedAt).Round(time.Second)
				if pt.StartedAt.IsZero() {
					elapsed = 0
				}
				_ = trace.AppendEvent(pt.RunPath, trace.Event{
					Type:    "agent_heartbeat",
					RunID:   pt.RunID,
					TaskID:  pt.TaskID,
					Status:  "running",
					Message: pt.Adapter,
					Data: map[string]string{
						"invocation_id": pt.InvocationID,
						"role":          pt.Role,
						"adapter":       pt.Adapter,
						"elapsed":       elapsed.String(),
						"command":       pt.Command,
					},
				})
			}
		}
	}()
	return func() {
		close(done)
	}
}

func traceProcessLogs(pt *ProcessTrace, stdout, stderr []byte) {
	if pt == nil || strings.TrimSpace(pt.RunPath) == "" || strings.TrimSpace(pt.InvocationID) == "" {
		return
	}
	stdoutPath, _ := trace.WriteAgentProcessLog(pt.RunPath, pt.InvocationID, "stdout", stdout)
	stderrPath, _ := trace.WriteAgentProcessLog(pt.RunPath, pt.InvocationID, "stderr", stderr)
	pt.StdoutLogPath = stdoutPath
	pt.StderrLogPath = stderrPath
	if len(stdout) > 0 {
		_ = trace.AppendEvent(pt.RunPath, trace.Event{
			Type:    "agent_stdout_chunk",
			RunID:   pt.RunID,
			TaskID:  pt.TaskID,
			Status:  "running",
			Message: trace.Summarize(string(stdout)),
			ArtifactPaths: map[string]string{
				"stdout_log": stdoutPath,
			},
			Data: map[string]string{
				"invocation_id": pt.InvocationID,
				"role":          pt.Role,
				"adapter":       pt.Adapter,
			},
		})
	}
	if len(stderr) > 0 {
		_ = trace.AppendEvent(pt.RunPath, trace.Event{
			Type:    "agent_stderr_chunk",
			RunID:   pt.RunID,
			TaskID:  pt.TaskID,
			Status:  "running",
			Message: trace.Summarize(string(stderr)),
			ArtifactPaths: map[string]string{
				"stderr_log": stderrPath,
			},
			Data: map[string]string{
				"invocation_id": pt.InvocationID,
				"role":          pt.Role,
				"adapter":       pt.Adapter,
			},
		})
	}
}

func traceProcessFinish(pt *ProcessTrace, err error, failureKind string) {
	if pt == nil {
		return
	}
	pt.ExitCode = exitCode(err)
	pt.FailureKind = failureKind
	status := "completed"
	if err != nil {
		status = "fail"
	}
	data := map[string]string{
		"invocation_id": pt.InvocationID,
		"role":          pt.Role,
		"adapter":       pt.Adapter,
		"exit_code":     fmt.Sprintf("%d", pt.ExitCode),
		"failure_kind":  failureKind,
	}
	if pt.TokenUsage != nil {
		data["input_tokens"] = fmt.Sprintf("%d", pt.TokenUsage.InputTokens)
		data["output_tokens"] = fmt.Sprintf("%d", pt.TokenUsage.OutputTokens)
		data["total_tokens"] = fmt.Sprintf("%d", pt.TokenUsage.TotalTokens)
		data["token_usage_estimated"] = fmt.Sprintf("%t", pt.TokenUsage.Estimated)
		data["token_usage_source"] = pt.TokenUsage.Source
	}
	_ = trace.AppendEvent(pt.RunPath, trace.Event{
		Type:    "agent_process_finished",
		RunID:   pt.RunID,
		TaskID:  pt.TaskID,
		Status:  status,
		Message: trace.Summarize(errorString(err)),
		ArtifactPaths: map[string]string{
			"stdout_log": pt.StdoutLogPath,
			"stderr_log": pt.StderrLogPath,
		},
		Data: data,
	})
}

func traceProcessOutputWritten(pt *ProcessTrace, outputPath string) {
	if pt == nil {
		return
	}
	_ = trace.AppendEvent(pt.RunPath, trace.Event{
		Type:    "agent_output_written",
		RunID:   pt.RunID,
		TaskID:  pt.TaskID,
		Status:  "completed",
		Message: outputPath,
		ArtifactPaths: map[string]string{
			"output": outputPath,
		},
		Data: map[string]string{"invocation_id": pt.InvocationID},
	})
}

func classifyFailure(ctx context.Context, err error, stdout, stderr []byte, outputPath string) string {
	if err == nil {
		return ""
	}
	if ctx.Err() != nil {
		return "timeout"
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		if looksAuthFailure(stdout) || looksAuthFailure(stderr) {
			return "auth_or_session_failed"
		}
		return "nonzero_exit"
	}
	if strings.Contains(strings.ToLower(err.Error()), "executable file not found") {
		return "binary_missing"
	}
	return "start_failed"
}

func looksAuthFailure(data []byte) bool {
	text := strings.ToLower(string(data))
	for _, marker := range []string{"auth", "login", "session", "unauthorized", "permission denied", "api key"} {
		if strings.Contains(text, marker) {
			return true
		}
	}
	return false
}

func exitCode(err error) int {
	if err == nil {
		return 0
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		return exitErr.ExitCode()
	}
	return -1
}

func redactArgs(args []string) []string {
	out := append([]string{}, args...)
	for i, arg := range out {
		lowered := strings.ToLower(arg)
		if strings.Contains(lowered, "token") || strings.Contains(lowered, "secret") || strings.Contains(lowered, "password") || strings.Contains(lowered, "api-key") || strings.Contains(lowered, "apikey") {
			if strings.Contains(arg, "=") {
				key, _, _ := strings.Cut(arg, "=")
				out[i] = key + "=<redacted>"
			} else if i+1 < len(out) {
				out[i+1] = "<redacted>"
			}
		}
	}
	return out
}

func commandName(cmd *exec.Cmd) string {
	if len(cmd.Args) > 0 {
		return cmd.Args[0]
	}
	return cmd.Path
}

func fileExists(path string) bool {
	info, err := os.Stat(path)
	return err == nil && !info.IsDir()
}

func errorString(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

func recordPromptTokens(pt *ProcessTrace, prompt string) {
	if pt == nil {
		return
	}
	usage := ensureTokenUsage(pt)
	usage.InputTokens = trace.EstimateTokens(prompt)
	usage.Estimated = true
	usage.Source = "argora_estimate"
	updateTotalTokens(usage)
}

func addPromptTokens(pt *ProcessTrace, prompt string) {
	if pt == nil {
		return
	}
	usage := ensureTokenUsage(pt)
	usage.InputTokens += trace.EstimateTokens(prompt)
	usage.Estimated = true
	usage.Source = "argora_estimate"
	updateTotalTokens(usage)
}

func recordOutputTokens(pt *ProcessTrace, outputPath string, stdout, stderr []byte) {
	if pt == nil {
		return
	}
	if provider, ok := parseProviderTokenUsage(stdout, stderr); ok {
		pt.TokenUsage = &provider
		updateTotalTokens(pt.TokenUsage)
		return
	}
	output := stdout
	if len(output) == 0 && strings.TrimSpace(outputPath) != "" {
		if data, err := os.ReadFile(outputPath); err == nil {
			output = data
		}
	}
	usage := ensureTokenUsage(pt)
	usage.OutputTokens = trace.EstimateTokens(string(output))
	usage.Estimated = true
	if usage.Source == "" {
		usage.Source = "argora_estimate"
	}
	updateTotalTokens(usage)
}

func ensureTokenUsage(pt *ProcessTrace) *trace.TokenUsage {
	if pt.TokenUsage == nil {
		pt.TokenUsage = &trace.TokenUsage{Estimated: true, Source: "argora_estimate"}
	}
	return pt.TokenUsage
}

func updateTotalTokens(usage *trace.TokenUsage) {
	if usage == nil {
		return
	}
	if usage.InputTokens > 0 || usage.OutputTokens > 0 {
		usage.TotalTokens = usage.InputTokens + usage.OutputTokens
	}
}

func parseProviderTokenUsage(streams ...[]byte) (trace.TokenUsage, bool) {
	for _, stream := range streams {
		for _, candidate := range jsonCandidates(string(stream)) {
			if usage, ok := tokenUsageFromJSON(candidate); ok {
				return usage, true
			}
		}
	}
	return trace.TokenUsage{}, false
}

func jsonCandidates(text string) [][]byte {
	var out [][]byte
	text = strings.TrimSpace(text)
	if text == "" {
		return out
	}
	if json.Valid([]byte(text)) {
		out = append(out, []byte(text))
	}
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if json.Valid([]byte(line)) {
			out = append(out, []byte(line))
		}
	}
	for i, r := range text {
		if r != '{' {
			continue
		}
		if candidate, ok := balancedJSONCandidate(text[i:]); ok {
			out = append(out, candidate)
		}
	}
	return out
}

func tokenUsageFromJSON(data []byte) (trace.TokenUsage, bool) {
	var value any
	if err := json.Unmarshal(data, &value); err != nil {
		return trace.TokenUsage{}, false
	}
	if usage, ok := findTokenUsage(value); ok {
		usage.Estimated = false
		if usage.Source == "" {
			usage.Source = "provider"
		}
		updateTotalTokens(&usage)
		return usage, true
	}
	return trace.TokenUsage{}, false
}

func findTokenUsage(value any) (trace.TokenUsage, bool) {
	switch typed := value.(type) {
	case map[string]any:
		if usage, ok := tokenUsageFromMap(typed); ok {
			return usage, true
		}
		for _, nested := range typed {
			if usage, ok := findTokenUsage(nested); ok {
				return usage, true
			}
		}
	case []any:
		for _, nested := range typed {
			if usage, ok := findTokenUsage(nested); ok {
				return usage, true
			}
		}
	}
	return trace.TokenUsage{}, false
}

func tokenUsageFromMap(values map[string]any) (trace.TokenUsage, bool) {
	input := firstInt(values, "input_tokens", "prompt_tokens", "cache_creation_input_tokens", "cache_read_input_tokens")
	output := firstInt(values, "output_tokens", "completion_tokens")
	total := firstInt(values, "total_tokens")
	if input == 0 && output == 0 && total == 0 {
		return trace.TokenUsage{}, false
	}
	if input == 0 {
		input = firstInt(values, "input")
	}
	if output == 0 {
		output = firstInt(values, "output")
	}
	return trace.TokenUsage{
		InputTokens:  input,
		OutputTokens: output,
		TotalTokens:  total,
		Source:       "provider",
	}, true
}

func firstInt(values map[string]any, keys ...string) int {
	for _, key := range keys {
		if value, ok := values[key]; ok {
			if n := numericValue(value); n > 0 {
				return n
			}
		}
	}
	return 0
}

func numericValue(value any) int {
	switch typed := value.(type) {
	case float64:
		return int(typed)
	case int:
		return typed
	case json.Number:
		n, _ := typed.Int64()
		return int(n)
	}
	return 0
}

type codexWorker struct {
	adapter CodexAdapter
}

func (w codexWorker) RunWorker(ctx context.Context, req WorkerRequest) error {
	return w.adapter.RunWorkerRequest(ctx, req)
}

type claudeWorker struct {
	adapter ClaudeAdapter
}

func (w claudeWorker) RunWorker(ctx context.Context, req WorkerRequest) error {
	return w.adapter.RunWorkerRequest(ctx, req)
}

func permissionMode(value, fallback string) string {
	if strings.TrimSpace(value) == "" {
		return fallback
	}
	return strings.TrimSpace(value)
}

func claudeShortPrompt(promptPath string, pt *ProcessTrace) string {
	if pt != nil && pt.Role == "worker" {
		return fmt.Sprintf("Read the Argora worker instruction prompt from %s and follow it exactly. You are in the task worktree; make the required repository file changes, then write only a concise completion summary to stdout.", promptPath)
	}
	return fmt.Sprintf("Read the Argora instruction prompt from %s and follow it exactly. Write only the requested final artifact content to stdout.", promptPath)
}

func claudeJSONCorrectionPrompt(promptPath string) string {
	return fmt.Sprintf("Read the Argora instruction prompt from %s again. Your previous response was not valid JSON. Write only the requested JSON artifact to stdout, with no commentary and no Markdown fence.", promptPath)
}
