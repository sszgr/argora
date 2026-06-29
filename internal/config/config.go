package config

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"argora/internal/memory"

	"github.com/pelletier/go-toml/v2"
)

const envArgoraHome = "ARGORA_HOME"

type Config struct {
	DefaultAgent              string         `toml:"default_agent"`
	MaxParallelTasks          int            `toml:"max_parallel_tasks"`
	DefaultTaskTimeoutMinutes int            `toml:"default_task_timeout_minutes"`
	RequirePlanApproval       bool           `toml:"require_plan_approval"`
	RequireTaskApproval       bool           `toml:"require_task_approval"`
	RequireReview             bool           `toml:"require_review"`
	RequireTests              bool           `toml:"require_tests"`
	Paths                     PathsConfig    `toml:"paths"`
	Git                       GitConfig      `toml:"git"`
	Memory                    MemoryConfig   `toml:"memory"`
	Language                  LanguageConfig `toml:"language"`
	Agents                    AgentsConfig   `toml:"agents"`
}

type PathsConfig struct {
	WorktreesDir string `toml:"worktrees_dir"`
}

type GitConfig struct {
	BranchPrefix string `toml:"branch_prefix"`
}

type MemoryConfig struct {
	AutoApply bool `toml:"auto_apply"`
}

type LanguageConfig struct {
	OwnerLanguage       string `toml:"owner_language"`
	EngineeringLanguage string `toml:"engineering_language"`
}

type AgentsConfig struct {
	Codex  CodexAgentConfig  `toml:"codex"`
	Claude ClaudeAgentConfig `toml:"claude"`
	Custom CustomAgentConfig `toml:"custom"`
}

type CodexAgentConfig struct {
	Enabled bool   `toml:"enabled"`
	Binary  string `toml:"binary"`
	Model   string `toml:"model,omitempty"`
}

type ClaudeAgentConfig struct {
	Enabled        bool   `toml:"enabled"`
	Binary         string `toml:"binary"`
	Model          string `toml:"model,omitempty"`
	PermissionMode string `toml:"permission_mode,omitempty"`
}

type CustomAgentConfig struct {
	Enabled bool   `toml:"enabled"`
	Command string `toml:"command"`
}

type Paths struct {
	Home         string
	ConfigPath   string
	RegistryPath string
	ProjectsDir  string
	WorktreesDir string
}

func LoadOrCreate() (Config, Paths, error) {
	paths, err := ResolvePaths(Default())
	if err != nil {
		return Config{}, Paths{}, err
	}
	if err := os.MkdirAll(paths.Home, 0o755); err != nil {
		return Config{}, Paths{}, fmt.Errorf("create argora home: %w", err)
	}

	if _, err := os.Stat(paths.ConfigPath); errors.Is(err, os.ErrNotExist) {
		if err := WriteDefault(paths.ConfigPath); err != nil {
			return Config{}, Paths{}, err
		}
	} else if err != nil {
		return Config{}, Paths{}, fmt.Errorf("stat config: %w", err)
	}

	cfg, err := Load(paths.ConfigPath)
	if err != nil {
		return Config{}, Paths{}, err
	}
	paths, err = ResolvePaths(cfg)
	if err != nil {
		return Config{}, Paths{}, err
	}
	if err := os.MkdirAll(paths.WorktreesDir, 0o755); err != nil {
		return Config{}, Paths{}, fmt.Errorf("create worktrees dir: %w", err)
	}
	if err := memory.CreateGlobalMemory(paths.Home); err != nil {
		return Config{}, Paths{}, fmt.Errorf("create global memory: %w", err)
	}
	return cfg, paths, nil
}

func Default() Config {
	worktreesDir := "~/.argora/worktrees"
	if home := os.Getenv(envArgoraHome); home != "" {
		worktreesDir = filepath.Join(home, "worktrees")
	}
	return Config{
		DefaultAgent:              "codex",
		MaxParallelTasks:          3,
		DefaultTaskTimeoutMinutes: 45,
		RequirePlanApproval:       true,
		RequireTaskApproval:       true,
		RequireReview:             true,
		RequireTests:              true,
		Paths: PathsConfig{
			WorktreesDir: worktreesDir,
		},
		Git: GitConfig{
			BranchPrefix: "argora",
		},
		Memory: MemoryConfig{
			AutoApply: false,
		},
		Language: LanguageConfig{
			OwnerLanguage:       "auto",
			EngineeringLanguage: "en-US",
		},
		Agents: AgentsConfig{
			Codex: CodexAgentConfig{
				Enabled: true,
				Binary:  "codex",
			},
			Claude: ClaudeAgentConfig{
				Enabled:        false,
				Binary:         "claude",
				PermissionMode: "plan",
			},
			Custom: CustomAgentConfig{
				Enabled: false,
				Command: "",
			},
		},
	}
}

func Load(path string) (Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return Config{}, fmt.Errorf("read config: %w", err)
	}
	data = bytes.TrimPrefix(data, []byte{0xEF, 0xBB, 0xBF})
	cfg := Default()
	if err := toml.Unmarshal(data, &cfg); err != nil {
		return Config{}, fmt.Errorf("parse config: %w", err)
	}
	return cfg, nil
}

