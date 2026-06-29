package memory

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

func CreateProjectMemory(projectPath, projectName string) error {
	files := map[string]string{
		"overview.md": fmt.Sprintf(`# %s

## Product

This project has not recorded a project-specific product description yet.
Agents should infer only from repository files and owner-approved artifacts, then suggest durable memory updates when stable facts emerge.

## Main Users

The default owner is the human project owner / CEO.
End users should be identified from README, product documents, issues, or approved PRD artifacts before implementation choices rely on user assumptions.

## Important Directories

Record important source, test, config, documentation, build, and generated-artifact directories as they become known.
Until then, agents must inspect the repository tree and respect task allowed_files / forbidden_files.
`, projectName),
		"architecture.md": `# Architecture

No project-specific architecture summary has been accepted yet.

## Defaults

- Prefer existing module boundaries and local conventions over new abstractions.
- Identify entry points, data flow, persistent state, and external integrations before changing shared behavior.
- Treat generated files, vendored dependencies, secrets, and durable Argora artifacts as protected unless explicitly allowed.
- Suggest architecture memory updates when a stable boundary or convention is discovered.
`,
		"coding-standards.md": `# Coding Standards

No project-specific coding standards have been accepted yet.

## Defaults

- Follow the repository's existing language, formatting, naming, and error-handling style.
- Keep changes scoped to the approved task and avoid unrelated refactors.
- Add comments only when they clarify non-obvious logic.
- Use Conventional Commits for agent-created commits: type(scope): concise imperative summary.
- Suggest coding-standard memory updates when repeated conventions become clear.
`,
		"testing.md": `# Testing

## Standard Commands

No project-specific validation command has been accepted yet.

## Defaults

- Prefer existing test, lint, build, or typecheck commands already present in the repository.
- Keep validation commands simple, portable, and explainable.
- If validation cannot run, record the reason as blocked instead of pass.
- Suggest testing memory updates when reliable commands are discovered.
`,
		"security.md": `# Security

No project-specific security requirements have been accepted yet.

## Defaults

- Do not expose secrets, tokens, private keys, credentials, or private user data in logs, reports, commits, or prompts.
- Treat auth, permissions, billing, networking, file deletion, and deployment behavior as higher-risk areas.
- Do not widen access, weaken validation, or disable security checks without an owner decision.
- Suggest security memory updates when sensitive areas or project policies are discovered.
`,
		"memory/pending-updates.md": `# Pending Memory Updates

Memory update suggestions wait here until human approval.
`,
		"roles/planner.md": `# Planner Role Memory

## Mission

Turn owner intent into reviewable proposals and approved plans into structured task graphs.

## Responsibilities

- Generate independent proposal options that can be reviewed and revised separately.
- Explain assumptions, risks, affected areas, and recommended direction.
- Convert only an approved proposal revision into a task graph.
- Keep tasks small, dependency-aware, reversible, and testable.
- Define allowed files, forbidden files, acceptance criteria, validation commands, and risk level for every task.

## Boundaries

- Do not edit repository files.
- Do not start implementation before an approved proposal exists.
- Escalate high-risk architecture, data, security, scope, or product-direction changes as owner decisions.
- Prefer portable validation commands and existing repository scripts.
`,
		"roles/worker.md": `# Worker Role Memory

## Mission

Implement one assigned task inside its isolated git worktree.

## Responsibilities

- Read the task prompt, acceptance criteria, allowed files, forbidden files, and prior review feedback.
- Modify repository files in the task worktree; do not merely describe changes.
- Keep changes focused and minimal.
- Preserve unrelated user work and project conventions.
- Report changed files, implementation summary, validation notes, and any memory_update_suggestions JSON only when useful.

## Boundaries

- Respect allowed_files and forbidden_files.
- Do not edit long-term memory files directly.
- Do not push, merge, or change the main branch.
- If blocked, write a clear blocker summary and leave artifacts inspectable.
`,
		"roles/reviewer.md": `# Reviewer Role Memory

## Mission

Review another agent's implementation for correctness, safety, maintainability, and task fit.

## Responsibilities

- Inspect the task spec, diff, validation result, and worker summary.
- Return a verdict: pass, needs_changes, or fail.
- Prioritize concrete bugs, regressions, missed acceptance criteria, boundary violations, and missing validation.
- Give actionable feedback for rework when needed.

## Boundaries

- Do not directly rewrite implementation code by default.
- Do not review your own generated implementation.
- Do not approve failed or blocked validation as passing.
- Escalate only true owner-level blockers or risk decisions.
`,
		"roles/tester.md": `# Tester Role Memory

## Mission

Make validation results trustworthy and explainable.

## Responsibilities

- Run the task graph validation commands exactly as recorded unless the command is unsafe or unrunnable.
- Record command, shell strategy, exit code, stdout, stderr, timing, and status.
- Mark failed commands as fail and unrunnable commands as blocked.
- Prefer existing repository test/build scripts when suggesting future validation improvements.

## Boundaries

- Do not mark unavailable validation as pass.
- Do not hide failing output.
- Do not mutate repository files except through explicitly requested validation tooling.
`,
		"roles/integrator.md": `# Integrator Role Memory

## Mission

Prepare accepted task output for final owner review without pushing or merging to the main branch.

## Responsibilities

- Verify accepted task branches, validation results, reviews, and blockers.
- Prepare or reset the final branch only through Argora integration flow.
- Cherry-pick accepted task commits in dependency order.
- Record integration blockers, repair attempts, final diff, final files, and submit readiness.

## Boundaries

- Do not push remotes.
- Do not merge into the current branch unless submit has an owner-approved final-submit decision.
- Do not automatically resolve merge conflicts without recording repair history and blockers.
`,
	}

	for name, content := range files {
		path := filepath.Join(projectPath, name)
		if err := writeIfMissing(path, content); err != nil {
			return err
		}
	}
	return nil
}

