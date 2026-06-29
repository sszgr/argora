package taskgraph

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
)

type Graph struct {
	RunID string `json:"run_id"`
	Tasks []Task `json:"tasks"`
}

type Task struct {
	ID                 string   `json:"id"`
	Title              string   `json:"title"`
	Description        string   `json:"description"`
	AssignedAgent      string   `json:"assigned_agent"`
	Dependencies       []string `json:"dependencies"`
	AllowedFiles       []string `json:"allowed_files"`
	ForbiddenFiles     []string `json:"forbidden_files"`
	AcceptanceCriteria []string `json:"acceptance_criteria"`
	ValidationCommands []string `json:"validation_commands"`
	RiskLevel          string   `json:"risk_level"`
}

type ValidationCommandLint struct {
	Command   string   `json:"command"`
	OK        bool     `json:"ok"`
	Severity  string   `json:"severity"`
	Code      string   `json:"code,omitempty"`
	Message   string   `json:"message"`
	ShellHint string   `json:"shell_hint"`
	Portable  bool     `json:"portable"`
	Warnings  []string `json:"warnings,omitempty"`
}

func Load(path string) (Graph, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return Graph{}, fmt.Errorf("read task graph: %w", err)
	}
	var graph Graph
	if err := json.Unmarshal(data, &graph); err != nil {
		return Graph{}, fmt.Errorf("parse task graph: %w", err)
	}
	return graph, nil
}

func Save(path string, graph Graph) error {
	data, err := json.MarshalIndent(graph, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal task graph: %w", err)
	}
	data = append(data, '\n')
	if err := os.WriteFile(path, data, 0o644); err != nil {
		return fmt.Errorf("write task graph: %w", err)
	}
	return nil
}

func Validate(graph Graph, expectedRunID string) error {
	if strings.TrimSpace(graph.RunID) != expectedRunID {
		return fmt.Errorf("task graph run_id %q does not match expected run %q", graph.RunID, expectedRunID)
	}
	if len(graph.Tasks) == 0 {
		return fmt.Errorf("task graph must contain at least one task")
	}
	ids := make(map[string]struct{}, len(graph.Tasks))
	for i, task := range graph.Tasks {
		if strings.TrimSpace(task.ID) == "" {
			return fmt.Errorf("task %d has empty id", i)
		}
		if _, exists := ids[task.ID]; exists {
			return fmt.Errorf("duplicate task id %q", task.ID)
		}
		ids[task.ID] = struct{}{}
		if strings.TrimSpace(task.Title) == "" {
			return fmt.Errorf("task %q has empty title", task.ID)
		}
		if strings.TrimSpace(task.Description) == "" {
			return fmt.Errorf("task %q has empty description", task.ID)
		}
		if strings.TrimSpace(task.AssignedAgent) == "" {
			return fmt.Errorf("task %q has empty assigned_agent", task.ID)
		}
		if len(nonEmpty(task.AcceptanceCriteria)) == 0 {
			return fmt.Errorf("task %q must include acceptance_criteria", task.ID)
		}
		if len(nonEmpty(task.ValidationCommands)) == 0 {
			return fmt.Errorf("task %q must include validation_commands", task.ID)
		}
		for _, command := range nonEmpty(task.ValidationCommands) {
			if err := ValidateValidationCommand(command); err != nil {
				return fmt.Errorf("task %q has invalid validation command %q: %w", task.ID, command, err)
			}
		}
		if err := validateFileBoundaries(task); err != nil {
			return err
		}
		switch task.RiskLevel {
		case "low", "medium", "high":
		default:
			return fmt.Errorf("task %q has invalid risk_level %q", task.ID, task.RiskLevel)
		}
	}
	for _, task := range graph.Tasks {
		for _, dep := range task.Dependencies {
			dep = strings.TrimSpace(dep)
			if dep == "" {
				continue
			}
			if dep == task.ID {
				return fmt.Errorf("task %q depends on itself", task.ID)
			}
			if _, exists := ids[dep]; !exists {
				return fmt.Errorf("task %q depends on unknown task %q", task.ID, dep)
			}
		}
	}
	return nil
}

func ValidateValidationCommand(command string) error {
	result := LintValidationCommand(command)
	if result.OK {
		return nil
	}
	return fmt.Errorf("%s", result.Message)
}

