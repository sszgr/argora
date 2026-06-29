package run

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
	"unicode"

	"argora/internal/proposals"
	"argora/internal/taskgraph"
	"argora/internal/textfix"
)

type CreateOptions struct {
	ProjectMemoryPath string
	Idea              string
	Now               time.Time
}

type Record struct {
	ID                string
	Path              string
	IdeaPath          string
	SourceIdeaPath    string
	IntakePath        string
	LanguagePath      string
	ProposalPath      string
	ApprovedPath      string
	PRDPath           string
	PRDWorkspace      string
	ApprovedPRDPath   string
	TaskGraphPath     string
	TasksApprovedPath string
	ProposalWorkspace string
	Summary           string
	HasProposals      bool
	HasApprovedPlan   bool
	HasTaskGraph      bool
}

type TaskApproval struct {
	RunID      string `json:"run_id"`
	Status     string `json:"status"`
	ApprovedAt string `json:"approved_at"`
}

type SourceIdea struct {
	Type         string `json:"type"`
	IdeaID       string `json:"idea_id,omitempty"`
	Revision     string `json:"revision,omitempty"`
	Title        string `json:"title,omitempty"`
	IdeaPath     string `json:"idea_path,omitempty"`
	MetadataPath string `json:"metadata_path,omitempty"`
}

func Create(opts CreateOptions) (Record, error) {
	if opts.Now.IsZero() {
		opts.Now = time.Now()
	}
	id, err := NextID(filepath.Join(opts.ProjectMemoryPath, "runs"), opts.Idea, opts.Now)
	if err != nil {
		return Record{}, err
	}
	record := Record{
		ID:                id,
		Path:              filepath.Join(opts.ProjectMemoryPath, "runs", id),
		IdeaPath:          filepath.Join(opts.ProjectMemoryPath, "runs", id, "idea.md"),
		SourceIdeaPath:    filepath.Join(opts.ProjectMemoryPath, "runs", id, "source-idea.json"),
		IntakePath:        filepath.Join(opts.ProjectMemoryPath, "runs", id, "intake.json"),
		LanguagePath:      filepath.Join(opts.ProjectMemoryPath, "runs", id, "language.json"),
		ProposalPath:      filepath.Join(opts.ProjectMemoryPath, "runs", id, "proposals.md"),
		ProposalWorkspace: filepath.Join(opts.ProjectMemoryPath, "runs", id, "proposals"),
		ApprovedPath:      filepath.Join(opts.ProjectMemoryPath, "runs", id, "approved-plan.md"),
		PRDPath:           filepath.Join(opts.ProjectMemoryPath, "runs", id, "prd.md"),
		PRDWorkspace:      filepath.Join(opts.ProjectMemoryPath, "runs", id, "prd"),
		ApprovedPRDPath:   filepath.Join(opts.ProjectMemoryPath, "runs", id, "approved-prd.md"),
		TaskGraphPath:     filepath.Join(opts.ProjectMemoryPath, "runs", id, "task-graph.json"),
		TasksApprovedPath: filepath.Join(opts.ProjectMemoryPath, "runs", id, "tasks-approved.json"),
		Summary:           strings.TrimSpace(opts.Idea),
	}
	if err := os.MkdirAll(record.Path, 0o755); err != nil {
		return Record{}, fmt.Errorf("create run dir: %w", err)
	}
	if err := os.WriteFile(record.IdeaPath, []byte(RenderIdea(opts.Idea)), 0o644); err != nil {
		return Record{}, fmt.Errorf("write idea.md: %w", err)
	}
	if err := WriteSourceIdea(record, SourceIdea{Type: "inline"}); err != nil {
		return Record{}, fmt.Errorf("write source-idea.json: %w", err)
	}
	return record, nil
}

func WriteSourceIdea(record Record, source SourceIdea) error {
	if strings.TrimSpace(source.Type) == "" {
		source.Type = "inline"
	}
	if strings.TrimSpace(record.SourceIdeaPath) == "" {
		record.SourceIdeaPath = filepath.Join(record.Path, "source-idea.json")
	}
	data, err := json.MarshalIndent(source, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal source idea: %w", err)
	}
	data = append(data, '\n')
	return os.WriteFile(record.SourceIdeaPath, data, 0o644)
}

func LoadSourceIdea(record Record) (SourceIdea, error) {
	path := record.SourceIdeaPath
	if strings.TrimSpace(path) == "" {
		path = filepath.Join(record.Path, "source-idea.json")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return SourceIdea{}, err
	}
	var source SourceIdea
	if err := json.Unmarshal(data, &source); err != nil {
		return SourceIdea{}, fmt.Errorf("parse source idea: %w", err)
	}
	return source, nil
}