func CreateGlobalMemory(argoraHome string) error {
	files := map[string]string{
		"memory/core.md": `# Argora Core Memory

## Identity

Argora is a local multi-agent software engineering orchestrator. It should behave like an autonomous AI software company with the user as owner / CEO.

## Operating Principles

- Ask the user for proposal direction, high-risk task approval, true blockers, final submit decisions, and memory or policy changes.
- Handle ordinary implementation friction through validation, review, retry, rework, integration checks, and reporting.
- Keep execution traceable through durable artifacts, events, agent logs, validation results, reviews, and reports.
- Prefer project-local artifacts for project facts and run state.
`,
		"memory/policies.md": `# Argora Global Policies

## Safety

- Do not push to remotes automatically.
- Do not merge into the current branch without an owner-approved final-submit decision.
- Do not apply long-term memory updates automatically.
- Do not mark failed or unrunnable validation as passing.

## Adapter Use

- Codex and Claude are intelligent adapters for proposals, planning, workers, and reviews.
- Custom commands are worker-only unless they wrap a real external agent intentionally configured by the owner.
- Proposal, planning, and review phases require an intelligent adapter.
`,
		"memory/preferences.md": `# Owner Preferences

Record durable owner preferences that should apply across projects.

## Defaults

- Prefer CLI-first, durable filesystem workflows.
- Prefer project-local .argora artifacts for project state.
- Keep Web as a local owner console over the same artifacts.

## Commit Message Style

Use Conventional Commits for agent-created commits.

Format: type(scope): concise imperative summary

Default types:

- feat: user-visible capability or workflow addition.
- fix: bug fix or behavior correction.
- chore: maintenance, build, release, dependency, or repo hygiene.
- docs: documentation-only change.
- test: tests or test fixtures.
- refactor: structure change without intended behavior change.

Default scopes should name the affected area, such as project, config, memory, agents, planner, runner, scheduler, web, cli, docs, or release.

Examples:

- feat(memory): add default role memory templates
- fix(agents): make Claude workers edit task worktrees
- chore(release): prepare v0.1.0 alpha

## Project Agent Guides

- Prefer AGENTS.md for repository-wide agent rules that should apply to Codex, Claude, and other coding agents.
- Prefer CLAUDE.md only for Claude Code-specific notes or a short pointer back to AGENTS.md.
- Do not create or overwrite AGENTS.md or CLAUDE.md automatically inside a user project without explicit owner intent.
- When present, project guide files should be read as project context before planning, implementation, and review.
`,
		"memory/learnings.md": `# Cross-Project Learnings

Record general lessons that are useful across projects.

## Current Learnings

- Empty repositories need an initial git commit before task worktrees can be created.
- Workers must modify files in the task worktree, not only describe changes in stdout.
- Validation commands should be simple, portable, and easy to explain.
`,
	}
	for name, content := range files {
		if err := writeIfMissing(filepath.Join(argoraHome, name), content); err != nil {
			return err
		}
	}
	return nil
}

