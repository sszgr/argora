package runner

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"strings"
	"time"

	"argora/internal/agents"
	argoragit "argora/internal/git"
	"argora/internal/guides"
	"argora/internal/registry"
	runpkg "argora/internal/run"
	"argora/internal/taskgraph"
	"argora/internal/tester"
	"argora/internal/trace"
)

const (
	ErrorStatusFailed  = "failed"
	ErrorStatusBlocked = "blocked"
)

var dependencyBootstrapCommand = exec.CommandContext

type TaskError struct {
	Status string
	Err    error
}

func (e *TaskError) Error() string {
	if e == nil || e.Err == nil {
		return ""
	}
	return e.Err.Error()
}

func (e *TaskError) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.Err
}

func FailedError(err error) error {
	if err == nil {
		return nil
	}
	return &TaskError{Status: ErrorStatusFailed, Err: err}
}

func BlockedError(err error) error {
	if err == nil {
		return nil
	}
	return &TaskError{Status: ErrorStatusBlocked, Err: err}
}

func ErrorStatus(err error) string {
	var taskErr *TaskError
	if errors.As(err, &taskErr) && taskErr.Status != "" {
		return taskErr.Status
	}
	return ErrorStatusFailed
}

type Options struct {
	Project        registry.Project
	Run            runpkg.Record
	Task           taskgraph.Task
	WorktreesDir   string
	BranchPrefix   string
	BaseRef        string
	AgentConfig    agents.WorkerConfig
	TaskTimeout    time.Duration
	Attempt        int
	ReviewFeedback string
}

type Result struct {
	Branch       string
	WorktreePath string
	ChangedFiles []string
	LatestCommit string
	TestResult   tester.Result
}

type BoundaryAmendment struct {
	ID                   string   `json:"id"`
	RunID                string   `json:"run_id"`
	TaskID               string   `json:"task_id"`
	Attempt              int      `json:"attempt"`
	Status               string   `json:"status"`
	RiskLevel            string   `json:"risk_level"`
	DecisionRequired     bool     `json:"decision_required"`
	RequestedFiles       []string `json:"requested_files"`
	Reason               string   `json:"reason"`
	Source               string   `json:"source"`
	SourceFailure        string   `json:"source_failure"`
	ExpectedRetryTarget  string   `json:"expected_retry_target"`
	AllowedFilesBefore   []string `json:"allowed_files_before"`
	ForbiddenFilesBefore []string `json:"forbidden_files_before"`
	CreatedAt            string   `json:"created_at"`
}