func LintValidationCommand(command string) ValidationCommandLint {
	command = strings.TrimSpace(command)
	result := ValidationCommandLint{
		Command:   command,
		OK:        true,
		Severity:  "ok",
		Message:   "validation command looks acceptable",
		ShellHint: inferValidationShell(command),
		Portable:  inferValidationPortable(command),
	}
	if command == "" {
		return validationCommandError(result, "empty_command", "command is empty")
	}
	lowered := strings.ToLower(command)
	for _, forbidden := range []string{"git push", "git reset --hard", "rm -rf /", "remove-item -recurse -force /", "format "} {
		if strings.Contains(lowered, forbidden) {
			return validationCommandError(result, "dangerous_fragment", fmt.Sprintf("dangerous command fragment %q", forbidden))
		}
	}
	if strings.Count(command, "`")%2 != 0 || strings.Count(command, `"`)%2 != 0 || strings.Count(command, "'")%2 != 0 {
		return validationCommandError(result, "unbalanced_quoting", "unbalanced shell quoting")
	}
	if strings.Contains(lowered, "powershell") && strings.Contains(command, "\n") {
		return validationCommandError(result, "multiline_powershell", "multi-line powershell validation commands are not supported; use a script or short explicit command")
	}
	if strings.HasPrefix(lowered, "powershell") || strings.HasPrefix(lowered, "pwsh") {
		if !strings.Contains(lowered, "-command") && !strings.Contains(lowered, "-file") {
			return validationCommandError(result, "powershell_missing_mode", "explicit powershell command must use -Command or -File")
		}
	}
	if strings.Contains(command, "! grep") || strings.HasPrefix(strings.TrimSpace(command), "! ") {
		result.Severity = "warning"
		result.Code = "fragile_shell_negation"
		result.Message = "validation command uses shell negation; prefer a positive check or an explicit script"
		result.Warnings = append(result.Warnings, result.Message)
	}
	if strings.HasPrefix(lowered, "npx ") {
		result.Severity = "warning"
		result.Code = firstNonEmpty(result.Code, "npx_may_download")
		warning := "bare npx may download a different tool version; prefer a repository script or npm exec --no -- <tool>"
		result.Message = warning
		result.Warnings = append(result.Warnings, warning)
	}
	if strings.Contains(lowered, "playwright install") && strings.Contains(lowered, "--with-deps") {
		return validationCommandError(result, "system_dependency_install", "validation commands must not install system packages; provision browser dependencies in the runtime or test environment")
	}
	if result.ShellHint == "powershell" && strings.Count(command, `"`) > 2 {
		result.Severity = "warning"
		result.Code = firstNonEmpty(result.Code, "complex_powershell_quoting")
		warning := "PowerShell command has nested quoting; prefer a short command or a script file"
		result.Message = warning
		result.Warnings = append(result.Warnings, warning)
	}
	return result
}

func LintValidationCommands(commands []string) []ValidationCommandLint {
	results := make([]ValidationCommandLint, 0, len(commands))
	for _, command := range commands {
		results = append(results, LintValidationCommand(command))
	}
	return results
}

func validationCommandError(result ValidationCommandLint, code, message string) ValidationCommandLint {
	result.OK = false
	result.Severity = "error"
	result.Code = code
	result.Message = message
	return result
}

func inferValidationShell(command string) string {
	trimmed := strings.ToLower(strings.TrimSpace(command))
	fields := strings.Fields(trimmed)
	if len(fields) > 0 {
		first := strings.Trim(fields[0], `"'`)
		switch {
		case first == "cmd" || first == "cmd.exe":
			return "windows_shell"
		case first == "powershell" || first == "powershell.exe" || first == "pwsh" || first == "pwsh.exe":
			return "powershell"
		}
	}
	if strings.Contains(trimmed, "test-path") || strings.Contains(trimmed, "select-string") || strings.Contains(trimmed, "get-") {
		return "powershell"
	}
	if strings.HasPrefix(trimmed, "grep ") || strings.HasPrefix(trimmed, "! grep ") || strings.HasPrefix(trimmed, "test ") || strings.HasPrefix(trimmed, "sed ") || strings.HasPrefix(trimmed, "awk ") || strings.Contains(trimmed, " && ") || strings.Contains(trimmed, " || ") {
		return "posix"
	}
	return "default_shell"
}

func inferValidationPortable(command string) bool {
	switch inferValidationShell(command) {
	case "powershell", "windows_shell":
		return false
	default:
		return true
	}
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return strings.TrimSpace(value)
		}
	}
	return ""
}

func FindTask(graph Graph, id string) (Task, bool) {
	for _, task := range graph.Tasks {
		if task.ID == id {
			return task, true
		}
	}
	return Task{}, false
}

func nonEmpty(values []string) []string {
	var out []string
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			out = append(out, value)
		}
	}
	return out
}

func validateFileBoundaries(task Task) error {
	allowed := normalizedSet(task.AllowedFiles)
	for _, item := range task.ForbiddenFiles {
		pattern := normalizePath(item)
		if pattern == "" {
			continue
		}
		if strings.HasPrefix(pattern, "!") {
			return fmt.Errorf("task %q forbidden_files entry %q uses unsupported negation", task.ID, item)
		}
		if len(allowed) > 0 && pattern == "*" {
			return fmt.Errorf("task %q forbidden_files entry %q conflicts with allowed_files", task.ID, item)
		}
		if _, exists := allowed[pattern]; exists {
			return fmt.Errorf("task %q forbids allowed file %q", task.ID, pattern)
		}
	}
	return nil
}

func normalizedSet(values []string) map[string]struct{} {
	out := map[string]struct{}{}
	for _, value := range values {
		value = normalizePath(value)
		if value != "" {
			out[value] = struct{}{}
		}
	}
	return out
}

func normalizePath(value string) string {
	return strings.Trim(strings.ReplaceAll(strings.TrimSpace(value), "\\", "/"), "/")
}
