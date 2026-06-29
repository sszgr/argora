package planner

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"argora/internal/registry"
)

func TestProposalPromptIncludesRequiredSections(t *testing.T) {
	prompt := ProposalPrompt(registry.Project{ID: "argora", Name: "Argora", RepoPath: "/repo"}, "add runs")
	for _, want := range []string{"Planner Agent", "add runs", "2-4 implementation proposals", "proposals.md only", "delivery increments", "deferred scope", "Prefer MVP depth"} {
		if !strings.Contains(prompt, want) {
			t.Fatalf("prompt missing %q:\n%s", want, prompt)
		}
	}
}

func TestOwnerLanguageInstructionIsIncluded(t *testing.T) {
	prompt := ProposalPromptWithIntakeAndLanguage(
		registry.Project{ID: "argora", Name: "Argora", RepoPath: "/repo"},
		"build a feedback tool",
		"",
		"Language policy:\n- Owner-facing language: zh-CN.\n- Engineering language: en-US.",
	)
	if !strings.Contains(prompt, "Owner-facing language: zh-CN") {
		t.Fatalf("prompt missing language instruction:\n%s", prompt)
	}
}

func TestTaskGraphPromptIncludesSchemaRequirements(t *testing.T) {
	prompt := TaskGraphPrompt(registry.Project{ID: "argora", Name: "Argora", RepoPath: "/repo"}, "run-1", "# Approved")
	for _, want := range []string{"Output JSON only", `"run_id": "run-1"`, "approved implementation plan", "risk_level", "Do not use gitignore-style negation", "Do not include a forbidden_files pattern that overlaps allowed_files", "do not use PCRE-only escapes", "Avoid complex inline PowerShell scripts", `Avoid shell negation such as "! grep ..."`, "Plan only the approved delivery increment", "target 1-4 implementation tasks"} {
		if !strings.Contains(prompt, want) {
			t.Fatalf("prompt missing %q:\n%s", want, prompt)
		}
	}
}

func TestPlannerPromptsIncludeRepoGuidesWhenPresent(t *testing.T) {
	repo := t.TempDir()
	if err := os.WriteFile(filepath.Join(repo, "AGENTS.md"), []byte("# AGENTS\n\nKeep it simple."), 0o644); err != nil {
		t.Fatal(err)
	}
	prompt := ProposalPrompt(registry.Project{ID: "argora", Name: "Argora", RepoPath: repo}, "add runs")
	if !strings.Contains(prompt, "Argora context") || !strings.Contains(prompt, "Keep it simple.") {
		t.Fatalf("prompt missing repo guides:\n%s", prompt)
	}
}