func RunTask(ctx context.Context, opts Options) (Result, error) {
	if opts.TaskTimeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, opts.TaskTimeout)
		defer cancel()
	}

	branch := argoragit.BranchName(opts.BranchPrefix, opts.Run.ID, opts.Task.ID)
	worktreePath := argoragit.WorktreePath(opts.WorktreesDir, opts.Project.ID, opts.Run.ID, opts.Task.ID)
	attempt := opts.Attempt
	if attempt < 1 {
		attempt = 1
	}
	if err := argoragit.RequireHeadCommit(ctx, opts.Project.RepoPath); err != nil {
		appendTaskEvent(opts.Run, opts.Task.ID, attempt, "task_blocked", "blocked", err.Error(), nil)
		return Result{}, BlockedError(err)
	}
	if err := argoragit.EnsureWorktreeFromRef(ctx, opts.Project.RepoPath, worktreePath, branch, opts.BaseRef); err != nil {
		appendTaskEvent(opts.Run, opts.Task.ID, attempt, "task_blocked", "blocked", err.Error(), nil)
		return Result{}, BlockedError(err)
	}
	lockFingerprint, err := prepareNPMDependencies(ctx, opts.Run, opts.Task.ID, attempt, worktreePath, "")
	if err != nil {
		appendTaskEvent(opts.Run, opts.Task.ID, attempt, "task_blocked", "blocked", err.Error(), nil)
		return Result{Branch: branch, WorktreePath: worktreePath}, BlockedError(err)
	}

	taskPath := filepath.Join(opts.Run.Path, "tasks", opts.Task.ID+".md")
	resultPath := filepath.Join(opts.Run.Path, "results", opts.Task.ID+"-result.md")
	testJSONPath := filepath.Join(opts.Run.Path, "tests", opts.Task.ID+"-test.json")
	testMarkdownPath := filepath.Join(opts.Run.Path, "tests", opts.Task.ID+"-test.md")
	for _, dir := range []string{filepath.Dir(taskPath), filepath.Dir(resultPath), filepath.Dir(testJSONPath)} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			appendTaskEvent(opts.Run, opts.Task.ID, attempt, "task_blocked", "blocked", err.Error(), nil)
			return Result{}, BlockedError(fmt.Errorf("create run output dir: %w", err))
		}
	}
	prompt := PromptWithFeedbackAndGuides(opts.Task, opts.ReviewFeedback, guides.BuildContext(opts.Project, "worker"))
	if err := os.WriteFile(taskPath, []byte(prompt), 0o644); err != nil {
		appendTaskEvent(opts.Run, opts.Task.ID, attempt, "task_blocked", "blocked", err.Error(), nil)
		return Result{}, BlockedError(fmt.Errorf("write task prompt: %w", err))
	}

	worker, err := agents.SelectWorker(opts.AgentConfig)
	if err != nil {
		writeBlockedTest(testJSONPath, testMarkdownPath, opts.Task.ID, fmt.Sprintf("agent failed: %v", err))
		appendTaskEvent(opts.Run, opts.Task.ID, attempt, "task_blocked", "blocked", err.Error(), taskArtifacts(taskPath, resultPath, testJSONPath, testMarkdownPath, "", worktreePath))
		return Result{Branch: branch, WorktreePath: worktreePath}, BlockedError(err)
	}
	appendTaskEvent(opts.Run, opts.Task.ID, attempt, "worker_started", "running", "", taskArtifacts(taskPath, resultPath, testJSONPath, testMarkdownPath, "", worktreePath))
	workerStarted := time.Now()
	invocationID := trace.NewInvocationID("worker", opts.Task.ID)
	processTrace := &agents.ProcessTrace{
		RunPath:      opts.Run.Path,
		RunID:        opts.Run.ID,
		InvocationID: invocationID,
		Role:         "worker",
		TaskID:       opts.Task.ID,
		Adapter:      workerAdapterName(opts.AgentConfig),
	}
	err = worker.RunWorker(ctx, agents.WorkerRequest{
		RepoRoot:     worktreePath,
		Prompt:       prompt,
		OutputPath:   resultPath,
		ProcessTrace: processTrace,
	})
	workerFinished := time.Now()
	workerStatus, workerSummary := trace.StatusAndSummary(err)
	if ctx.Err() != nil && err != nil {
		workerStatus = "blocked"
	}
	workerErrorLog := ""
	if err != nil {
		workerErrorLog, _ = trace.WriteTaskLog(opts.Run.Path, opts.Task.ID, attempt, "worker-error", err.Error())
	}
	invocationPath, _ := trace.WriteInvocation(opts.Run.Path, trace.Invocation{
		ID:             invocationID,
		Role:           "worker",
		TaskID:         opts.Task.ID,
		Adapter:        workerAdapterName(opts.AgentConfig),
		RepoRoot:       worktreePath,
		Command:        processTrace.Command,
		Args:           processTrace.Args,
		Sandbox:        processTrace.Sandbox,
		PermissionMode: processTrace.PermissionMode,
		PromptPath:     processTrace.PromptPath,
		OutputPath:     resultPath,
		StdoutLogPath:  processTrace.StdoutLogPath,
		StderrLogPath:  processTrace.StderrLogPath,
		StartedAt:      workerStarted.Format(time.RFC3339Nano),
		FinishedAt:     workerFinished.Format(time.RFC3339Nano),
		DurationMS:     workerFinished.Sub(workerStarted).Milliseconds(),
		Status:         workerStatus,
		ExitCode:       processTrace.ExitCode,
		FailureKind:    processTrace.FailureKind,
		ErrorSummary:   workerSummary,
		ErrorLogPath:   workerErrorLog,
		TokenUsage:     processTrace.TokenUsage,
	})
	workerArtifacts := taskArtifacts(taskPath, resultPath, testJSONPath, testMarkdownPath, invocationPath, worktreePath)
	if workerErrorLog != "" {
		workerArtifacts["error_log"] = workerErrorLog
	}
	appendTaskEvent(opts.Run, opts.Task.ID, attempt, "worker_finished", workerStatus, workerSummary, workerArtifacts)
	if err != nil {
		if ctx.Err() != nil {
			writeBlockedTest(testJSONPath, testMarkdownPath, opts.Task.ID, fmt.Sprintf("agent failed: %s", trace.Summarize(err.Error())))
			appendTaskEvent(opts.Run, opts.Task.ID, attempt, "task_blocked", "blocked", workerSummary, workerArtifacts)
			copyAttemptArtifacts(opts.Run.Path, opts.Task.ID, attempt, attemptArtifacts(taskPath, resultPath, testJSONPath, testMarkdownPath))
			return Result{Branch: branch, WorktreePath: worktreePath}, BlockedError(err)
		}
		writeFailedTest(testJSONPath, testMarkdownPath, opts.Task.ID, fmt.Sprintf("agent failed: %s", trace.Summarize(err.Error())))
		appendTaskEvent(opts.Run, opts.Task.ID, attempt, "task_failed", "failed", workerSummary, workerArtifacts)
		copyAttemptArtifacts(opts.Run.Path, opts.Task.ID, attempt, attemptArtifacts(taskPath, resultPath, testJSONPath, testMarkdownPath))
		return Result{Branch: branch, WorktreePath: worktreePath}, FailedError(err)
	}
	changedFiles, err := argoragit.ChangedFiles(ctx, worktreePath)
	if err != nil {
		writeBlockedTest(testJSONPath, testMarkdownPath, opts.Task.ID, err.Error())
		appendTaskEvent(opts.Run, opts.Task.ID, attempt, "task_blocked", "blocked", err.Error(), workerArtifacts)
		copyAttemptArtifacts(opts.Run.Path, opts.Task.ID, attempt, attemptArtifacts(taskPath, resultPath, testJSONPath, testMarkdownPath))
		return Result{Branch: branch, WorktreePath: worktreePath}, BlockedError(err)
	}
	changedFiles = filterDependencyArtifacts(changedFiles)
	if err := CheckBoundaries(changedFiles, opts.Task.AllowedFiles, opts.Task.ForbiddenFiles); err != nil {
		if amendment, amendmentArtifacts, amendmentErr := writeBoundaryAmendment(opts.Run, opts.Task, attempt, changedFiles, err.Error()); amendmentErr == nil {
			for key, value := range amendmentArtifacts {
				workerArtifacts[key] = value
			}
			appendTaskEvent(opts.Run, opts.Task.ID, attempt, "task_boundary_amendment_proposed", amendment.Status, amendment.Reason, amendmentArtifacts)
		} else {
			workerArtifacts["amendment_error"] = amendmentErr.Error()
		}
		writeBlockedTest(testJSONPath, testMarkdownPath, opts.Task.ID, err.Error())
		appendTaskEvent(opts.Run, opts.Task.ID, attempt, "task_blocked", "blocked", err.Error(), workerArtifacts)
		copyAttemptArtifacts(opts.Run.Path, opts.Task.ID, attempt, attemptArtifacts(taskPath, resultPath, testJSONPath, testMarkdownPath))
		return Result{Branch: branch, WorktreePath: worktreePath, ChangedFiles: changedFiles}, BlockedError(err)
	}
	if _, err := prepareNPMDependencies(ctx, opts.Run, opts.Task.ID, attempt, worktreePath, lockFingerprint); err != nil {
		appendTaskEvent(opts.Run, opts.Task.ID, attempt, "task_blocked", "blocked", err.Error(), workerArtifacts)
		copyAttemptArtifacts(opts.Run.Path, opts.Task.ID, attempt, attemptArtifacts(taskPath, resultPath, testJSONPath, testMarkdownPath))
		return Result{Branch: branch, WorktreePath: worktreePath, ChangedFiles: changedFiles}, BlockedError(err)
	}

	appendTaskEvent(opts.Run, opts.Task.ID, attempt, "validation_started", "running", "", workerArtifacts)
	testResult := tester.Run(ctx, opts.Task.ID, worktreePath, opts.Task.ValidationCommands)
	if err := tester.WriteJSON(testJSONPath, testResult); err != nil {
		appendTaskEvent(opts.Run, opts.Task.ID, attempt, "task_blocked", "blocked", err.Error(), workerArtifacts)
		return Result{}, BlockedError(err)
	}
	if err := tester.WriteMarkdown(testMarkdownPath, testResult); err != nil {
		appendTaskEvent(opts.Run, opts.Task.ID, attempt, "task_blocked", "blocked", err.Error(), workerArtifacts)
		return Result{}, BlockedError(err)
	}
	validationArtifacts := taskArtifacts(taskPath, resultPath, testJSONPath, testMarkdownPath, invocationPath, worktreePath)
	appendTaskEvent(opts.Run, opts.Task.ID, attempt, "validation_finished", testResult.Status, testResult.FailureReason, validationArtifacts)
	if testResult.Status != "pass" {
		err := fmt.Errorf("validation status is %s: %s", testResult.Status, testResult.FailureReason)
		if testResult.Status == "blocked" {
			appendTaskEvent(opts.Run, opts.Task.ID, attempt, "task_blocked", "blocked", err.Error(), validationArtifacts)
			copyAttemptArtifacts(opts.Run.Path, opts.Task.ID, attempt, attemptArtifacts(taskPath, resultPath, testJSONPath, testMarkdownPath))
			return Result{Branch: branch, WorktreePath: worktreePath, ChangedFiles: changedFiles, TestResult: testResult}, BlockedError(err)
		}
		appendTaskEvent(opts.Run, opts.Task.ID, attempt, "task_failed", "failed", err.Error(), validationArtifacts)
		copyAttemptArtifacts(opts.Run.Path, opts.Task.ID, attempt, attemptArtifacts(taskPath, resultPath, testJSONPath, testMarkdownPath))
		return Result{Branch: branch, WorktreePath: worktreePath, ChangedFiles: changedFiles, TestResult: testResult}, FailedError(err)
	}
	committed, err := argoragit.CommitAll(ctx, worktreePath, taskCommitMessage(opts.Task, changedFiles))
	if err != nil {
		writeBlockedTest(testJSONPath, testMarkdownPath, opts.Task.ID, err.Error())
		appendTaskEvent(opts.Run, opts.Task.ID, attempt, "task_blocked", "blocked", err.Error(), validationArtifacts)
		copyAttemptArtifacts(opts.Run.Path, opts.Task.ID, attempt, attemptArtifacts(taskPath, resultPath, testJSONPath, testMarkdownPath))
		return Result{Branch: branch, WorktreePath: worktreePath, ChangedFiles: changedFiles, TestResult: testResult}, BlockedError(err)
	}
	commitStatus := "skipped"
	if committed {
		commitStatus = "committed"
	}
	latestCommit, err := argoragit.HeadCommit(ctx, worktreePath)
	if err != nil {
		writeBlockedTest(testJSONPath, testMarkdownPath, opts.Task.ID, err.Error())
		appendTaskEvent(opts.Run, opts.Task.ID, attempt, "task_blocked", "blocked", err.Error(), validationArtifacts)
		copyAttemptArtifacts(opts.Run.Path, opts.Task.ID, attempt, attemptArtifacts(taskPath, resultPath, testJSONPath, testMarkdownPath))
		return Result{Branch: branch, WorktreePath: worktreePath, ChangedFiles: changedFiles, TestResult: testResult}, BlockedError(err)
	}
	appendTaskEvent(opts.Run, opts.Task.ID, attempt, "task_branch_commit", commitStatus, branch, validationArtifacts)
	copyAttemptArtifacts(opts.Run.Path, opts.Task.ID, attempt, attemptArtifacts(taskPath, resultPath, testJSONPath, testMarkdownPath))
	appendTaskEvent(opts.Run, opts.Task.ID, attempt, "task_completed", "completed", "", validationArtifacts)
	return Result{Branch: branch, WorktreePath: worktreePath, ChangedFiles: changedFiles, LatestCommit: latestCommit, TestResult: testResult}, nil
}