func LoadOverlay(path string, base Config) (Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return Config{}, fmt.Errorf("read config: %w", err)
	}
	data = bytes.TrimPrefix(data, []byte{0xEF, 0xBB, 0xBF})
	cfg := base
	if err := toml.Unmarshal(data, &cfg); err != nil {
		return Config{}, fmt.Errorf("parse config: %w", err)
	}
	return cfg, nil
}

func WriteDefault(path string) error {
	return Write(path, Default())
}

func Write(path string, cfg Config) error {
	data, err := toml.Marshal(cfg)
	if err != nil {
		return fmt.Errorf("marshal config: %w", err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fmt.Errorf("create config dir: %w", err)
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		return fmt.Errorf("write config: %w", err)
	}
	return nil
}

func ProjectConfigPath(projectMemoryPath string) string {
	return filepath.Join(projectMemoryPath, "config.toml")
}

func EnsureProjectConfig(projectMemoryPath string) (string, error) {
	path := ProjectConfigPath(projectMemoryPath)
	if _, err := os.Stat(path); err == nil {
		return path, nil
	} else if err != nil && !errors.Is(err, os.ErrNotExist) {
		return "", fmt.Errorf("stat project config: %w", err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return "", fmt.Errorf("create project config dir: %w", err)
	}
	template := `# Project-local Argora configuration.
# Values set here override ~/.argora/config.toml for this repository only.
#
# Example:
# default_agent = "claude"
#
# [paths]
# worktrees_dir = ".argora/worktrees"
#
# [language]
# owner_language = "auto" # auto, zh-CN, or en-US
# engineering_language = "en-US"
#
# [agents.claude]
# enabled = true
# binary = "claude"
# permission_mode = "acceptEdits"

[paths]
worktrees_dir = ".argora/worktrees"
`
	if err := os.WriteFile(path, []byte(template), 0o644); err != nil {
		return "", fmt.Errorf("write project config: %w", err)
	}
	return path, nil
}

func LoadProject(projectMemoryPath string, base Config) (Config, string, error) {
	path := ProjectConfigPath(projectMemoryPath)
	if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
		return base, path, nil
	} else if err != nil {
		return Config{}, "", fmt.Errorf("stat project config: %w", err)
	}
	cfg, err := LoadOverlay(path, base)
	if err != nil {
		return Config{}, "", err
	}
	return cfg, path, nil
}

func ResolvePaths(cfg Config) (Paths, error) {
	home, err := ArgoraHome()
	if err != nil {
		return Paths{}, err
	}
	worktreesDir, err := ExpandPath(cfg.Paths.WorktreesDir)
	if err != nil {
		return Paths{}, err
	}
	return Paths{
		Home:         home,
		ConfigPath:   filepath.Join(home, "config.toml"),
		RegistryPath: filepath.Join(home, "registry.json"),
		ProjectsDir:  "",
		WorktreesDir: worktreesDir,
	}, nil
}

func ResolveProjectPaths(cfg Config, repoRoot string) (Paths, error) {
	paths, err := ResolvePaths(cfg)
	if err != nil {
		return Paths{}, err
	}
	worktreesDir := strings.TrimSpace(cfg.Paths.WorktreesDir)
	if worktreesDir == "" {
		return Paths{}, errors.New("worktrees dir is empty")
	}
	if isRelativeLocalPath(worktreesDir) {
		repoAbs, err := filepath.Abs(repoRoot)
		if err != nil {
			return Paths{}, fmt.Errorf("resolve repo root: %w", err)
		}
		resolved, err := filepath.Abs(filepath.Join(repoAbs, worktreesDir))
		if err != nil {
			return Paths{}, fmt.Errorf("resolve project worktrees dir: %w", err)
		}
		if !pathWithin(resolved, repoAbs) {
			return Paths{}, fmt.Errorf("project worktrees_dir %q escapes repository root", worktreesDir)
		}
		paths.WorktreesDir = resolved
	}
	return paths, nil
}

func ArgoraHome() (string, error) {
	if home := os.Getenv(envArgoraHome); home != "" {
		return filepath.Abs(home)
	}
	userHome, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("resolve user home: %w", err)
	}
	return filepath.Join(userHome, ".argora"), nil
}

func isRelativeLocalPath(path string) bool {
	return path != "" && !filepath.IsAbs(path) && path != "~" && !strings.HasPrefix(path, "~/") && !strings.HasPrefix(path, `~\`)
}

func pathWithin(path, root string) bool {
	path = filepath.Clean(path)
	root = filepath.Clean(root)
	rel, err := filepath.Rel(root, path)
	if err != nil {
		return false
	}
	return rel == "." || (rel != "" && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)))
}

func ExpandPath(path string) (string, error) {
	if path == "" {
		return "", errors.New("path is empty")
	}
	if path == "~" {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", fmt.Errorf("resolve user home: %w", err)
		}
		return home, nil
	}
	if strings.HasPrefix(path, "~/") || strings.HasPrefix(path, `~\`) {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", fmt.Errorf("resolve user home: %w", err)
		}
		return filepath.Join(home, path[2:]), nil
	}
	return filepath.Abs(path)
}
