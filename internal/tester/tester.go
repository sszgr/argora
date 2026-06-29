package tester

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

type Result struct {
	TaskID        string          `json:"task_id"`
	Status        string          `json:"status"`
	Commands      []CommandResult `json:"commands"`
	FailureReason string          `json:"failure_reason"`
}

type CommandResult struct {
	Command       string `json:"command"`
	Shell         string `json:"shell,omitempty"`
	ExitCode      int    `json:"exit_code"`
	StdoutSummary string `json:"stdout_summary"`
	StderrSummary string `json:"stderr_summary"`
	StartedAt     string `json:"started_at"`
	FinishedAt    string `json:"finished_at"`
	DurationMS    int64  `json:"duration_ms"`
}

func loadEnvFile(workdir string) []string {
	data, err := os.ReadFile(filepath.Join(workdir, ".env"))
	if err != nil {
		return nil
	}
	var vars []string
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		parts := strings.SplitN(line, "=", 2)
		if len(parts) == 2 {
			vars = append(vars, strings.TrimSpace(parts[0])+"="+strings.TrimSpace(parts[1]))
		}
	}
	return vars
}

func bootstrapEnvironment(ctx context.Context, workdir string) {
	if _, err := os.Stat(filepath.Join(workdir, "package.json")); err == nil {
		cmd := exec.CommandContext(ctx, "npm", "install", "--prefer-offline", "--no-audit", "--no-fund", "--no-progress")
		cmd.Dir = workdir
		cmd.Output()
	}
	if _, err := os.Stat(filepath.Join(workdir, "go.mod")); err == nil {
		cmd := exec.CommandContext(ctx, "go", "mod", "download")
		cmd.Dir = workdir
		cmd.Output()
	}
}

func Run(ctx context.Context, taskID, workdir string, commands []string) Result {
	result := Result{TaskID: taskID, Status: "pass"}
	bootstrapEnvironment(ctx, workdir)
	for _, command := range commands {
		command = strings.TrimSpace(command)
		if command == "" {
			continue
		}
		command = normalizeValidationCommand(command)
		cmdResult, blocked := runCommand(ctx, workdir, command)
		result.Commands = append(result.Commands, cmdResult)
		if blocked {
			result.Status = "blocked"
			result.FailureReason = fmt.Sprintf("command could not start: %s", command)
			return result
		}
		if cmdResult.ExitCode != 0 {
			result.Status = "fail"
			result.FailureReason = failureReasonForCommand(cmdResult)
			return result
		}
	}
	return result
}

func failureReasonForCommand(command CommandResult) string {
	reason := fmt.Sprintf("command failed: %s", command.Command)
	if output := strings.TrimSpace(command.StdoutSummary); output != "" {
		reason += "\nstdout:\n" + output
	}
	if output := strings.TrimSpace(command.StderrSummary); output != "" {
		reason += "\nstderr:\n" + output
	}
	return reason
}

func ValidationFeedback(result Result) string {
	if result.Status == "pass" {
		return ""
	}
	parts := []string{result.FailureReason}
	for i := len(result.Commands) - 1; i >= 0; i-- {
		command := result.Commands[i]
		if command.ExitCode == 0 {
			continue
		}
		if output := strings.TrimSpace(command.StdoutSummary); output != "" && !strings.Contains(result.FailureReason, output) {
			parts = append(parts, "Failed command stdout:\n"+output)
		}
		if output := strings.TrimSpace(command.StderrSummary); output != "" && !strings.Contains(result.FailureReason, output) {
			parts = append(parts, "Failed command stderr:\n"+output)
		}
		break
	}
	return strings.Join(parts, "\n\n")
}

func normalizeValidationCommand(command string) string {
	if !strings.Contains(command, `\s`) {
		return command
	}
	lowered := strings.ToLower(command)
	if !strings.Contains(lowered, "grep") || grepUsesPCRE(command) {
		return command
	}
	return strings.ReplaceAll(command, `\s`, `[[:space:]]`)
}

func grepUsesPCRE(command string) bool {
	for _, field := range strings.Fields(command) {
		if field == "-P" || strings.HasPrefix(field, "-") && strings.Contains(field, "P") {
			return true
		}
	}
	return false
}

func WriteJSON(path string, result Result) error {
	data, err := json.MarshalIndent(result, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal test result: %w", err)
	}
	data = append(data, '\n')
	if err := os.WriteFile(path, data, 0o644); err != nil {
		return fmt.Errorf("write test json: %w", err)
	}
	return nil
}

func WriteMarkdown(path string, result Result) error {
	var b strings.Builder
	fmt.Fprintf(&b, "# Test Result: %s\n\n", result.TaskID)
	fmt.Fprintf(&b, "Status: %s\n\n", result.Status)
	if result.FailureReason != "" {
		fmt.Fprintf(&b, "Failure reason: %s\n\n", result.FailureReason)
	}
	for _, command := range result.Commands {
		fmt.Fprintf(&b, "## `%s`\n\n", command.Command)
		fmt.Fprintf(&b, "Exit code: %d\n\n", command.ExitCode)
		fmt.Fprintf(&b, "Stdout:\n\n```text\n%s\n```\n\n", command.StdoutSummary)
		fmt.Fprintf(&b, "Stderr:\n\n```text\n%s\n```\n\n", command.StderrSummary)
	}
	if err := os.WriteFile(path, []byte(b.String()), 0o644); err != nil {
		return fmt.Errorf("write test markdown: %w", err)
	}
	return nil
}