func prepareNPMDependencies(ctx context.Context, run runpkg.Record, taskID string, attempt int, worktreePath, previousFingerprint string) (string, error) {
	pkgPath := filepath.Join(worktreePath, "package.json")
	if _, err := os.Stat(pkgPath); os.IsNotExist(err) {
		return "", nil
	}
	lockPath := filepath.Join(worktreePath, "package-lock.json")
	data, lockErr := os.ReadFile(lockPath)
	hasLock := lockErr == nil
	if lockErr != nil && !os.IsNotExist(lockErr) {
		return "", fmt.Errorf("read package-lock.json: %w", lockErr)
	}
	var fingerprint string
	if hasLock {
		fingerprint = fmt.Sprintf("%x", sha256.Sum256(data))
	}
	nodeModulesPath := filepath.Join(worktreePath, "node_modules")
	_, nodeModulesErr := os.Stat(nodeModulesPath)
	if hasLock && previousFingerprint == fingerprint && nodeModulesErr == nil {
		return fingerprint, nil
	}

	installCmds := [][]string{{"install", "--ignore-scripts", "--include=dev", "--no-audit", "--no-fund", "--no-progress"}}
	if hasLock {
		installCmds = [][]string{
			{"ci", "--ignore-scripts", "--include=dev", "--no-audit", "--no-fund"},
			{"install", "--ignore-scripts", "--include=dev", "--no-audit", "--no-fund", "--no-progress"},
		}
	}

	artifacts := map[string]string{"worktree": worktreePath, "package_json": pkgPath}
	for _, installCmd := range installCmds {
		appendTaskEvent(run, taskID, attempt, "dependency_bootstrap_started", "running", "npm "+strings.Join(installCmd, " "), artifacts)
		cmd := dependencyBootstrapCommand(ctx, "npm", installCmd...)
		cmd.Dir = worktreePath
		var stdout, stderr bytes.Buffer
		cmd.Stdout = &stdout
		cmd.Stderr = &stderr
		err := cmd.Run()
		if err == nil {
			appendTaskEvent(run, taskID, attempt, "dependency_bootstrap_finished", "completed", "npm dependencies ready", artifacts)
			return fingerprint, nil
		}
		lastStderr := stderr.String()
		lastErr := err
		// If we have a fallback, try it.
		if len(installCmds) > 1 && installCmd[0] == "ci" {
			_ = os.Remove(filepath.Join(worktreePath, "package-lock.json"))
			continue
		}
		summary := trace.Summarize(strings.TrimSpace(lastStderr + "\n" + stdout.String()))
		if summary == "" {
			summary = lastErr.Error()
		}
		logPath, _ := trace.WriteTaskLog(run.Path, taskID, attempt, "dependency-bootstrap-error", lastStderr+"\n"+stdout.String())
		if logPath != "" {
			artifacts["error_log"] = logPath
		}
		appendTaskEvent(run, taskID, attempt, "dependency_bootstrap_finished", "blocked", summary, artifacts)
		return fingerprint, fmt.Errorf("prepare npm dependencies: %w: %s", lastErr, summary)
	}
	return fingerprint, nil
}

