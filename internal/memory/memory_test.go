package memory

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestCreateProjectMemoryWritesDefaultRoleMemory(t *testing.T) {
	projectPath := t.TempDir()
	if err := CreateProjectMemory(projectPath, "Example"); err != nil {
		t.Fatal(err)
	}
	for _, item := range []struct {
		path string
		want string
	}{
		{"roles/planner.md", "structured task graphs"},
		{"roles/worker.md", "Modify repository files in the task worktree"},
		{"roles/reviewer.md", "Do not directly rewrite implementation code"},
		{"roles/tester.md", "Mark failed commands as fail"},
		{"roles/integrator.md", "Do not push remotes"},
	} {
		assertFileContains(t, filepath.Join(projectPath, item.path), item.want)
	}
	for _, path := range []string{"overview.md", "architecture.md", "coding-standards.md", "testing.md", "security.md"} {
		assertFileNotContains(t, filepath.Join(projectPath, path), "TODO:")
	}
}

func TestCreateGlobalMemoryWritesArgoraDefaults(t *testing.T) {
	home := t.TempDir()
	if err := CreateGlobalMemory(home); err != nil {
		t.Fatal(err)
	}
	for _, item := range []struct {
		path string
		want string
	}{
		{"memory/core.md", "autonomous AI software company"},
		{"memory/policies.md", "Do not push to remotes automatically"},
		{"memory/preferences.md", "Prefer AGENTS.md for repository-wide agent rules"},
		{"memory/learnings.md", "initial git commit"},
	} {
		assertFileContains(t, filepath.Join(home, item.path), item.want)
	}
}

func TestExtractSuggestionsAcceptsExplicitJSONAndSkipsMalformed(t *testing.T) {
	text := `noise
{"memory_update_suggestions":[{"target_file":"project/testing.md","type":"add","reason":"Missing env doc","suggested_text":"Set DATABASE_URL.","confidence":"high"}]}
{"memory_update_suggestions":"bad"}
`
	suggestions, warnings := ExtractSuggestions(text, "run-1", "worker")
	if len(suggestions) != 1 {
		t.Fatalf("suggestions = %d, want 1: %#v", len(suggestions), suggestions)
	}
	if suggestions[0].Target != "project/testing.md" || suggestions[0].SourceRun != "run-1" || suggestions[0].SourceAgent != "worker" {
		t.Fatalf("unexpected suggestion: %#v", suggestions[0])
	}
	if len(warnings) != 1 {
		t.Fatalf("warnings = %d, want 1: %#v", len(warnings), warnings)
	}
}

func TestExtractSuggestionsSkipsPromptTextWithoutLooping(t *testing.T) {
	text := `Task example:
{"verdict":"pass"}
If useful, include memory_update_suggestions in your final response.`
	suggestions, warnings := ExtractSuggestions(text, "run-1", "reviewer")
	if len(suggestions) != 0 {
		t.Fatalf("suggestions = %#v, want none", suggestions)
	}
	if len(warnings) != 0 {
		t.Fatalf("warnings = %#v, want none", warnings)
	}
}

func TestAddSuggestionsCreatesStableIDsAndPreservesExisting(t *testing.T) {
	projectPath := t.TempDir()
	now := time.Date(2026, 5, 9, 10, 0, 0, 0, time.FixedZone("CST", 8*60*60))
	_, added, err := AddSuggestions(projectPath, []Suggestion{
		{Target: "project/testing.md", Type: "add", Reason: "A", SuggestedText: "Text A", SourceRun: "run-1", SourceAgent: "worker", Confidence: "high"},
	}, now)
	if err != nil {
		t.Fatal(err)
	}
	if added != 1 {
		t.Fatalf("added = %d, want 1", added)
	}
	_, added, err = AddSuggestions(projectPath, []Suggestion{
		{Target: "project/security.md", Type: "add", Reason: "B", SuggestedText: "Text B", SourceRun: "run-2", SourceAgent: "reviewer", Confidence: "medium"},
		{Target: "project/testing.md", Type: "add", Reason: "A", SuggestedText: "Text A", SourceRun: "run-1", SourceAgent: "worker", Confidence: "high"},
	}, now)
	if err != nil {
		t.Fatal(err)
	}
	if added != 1 {
		t.Fatalf("added = %d, want 1", added)
	}
	store, err := LoadStore(projectPath)
	if err != nil {
		t.Fatal(err)
	}
	if len(store.Suggestions) != 2 || store.Suggestions[0].ID != "mem-001" || store.Suggestions[1].ID != "mem-002" {
		t.Fatalf("unexpected store: %#v", store.Suggestions)
	}
	assertFileContains(t, PendingMarkdownPath(projectPath), "mem-002")
}

func TestSetStatusUpdatesOnlySuggestionStatus(t *testing.T) {
	projectPath := t.TempDir()
	now := time.Date(2026, 5, 9, 10, 0, 0, 0, time.UTC)
	if _, _, err := AddSuggestions(projectPath, []Suggestion{
		{Target: "project/testing.md", Type: "add", Reason: "A", SuggestedText: "Text A"},
	}, now); err != nil {
		t.Fatal(err)
	}
	suggestion, err := SetStatus(projectPath, "mem-001", "accepted", now.Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if suggestion.Status != "accepted" || suggestion.UpdatedAt == suggestion.CreatedAt {
		t.Fatalf("unexpected status update: %#v", suggestion)
	}
}

func assertFileContains(t *testing.T, path, want string) {
	t.Helper()
	data, err := os.ReadFile(filepath.Clean(path))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), want) {
		t.Fatalf("%s missing %q:\n%s", path, want, string(data))
	}
}

func assertFileNotContains(t *testing.T, path, unwanted string) {
	t.Helper()
	data, err := os.ReadFile(filepath.Clean(path))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), unwanted) {
		t.Fatalf("%s unexpectedly contains %q:\n%s", path, unwanted, string(data))
	}
}