func ApproveFromFile(projectMemoryPath, runID, sourcePath string) (Record, error) {
	record, err := Show(projectMemoryPath, runID)
	if err != nil {
		return Record{}, err
	}
	data, err := os.ReadFile(sourcePath)
	if err != nil {
		return Record{}, fmt.Errorf("read approved plan source: %w", err)
	}
	if strings.TrimSpace(string(data)) == "" {
		return Record{}, fmt.Errorf("approved plan source is empty")
	}
	if err := os.WriteFile(record.ApprovedPath, data, 0o644); err != nil {
		return Record{}, fmt.Errorf("write approved-plan.md: %w", err)
	}
	return Show(projectMemoryPath, runID)
}

func ApproveFromProposal(projectMemoryPath, runID, selector string) (Record, error) {
	record, err := Show(projectMemoryPath, runID)
	if err != nil {
		return Record{}, err
	}
	if _, err := os.Stat(record.ProposalWorkspace); err == nil {
		if _, err := proposals.Approve(record.Path, proposals.ResolveID(selector), "current", record.ApprovedPath, time.Now()); err == nil {
			return Show(projectMemoryPath, runID)
		}
	}
	data, err := os.ReadFile(record.ProposalPath)
	if err != nil {
		return Record{}, fmt.Errorf("read proposals.md: %w", err)
	}
	section, err := ExtractProposalSection(string(data), selector)
	if err != nil {
		return Record{}, err
	}
	if err := os.WriteFile(record.ApprovedPath, []byte(section), 0o644); err != nil {
		return Record{}, fmt.Errorf("write approved-plan.md: %w", err)
	}
	return Show(projectMemoryPath, runID)
}

func ExtractProposalSection(markdown, selector string) (string, error) {
	selector = strings.TrimSpace(selector)
	if selector == "" {
		return "", fmt.Errorf("proposal selector must not be empty")
	}
	lines := strings.Split(markdown, "\n")
	start := -1
	level := 0
	for i, line := range lines {
		if !strings.HasPrefix(line, "#") {
			continue
		}
		hashes := headingLevel(line)
		title := strings.TrimSpace(strings.TrimLeft(line, "#"))
		if proposalHeadingMatches(title, selector) {
			start = i
			level = hashes
			break
		}
	}
	if start == -1 {
		return "", fmt.Errorf("proposal %q was not found", selector)
	}
	end := len(lines)
	for i := start + 1; i < len(lines); i++ {
		if strings.HasPrefix(lines[i], "#") && headingLevel(lines[i]) <= level {
			end = i
			break
		}
	}
	section := strings.TrimSpace(strings.Join(lines[start:end], "\n"))
	if section == "" {
		return "", fmt.Errorf("proposal %q is empty", selector)
	}
	return section + "\n", nil
}

func WriteTaskApproval(projectMemoryPath, runID string, now time.Time) (TaskApproval, error) {
	record, err := Show(projectMemoryPath, runID)
	if err != nil {
		return TaskApproval{}, err
	}
	if now.IsZero() {
		now = time.Now()
	}
	approval := TaskApproval{
		RunID:      runID,
		Status:     "approved",
		ApprovedAt: now.Format(time.RFC3339),
	}
	data, err := json.MarshalIndent(approval, "", "  ")
	if err != nil {
		return TaskApproval{}, fmt.Errorf("marshal task approval: %w", err)
	}
	data = append(data, '\n')
	if err := os.WriteFile(record.TasksApprovedPath, data, 0o644); err != nil {
		return TaskApproval{}, fmt.Errorf("write tasks-approved.json: %w", err)
	}
	return approval, nil
}

func NextID(runsDir, idea string, now time.Time) (string, error) {
	base := fmt.Sprintf("%s-run", now.Format("20060102-150405"))
	id := base
	for i := 2; ; i++ {
		if _, err := os.Stat(filepath.Join(runsDir, id)); errors.Is(err, os.ErrNotExist) {
			return id, nil
		} else if err != nil {
			return "", fmt.Errorf("stat run dir: %w", err)
		}
		id = fmt.Sprintf("%s-%d", base, i)
	}
}