// BootstrapNPMDependencies prepares local npm dependencies for validation paths
// that run outside the normal worker attempt lifecycle, such as integration repair.
func BootstrapNPMDependencies(ctx context.Context, run runpkg.Record, taskID, worktreePath string) error {
	_, err := prepareNPMDependencies(ctx, run, taskID, 0, worktreePath, "")
	return err
}

func attemptArtifacts(taskPath, resultPath, testJSONPath, testMarkdownPath string) map[string]string {
	return map[string]string{
		"worker-result.md": resultPath,
		"validation.json":  testJSONPath,
		"validation.md":    testMarkdownPath,
		"task.md":          taskPath,
	}
}

func Prompt(task taskgraph.Task) string {
	return PromptWithFeedback(task, "")
}

func PromptWithFeedback(task taskgraph.Task, feedback string) string {
	return PromptWithFeedbackAndGuides(task, feedback, "")
}

func PromptWithFeedbackAndGuides(task taskgraph.Task, feedback, guideContext string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# Task %s: %s\n\n", task.ID, task.Title)
	if formatted := guides.FormatForPrompt(guideContext); formatted != "" {
		fmt.Fprintf(&b, "%s\n", formatted)
	}
	fmt.Fprintf(&b, "## Description\n\n%s\n\n", task.Description)
	writeList(&b, "Acceptance Criteria", task.AcceptanceCriteria)
	writeList(&b, "Validation Commands", task.ValidationCommands)
	writeList(&b, "Allowed Files", task.AllowedFiles)
	writeList(&b, "Forbidden Files", task.ForbiddenFiles)
	fmt.Fprintf(&b, "## Rules\n\n")
	fmt.Fprintf(&b, "- You are running inside the task worktree. Modify the repository files in this working directory to satisfy the task; do not merely describe the desired changes.\n")
	fmt.Fprintf(&b, "- Write a concise final summary to stdout or the requested result artifact only after the file changes are made.\n")
	fmt.Fprintf(&b, "- Make minimal targeted changes.\n")
	fmt.Fprintf(&b, "- Respect allowed_files and forbidden_files.\n")
	fmt.Fprintf(&b, "- Do not update long-term memory directly.\n")
	fmt.Fprintf(&b, "- If useful, include memory_update_suggestions in your final response.\n")
	fmt.Fprintf(&b, "- If another bounded task should be queued for a later agent, include a JSON object with follow_up_work; each item needs type, title, description, assigned_role, risk_level, allowed_files, acceptance_criteria, and validation_commands.\n")
	if strings.TrimSpace(feedback) != "" {
		fmt.Fprintf(&b, "\n## Prior Review Feedback\n\n%s\n", strings.TrimSpace(feedback))
	}
	return b.String()
}