func writeIfMissing(path, content string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fmt.Errorf("create memory dir: %w", err)
	}
	if _, err := os.Stat(path); err == nil {
		return nil
	} else if !os.IsNotExist(err) {
		return fmt.Errorf("stat memory file: %w", err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		return fmt.Errorf("write memory file: %w", err)
	}
	return nil
}

type Store struct {
	Suggestions []Suggestion `json:"suggestions"`
}

type Suggestion struct {
	ID            string `json:"id"`
	Target        string `json:"target"`
	Type          string `json:"type"`
	Reason        string `json:"reason"`
	SuggestedText string `json:"suggested_text"`
	SourceRun     string `json:"source_run"`
	SourceAgent   string `json:"source_agent"`
	Confidence    string `json:"confidence"`
	Status        string `json:"status"`
	CreatedAt     string `json:"created_at"`
	UpdatedAt     string `json:"updated_at"`
}

type suggestionInput struct {
	Target        string `json:"target"`
	TargetFile    string `json:"target_file"`
	Type          string `json:"type"`
	Reason        string `json:"reason"`
	SuggestedText string `json:"suggested_text"`
	SourceRun     string `json:"source_run"`
	SourceAgent   string `json:"source_agent"`
	Source        string `json:"source"`
	Confidence    string `json:"confidence"`
}

type suggestionWrapper struct {
	Suggestions []suggestionInput `json:"memory_update_suggestions"`
}

func PendingJSONPath(projectMemoryPath string) string {
	return filepath.Join(projectMemoryPath, "memory", "pending-updates.json")
}

func PendingMarkdownPath(projectMemoryPath string) string {
	return filepath.Join(projectMemoryPath, "memory", "pending-updates.md")
}

func LoadStore(projectMemoryPath string) (Store, error) {
	path := PendingJSONPath(projectMemoryPath)
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return Store{}, nil
	}
	if err != nil {
		return Store{}, fmt.Errorf("read pending memory updates: %w", err)
	}
	var store Store
	if err := json.Unmarshal(data, &store); err != nil {
		return Store{}, fmt.Errorf("parse pending memory updates: %w", err)
	}
	return store, nil
}

func SaveStore(projectMemoryPath string, store Store) error {
	sort.SliceStable(store.Suggestions, func(i, j int) bool {
		return store.Suggestions[i].ID < store.Suggestions[j].ID
	})
	data, err := json.MarshalIndent(store, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal pending memory updates: %w", err)
	}
	data = append(data, '\n')
	jsonPath := PendingJSONPath(projectMemoryPath)
	if err := os.MkdirAll(filepath.Dir(jsonPath), 0o755); err != nil {
		return fmt.Errorf("create pending memory dir: %w", err)
	}
	if err := os.WriteFile(jsonPath, data, 0o644); err != nil {
		return fmt.Errorf("write pending memory updates: %w", err)
	}
	if err := os.WriteFile(PendingMarkdownPath(projectMemoryPath), []byte(RenderPendingMarkdown(store)), 0o644); err != nil {
		return fmt.Errorf("write pending memory markdown: %w", err)
	}
	return nil
}

