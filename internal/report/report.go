package report

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"argora/internal/decisions"
	argoragit "argora/internal/git"
	"argora/internal/memory"
	"argora/internal/registry"
	"argora/internal/reviewer"
	runpkg "argora/internal/run"
	"argora/internal/scheduler"
	"argora/internal/taskgraph"
	"argora/internal/tester"
	"argora/internal/textfix"
	"argora/internal/trace"
)

type Options struct {
	Project           registry.Project
	ProjectMemoryPath string
	Run               runpkg.Record
	WorktreesDir      string
	BranchPrefix      string
	Now               time.Time
}

type Result struct {
	Path              string
	MemoryAdded       int
	MemoryWarnings    []string
	UnresolvedIssues  []string
	RecommendedAction string
}

type taskSummary struct {
	Task         taskgraph.Task
	Status       scheduler.TaskStatus
	Test         tester.Result
	Review       reviewer.Review
	HasStatus    bool
	HasTest      bool
	HasReview    bool
	Branch       string
	WorktreePath string
	ChangedFiles []string
	AttemptPaths []string
}

type tokenUsageSummary struct {
	Invocations  int
	InputTokens  int
	OutputTokens int
	TotalTokens  int
	Estimated    bool
	ByRole       map[string]trace.TokenUsage
}

type amendmentSummary struct {
	ID                  string   `json:"id"`
	TaskID              string   `json:"task_id"`
	Attempt             int      `json:"attempt"`
	Status              string   `json:"status"`
	RiskLevel           string   `json:"risk_level"`
	DecisionRequired    bool     `json:"decision_required"`
	RequestedFiles      []string `json:"requested_files"`
	Reason              string   `json:"reason"`
	SourceFailure       string   `json:"source_failure"`
	ExpectedRetryTarget string   `json:"expected_retry_target"`
}

type previewFeedbackSummary struct {
	ID            string `json:"id"`
	Root          string `json:"root"`
	Status        string `json:"status"`
	Message       string `json:"message"`
	DerivedWorkID string `json:"derived_work_id"`
	DecisionID    string `json:"decision_id"`
	CreatedAt     string `json:"created_at"`
}

func Generate(opts Options) (Result, error) {
	if opts.Now.IsZero() {
		opts.Now = time.Now()
	}
	graph, err := taskgraph.Load(opts.Run.TaskGraphPath)
	if err != nil {
		return Result{}, err
	}
	if err := taskgraph.Validate(graph, opts.Run.ID); err != nil {
		return Result{}, fmt.Errorf("invalid task graph: %w", err)
	}
	status, _ := loadRunStatus(filepath.Join(opts.Run.Path, "run-status.json"))
	tasks := loadTaskSummaries(opts, graph, status)
	unresolved := unresolvedIssues(tasks, status.Status)
	recommendation := recommendedAction(unresolved, opts.Run.Path)
	tokenUsage := aggregateTokenUsage(opts.Run.Path)

	suggestions, warnings := collectRunMemorySuggestions(opts.Run.Path, opts.Run.ID)
	_, added, err := memory.AddSuggestions(opts.ProjectMemoryPath, suggestions, opts.Now)
	if err != nil {
		return Result{}, err
	}

	reportPath := filepath.Join(opts.Run.Path, "final-report.md")
	content := render(RenderInput{
		Project:           opts.Project,
		Run:               opts.Run,
		SourceIdea:        sourceIdeaSummary(opts.Run),
		Integration:       integrationSummary(opts.Run.Path),
		Submit:            submitSummary(opts.Run.Path),
		Graph:             graph,
		Status:            status,
		Tasks:             tasks,
		Amendments:        loadAmendments(opts.Run.Path),
		PreviewFeedback:   loadPreviewFeedbackSummaries(opts.Run.Path),
		TokenUsage:        tokenUsage,
		UnresolvedIssues:  unresolved,
		RecommendedAction: recommendation,
		MemoryAdded:       added,
		MemoryWarnings:    warnings,
	})
	if err := os.WriteFile(reportPath, []byte(content), 0o644); err != nil {
		return Result{}, fmt.Errorf("write final report: %w", err)
	}
	return Result{
		Path:              reportPath,
		MemoryAdded:       added,
		MemoryWarnings:    warnings,
		UnresolvedIssues:  unresolved,
		RecommendedAction: recommendation,
	}, nil
}