func taskCommitMessage(task taskgraph.Task, changedFiles []string) string {
	return fmt.Sprintf("%s(%s): %s\n\nArgora-Task-ID: %s", taskCommitType(task, changedFiles), taskCommitScope(task, changedFiles), taskCommitSummary(task), task.ID)
}

func taskCommitType(task taskgraph.Task, changedFiles []string) string {
	joined := strings.ToLower(strings.Join([]string{task.Title, task.Description, task.AssignedAgent}, " "))
	if allChangedFilesMatch(changedFiles, isDocsPath) || containsAny(joined, "docs", "documentation", "readme") {
		return "docs"
	}
	if allChangedFilesMatch(changedFiles, isTestPath) || containsAny(joined, "test", "tests", "qa", "spec", "fixture") {
		return "test"
	}
	if containsAny(joined, "fix", "bug", "repair", "regression", "broken", "error") {
		return "fix"
	}
	if containsAny(joined, "refactor", "cleanup", "restructure") {
		return "refactor"
	}
	if containsAny(joined, "chore", "release", "build", "dependency", "dependencies", "config", "maintenance") {
		return "chore"
	}
	return "feat"
}

func taskCommitScope(task taskgraph.Task, changedFiles []string) string {
	scopes := map[string]bool{}
	for _, file := range changedFiles {
		if scope := scopeFromPath(file); scope != "" {
			scopes[scope] = true
		}
	}
	if len(scopes) == 1 {
		for scope := range scopes {
			return scope
		}
	}
	agent := strings.ToLower(task.AssignedAgent)
	switch {
	case strings.Contains(agent, "frontend"):
		return "web"
	case strings.Contains(agent, "backend"):
		return "backend"
	case strings.Contains(agent, "test"), strings.Contains(agent, "qa"):
		return "test"
	case strings.Contains(agent, "doc"):
		return "docs"
	}
	return "task"
}

