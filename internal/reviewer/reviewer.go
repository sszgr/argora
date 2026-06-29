package reviewer

import (
	"encoding/json"
	"fmt"
	"os"
	"sort"
	"strings"

	"argora/internal/guides"
	"argora/internal/taskgraph"
	"argora/internal/tester"
)

type Review struct {
	Verdict           string   `json:"verdict"`
	Summary           string   `json:"summary"`
	BlockingIssues    []string `json:"blocking_issues"`
	NonBlockingIssues []string `json:"non_blocking_issues"`
	SecurityConcerns  []string `json:"security_concerns"`
	TestConcerns      []string `json:"test_concerns"`
	Confidence        float64  `json:"confidence"`
}

func (r *Review) UnmarshalJSON(data []byte) error {
	type rawReview struct {
		Verdict           string          `json:"verdict"`
		Summary           string          `json:"summary"`
		BlockingIssues    json.RawMessage `json:"blocking_issues"`
		NonBlockingIssues json.RawMessage `json:"non_blocking_issues"`
		SecurityConcerns  json.RawMessage `json:"security_concerns"`
		TestConcerns      json.RawMessage `json:"test_concerns"`
		Confidence        float64         `json:"confidence"`
	}
	var raw rawReview
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	r.Verdict = raw.Verdict
	r.Summary = raw.Summary
	r.Confidence = raw.Confidence
	var err error
	if r.BlockingIssues, err = issueList(raw.BlockingIssues); err != nil {
		return fmt.Errorf("blocking_issues: %w", err)
	}
	if r.NonBlockingIssues, err = issueList(raw.NonBlockingIssues); err != nil {
		return fmt.Errorf("non_blocking_issues: %w", err)
	}
	if r.SecurityConcerns, err = issueList(raw.SecurityConcerns); err != nil {
		return fmt.Errorf("security_concerns: %w", err)
	}
	if r.TestConcerns, err = issueList(raw.TestConcerns); err != nil {
		return fmt.Errorf("test_concerns: %w", err)
	}
	return nil
}

type PromptInput struct {
	Task         taskgraph.Task
	TaskPrompt   string
	WorkerResult string
	TestResult   tester.Result
	Diff         string
	GuideContext string
}

func Prompt(input PromptInput) string {
	return fmt.Sprintf(`You are the Reviewer Agent for Argora.

Review another agent's task implementation. Do not modify code.
Use the task spec, acceptance criteria, validation result, worker result, and git diff.
Argora should continue autonomously for ordinary implementation issues: use needs_changes or fail for worker-reworkable problems.
Only describe human-decision concerns in the summary or blocking issues when the implementation would change product direction, scope, security boundaries, data safety, or release risk in a way the owner must decide.
%s

Output JSON only. Do not include Markdown fences or commentary.

Required JSON shape:
{
  "verdict": "pass",
  "summary": "Implementation satisfies the task requirements.",
  "blocking_issues": [],
  "non_blocking_issues": [],
  "security_concerns": [],
  "test_concerns": [],
  "follow_up_work": [],
  "confidence": 0.86
}

Valid verdicts: pass, pass_with_notes, needs_changes, fail.
Optional follow_up_work items are for bounded routine work another agent should do after this task, not for owner-level decisions. Each item should include type, title, description, assigned_role, risk_level, allowed_files, acceptance_criteria, and validation_commands.

Task:
- ID: %s
- Title: %s
- Description: %s

Acceptance criteria:
%s

Validation commands:
%s

Validation result:
- Status: %s
- Failure reason: %s

Task prompt:
%s

Worker result:
%s

Git diff:
%s
`, guides.FormatForPrompt(input.GuideContext), input.Task.ID, input.Task.Title, input.Task.Description, list(input.Task.AcceptanceCriteria), list(input.Task.ValidationCommands), input.TestResult.Status, input.TestResult.FailureReason, emptyDefault(input.TaskPrompt), emptyDefault(input.WorkerResult), emptyDefault(input.Diff))
}

func Load(path string) (Review, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return Review{}, fmt.Errorf("read review: %w", err)
	}
	var review Review
	if err := json.Unmarshal(data, &review); err != nil {
		return Review{}, fmt.Errorf("parse review: %w", err)
	}
	Normalize(&review)
	return review, nil
}