func LatestRun(projectMemoryPath string) (runpkg.Record, error) {
	records, err := runpkg.List(projectMemoryPath)
	if err != nil {
		return runpkg.Record{}, err
	}
	if len(records) == 0 {
		return runpkg.Record{}, fmt.Errorf("no runs found")
	}
	return records[0], nil
}

type RenderInput struct {
	Project           registry.Project
	Run               runpkg.Record
	SourceIdea        string
	Integration       []string
	Submit            string
	Graph             taskgraph.Graph
	Status            scheduler.Status
	Tasks             []taskSummary
	Amendments        []amendmentSummary
	PreviewFeedback   []previewFeedbackSummary
	TokenUsage        tokenUsageSummary
	UnresolvedIssues  []string
	RecommendedAction string
	MemoryAdded       int
	MemoryWarnings    []string
}

func render(input RenderInput) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# Final Report: %s\n\n", input.Run.ID)
	fmt.Fprintf(&b, "Project: %s\n\n", input.Project.Name)
	fmt.Fprintf(&b, "Run status: %s\n\n", emptyDefault(input.Status.Status, "unknown"))
	fmt.Fprintf(&b, "Source idea: %s\n\n", emptyDefault(input.SourceIdea, "unknown"))
	writeSection(&b, "Original Idea", readOptional(input.Run.IdeaPath))
	writeSection(&b, "Approved Plan", readOptional(input.Run.ApprovedPath))

	fmt.Fprintf(&b, "## Tasks\n\n")
	fmt.Fprintf(&b, "| Task | Title | Status | Attempts | Validation | Review | Branch |\n")
	fmt.Fprintf(&b, "| --- | --- | --- | ---: | --- | --- | --- |\n")
	for _, task := range input.Tasks {
		fmt.Fprintf(&b, "| %s | %s | %s | %d | %s | %s | `%s` |\n",
			task.Task.ID,
			escapeTable(task.Task.Title),
			emptyDefault(task.Status.Status, "unknown"),
			task.Status.Attempts,
			emptyDefault(task.Test.Status, "missing"),
			reviewVerdict(task),
			task.Branch,
		)
	}
	fmt.Fprintln(&b)

	fmt.Fprintf(&b, "## Task Attempts\n\n")
	for _, task := range input.Tasks {
		fmt.Fprintf(&b, "### %s\n\n", task.Task.ID)
		if len(task.AttemptPaths) == 0 {
			fmt.Fprintf(&b, "- None recorded.\n\n")
			continue
		}
		for _, attempt := range task.AttemptPaths {
			fmt.Fprintf(&b, "- %s\n", attempt)
		}
		fmt.Fprintln(&b)
	}

	fmt.Fprintf(&b, "## Modified Files\n\n")
	for _, task := range input.Tasks {
		fmt.Fprintf(&b, "### %s\n\n", task.Task.ID)
		if len(task.ChangedFiles) == 0 {
			fmt.Fprintf(&b, "- None detected or worktree unavailable.\n\n")
			continue
		}
		for _, file := range task.ChangedFiles {
			fmt.Fprintf(&b, "- %s\n", file)
		}
		fmt.Fprintln(&b)
	}

	writeIssues(&b, "Unresolved Issues", input.UnresolvedIssues)
	writeIssues(&b, "Risks", risks(input.Tasks))
	writeAmendments(&b, input.Amendments)
	writePreviewFeedback(&b, input.PreviewFeedback)
	writeTokenUsage(&b, input.TokenUsage)

	fmt.Fprintf(&b, "## Integration\n\n")
	if len(input.Integration) == 0 {
		fmt.Fprintf(&b, "- Missing integration report\n\n")
	} else {
		for _, line := range input.Integration {
			fmt.Fprintf(&b, "- %s\n", line)
		}
		fmt.Fprintln(&b)
	}
	fmt.Fprintf(&b, "## Submit\n\n%s\n\n", emptyDefault(input.Submit, "not_submitted"))

	fmt.Fprintf(&b, "## Recommended Next Action\n\n%s\n\n", input.RecommendedAction)
	fmt.Fprintf(&b, "## Memory Suggestions\n\n")
	fmt.Fprintf(&b, "Added pending suggestions: %d\n\n", input.MemoryAdded)
	if len(input.MemoryWarnings) > 0 {
		fmt.Fprintf(&b, "Warnings:\n\n")
		for _, warning := range input.MemoryWarnings {
			fmt.Fprintf(&b, "- %s\n", warning)
		}
		fmt.Fprintln(&b)
	}
	return b.String()
}