func taskCommitSummary(task taskgraph.Task) string {
	summary := strings.TrimSpace(task.Title)
	if summary == "" {
		summary = strings.TrimSpace(task.Description)
	}
	if summary == "" {
		summary = "complete " + strings.TrimSpace(task.ID)
	}
	summary = strings.ReplaceAll(summary, "\r", " ")
	summary = strings.ReplaceAll(summary, "\n", " ")
	summary = strings.Join(strings.Fields(summary), " ")
	summary = strings.Trim(summary, ". ")
	if summary == "" {
		summary = "complete task"
	}
	if len(summary) > 72 {
		summary = strings.TrimSpace(summary[:72])
	}
	if summary != "" {
		summary = strings.ToLower(summary[:1]) + summary[1:]
	}
	return summary
}

func scopeFromPath(file string) string {
	normalized := filepath.ToSlash(strings.TrimSpace(file))
	parts := strings.Split(normalized, "/")
	if len(parts) == 0 || parts[0] == "" {
		return ""
	}
	if parts[0] == "internal" && len(parts) > 1 {
		return sanitizeCommitScope(parts[1])
	}
	if parts[0] == "cmd" {
		return "cli"
	}
	if parts[0] == "web" {
		return "web"
	}
	if parts[0] == "docs" || strings.EqualFold(filepath.Base(normalized), "README.md") {
		return "docs"
	}
	if strings.HasSuffix(normalized, "_test.go") || strings.Contains(normalized, ".test.") || strings.Contains(normalized, ".spec.") {
		return "test"
	}
	return sanitizeCommitScope(parts[0])
}

func sanitizeCommitScope(scope string) string {
	scope = strings.ToLower(strings.TrimSpace(scope))
	var b strings.Builder
	lastDash := false
	for _, r := range scope {
		switch {
		case r >= 'a' && r <= 'z' || r >= '0' && r <= '9':
			b.WriteRune(r)
			lastDash = false
		case !lastDash:
			b.WriteByte('-')
			lastDash = true
		}
	}
	return strings.Trim(b.String(), "-")
}

func allChangedFilesMatch(changedFiles []string, match func(string) bool) bool {
	if len(changedFiles) == 0 {
		return false
	}
	for _, file := range changedFiles {
		if !match(file) {
			return false
		}
	}
	return true
}

func isDocsPath(file string) bool {
	normalized := filepath.ToSlash(strings.TrimSpace(file))
	return strings.HasPrefix(normalized, "docs/") || strings.EqualFold(filepath.Base(normalized), "README.md") || strings.HasSuffix(strings.ToLower(normalized), ".md")
}