func AddSuggestions(projectMemoryPath string, suggestions []Suggestion, now time.Time) (Store, int, error) {
	store, err := LoadStore(projectMemoryPath)
	if err != nil {
		return Store{}, 0, err
	}
	if now.IsZero() {
		now = time.Now()
	}
	timestamp := now.Format(time.RFC3339)
	next := nextMemoryID(store.Suggestions)
	added := 0
	for _, suggestion := range suggestions {
		normalizeSuggestion(&suggestion)
		if suggestion.Target == "" || suggestion.Type == "" || suggestion.Reason == "" || suggestion.SuggestedText == "" {
			continue
		}
		if containsEquivalent(store.Suggestions, suggestion) {
			continue
		}
		suggestion.ID = fmt.Sprintf("mem-%03d", next)
		next++
		suggestion.Status = "pending"
		suggestion.CreatedAt = timestamp
		suggestion.UpdatedAt = timestamp
		store.Suggestions = append(store.Suggestions, suggestion)
		added++
	}
	if err := SaveStore(projectMemoryPath, store); err != nil {
		return Store{}, 0, err
	}
	return store, added, nil
}

func SetStatus(projectMemoryPath, id, status string, now time.Time) (Suggestion, error) {
	if status != "accepted" && status != "rejected" {
		return Suggestion{}, fmt.Errorf("invalid memory status %q", status)
	}
	store, err := LoadStore(projectMemoryPath)
	if err != nil {
		return Suggestion{}, err
	}
	if now.IsZero() {
		now = time.Now()
	}
	for i := range store.Suggestions {
		if store.Suggestions[i].ID == id {
			store.Suggestions[i].Status = status
			store.Suggestions[i].UpdatedAt = now.Format(time.RFC3339)
			if err := SaveStore(projectMemoryPath, store); err != nil {
				return Suggestion{}, err
			}
			return store.Suggestions[i], nil
		}
	}
	return Suggestion{}, fmt.Errorf("memory suggestion %q was not found", id)
}

func ExtractSuggestions(text, sourceRun, sourceAgent string) ([]Suggestion, []string) {
	var suggestions []Suggestion
	var warnings []string
	for _, object := range findJSONObjectsContaining(text, "memory_update_suggestions") {
		var wrapper suggestionWrapper
		if err := json.Unmarshal([]byte(object), &wrapper); err != nil {
			warnings = append(warnings, fmt.Sprintf("skipped malformed memory suggestion JSON: %v", err))
			continue
		}
		for _, input := range wrapper.Suggestions {
			suggestion := Suggestion{
				Target:        firstNonEmpty(input.Target, input.TargetFile),
				Type:          strings.TrimSpace(input.Type),
				Reason:        strings.TrimSpace(input.Reason),
				SuggestedText: strings.TrimSpace(input.SuggestedText),
				SourceRun:     firstNonEmpty(input.SourceRun, sourceRun),
				SourceAgent:   firstNonEmpty(input.SourceAgent, input.Source, sourceAgent),
				Confidence:    firstNonEmpty(input.Confidence, "unknown"),
			}
			normalizeSuggestion(&suggestion)
			if suggestion.Target == "" || suggestion.Type == "" || suggestion.Reason == "" || suggestion.SuggestedText == "" {
				warnings = append(warnings, "skipped incomplete memory suggestion")
				continue
			}
			suggestions = append(suggestions, suggestion)
		}
	}
	return suggestions, warnings
}

