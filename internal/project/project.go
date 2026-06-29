package project

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"
	"unicode"

	"argora/internal/config"
	"argora/internal/memory"
	"argora/internal/registry"
)

const (
	projectDirName  = ".argora"
	projectFileName = "project.json"

	defaultGitUserName  = "argora"
	defaultGitUserEmail = "argora@sszgr.com"
)

var validProjectID = regexp.MustCompile(`^[a-z0-9_-]+$`)

type File struct {
	ProjectID string `json:"project_id"`
	Version   int    `json:"version"`
}

type InitOptions struct {
	ExternalOnly bool
	ProjectID    string
	Name         string
}

type InitResult struct {
	Entry           registry.Project
	ProjectFilePath string
	GitInitialized  bool
}

func Init(ctx context.Context, cfg config.Config, paths config.Paths, opts InitOptions) (InitResult, error) {
	_ = cfg
	repoRoot, initialized, err := ensureGitRepository(ctx, ".")
	if err != nil {
		return InitResult{}, err
	}

	id := opts.ProjectID
	if id == "" {
		id = SanitizeProjectID(filepath.Base(repoRoot))
	}
	if err := ValidateProjectID(id); err != nil {
		return InitResult{}, err
	}

	name := opts.Name
	if name == "" {
		name = DefaultProjectName(id)
	}

	projectDir := ProjectDir(repoRoot)
	projectMemoryPath := projectDir
	if err := memory.CreateProjectMemory(projectMemoryPath, name); err != nil {
		return InitResult{}, err
	}
	if err := ensureGitExclude(repoRoot, projectDirName+"/"); err != nil {
		return InitResult{}, err
	}
	if !opts.ExternalOnly {
		if err := WriteFile(ProjectFilePath(repoRoot), File{ProjectID: id, Version: 1}); err != nil {
			return InitResult{}, err
		}
	}

	reg, err := registry.LoadOrCreate(paths.RegistryPath)
	if err != nil {
		return InitResult{}, err
	}
	now := time.Now()
	entry := reg.Upsert(registry.Project{
		ID:         id,
		Name:       name,
		RepoPath:   repoRoot,
		RemoteURL:  remoteURL(ctx, repoRoot),
		MemoryPath: projectMemoryPath,
	}, now)
	if err := reg.Save(paths.RegistryPath); err != nil {
		return InitResult{}, err
	}

	return InitResult{
		Entry:           entry,
		ProjectFilePath: ProjectFilePath(repoRoot),
		GitInitialized:  initialized,
	}, nil
}

func Current(reg *registry.Registry) (registry.Project, error) {
	repoRoot, err := DetectGitRoot(".")
	if err != nil {
		return registry.Project{}, err
	}

	if file, err := ReadFile(ProjectFilePath(repoRoot)); err == nil {
		if entry, ok := reg.FindByID(file.ProjectID); ok {
			return entry, nil
		}
		return registry.Project{}, fmt.Errorf("project file references unregistered project %q", file.ProjectID)
	} else if !errors.Is(err, os.ErrNotExist) {
		return registry.Project{}, err
	}

	if entry, ok := reg.FindByRepoPath(repoRoot); ok {
		return entry, nil
	}
	return registry.Project{}, fmt.Errorf("current repository is not registered")
}

func ProjectDir(repoRoot string) string {
	return filepath.Join(repoRoot, projectDirName)
}

func ProjectFilePath(repoRoot string) string {
	return filepath.Join(ProjectDir(repoRoot), projectFileName)
}

func ensureGitExclude(repoRoot, pattern string) error {
	excludePath := filepath.Join(repoRoot, ".git", "info", "exclude")
	data, err := os.ReadFile(excludePath)
	if errors.Is(err, os.ErrNotExist) {
		if err := os.MkdirAll(filepath.Dir(excludePath), 0o755); err != nil {
			return fmt.Errorf("create git exclude dir: %w", err)
		}
	} else if err != nil {
		return fmt.Errorf("read git exclude: %w", err)
	}
	for _, line := range strings.Split(string(data), "\n") {
		if strings.TrimSpace(line) == pattern {
			return nil
		}
	}
	content := string(data)
	if strings.TrimSpace(content) != "" && !strings.HasSuffix(content, "\n") {
		content += "\n"
	}
	content += pattern + "\n"
	if err := os.WriteFile(excludePath, []byte(content), 0o644); err != nil {
		return fmt.Errorf("write git exclude: %w", err)
	}
	return nil
}