func isTestPath(file string) bool {
	normalized := strings.ToLower(filepath.ToSlash(strings.TrimSpace(file)))
	return strings.HasSuffix(normalized, "_test.go") || strings.Contains(normalized, ".test.") || strings.Contains(normalized, ".spec.") || strings.Contains(normalized, "/testdata/")
}

func containsAny(text string, needles ...string) bool {
	for _, needle := range needles {
		if strings.Contains(text, needle) {
			return true
		}
	}
	return false
}

func CheckBoundaries(changedFiles, allowed, forbidden []string) error {
	for _, file := range changedFiles {
		normalized := filepath.ToSlash(file)
		for _, pattern := range forbidden {
			if matchPattern(pattern, normalized) {
				return fmt.Errorf("changed forbidden file %q matching %q", normalized, pattern)
			}
		}
		if len(allowed) > 0 {
			ok := false
			for _, pattern := range allowed {
				if matchPattern(pattern, normalized) {
					ok = true
					break
				}
			}
			if !ok {
				return fmt.Errorf("changed file %q is not allowed", normalized)
			}
		}
	}
	return nil
}

func filterDependencyArtifacts(files []string) []string {
	out := make([]string, 0, len(files))
	for _, f := range files {
		normalized := filepath.ToSlash(f)
		if strings.HasPrefix(normalized, "node_modules/") || strings.Contains(normalized, "/node_modules/") {
			continue
		}
		if strings.HasSuffix(normalized, ".package-lock.json") || strings.HasSuffix(normalized, "package-lock.json") {
			continue
		}
		out = append(out, f)
	}
	return out
}

func boundaryAmendmentFiles(changedFiles, allowed, forbidden []string) []string {
	requested := []string{}
	seen := map[string]bool{}
	for _, file := range changedFiles {
		normalized := filepath.ToSlash(file)
		blocked := false
		for _, pattern := range forbidden {
			if matchPattern(pattern, normalized) {
				blocked = true
				break
			}
		}
		if !blocked && len(allowed) > 0 {
			allowedMatch := false
			for _, pattern := range allowed {
				if matchPattern(pattern, normalized) {
					allowedMatch = true
					break
				}
			}
			blocked = !allowedMatch
		}
		if blocked && !seen[normalized] {
			requested = append(requested, normalized)
			seen[normalized] = true
		}
	}
	return requested
}

func writeBoundaryAmendment(run runpkg.Record, task taskgraph.Task, attempt int, changedFiles []string, reason string) (BoundaryAmendment, map[string]string, error) {
	requested := boundaryAmendmentFiles(changedFiles, task.AllowedFiles, task.ForbiddenFiles)
	id := fmt.Sprintf("%s-attempt-%03d", task.ID, attempt)
	risk := strings.ToLower(strings.TrimSpace(task.RiskLevel))
	if risk == "" {
		risk = "medium"
	}
	amendment := BoundaryAmendment{
		ID:                   id,
		RunID:                run.ID,
		TaskID:               task.ID,
		Attempt:              attempt,
		Status:               amendmentStatus(risk),
		RiskLevel:            risk,
		DecisionRequired:     amendmentDecisionRequired(risk),
		RequestedFiles:       requested,
		Reason:               "Worker changed files outside the approved task boundary.",
		Source:               "boundary_check",
		SourceFailure:        reason,
		ExpectedRetryTarget:  task.ID,
		AllowedFilesBefore:   task.AllowedFiles,
		ForbiddenFilesBefore: task.ForbiddenFiles,
		CreatedAt:            time.Now().Format(time.RFC3339Nano),
	}
	dir := filepath.Join(run.Path, "task-graph-amendments")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return amendment, nil, err
	}
	jsonPath := filepath.Join(dir, id+".json")
	data, err := json.MarshalIndent(amendment, "", "  ")
	if err != nil {
		return amendment, nil, err
	}
	if err := os.WriteFile(jsonPath, append(data, '\n'), 0o644); err != nil {
		return amendment, nil, err
	}
	mdPath := filepath.Join(dir, id+".md")
	if err := os.WriteFile(mdPath, []byte(boundaryAmendmentMarkdown(amendment)), 0o644); err != nil {
		return amendment, nil, err
	}
	return amendment, map[string]string{
		"amendment":      jsonPath,
		"amendment_note": mdPath,
	}, nil
}

