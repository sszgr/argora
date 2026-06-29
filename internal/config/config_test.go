package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLoadOrCreateUsesArgoraHome(t *testing.T) {
	home := t.TempDir()
	t.Setenv(envArgoraHome, home)

	cfg, paths, err := LoadOrCreate()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.DefaultAgent != "codex" {
		t.Fatalf("default agent = %q, want codex", cfg.DefaultAgent)
	}
	if cfg.Agents.Custom.Enabled {
		t.Fatalf("custom command adapter should be disabled by default")
	}
	if cfg.Agents.Claude.Binary != "claude" {
		t.Fatalf("claude binary = %q, want claude", cfg.Agents.Claude.Binary)
	}
	if paths.Home != home {
		t.Fatalf("home = %q, want %q", paths.Home, home)
	}
	if _, err := os.Stat(filepath.Join(home, "config.toml")); err != nil {
		t.Fatalf("config not created: %v", err)
	}
	if _, err := os.Stat(filepath.Join(home, "worktrees")); err != nil {
		t.Fatalf("worktrees dir not created: %v", err)
	}
	if _, err := os.Stat(filepath.Join(home, "memory", "core.md")); err != nil {
		t.Fatalf("global core memory not created: %v", err)
	}
	if _, err := os.Stat(filepath.Join(home, "memory", "policies.md")); err != nil {
		t.Fatalf("global policy memory not created: %v", err)
	}
}

func TestLoadClaudeConfig(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(path, []byte(`default_agent = "claude"

[agents.claude]
enabled = true
binary = "claude"
model = "sonnet"
permission_mode = "acceptEdits"
`), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.DefaultAgent != "claude" || !cfg.Agents.Claude.Enabled || cfg.Agents.Claude.Model != "sonnet" || cfg.Agents.Claude.PermissionMode != "acceptEdits" {
		t.Fatalf("unexpected claude config: %+v", cfg)
	}
}

func TestExpandPath(t *testing.T) {
	got, err := ExpandPath(".")
	if err != nil {
		t.Fatal(err)
	}
	if !filepath.IsAbs(got) {
		t.Fatalf("ExpandPath did not return absolute path: %q", got)
	}
}

func TestLoadAcceptsUTF8BOM(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	data := append([]byte{0xEF, 0xBB, 0xBF}, []byte(`default_agent = "codex"`)...)
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.DefaultAgent != "codex" {
		t.Fatalf("default agent = %q", cfg.DefaultAgent)
	}
}

func TestLoadOverlayKeepsBaseValues(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(path, []byte(`default_agent = "claude"

[agents.claude]
enabled = true
model = "sonnet"
`), 0o644); err != nil {
		t.Fatal(err)
	}
	base := Default()
	base.Paths.WorktreesDir = "/tmp/global-worktrees"
	base.Agents.Codex.Binary = "global-codex"

	cfg, err := LoadOverlay(path, base)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.DefaultAgent != "claude" {
		t.Fatalf("default agent = %q, want claude", cfg.DefaultAgent)
	}
	if cfg.Paths.WorktreesDir != "/tmp/global-worktrees" {
		t.Fatalf("worktrees dir = %q", cfg.Paths.WorktreesDir)
	}
	if cfg.Agents.Codex.Binary != "global-codex" {
		t.Fatalf("codex binary = %q", cfg.Agents.Codex.Binary)
	}
	if !cfg.Agents.Claude.Enabled || cfg.Agents.Claude.Model != "sonnet" {
		t.Fatalf("unexpected claude config: %+v", cfg.Agents.Claude)
	}
}

func TestEnsureProjectConfigCreatesTemplate(t *testing.T) {
	projectMemoryPath := filepath.Join(t.TempDir(), ".argora")
	path, err := EnsureProjectConfig(projectMemoryPath)
	if err != nil {
		t.Fatal(err)
	}
	if path != filepath.Join(projectMemoryPath, "config.toml") {
		t.Fatalf("path = %q", path)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(data) == 0 || data[0] != '#' || !strings.Contains(string(data), `worktrees_dir = ".argora/worktrees"`) {
		t.Fatalf("project config template should include project-local worktrees default, got %q", string(data))
	}
}

func TestResolveProjectPathsResolvesRelativeWorktreesFromRepoRoot(t *testing.T) {
	repo := t.TempDir()
	cfg := Default()
	cfg.Paths.WorktreesDir = ".argora/worktrees"
	paths, err := ResolveProjectPaths(cfg, repo)
	if err != nil {
		t.Fatal(err)
	}
	want := filepath.Join(repo, ".argora", "worktrees")
	if paths.WorktreesDir != want {
		t.Fatalf("worktrees dir = %q, want %q", paths.WorktreesDir, want)
	}
}

func TestResolveProjectPathsRejectsEscapingRelativeWorktrees(t *testing.T) {
	cfg := Default()
	cfg.Paths.WorktreesDir = "../outside"
	_, err := ResolveProjectPaths(cfg, t.TempDir())
	if err == nil || !strings.Contains(err.Error(), "escapes repository root") {
		t.Fatalf("expected escape error, got %v", err)
	}
}