func SaveJSON(path string, review Review) error {
	Normalize(&review)
	data, err := json.MarshalIndent(review, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal review: %w", err)
	}
	data = append(data, '\n')
	if err := os.WriteFile(path, data, 0o644); err != nil {
		return fmt.Errorf("write review json: %w", err)
	}
	return nil
}

func WriteMarkdown(path string, review Review) error {
	var b strings.Builder
	fmt.Fprintf(&b, "# Review\n\n")
	fmt.Fprintf(&b, "Verdict: %s\n\n", review.Verdict)
	fmt.Fprintf(&b, "Summary: %s\n\n", review.Summary)
	writeIssues(&b, "Blocking Issues", review.BlockingIssues)
	writeIssues(&b, "Non-Blocking Issues", review.NonBlockingIssues)
	writeIssues(&b, "Security Concerns", review.SecurityConcerns)
	writeIssues(&b, "Test Concerns", review.TestConcerns)
	fmt.Fprintf(&b, "Confidence: %.2f\n", review.Confidence)
	if err := os.WriteFile(path, []byte(b.String()), 0o644); err != nil {
		return fmt.Errorf("write review markdown: %w", err)
	}
	return nil
}

func Validate(review Review) error {
	switch review.Verdict {
	case "pass", "pass_with_notes", "needs_changes", "fail":
	default:
		return fmt.Errorf("invalid review verdict %q", review.Verdict)
	}
	if strings.TrimSpace(review.Summary) == "" {
		return fmt.Errorf("review summary must not be empty")
	}
	if review.Confidence < 0 || review.Confidence > 1 {
		return fmt.Errorf("review confidence must be between 0 and 1")
	}
	return nil
}

func Normalize(review *Review) {
	if review.BlockingIssues == nil {
		review.BlockingIssues = []string{}
	}
	if review.NonBlockingIssues == nil {
		review.NonBlockingIssues = []string{}
	}
	if review.SecurityConcerns == nil {
		review.SecurityConcerns = []string{}
	}
	if review.TestConcerns == nil {
		review.TestConcerns = []string{}
	}
}

func list(values []string) string {
	if len(values) == 0 {
		return "- None"
	}
	var b strings.Builder
	for _, value := range values {
		fmt.Fprintf(&b, "- %s\n", value)
	}
	return strings.TrimSpace(b.String())
}

func emptyDefault(value string) string {
	if strings.TrimSpace(value) == "" {
		return "(none)"
	}
	return value
}

func writeIssues(b *strings.Builder, title string, issues []string) {
	fmt.Fprintf(b, "## %s\n\n", title)
	if len(issues) == 0 {
		fmt.Fprintf(b, "- None\n\n")
		return
	}
	for _, issue := range issues {
		fmt.Fprintf(b, "- %s\n", issue)
	}
	fmt.Fprintln(b)
}

func issueList(raw json.RawMessage) ([]string, error) {
	if len(raw) == 0 || string(raw) == "null" {
		return []string{}, nil
	}
	var values []string
	if err := json.Unmarshal(raw, &values); err == nil {
		return cleanIssues(values), nil
	}
	var single string
	if err := json.Unmarshal(raw, &single); err == nil {
		return cleanIssues([]string{single}), nil
	}
	var objects []map[string]any
	if err := json.Unmarshal(raw, &objects); err == nil {
		out := make([]string, 0, len(objects))
		for _, object := range objects {
			out = append(out, objectIssueText(object))
		}
		return cleanIssues(out), nil
	}
	return nil, fmt.Errorf("must be an array of strings, an array of objects, or a string")
}

func objectIssueText(object map[string]any) string {
	preferred := []string{"issue", "summary", "description", "message", "text", "title"}
	for _, key := range preferred {
		if value, ok := object[key]; ok && strings.TrimSpace(fmt.Sprint(value)) != "" {
			return strings.TrimSpace(fmt.Sprint(value))
		}
	}
	keys := make([]string, 0, len(object))
	for key := range object {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, key := range keys {
		value := strings.TrimSpace(fmt.Sprint(object[key]))
		if value != "" {
			parts = append(parts, key+": "+value)
		}
	}
	return strings.Join(parts, "; ")
}

func cleanIssues(values []string) []string {
	out := make([]string, 0, len(values))
	for _, value := range values {
		if trimmed := strings.TrimSpace(value); trimmed != "" {
			out = append(out, trimmed)
		}
	}
	return out
}