func amendmentStatus(risk string) string {
	if amendmentDecisionRequired(risk) {
		return "owner_decision_required"
	}
	return "queue_review_required"
}

func amendmentDecisionRequired(risk string) bool {
	switch strings.ToLower(strings.TrimSpace(risk)) {
	case "high", "critical":
		return true
	default:
		return false
	}
}

func boundaryAmendmentMarkdown(amendment BoundaryAmendment) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# Task Boundary Amendment\n\n")
	fmt.Fprintf(&b, "- Run: %s\n", amendment.RunID)
	fmt.Fprintf(&b, "- Task: %s\n", amendment.TaskID)
	fmt.Fprintf(&b, "- Attempt: %d\n", amendment.Attempt)
	fmt.Fprintf(&b, "- Status: %s\n", amendment.Status)
	fmt.Fprintf(&b, "- Risk: %s\n", amendment.RiskLevel)
	fmt.Fprintf(&b, "- Expected retry target: %s\n\n", amendment.ExpectedRetryTarget)
	fmt.Fprintf(&b, "## Reason\n\n%s\n\n", amendment.Reason)
	fmt.Fprintf(&b, "## Source Failure\n\n%s\n\n", amendment.SourceFailure)
	writeList(&b, "Requested Files", amendment.RequestedFiles)
	writeList(&b, "Allowed Files Before", amendment.AllowedFilesBefore)
	writeList(&b, "Forbidden Files Before", amendment.ForbiddenFilesBefore)
	return b.String()
}

func matchPattern(pattern, file string) bool {
	pattern = filepath.ToSlash(strings.TrimSpace(pattern))
	file = filepath.ToSlash(strings.TrimSpace(file))
	if pattern == "" {
		return false
	}
	if pattern == file {
		return true
	}
	if pattern == "*" || pattern == "**" {
		return true
	}
	if strings.HasSuffix(pattern, "/**") {
		return strings.HasPrefix(file, strings.TrimSuffix(pattern, "/**")+"/")
	}
	ok, err := path.Match(pattern, file)
	return err == nil && ok
}

func writeList(b *strings.Builder, title string, items []string) {
	fmt.Fprintf(b, "## %s\n\n", title)
	if len(items) == 0 {
		fmt.Fprintf(b, "- None\n\n")
		return
	}
	for _, item := range items {
		fmt.Fprintf(b, "- %s\n", item)
	}
	fmt.Fprintln(b)
}

func writeBlockedTest(jsonPath, markdownPath, taskID, reason string) {
	result := tester.Result{TaskID: taskID, Status: "blocked", FailureReason: reason}
	_ = tester.WriteJSON(jsonPath, result)
	_ = tester.WriteMarkdown(markdownPath, result)
}

func writeFailedTest(jsonPath, markdownPath, taskID, reason string) {
	result := tester.Result{TaskID: taskID, Status: "fail", FailureReason: reason}
	_ = tester.WriteJSON(jsonPath, result)
	_ = tester.WriteMarkdown(markdownPath, result)
}

func appendTaskEvent(run runpkg.Record, taskID string, attempt int, eventType, status, message string, artifacts map[string]string) {
	_ = trace.AppendEvent(run.Path, trace.Event{
		Type:          eventType,
		RunID:         run.ID,
		TaskID:        taskID,
		Attempt:       attempt,
		Status:        status,
		Message:       trace.Summarize(message),
		ArtifactPaths: artifacts,
	})
}

func copyAttemptArtifacts(runPath, taskID string, attempt int, artifacts map[string]string) {
	dir := filepath.Join(runPath, "attempts", taskID, fmt.Sprintf("%03d", attempt))
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return
	}
	for name, source := range artifacts {
		data, err := os.ReadFile(source)
		if err != nil {
			continue
		}
		_ = os.WriteFile(filepath.Join(dir, name), data, 0o644)
	}
}

func taskArtifacts(taskPath, resultPath, testJSONPath, testMarkdownPath, invocationPath, worktreePath string) map[string]string {
	artifacts := map[string]string{
		"task_prompt":   taskPath,
		"worker_result": resultPath,
		"test_json":     testJSONPath,
		"test_markdown": testMarkdownPath,
		"worktree":      worktreePath,
	}
	if invocationPath != "" {
		artifacts["agent_invocation"] = invocationPath
	}
	return artifacts
}

func workerAdapterName(cfg agents.WorkerConfig) string {
	name := strings.ToLower(strings.TrimSpace(cfg.DefaultAgent))
	if name == "" {
		return "codex"
	}
	return name
}