func sourceIdeaSummary(record runpkg.Record) string {
	source, err := runpkg.LoadSourceIdea(record)
	if err != nil {
		return "unknown"
	}
	if source.Type == "saved" {
		return fmt.Sprintf("saved id=%s revision=%s title=%s", source.IdeaID, source.Revision, source.Title)
	}
	return "inline"
}

func integrationSummary(runPath string) []string {
	text := readOptional(filepath.Join(runPath, "integration-report.md"))
	var out []string
	for _, prefix := range []string{"Readiness:", "Final branch:", "Final worktree:"} {
		if line := firstLineWithPrefix(text, prefix); line != "" {
			out = append(out, line)
		}
	}
	return out
}

func submitSummary(runPath string) string {
	event, ok := latestTraceEvent(runPath, "submit_finished")
	if !ok {
		return "not_submitted"
	}
	if event.Message != "" {
		return fmt.Sprintf("%s %s", event.Status, event.Message)
	}
	return event.Status
}

func loadRunStatus(path string) (scheduler.Status, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return scheduler.Status{}, err
	}
	var status scheduler.Status
	if err := json.Unmarshal(data, &status); err != nil {
		return scheduler.Status{}, fmt.Errorf("parse run status: %w", err)
	}
	return status, nil
}

func loadTaskSummaries(opts Options, graph taskgraph.Graph, status scheduler.Status) []taskSummary {
	statusByID := map[string]scheduler.TaskStatus{}
	for _, taskStatus := range status.Tasks {
		statusByID[taskStatus.ID] = taskStatus
	}
	integrationFiles := integrationChangedFiles(opts.Run.Path)
	summaries := make([]taskSummary, 0, len(graph.Tasks))
	for _, task := range graph.Tasks {
		summary := taskSummary{
			Task:         task,
			Branch:       argoragit.BranchName(opts.BranchPrefix, opts.Run.ID, task.ID),
			WorktreePath: argoragit.WorktreePath(opts.WorktreesDir, opts.Project.ID, opts.Run.ID, task.ID),
		}
		if taskStatus, ok := statusByID[task.ID]; ok {
			summary.Status = taskStatus
			summary.HasStatus = true
		}
		if testResult, err := loadTest(filepath.Join(opts.Run.Path, "tests", task.ID+"-test.json")); err == nil {
			summary.Test = testResult
			summary.HasTest = true
		}
		if reviewResult, err := reviewer.Load(filepath.Join(opts.Run.Path, "reviews", task.ID+"-review.json")); err == nil {
			summary.Review = reviewResult
			summary.HasReview = true
		}
		summary.ChangedFiles = integrationFiles[task.ID]
		if len(summary.ChangedFiles) == 0 {
			if files, err := argoragit.ChangedFiles(context.Background(), summary.WorktreePath); err == nil {
				summary.ChangedFiles = files
			}
		}
		if len(summary.ChangedFiles) == 0 {
			if files, err := argoragit.BranchChangedFiles(context.Background(), opts.Project.RepoPath, summary.Branch); err == nil {
				summary.ChangedFiles = files
			}
		}
		if len(summary.ChangedFiles) == 0 {
			files := task.AllowedFiles
			for _, file := range files {
				file = strings.TrimSpace(file)
				if file != "" {
					summary.ChangedFiles = append(summary.ChangedFiles, filepath.ToSlash(file))
				}
			}
		}
		if len(summary.ChangedFiles) == 0 {
			if files, err := argoragit.ChangedFiles(context.Background(), summary.WorktreePath); err == nil {
				summary.ChangedFiles = files
			}
		}
		summary.AttemptPaths = taskAttemptPaths(opts.Run.Path, task.ID)
		summaries = append(summaries, summary)
	}
	return summaries
}

