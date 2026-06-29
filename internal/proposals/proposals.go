package proposals

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

type Metadata struct {
	ID              string `json:"id"`
	Title           string `json:"title"`
	CurrentRevision string `json:"current_revision"`
	Status          string `json:"status"`
	CreatedAt       string `json:"created_at"`
	UpdatedAt       string `json:"updated_at"`
}

type Proposal struct {
	Metadata Metadata
	Path     string
}

type Review struct {
	ProposalID          string   `json:"proposal_id,omitempty"`
	Revision            string   `json:"revision,omitempty"`
	Verdict             string   `json:"verdict"`
	Summary             string   `json:"summary"`
	Risks               []string `json:"risks"`
	RevisionSuggestions []string `json:"revision_suggestions"`
	Confidence          float64  `json:"confidence"`
}

func WorkspacePath(runPath string) string {
	return filepath.Join(runPath, "proposals")
}

func InitializeFromSummary(runPath string, now time.Time) ([]Proposal, error) {
	if now.IsZero() {
		now = time.Now()
	}
	summaryPath := filepath.Join(runPath, "proposals.md")
	data, err := os.ReadFile(summaryPath)
	if err != nil {
		return nil, fmt.Errorf("read proposals.md: %w", err)
	}
	sections := splitSections(string(data))
	if len(sections) == 0 {
		sections = []section{{Title: "Proposal A", Body: strings.TrimSpace(string(data))}}
	}
	out := make([]Proposal, 0, len(sections))
	for i, section := range sections {
		id := proposalID(section.Title, i)
		dir := filepath.Join(WorkspacePath(runPath), id)
		proposalPath := filepath.Join(dir, "proposal.md")
		if err := os.MkdirAll(filepath.Join(dir, "revisions"), 0o755); err != nil {
			return nil, fmt.Errorf("create proposal dir: %w", err)
		}
		if err := os.MkdirAll(filepath.Join(dir, "reviews"), 0o755); err != nil {
			return nil, fmt.Errorf("create proposal reviews dir: %w", err)
		}
		body := strings.TrimSpace(section.Body)
		if body == "" {
			body = "# " + section.Title
		}
		body += "\n"
		if err := os.WriteFile(proposalPath, []byte(body), 0o644); err != nil {
			return nil, fmt.Errorf("write proposal: %w", err)
		}
		revisionPath := filepath.Join(dir, "revisions", "001.md")
		if err := os.WriteFile(revisionPath, []byte(body), 0o644); err != nil {
			return nil, fmt.Errorf("write initial proposal revision: %w", err)
		}
		meta := Metadata{
			ID:              id,
			Title:           section.Title,
			CurrentRevision: "001",
			Status:          "draft",
			CreatedAt:       now.Format(time.RFC3339),
			UpdatedAt:       now.Format(time.RFC3339),
		}
		if err := SaveMetadata(dir, meta); err != nil {
			return nil, err
		}
		out = append(out, Proposal{Metadata: meta, Path: proposalPath})
	}
	return out, nil
}

func List(runPath string) ([]Proposal, error) {
	root := WorkspacePath(runPath)
	entries, err := os.ReadDir(root)
	if os.IsNotExist(err) {
		return []Proposal{}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read proposals workspace: %w", err)
	}
	var out []Proposal
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		dir := filepath.Join(root, entry.Name())
		meta, err := LoadMetadata(dir)
		if err != nil {
			return nil, err
		}
		out = append(out, Proposal{Metadata: meta, Path: filepath.Join(dir, "proposal.md")})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Metadata.ID < out[j].Metadata.ID })
	return out, nil
}

func Show(runPath, id, revision string) (string, string, Metadata, error) {
	id = ResolveID(id)
	dir := filepath.Join(WorkspacePath(runPath), id)
	meta, err := LoadMetadata(dir)
	if err != nil {
		return "", "", Metadata{}, err
	}
	path := filepath.Join(dir, "proposal.md")
	if strings.TrimSpace(revision) != "" && revision != "current" {
		path = filepath.Join(dir, "revisions", revision+".md")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return "", "", Metadata{}, fmt.Errorf("read proposal: %w", err)
	}
	return string(data), path, meta, nil
}

func AddRevision(runPath, id string, content []byte, now time.Time) (string, string, error) {
	id = ResolveID(id)
	if now.IsZero() {
		now = time.Now()
	}
	dir := filepath.Join(WorkspacePath(runPath), id)
	meta, err := LoadMetadata(dir)
	if err != nil {
		return "", "", err
	}
	next := nextRevisionID(dir)
	body := strings.TrimSpace(string(content))
	if body == "" {
		return "", "", fmt.Errorf("proposal revision is empty")
	}
	body += "\n"
	revisionPath := filepath.Join(dir, "revisions", next+".md")
	if err := os.WriteFile(revisionPath, []byte(body), 0o644); err != nil {
		return "", "", fmt.Errorf("write proposal revision: %w", err)
	}
	proposalPath := filepath.Join(dir, "proposal.md")
	if err := os.WriteFile(proposalPath, []byte(body), 0o644); err != nil {
		return "", "", fmt.Errorf("write current proposal: %w", err)
	}
	meta.CurrentRevision = next
	meta.Status = "revised"
	meta.UpdatedAt = now.Format(time.RFC3339)
	if err := SaveMetadata(dir, meta); err != nil {
		return "", "", err
	}
	return next, proposalPath, nil
}

