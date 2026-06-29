package project

import (
	"os"
	"path/filepath"
	"testing"
)

func TestSanitizeProjectID(t *testing.T) {
	tests := map[string]string{
		"Argora":          "argora",
		"My SaaS App":     "my-saas-app",
		"hello.world":     "hello-world",
		"  weird--Name  ": "weird-name",
		"!!!":             "project",
	}
	for input, want := range tests {
		if got := SanitizeProjectID(input); got != want {
			t.Fatalf("SanitizeProjectID(%q) = %q, want %q", input, got, want)
		}
	}
}

func TestValidateProjectID(t *testing.T) {
	valid := []string{"argora", "my-app", "my_app", "app123"}
	for _, id := range valid {
		if err := ValidateProjectID(id); err != nil {
			t.Fatalf("ValidateProjectID(%q) unexpected error: %v", id, err)
		}
	}
	invalid := []string{"Argora", "my app", "my.app", ""}
	for _, id := range invalid {
		if err := ValidateProjectID(id); err == nil {
			t.Fatalf("ValidateProjectID(%q) expected error", id)
		}
	}
}

func TestProjectFileReadWrite(t *testing.T) {
	root := t.TempDir()
	path := ProjectFilePath(root)
	want := File{ProjectID: "argora", Version: 1}
	if err := WriteFile(path, want); err != nil {
		t.Fatal(err)
	}
	got, err := ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if got != want {
		t.Fatalf("project file = %+v, want %+v", got, want)
	}
}

func TestProjectPathsUseRepoLocalArgoraDir(t *testing.T) {
	root := filepath.Join(t.TempDir(), "repo")
	if got := ProjectDir(root); got != filepath.Join(root, ".argora") {
		t.Fatalf("project dir = %q", got)
	}
	if got := ProjectFilePath(root); got != filepath.Join(root, ".argora", "project.json") {
		t.Fatalf("project file = %q", got)
	}
}

func TestEnsureGitExcludeAddsArgoraDirOnce(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, ".git", "info"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := ensureGitExclude(root, ".argora/"); err != nil {
		t.Fatal(err)
	}
	if err := ensureGitExclude(root, ".argora/"); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(root, ".git", "info", "exclude"))
	if err != nil {
		t.Fatal(err)
	}
	if got := string(data); got != ".argora/\n" {
		t.Fatalf("exclude = %q", got)
	}
}

func TestDetectGitRootFromSubdirectory(t *testing.T) {
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	sub := filepath.Join(root, "a", "b")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	got, err := DetectGitRoot(sub)
	if err != nil {
		t.Fatal(err)
	}
	if got != root {
		t.Fatalf("git root = %q, want %q", got, root)
	}
}