func DetectGitRoot(start string) (string, error) {
	dir, err := filepath.Abs(start)
	if err != nil {
		return "", fmt.Errorf("resolve start path: %w", err)
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, ".git")); err == nil {
			return filepath.Clean(dir), nil
		} else if !errors.Is(err, os.ErrNotExist) {
			return "", fmt.Errorf("stat .git: %w", err)
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", fmt.Errorf("not inside a git repository")
		}
		dir = parent
	}
}

func ensureGitRepository(ctx context.Context, start string) (string, bool, error) {
	repoRoot, err := DetectGitRoot(start)
	if err == nil {
		return repoRoot, false, nil
	}
	if !strings.Contains(err.Error(), "not inside a git repository") {
		return "", false, err
	}

	dir, absErr := filepath.Abs(start)
	if absErr != nil {
		return "", false, fmt.Errorf("resolve start path: %w", absErr)
	}
	if err := runGit(ctx, dir, "init"); err != nil {
		return "", false, err
	}
	if err := runGit(ctx, dir, "config", "user.name", defaultGitUserName); err != nil {
		return "", false, err
	}
	if err := runGit(ctx, dir, "config", "user.email", defaultGitUserEmail); err != nil {
		return "", false, err
	}
	repoRoot, err = DetectGitRoot(dir)
	if err != nil {
		return "", false, err
	}
	return repoRoot, true, nil
}

func runGit(ctx context.Context, dir string, args ...string) error {
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("git %s: %w: %s", strings.Join(args, " "), err, strings.TrimSpace(string(out)))
	}
	return nil
}

func SanitizeProjectID(input string) string {
	var b strings.Builder
	lastSep := false
	for _, r := range strings.ToLower(input) {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			b.WriteRune(r)
			lastSep = false
		case r == '_' || r == '-':
			if !lastSep {
				b.WriteRune(r)
				lastSep = true
			}
		case unicode.IsSpace(r) || r == '.':
			if !lastSep {
				b.WriteRune('-')
				lastSep = true
			}
		default:
			if !lastSep {
				b.WriteRune('-')
				lastSep = true
			}
		}
	}
	out := strings.Trim(b.String(), "-_")
	if out == "" {
		return "project"
	}
	return out
}

func ValidateProjectID(id string) error {
	if !validProjectID.MatchString(id) {
		return fmt.Errorf("project id %q must contain only lowercase letters, numbers, dashes, and underscores", id)
	}
	return nil
}

func DefaultProjectName(id string) string {
	parts := strings.FieldsFunc(id, func(r rune) bool { return r == '-' || r == '_' })
	for i, part := range parts {
		if part == "" {
			continue
		}
		parts[i] = strings.ToUpper(part[:1]) + part[1:]
	}
	if len(parts) == 0 {
		return "Project"
	}
	return strings.Join(parts, " ")
}

func WriteFile(path string, file File) error {
	data, err := json.MarshalIndent(file, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal project file: %w", err)
	}
	data = append(data, '\n')
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fmt.Errorf("create project file dir: %w", err)
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		return fmt.Errorf("write project file: %w", err)
	}
	return nil
}

func ReadFile(path string) (File, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return File{}, err
	}
	var file File
	if err := json.Unmarshal(data, &file); err != nil {
		return File{}, fmt.Errorf("parse project file: %w", err)
	}
	return file, nil
}

func remoteURL(ctx context.Context, repoRoot string) string {
	cmd := exec.CommandContext(ctx, "git", "config", "--get", "remote.origin.url")
	cmd.Dir = repoRoot
	out, err := cmd.Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}
