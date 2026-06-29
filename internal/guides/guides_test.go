package guides

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"argora/internal/registry"
)

func TestLoadRepoGuidesReadsAgentsAndClaude(t *testing.T) {
	repo := t.TempDir()
	if err := os.WriteFile(filepath.Join(repo, "AGENTS.md"), []byte("# Agent Guide\n\nKeep changes small."), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "CLAUDE.md"), []byte("# Claude Guide\n\nFollow AGENTS.md."), 0o644); err != nil {
		t.Fatal(err)
	}
	context := LoadRepoGuides(repo)
	for _, want := range []string{"### AGENTS.md", "Keep changes small", "### CLAUDE.md", "Follow AGENTS.md"} {
		if !strings.Contains(context, want) {
			t.Fatalf("context missing %q:\n%s", want, context)
		}
	}
}

func TestBuildContextCombinesGlobalProjectRepoAndRoleMemory(t *testing.T) {
	home := t.TempDir()
	repo := t.TempDir()
	memoryPath := filepath.Join(repo, ".argora")
	t.Setenv("ARGORA_HOME", home)
	mustWrite(t, filepath.Join(home, "memory", "core.md"), "Global core memory.")
	mustWrite(t, filepath.Join(repo, "AGENTS.md"), "Repo guide.")
	mustWrite(t, filepath.Join(memoryPath, "overview.md"), "Project overview.")
	mustWrite(t, filepath.Join(memoryPath, "roles", "worker.md"), "Worker role memory.")

	context := BuildContext(registry.Project{ID: "p", RepoPath: repo, MemoryPath: memoryPath}, "worker")
	for _, want := range []string{
		"## Global Argora Memory",
		"Global core memory.",
		"## Repository Agent Guides",
		"Repo guide.",
		"## Project Memory",
		"Project overview.",
		"## Role Memory: worker",
		"Worker role memory.",
	} {
		if !strings.Contains(context, want) {
			t.Fatalf("context missing %q:\n%s", want, context)
		}
	}
}

func TestRoleDefinitionsCoverCompanyRoles(t *testing.T) {
	for _, role := range []string{"planner", "product", "design", "worker", "frontend", "tester", "reviewer", "integrator", "reporter"} {
		if !ValidRole(role) {
			t.Fatalf("expected role %q to be valid", role)
		}
	}
	if ValidRole("unknown") {
		t.Fatalf("unknown role should be invalid")
	}
}

func TestBuildContextSupportsProductDesignFrontendAndReporterRoles(t *testing.T) {
	repo := t.TempDir()
	memoryPath := filepath.Join(repo, ".argora")
	project := registry.Project{ID: "p", RepoPath: repo, MemoryPath: memoryPath}
	roleContent := map[string]string{
		"product":  "Product PRD rules.",
		"design":   "Design experience rules.",
		"frontend": "Frontend implementation rules.",
		"reporter": "Reporter release notes rules.",
	}
	for role, content := range roleContent {
		mustWrite(t, filepath.Join(memoryPath, "roles", role+".md"), content)
		context := BuildContext(project, role)
		if !strings.Contains(context, "## Role Memory: "+role) || !strings.Contains(context, content) {
			t.Fatalf("context for %s missing role content:\n%s", role, context)
		}
	}
	if got := LoadRoleMemory(project, "unknown"); got != "" {
		t.Fatalf("unknown role should not load memory, got %q", got)
	}
}

func TestInspectReportsAvailableContextFiles(t *testing.T) {
	home := t.TempDir()
	repo := t.TempDir()
	memoryPath := filepath.Join(repo, ".argora")
	t.Setenv("ARGORA_HOME", home)
	mustWrite(t, filepath.Join(home, "memory", "core.md"), "Global core memory.")
	mustWrite(t, filepath.Join(repo, "AGENTS.md"), "Repo guide.")
	mustWrite(t, filepath.Join(memoryPath, "overview.md"), "Project overview.")
	mustWrite(t, filepath.Join(memoryPath, "roles", "worker.md"), "Worker role memory.")

	status := Inspect(registry.Project{ID: "p", RepoPath: repo, MemoryPath: memoryPath})
	assertStringSliceContains(t, status.GlobalMemoryFiles, "memory/core.md")
	assertStringSliceContains(t, status.RepoGuideFiles, "AGENTS.md")
	assertStringSliceContains(t, status.ProjectMemoryFiles, "overview.md")
	assertStringSliceContains(t, status.RoleMemoryFiles, "roles/worker.md")
	assertFileStatus(t, status.Global, "core", true)
	assertFileStatus(t, status.RepoGuides, "agents", true)
	assertFileStatus(t, status.Project, "overview", true)
	assertFileStatus(t, status.Roles, "worker", true)
	assertFileStatus(t, status.Roles, "product", false)
}

func TestFormatForPromptSkipsEmptyContext(t *testing.T) {
	if got := FormatForPrompt(""); got != "" {
		t.Fatalf("expected empty prompt context, got %q", got)
	}
	if got := FormatForPrompt("Guide"); !strings.Contains(got, "Argora context") || !strings.Contains(got, "Guide") {
		t.Fatalf("unexpected prompt context: %q", got)
	}
}

func assertStringSliceContains(t *testing.T, values []string, want string) {
	t.Helper()
	for _, value := range values {
		if value == want {
			return
		}
	}
	t.Fatalf("%#v missing %q", values, want)
}

func assertFileStatus(t *testing.T, values []FileStatus, id string, exists bool) {
	t.Helper()
	for _, value := range values {
		if value.ID == id {
			if value.Exists != exists {
				t.Fatalf("status %q exists = %v, want %v", id, value.Exists, exists)
			}
			if strings.TrimSpace(value.RelPath) == "" {
				t.Fatalf("status %q missing rel path", id)
			}
			return
		}
	}
	t.Fatalf("missing file status %q in %#v", id, values)
}

func mustWrite(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}