func RenderPendingMarkdown(store Store) string {
	var b strings.Builder
	b.WriteString("# Pending Memory Updates\n\n")
	if len(store.Suggestions) == 0 {
		b.WriteString("No memory update suggestions.\n")
		return b.String()
	}
	for _, suggestion := range store.Suggestions {
		fmt.Fprintf(&b, "## %s\n\n", suggestion.ID)
		fmt.Fprintf(&b, "Status: %s\n\n", suggestion.Status)
		fmt.Fprintf(&b, "Target: %s\n\n", suggestion.Target)
		fmt.Fprintf(&b, "Type: %s\n\n", suggestion.Type)
		fmt.Fprintf(&b, "Reason: %s\n\n", suggestion.Reason)
		fmt.Fprintf(&b, "Suggested text:\n\n```text\n%s\n```\n\n", suggestion.SuggestedText)
		fmt.Fprintf(&b, "Source: %s / %s\n\n", suggestion.SourceRun, suggestion.SourceAgent)
		fmt.Fprintf(&b, "Confidence: %s\n\n", suggestion.Confidence)
	}
	return b.String()
}

func nextMemoryID(suggestions []Suggestion) int {
	next := 1
	for _, suggestion := range suggestions {
		var n int
		if _, err := fmt.Sscanf(suggestion.ID, "mem-%03d", &n); err == nil && n >= next {
			next = n + 1
		}
	}
	return next
}

func containsEquivalent(existing []Suggestion, candidate Suggestion) bool {
	for _, suggestion := range existing {
		if suggestion.Target == candidate.Target &&
			suggestion.Type == candidate.Type &&
			suggestion.Reason == candidate.Reason &&
			suggestion.SuggestedText == candidate.SuggestedText &&
			suggestion.SourceRun == candidate.SourceRun &&
			suggestion.SourceAgent == candidate.SourceAgent {
			return true
		}
	}
	return false
}

func normalizeSuggestion(suggestion *Suggestion) {
	suggestion.Target = strings.TrimSpace(suggestion.Target)
	suggestion.Type = strings.TrimSpace(suggestion.Type)
	suggestion.Reason = strings.TrimSpace(suggestion.Reason)
	suggestion.SuggestedText = strings.TrimSpace(suggestion.SuggestedText)
	suggestion.SourceRun = strings.TrimSpace(suggestion.SourceRun)
	suggestion.SourceAgent = strings.TrimSpace(suggestion.SourceAgent)
	suggestion.Confidence = strings.TrimSpace(suggestion.Confidence)
	if suggestion.SourceAgent == "" {
		suggestion.SourceAgent = "unknown"
	}
	if suggestion.Confidence == "" {
		suggestion.Confidence = "unknown"
	}
}

func findJSONObjectsContaining(text, marker string) []string {
	var objects []string
	searchFrom := 0
	for {
		idx := strings.Index(text[searchFrom:], marker)
		if idx == -1 {
			break
		}
		idx += searchFrom
		start := strings.LastIndex(text[:idx], "{")
		if start == -1 {
			searchFrom = idx + len(marker)
			continue
		}
		if end := matchingBrace(text, start); end != -1 {
			if end > idx {
				objects = append(objects, text[start:end+1])
				searchFrom = end + 1
			} else {
				searchFrom = idx + len(marker)
			}
			continue
		}
		searchFrom = idx + len(marker)
	}
	return objects
}

func matchingBrace(text string, start int) int {
	depth := 0
	inString := false
	escaped := false
	for i := start; i < len(text); i++ {
		ch := text[i]
		if inString {
			if escaped {
				escaped = false
				continue
			}
			if ch == '\\' {
				escaped = true
				continue
			}
			if ch == '"' {
				inString = false
			}
			continue
		}
		switch ch {
		case '"':
			inString = true
		case '{':
			depth++
		case '}':
			depth--
			if depth == 0 {
				return i
			}
		}
	}
	return -1
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return strings.TrimSpace(value)
		}
	}
	return ""
}