func Approve(runPath, id, revision, approvedPath string, now time.Time) (string, error) {
	id = ResolveID(id)
	body, sourcePath, meta, err := Show(runPath, id, revision)
	if err != nil {
		return "", err
	}
	if strings.TrimSpace(body) == "" {
		return "", fmt.Errorf("proposal %q is empty", id)
	}
	if err := os.WriteFile(approvedPath, []byte(body), 0o644); err != nil {
		return "", fmt.Errorf("write approved plan: %w", err)
	}
	dir := filepath.Join(WorkspacePath(runPath), id)
	if now.IsZero() {
		now = time.Now()
	}
	if strings.TrimSpace(revision) != "" && revision != "current" {
		meta.CurrentRevision = revision
	}
	meta.Status = "approved"
	meta.UpdatedAt = now.Format(time.RFC3339)
	if err := SaveMetadata(dir, meta); err != nil {
		return "", err
	}
	return sourcePath, nil
}

func ResolveID(selector string) string {
	selector = strings.TrimSpace(selector)
	if selector == "" {
		return selector
	}
	lower := strings.ToLower(selector)
	if strings.HasPrefix(lower, "proposal-") {
		return lower
	}
	if len(lower) == 1 && lower[0] >= 'a' && lower[0] <= 'z' {
		return "proposal-" + lower
	}
	return lower
}

func LoadReview(path string) (Review, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return Review{}, fmt.Errorf("read proposal review: %w", err)
	}
	var review Review
	if err := json.Unmarshal(data, &review); err != nil {
		return Review{}, fmt.Errorf("parse proposal review: %w", err)
	}
	NormalizeReview(&review)
	return review, nil
}

func ValidateReview(review Review) error {
	switch review.Verdict {
	case "pass", "revise", "reject":
	default:
		return fmt.Errorf("invalid proposal review verdict %q", review.Verdict)
	}
	if strings.TrimSpace(review.Summary) == "" {
		return fmt.Errorf("proposal review summary must not be empty")
	}
	if review.Confidence < 0 || review.Confidence > 1 {
		return fmt.Errorf("proposal review confidence must be between 0 and 1")
	}
	return nil
}

func SaveReview(path string, review Review) error {
	NormalizeReview(&review)
	data, err := json.MarshalIndent(review, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal proposal review: %w", err)
	}
	data = append(data, '\n')
	return os.WriteFile(path, data, 0o644)
}

func NormalizeReview(review *Review) {
	if review.Risks == nil {
		review.Risks = []string{}
	}
	if review.RevisionSuggestions == nil {
		review.RevisionSuggestions = []string{}
	}
}

func SaveMetadata(dir string, meta Metadata) error {
	data, err := json.MarshalIndent(meta, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal proposal metadata: %w", err)
	}
	data = append(data, '\n')
	if err := os.WriteFile(filepath.Join(dir, "metadata.json"), data, 0o644); err != nil {
		return fmt.Errorf("write proposal metadata: %w", err)
	}
	return nil
}

func LoadMetadata(dir string) (Metadata, error) {
	data, err := os.ReadFile(filepath.Join(dir, "metadata.json"))
	if err != nil {
		return Metadata{}, fmt.Errorf("read proposal metadata: %w", err)
	}
	var meta Metadata
	if err := json.Unmarshal(data, &meta); err != nil {
		return Metadata{}, fmt.Errorf("parse proposal metadata: %w", err)
	}
	return meta, nil
}

type section struct {
	Title string
	Body  string
}

func splitSections(markdown string) []section {
	lines := strings.Split(markdown, "\n")
	var starts []int
	for i, line := range lines {
		if !strings.HasPrefix(line, "##") || strings.HasPrefix(line, "###") {
			continue
		}
		title := strings.TrimSpace(strings.TrimLeft(line, "#"))
		if strings.Contains(strings.ToLower(title), "proposal") {
			starts = append(starts, i)
		}
	}
	var out []section
	for i, start := range starts {
		end := len(lines)
		if i+1 < len(starts) {
			end = starts[i+1]
		}
		title := strings.TrimSpace(strings.TrimLeft(lines[start], "#"))
		out = append(out, section{Title: title, Body: strings.TrimSpace(strings.Join(lines[start:end], "\n"))})
	}
	return out
}

func proposalID(title string, index int) string {
	title = strings.ToLower(strings.TrimSpace(title))
	if strings.Contains(title, "proposal a") || strings.Contains(title, "proposal 1") {
		return "proposal-a"
	}
	if strings.Contains(title, "proposal b") || strings.Contains(title, "proposal 2") {
		return "proposal-b"
	}
	if strings.Contains(title, "proposal c") || strings.Contains(title, "proposal 3") {
		return "proposal-c"
	}
	if strings.Contains(title, "proposal d") || strings.Contains(title, "proposal 4") {
		return "proposal-d"
	}
	return fmt.Sprintf("proposal-%c", 'a'+rune(index))
}

func nextRevisionID(dir string) string {
	matches, _ := filepath.Glob(filepath.Join(dir, "revisions", "*.md"))
	max := 0
	for _, match := range matches {
		base := strings.TrimSuffix(filepath.Base(match), ".md")
		var n int
		if _, err := fmt.Sscanf(base, "%03d", &n); err == nil && n > max {
			max = n
		}
	}
	return fmt.Sprintf("%03d", max+1)
}
