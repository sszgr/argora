package guides

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"argora/internal/registry"
)

const maxGuideBytes = 16 * 1024

var repoGuideFiles = []string{"AGENTS.md", "CLAUDE.md"}
var globalMemoryFiles = []string{
	"memory/core.md",
	"memory/policies.md",
	"memory/preferences.md",
	"memory/learnings.md",
}
var projectMemoryFiles = []string{
	"overview.md",
	"architecture.md",
	"coding-standards.md",
	"testing.md",
	"security.md",
}

type RoleDefinition struct {
	ID      string `json:"id"`
	Label   string `json:"label"`
	RelPath string `json:"rel_path"`
}

var roleDefinitions = []RoleDefinition{
	{ID: "planner", Label: "Planner", RelPath: filepath.Join("roles", "planner.md")},
	{ID: "product", Label: "Product", RelPath: filepath.Join("roles", "product.md")},
	{ID: "design", Label: "Design", RelPath: filepath.Join("roles", "design.md")},
	{ID: "worker", Label: "Worker", RelPath: filepath.Join("roles", "worker.md")},
	{ID: "frontend", Label: "Frontend", RelPath: filepath.Join("roles", "frontend.md")},
	{ID: "tester", Label: "Tester", RelPath: filepath.Join("roles", "tester.md")},
	{ID: "reviewer", Label: "Reviewer", RelPath: filepath.Join("roles", "reviewer.md")},
	{ID: "integrator", Label: "Integrator", RelPath: filepath.Join("roles", "integrator.md")},
	{ID: "reporter", Label: "Reporter", RelPath: filepath.Join("roles", "reporter.md")},
}

type FileStatus struct {
	ID      string `json:"id,omitempty"`
	Label   string `json:"label,omitempty"`
	RelPath string `json:"rel_path"`
	Path    string `json:"path"`
	Exists  bool   `json:"exists"`
}

type Status struct {
	GlobalMemoryFiles  []string
	RepoGuideFiles     []string
	ProjectMemoryFiles []string
	RoleMemoryFiles    []string
	Global             []FileStatus `json:"global,omitempty"`
	RepoGuides         []FileStatus `json:"repo_guides,omitempty"`
	Project            []FileStatus `json:"project,omitempty"`
	Roles              []FileStatus `json:"roles,omitempty"`
}

func BuildContext(project registry.Project, role string) string {
	role = NormalizeRole(role)
	var sections []string
	if global := LoadGlobalMemory(); global != "" {
		sections = append(sections, "## Global Argora Memory\n\n"+global)
	}
	if repoGuides := LoadRepoGuides(project.RepoPath); repoGuides != "" {
		sections = append(sections, "## Repository Agent Guides\n\n"+repoGuides)
	}
	if projectMemory := LoadProjectMemory(project); projectMemory != "" {
		sections = append(sections, "## Project Memory\n\n"+projectMemory)
	}
	if roleMemory := LoadRoleMemory(project, role); roleMemory != "" {
		sections = append(sections, fmt.Sprintf("## Role Memory: %s\n\n%s", strings.TrimSpace(role), roleMemory))
	}
	return strings.Join(sections, "\n\n")
}

func Inspect(project registry.Project) Status {
	home, _ := argoraHome()
	projectRoot := projectMemoryPath(project)
	return Status{
		GlobalMemoryFiles:  existingFiles(home, globalMemoryFiles),
		RepoGuideFiles:     existingFiles(project.RepoPath, repoGuideFiles),
		ProjectMemoryFiles: existingFiles(projectRoot, projectMemoryFiles),
		RoleMemoryFiles:    existingRoleFiles(projectRoot),
		Global:             inspectFiles(home, memoryFileDefinitions(globalMemoryFiles)),
		RepoGuides:         inspectFiles(project.RepoPath, guideFileDefinitions()),
		Project:            inspectFiles(projectRoot, memoryFileDefinitions(projectMemoryFiles)),
		Roles:              inspectRoleFiles(projectRoot),
	}
}

func RoleDefinitions() []RoleDefinition {
	out := make([]RoleDefinition, len(roleDefinitions))
	copy(out, roleDefinitions)
	return out
}

func RoleIDs() []string {
	out := make([]string, 0, len(roleDefinitions))
	for _, role := range roleDefinitions {
		out = append(out, role.ID)
	}
	return out
}

func ValidRole(role string) bool {
	return NormalizeRole(role) != ""
}

func NormalizeRole(role string) string {
	role = strings.ToLower(strings.TrimSpace(role))
	for _, candidate := range roleDefinitions {
		if role == candidate.ID {
			return candidate.ID
		}
	}
	return ""
}