func aggregateTokenUsage(runPath string) tokenUsageSummary {
	summary := tokenUsageSummary{ByRole: map[string]trace.TokenUsage{}}
	matches, _ := filepath.Glob(filepath.Join(trace.AgentLogsPath(runPath), "*.json"))
	sort.Strings(matches)
	for _, path := range matches {
		data, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		var invocation trace.Invocation
		if err := json.Unmarshal(data, &invocation); err != nil || invocation.TokenUsage == nil {
			continue
		}
		usage := invocation.TokenUsage
		summary.Invocations++
		summary.InputTokens += usage.InputTokens
		summary.OutputTokens += usage.OutputTokens
		summary.TotalTokens += usage.TotalTokens
		if usage.Estimated {
			summary.Estimated = true
		}
		role := emptyDefault(invocation.Role, "unknown")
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

func taskAttemptPaths(runPath, taskID string) []string {
	matches, _ := filepath.Glob(filepath.Join(runPath, "attempts", taskID, "*"))
	sort.Strings(matches)
	return matches
}

func loadTest(path string) (tester.Result, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return tester.Result{}, err
	}
	var result tester.Result
	if err := json.Unmarshal(data, &result); err != nil {
		return tester.Result{}, err
	}
	return result, nil
}

func collectRunMemorySuggestions(runPath, runID string) ([]memory.Suggestion, []string) {
	var all []memory.Suggestion
	var warnings []string
	for _, pattern := range []string{
		filepath.Join(runPath, "results", "*.md"),
		filepath.Join(runPath, "reviews", "*.json"),
		filepath.Join(runPath, "reviews", "*.md"),
		filepath.Join(runPath, "final-report.md"),
	} {
		matches, _ := filepath.Glob(pattern)
		sort.Strings(matches)
		for _, path := range matches {
			data, err := os.ReadFile(path)
			if err != nil {
				continue
			}
			sourceAgent := "worker"
			if strings.Contains(filepath.ToSlash(path), "/reviews/") {
				sourceAgent = "reviewer"
			}
			if filepath.Base(path) == "final-report.md" {
				sourceAgent = "report"
			}
			suggestions, fileWarnings := memory.ExtractSuggestions(string(data), runID, sourceAgent)
			all = append(all, suggestions...)
			for _, warning := range fileWarnings {
				warnings = append(warnings, fmt.Sprintf("%s: %s", filepath.Base(path), warning))
			}
		}
	}
	return all, warnings
}

func unresolvedIssues(tasks []taskSummary, runStatus string) []string {
	var issues []string
	if runStatus != "" && runStatus != scheduler.RunCompleted {
		issues = append(issues, fmt.Sprintf("run status is %s", runStatus))
	}
	for _, task := range tasks {
		if task.Status.Status == scheduler.TaskFailed || task.Status.Status == scheduler.TaskBlocked {
			issues = append(issues, fmt.Sprintf("%s is %s: %s", task.Task.ID, task.Status.Status, task.Status.Error))
		}
		if !task.HasTest {
			issues = append(issues, fmt.Sprintf("%s is missing validation output", task.Task.ID))
		} else if task.Test.Status != "pass" {
			issues = append(issues, fmt.Sprintf("%s validation is %s: %s", task.Task.ID, task.Test.Status, task.Test.FailureReason))
		}
		if !task.HasReview {
			issues = append(issues, fmt.Sprintf("%s is missing review output", task.Task.ID))
		} else if task.Review.Verdict == "needs_changes" || task.Review.Verdict == "fail" {
			issues = append(issues, fmt.Sprintf("%s review verdict is %s: %s", task.Task.ID, task.Review.Verdict, task.Review.Summary))
		}
	}
	return issues
}

func recommendedAction(issues []string, runPath string) string {
	if len(issues) == 0 {
		if submit := submitSummary(runPath); submit != "not_submitted" {
			return "Submit is complete. Inspect the submit commit and final report before starting another approved run."
		}
		if decision, ok, err := decisions.FindResolvedChoice(runPath, decisions.TypeFinalSubmit); err == nil && ok && decision.ResolvedChoice == "submit" {
			return "Final submit is approved. Run `argora submit <run-id>` to merge the final branch into the current branch."
		}
		if strings.Contains(readOptional(filepath.Join(runPath, "integration-report.md")), "Readiness: ready") {
			return "Review the final worktree, then resolve `final-submit` and run `argora submit <run-id>` if the owner approves."
		}
		return "Run `argora integrate <run-id>` to prepare the final branch and final-submit decision."
	}
	return "Resolve unresolved issues before integration. Missing reviews should be generated with `argora review <run-id> --task <task-id>`."
}

func risks(tasks []taskSummary) []string {
	var out []string
	for _, task := range tasks {
		if task.Task.RiskLevel != "low" {
			out = append(out, fmt.Sprintf("%s risk level is %s", task.Task.ID, task.Task.RiskLevel))
		}
		if task.HasReview {
			out = append(out, task.Review.BlockingIssues...)
			out = append(out, task.Review.SecurityConcerns...)
			out = append(out, task.Review.TestConcerns...)
		}
	}
	return out
}

func reviewVerdict(task taskSummary) string {
	if !task.HasReview {
		return "missing"
	}
	return task.Review.Verdict
}

func writeSection(b *strings.Builder, title, content string) {
	fmt.Fprintf(b, "## %s\n\n", title)
	content = strings.TrimSpace(content)
	if content == "" {
		content = "(missing)"
	}
	fmt.Fprintf(b, "%s\n\n", content)
}

func writeIssues(b *strings.Builder, title string, issues []string) {
	fmt.Fprintf(b, "## %s\n\n", title)
	if len(issues) == 0 {
		fmt.Fprintf(b, "- None\n\n")
		return
	}
	for _, issue := range issues {
		if strings.TrimSpace(issue) != "" {
			fmt.Fprintf(b, "- %s\n", issue)
		}
	}
	fmt.Fprintln(b)
}

func writeAmendments(b *strings.Builder, amendments []amendmentSummary) {
	fmt.Fprintf(b, "## Task Graph Amendments\n\n")
	if len(amendments) == 0 {
		fmt.Fprintf(b, "- None recorded.\n\n")
		return
	}
	fmt.Fprintf(b, "| Amendment | Task | Status | Risk | Requested Files | Reason |\n")
	fmt.Fprintf(b, "| --- | --- | --- | --- | --- | --- |\n")
	for _, amendment := range amendments {
		reason := amendment.Reason
		if strings.TrimSpace(reason) == "" {
			reason = amendment.SourceFailure
		}
		fmt.Fprintf(b, "| %s | %s | %s | %s | %s | %s |\n",
			escapeTable(amendment.ID),
			escapeTable(amendment.TaskID),
			escapeTable(amendment.Status),
			escapeTable(amendment.RiskLevel),
			escapeTable(strings.Join(amendment.RequestedFiles, ", ")),
			escapeTable(reason),
		)
	}
	fmt.Fprintln(b)
}

func loadAmendments(runPath string) []amendmentSummary {
	matches, _ := filepath.Glob(filepath.Join(runPath, "task-graph-amendments", "*.json"))
	sort.Strings(matches)
	out := []amendmentSummary{}
	for _, path := range matches {
		data, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		var amendment amendmentSummary
		if json.Unmarshal(data, &amendment) != nil {
			continue
		}
		out = append(out, amendment)
	}
	return out
}

func writePreviewFeedback(b *strings.Builder, feedback []previewFeedbackSummary) {
	fmt.Fprintf(b, "## Preview Feedback\n\n")
	if len(feedback) == 0 {
		fmt.Fprintf(b, "- None recorded.\n\n")
		return
	}
	fmt.Fprintf(b, "| Feedback | Root | Status | Derived Work | Decision | Message |\n")
	fmt.Fprintf(b, "| --- | --- | --- | --- | --- | --- |\n")
	for _, item := range feedback {
		fmt.Fprintf(b, "| %s | %s | %s | %s | %s | %s |\n",
			escapeTable(item.ID),
			escapeTable(item.Root),
			escapeTable(item.Status),
			escapeTable(item.DerivedWorkID),
			escapeTable(item.DecisionID),
			escapeTable(item.Message),
		)
	}
	fmt.Fprintln(b)
}

func loadPreviewFeedbackSummaries(runPath string) []previewFeedbackSummary {
	matches, _ := filepath.Glob(filepath.Join(runPath, "preview-feedback", "*.json"))
	sort.Strings(matches)
	out := []previewFeedbackSummary{}
	for _, path := range matches {
		data, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		var item previewFeedbackSummary
		if json.Unmarshal(data, &item) != nil {
			continue
		}
		out = append(out, item)
	}
	return out
}

func writeTokenUsage(b *strings.Builder, usage tokenUsageSummary) {
	fmt.Fprintf(b, "## Token Usage\n\n")
	if usage.Invocations == 0 {
		fmt.Fprintf(b, "- None recorded\n\n")
		return
	}
	fmt.Fprintf(b, "Recorded invocations: %d\n\n", usage.Invocations)
	fmt.Fprintf(b, "| Scope | Input | Output | Total | Estimated |\n")
	fmt.Fprintf(b, "| --- | ---: | ---: | ---: | --- |\n")
	fmt.Fprintf(b, "| All agents | %d | %d | %d | %s |\n", usage.InputTokens, usage.OutputTokens, usage.TotalTokens, yesNo(usage.Estimated))
	roles := make([]string, 0, len(usage.ByRole))
	for role := range usage.ByRole {
		roles = append(roles, role)
	}
	sort.Strings(roles)
	for _, role := range roles {
		roleUsage := usage.ByRole[role]
		fmt.Fprintf(b, "| %s | %d | %d | %d | %s |\n", escapeTable(role), roleUsage.InputTokens, roleUsage.OutputTokens, roleUsage.TotalTokens, yesNo(roleUsage.Estimated))
	}
	fmt.Fprintln(b)
}

func readOptional(path string) string {
	data, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	return textfix.RepairLikelyUTF8AsGBK(string(data))
}

func integrationChangedFiles(runPath string) map[string][]string {
	text := readOptional(filepath.Join(runPath, "integration-report.md"))
	out := map[string][]string{}
	currentTask := ""
	inChangedFiles := false
	for _, line := range strings.Split(text, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "## Changed Files" {
			inChangedFiles = true
			currentTask = ""
			continue
		}
		if !inChangedFiles {
			continue
		}
		if strings.HasPrefix(trimmed, "## ") {
			break
		}
		if strings.HasPrefix(trimmed, "### ") {
			currentTask = strings.TrimSpace(strings.TrimPrefix(trimmed, "### "))
			continue
		}
		if currentTask != "" && strings.HasPrefix(trimmed, "- ") {
			file := strings.TrimSpace(strings.TrimPrefix(trimmed, "- "))
			if file != "" && !strings.EqualFold(file, "None") {
				out[currentTask] = append(out[currentTask], file)
			}
		}
	}
	return out
}

func firstLineWithPrefix(text, prefix string) string {
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, prefix) {
			return line
		}
	}
	return ""
}

func latestTraceEvent(runPath, eventType string) (trace.Event, bool) {
	data, err := os.ReadFile(trace.EventsPath(runPath))
	if err != nil {
		return trace.Event{}, false
	}
	var latest trace.Event
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		var event trace.Event
		if err := json.Unmarshal([]byte(line), &event); err != nil {
			continue
		}
		if event.Type == eventType {
			latest = event
		}
	}
	return latest, latest.Type != ""
}

func emptyDefault(value, fallback string) string {
	if strings.TrimSpace(value) == "" {
		return fallback
	}
	return strings.TrimSpace(value)
}

func yesNo(value bool) string {
	if value {
		return "yes"
	}
	return "no"
}

func escapeTable(value string) string {
	return strings.ReplaceAll(value, "|", "\\|")
}