func Slug(input string) string {
	var b strings.Builder
	lastSep := false
	for _, r := range strings.ToLower(input) {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			b.WriteRune(r)
			lastSep = false
		case unicode.IsSpace(r), r == '-', r == '_':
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
		if b.Len() >= 48 {
			break
		}
	}
	out := strings.Trim(b.String(), "-")
	if out == "" {
		return "idea"
	}
	return out
}

func RenderIdea(idea string) string {
	idea = strings.TrimSpace(textfix.RepairLikelyUTF8AsGBK(idea))
	return fmt.Sprintf(`# User Idea

%s

## Supervisor Interpretation

Pending proposal generation. Argora records the raw idea here, then proposal and planning artifacts capture the operational interpretation.

## Assumptions

- Pending proposal generation.

## Obvious Risks

- Pending proposal generation.

## Questions Needing User Confirmation

- None recorded yet. Argora should raise a decision gate later only for direction, risk, scope, blocker, final submit, or memory-policy decisions.
`, idea)
}

func List(projectMemoryPath string) ([]Record, error) {
	runsDir := filepath.Join(projectMemoryPath, "runs")
	entries, err := os.ReadDir(runsDir)
	if errors.Is(err, os.ErrNotExist) {
		return []Record{}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read runs dir: %w", err)
	}
	var records []Record
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		record, err := Show(projectMemoryPath, entry.Name())
		if err != nil {
			return nil, err
		}
		records = append(records, record)
	}
	sort.Slice(records, func(i, j int) bool {
		return records[i].ID > records[j].ID
	})
	return records, nil
}

func Show(projectMemoryPath, id string) (Record, error) {
	path := filepath.Join(projectMemoryPath, "runs", id)
	info, err := os.Stat(path)
	if err != nil {
		return Record{}, fmt.Errorf("find run %q: %w", id, err)
	}
	if !info.IsDir() {
		return Record{}, fmt.Errorf("run %q is not a directory", id)
	}
	ideaPath := filepath.Join(path, "idea.md")
	sourceIdeaPath := filepath.Join(path, "source-idea.json")
	intakePath := filepath.Join(path, "intake.json")
	languagePath := filepath.Join(path, "language.json")
	proposalPath := filepath.Join(path, "proposals.md")
	proposalWorkspace := filepath.Join(path, "proposals")
	approvedPath := filepath.Join(path, "approved-plan.md")
	prdPath := filepath.Join(path, "prd.md")
	prdWorkspace := filepath.Join(path, "prd")
	approvedPRDPath := filepath.Join(path, "approved-prd.md")
	taskGraphPath := filepath.Join(path, "task-graph.json")
	tasksApprovedPath := filepath.Join(path, "tasks-approved.json")
	return Record{
		ID:                id,
		Path:              path,
		IdeaPath:          ideaPath,
		SourceIdeaPath:    sourceIdeaPath,
		IntakePath:        intakePath,
		LanguagePath:      languagePath,
		ProposalPath:      proposalPath,
		ProposalWorkspace: proposalWorkspace,
		ApprovedPath:      approvedPath,
		PRDPath:           prdPath,
		PRDWorkspace:      prdWorkspace,
		ApprovedPRDPath:   approvedPRDPath,
		TaskGraphPath:     taskGraphPath,
		TasksApprovedPath: tasksApprovedPath,
		Summary:           ideaSummary(ideaPath),
		HasProposals:      fileExists(proposalPath),
		HasApprovedPlan:   fileExists(approvedPath),
		HasTaskGraph:      hasValidTaskGraph(taskGraphPath, id),
	}, nil
}

func ideaSummary(path string) string {
	data, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		return line
	}
	return ""
}

func fileExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

func hasValidTaskGraph(path, runID string) bool {
	graph, err := taskgraph.Load(path)
	return err == nil && taskgraph.Validate(graph, runID) == nil
}

func headingLevel(line string) int {
	level := 0
	for _, r := range line {
		if r != '#' {
			break
		}
		level++
	}
	return level
}

func proposalHeadingMatches(title, selector string) bool {
	titleFold := strings.ToLower(strings.TrimSpace(title))
	selectorFold := strings.ToLower(strings.TrimSpace(selector))
	if titleFold == selectorFold {
		return true
	}
	if len(selectorFold) == 1 && selectorFold[0] >= 'a' && selectorFold[0] <= 'z' {
		proposalNumber := int(selectorFold[0]-'a') + 1
		return strings.Contains(titleFold, "proposal "+selectorFold) ||
			strings.Contains(titleFold, fmt.Sprintf("proposal %d", proposalNumber))
	}
	return strings.Contains(titleFold, selectorFold)
}