func runCommand(ctx context.Context, workdir, command string) (CommandResult, bool) {
	started := time.Now()
	var cmd *exec.Cmd
	shell := "sh"
	if runtime.GOOS == "windows" {
		var err error
		cmd, shell, err = windowsValidationCommand(ctx, workdir, command)
		if err != nil {
			finished := time.Now()
			return CommandResult{
				Command:       command,
				Shell:         shell,
				ExitCode:      -1,
				StderrSummary: summarize(err.Error()),
				StartedAt:     started.Format(time.RFC3339Nano),
				FinishedAt:    finished.Format(time.RFC3339Nano),
				DurationMS:    finished.Sub(started).Milliseconds(),
			}, true
		}
	} else {
		cmd = exec.CommandContext(ctx, "sh", "-c", command)
		cmd.Dir = workdir
	}
	cmd.Env = append(os.Environ(), loadEnvFile(workdir)...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	finished := time.Now()
	result := CommandResult{
		Command:       command,
		Shell:         shell,
		ExitCode:      exitCode(err),
		StdoutSummary: summarize(stdout.String()),
		StderrSummary: summarize(stderr.String()),
		StartedAt:     started.Format(time.RFC3339Nano),
		FinishedAt:    finished.Format(time.RFC3339Nano),
		DurationMS:    finished.Sub(started).Milliseconds(),
	}
	if err != nil && result.ExitCode == -1 {
		result.StderrSummary = summarize(err.Error() + "\n" + stderr.String())
		return result, true
	}
	return result, false
}

func windowsValidationCommand(ctx context.Context, workdir, command string) (*exec.Cmd, string, error) {
	if looksWindowsShellInvocation(command) {
		cmd := exec.CommandContext(ctx, "cmd", "/S", "/C", command)
		cmd.Dir = workdir
		cmd.Env = append(os.Environ(), loadEnvFile(workdir)...)
		return cmd, "windows_shell", nil
	}
	if looksPowerShell(command) || !looksPOSIX(command) {
		cmd := exec.CommandContext(ctx, "powershell", "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass", "-Command", command)
		cmd.Dir = workdir
		cmd.Env = append(os.Environ(), loadEnvFile(workdir)...)
		return cmd, "powershell", nil
	}
	if _, err := exec.LookPath("wsl"); err != nil {
		return nil, "wsl", fmt.Errorf("validation command looks POSIX but wsl was not found: %w", err)
	}
	wslPath, err := wslPath(ctx, workdir)
	if err != nil {
		return nil, "wsl", err
	}
	cmd := exec.CommandContext(ctx, "wsl", "--cd", wslPath, "sh", "-lc", command)
	cmd.Env = append(os.Environ(), loadEnvFile(workdir)...)
	return cmd, "wsl", nil
}

func looksWindowsShellInvocation(command string) bool {
	fields := strings.Fields(strings.TrimSpace(command))
	if len(fields) == 0 {
		return false
	}
	first := strings.ToLower(fields[0])
	first = strings.Trim(first, `"'`)
	base := strings.TrimSuffix(filepath.Base(first), ".exe")
	switch base {
	case "cmd", "powershell", "pwsh":
		return true
	default:
		return false
	}
}

func looksPowerShell(command string) bool {
	for _, marker := range []string{"Test-Path", "Select-String", "Get-", "Set-", "New-Item", "Remove-Item", "Write-Output"} {
		if strings.Contains(command, marker) {
			return true
		}
	}
	return false
}

func looksPOSIX(command string) bool {
	trimmed := strings.TrimSpace(command)
	if strings.Contains(trimmed, " && ") || strings.Contains(trimmed, " || ") {
		return true
	}
	for _, prefix := range []string{"test ", "grep ", "sed ", "awk ", "[ "} {
		if strings.HasPrefix(trimmed, prefix) {
			return true
		}
	}
	return false
}

func wslPath(ctx context.Context, path string) (string, error) {
	if converted, ok := windowsPathToWSL(path); ok {
		return converted, nil
	}
	cmd := exec.CommandContext(ctx, "wsl", "wslpath", "-a", path)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("convert workdir to wsl path: %w: %s", err, stderr.String())
	}
	converted := strings.TrimSpace(string(out))
	if converted == "" {
		return "", fmt.Errorf("convert workdir to wsl path: empty result")
	}
	return converted, nil
}

func windowsPathToWSL(path string) (string, bool) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", false
	}
	volume := filepath.VolumeName(abs)
	if len(volume) < 2 || volume[1] != ':' {
		return "", false
	}
	drive := strings.ToLower(volume[:1])
	rest := strings.TrimPrefix(abs, volume)
	rest = filepath.ToSlash(rest)
	rest = strings.TrimPrefix(rest, "/")
	return "/mnt/" + drive + "/" + rest, true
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

func summarize(value string) string {
	value = strings.TrimSpace(value)
	if len(value) <= 4000 {
		return value
	}
	return value[:4000] + "\n... truncated ..."
}