func LoadGlobalMemory() string {
	home, err := argoraHome()
	if err != nil {
		return ""
	}
	return loadNamedFiles(home, globalMemoryFiles)
}

func LoadRepoGuides(repoRoot string) string {
	repoRoot = strings.TrimSpace(repoRoot)
	if repoRoot == "" {
		return ""
	}
	return loadNamedFiles(repoRoot, repoGuideFiles)
}

func LoadProjectMemory(project registry.Project) string {
	root := projectMemoryPath(project)
	if root == "" {
		return ""
	}
	return loadNamedFiles(root, projectMemoryFiles)
}

func LoadRoleMemory(project registry.Project, role string) string {
	role = NormalizeRole(role)
	if role == "" {
		return ""
	}
	root := projectMemoryPath(project)
	if root == "" {
		return ""
	}
	content, ok := readGuide(filepath.Join(root, "roles", role+".md"))
	if !ok {
		return ""
	}
	return content
}

func FormatForPrompt(context string) string {
	context = strings.TrimSpace(context)
	if context == "" {
		return ""
	}
	return "\nArgora context:\n" + context + "\n"
}

func loadNamedFiles(root string, names []string) string {
	var sections []string
	for _, name := range names {
		content, ok := readGuide(filepath.Join(root, name))
		if !ok {
			continue
		}
		sections = append(sections, fmt.Sprintf("### %s\n\n%s", filepath.ToSlash(name), content))
	}
	return strings.Join(sections, "\n\n")
}

func existingFiles(root string, names []string) []string {
	if strings.TrimSpace(root) == "" {
		return nil
	}
	var out []string
	for _, name := range names {
		if _, ok := readGuide(filepath.Join(root, name)); ok {
			out = append(out, filepath.ToSlash(name))
		}
	}
	return out
}

func existingRoleFiles(root string) []string {
	if strings.TrimSpace(root) == "" {
		return nil
	}
	dir := filepath.Join(root, "roles")
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var out []string
	for _, entry := range entries {
		if entry.IsDir() || !strings.EqualFold(filepath.Ext(entry.Name()), ".md") {
			continue
		}
		if _, ok := readGuide(filepath.Join(dir, entry.Name())); ok {
			out = append(out, filepath.ToSlash(filepath.Join("roles", entry.Name())))
		}
	}
	return out
}

func inspectRoleFiles(root string) []FileStatus {
	defs := make([]FileStatus, 0, len(roleDefinitions))
	for _, role := range roleDefinitions {
		defs = append(defs, FileStatus{ID: role.ID, Label: role.Label, RelPath: filepath.ToSlash(role.RelPath)})
	}
	return inspectFiles(root, defs)
}

func memoryFileDefinitions(relPaths []string) []FileStatus {
	out := make([]FileStatus, 0, len(relPaths))
	for _, relPath := range relPaths {
		id := strings.TrimSuffix(filepath.Base(relPath), filepath.Ext(relPath))
		out = append(out, FileStatus{
			ID:      id,
			Label:   strings.Title(strings.ReplaceAll(id, "-", " ")),
			RelPath: filepath.ToSlash(relPath),
		})
	}
	return out
}

func guideFileDefinitions() []FileStatus {
	return []FileStatus{
		{ID: "agents", Label: "AGENTS.md", RelPath: "AGENTS.md"},
		{ID: "claude", Label: "CLAUDE.md", RelPath: "CLAUDE.md"},
	}
}

func inspectFiles(root string, defs []FileStatus) []FileStatus {
	out := make([]FileStatus, 0, len(defs))
	for _, def := range defs {
		status := def
		if strings.TrimSpace(root) != "" {
			status.Path = filepath.Join(root, filepath.FromSlash(def.RelPath))
			_, status.Exists = readGuide(status.Path)
		}
		out = append(out, status)
	}
	return out
}

func projectMemoryPath(project registry.Project) string {
	if strings.TrimSpace(project.MemoryPath) != "" {
		return project.MemoryPath
	}
	if strings.TrimSpace(project.RepoPath) != "" {
		return filepath.Join(project.RepoPath, ".argora")
	}
	return ""
}

func argoraHome() (string, error) {
	if home := os.Getenv("ARGORA_HOME"); home != "" {
		return filepath.Abs(home)
	}
	userHome, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(userHome, ".argora"), nil
}

func readGuide(path string) (string, bool) {
	info, err := os.Stat(path)
	if err != nil || info.IsDir() {
		return "", false
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return "", false
	}
	truncated := false
	if len(data) > maxGuideBytes {
		data = data[:maxGuideBytes]
		truncated = true
	}
	content := strings.TrimSpace(string(data))
	if content == "" {
		return "", false
	}
	if truncated {
		content += "\n\n... truncated ..."
	}
	return content, true
}
