package prd

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"argora/internal/artifacts"
)

const (
	StatusDraft    = "draft"
	StatusRevised  = "revised"
	StatusApproved = "approved"
)

type Metadata struct {
	RunID                  string `json:"run_id"`
	Status                 string `json:"status"`
	CurrentRevision        string `json:"current_revision"`
	ApprovedRevision       string `json:"approved_revision,omitempty"`
	SourceProposalID       string `json:"source_proposal_id,omitempty"`
	SourceProposalRevision string `json:"source_proposal_revision,omitempty"`
	SourceProposalPath     string `json:"source_proposal_path,omitempty"`
	CreatedAt              string `json:"created_at"`
	UpdatedAt              string `json:"updated_at"`
	ApprovedAt             string `json:"approved_at,omitempty"`
}

type Revision struct {
	ID       string `json:"id"`
	Path     string `json:"path"`
	Current  bool   `json:"current"`
	Approved bool   `json:"approved"`
}

type Message struct {
	Time     string `json:"time"`
	Role     string `json:"role"`
	Content  string `json:"content"`
	Revision string `json:"revision,omitempty"`
}

type SourceProposal struct {
	ID       string
	Revision string
	Path     string
}

func WorkspacePath(runPath string) string {
	return filepath.Join(runPath, "prd")
}

func CurrentPath(runPath string) string {
	return filepath.Join(runPath, "prd.md")
}

func ApprovedPath(runPath string) string {
	return filepath.Join(runPath, "approved-prd.md")
}

func MetadataPath(runPath string) string {
	return filepath.Join(WorkspacePath(runPath), "metadata.json")
}

func RevisionsPath(runPath string) string {
	return filepath.Join(WorkspacePath(runPath), "revisions")
}

func MessagesPath(runPath string) string {
	return filepath.Join(WorkspacePath(runPath), "messages.ndjson")
}

func AddRevision(runPath, runID string, content []byte, source SourceProposal, now time.Time) (Revision, Metadata, error) {
	if now.IsZero() {
		now = time.Now()
	}
	body := strings.TrimSpace(string(content))
	if body == "" {
		return Revision{}, Metadata{}, fmt.Errorf("prd revision is empty")
	}
	body += "\n"
	if err := os.MkdirAll(RevisionsPath(runPath), 0o755); err != nil {
		return Revision{}, Metadata{}, fmt.Errorf("create prd revisions dir: %w", err)
	}
	meta, err := LoadMetadata(runPath)
	if err != nil {
		if !os.IsNotExist(err) {
			return Revision{}, Metadata{}, err
		}
		meta = Metadata{
			RunID:                  strings.TrimSpace(runID),
			Status:                 StatusDraft,
			SourceProposalID:       strings.TrimSpace(source.ID),
			SourceProposalRevision: strings.TrimSpace(source.Revision),
			SourceProposalPath:     strings.TrimSpace(source.Path),
			CreatedAt:              now.Format(time.RFC3339),
		}
	}
	next := nextRevisionID(runPath)
	revisionPath := filepath.Join(RevisionsPath(runPath), next+".md")
	if err := os.WriteFile(revisionPath, []byte(body), 0o644); err != nil {
		return Revision{}, Metadata{}, fmt.Errorf("write prd revision: %w", err)
	}
	if err := os.WriteFile(CurrentPath(runPath), []byte(body), 0o644); err != nil {
		return Revision{}, Metadata{}, fmt.Errorf("write current prd: %w", err)
	}
	if strings.TrimSpace(meta.RunID) == "" {
		meta.RunID = strings.TrimSpace(runID)
	}
	if strings.TrimSpace(meta.SourceProposalID) == "" {
		meta.SourceProposalID = strings.TrimSpace(source.ID)
		meta.SourceProposalRevision = strings.TrimSpace(source.Revision)
		meta.SourceProposalPath = strings.TrimSpace(source.Path)
	}
	meta.CurrentRevision = next
	if meta.Status == StatusApproved {
		meta.Status = StatusRevised
	} else if meta.Status == "" {
		meta.Status = StatusDraft
	} else if next != "001" {
		meta.Status = StatusRevised
	}
	meta.UpdatedAt = now.Format(time.RFC3339)
	if meta.CreatedAt == "" {
		meta.CreatedAt = meta.UpdatedAt
	}
	if err := SaveMetadata(runPath, meta); err != nil {
		return Revision{}, Metadata{}, err
	}
	return Revision{ID: next, Path: revisionPath, Current: true, Approved: meta.ApprovedRevision == next}, meta, nil
}

func ListRevisions(runPath string) ([]Revision, Metadata, error) {
	meta, err := LoadMetadata(runPath)
	if err != nil {
		if os.IsNotExist(err) {
			return []Revision{}, Metadata{}, nil
		}
		return nil, Metadata{}, err
	}
	matches, err := filepath.Glob(filepath.Join(RevisionsPath(runPath), "*.md"))
	if err != nil {
		return nil, Metadata{}, err
	}
	sort.Strings(matches)
	out := make([]Revision, 0, len(matches))
	for _, match := range matches {
		id := strings.TrimSuffix(filepath.Base(match), ".md")
		out = append(out, Revision{
			ID:       id,
			Path:     match,
			Current:  id == meta.CurrentRevision,
			Approved: id == meta.ApprovedRevision,
		})
	}
	return out, meta, nil
}

func ShowRevision(runPath, revision string) (string, string, Metadata, error) {
	meta, err := LoadMetadata(runPath)
	if err != nil {
		return "", "", Metadata{}, err
	}
	revision = strings.TrimSpace(revision)
	path := CurrentPath(runPath)
	if revision != "" && revision != "current" {
		if !artifacts.ValidArtifactID(revision) {
			return "", "", Metadata{}, fmt.Errorf("invalid prd revision id")
		}
		path = filepath.Join(RevisionsPath(runPath), revision+".md")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return "", "", Metadata{}, fmt.Errorf("read prd revision: %w", err)
	}
	return string(data), path, meta, nil
}

func Approve(runPath, revision string, now time.Time) (string, Metadata, error) {
	if now.IsZero() {
		now = time.Now()
	}
	body, sourcePath, meta, err := ShowRevision(runPath, revision)
	if err != nil {
		return "", Metadata{}, err
	}
	if strings.TrimSpace(body) == "" {
		return "", Metadata{}, fmt.Errorf("prd revision is empty")
	}
	if revision == "" || revision == "current" {
		revision = meta.CurrentRevision
	}
	if strings.TrimSpace(revision) == "" {
		return "", Metadata{}, fmt.Errorf("prd current revision is unknown")
	}
	if err := os.WriteFile(ApprovedPath(runPath), []byte(body), 0o644); err != nil {
		return "", Metadata{}, fmt.Errorf("write approved-prd.md: %w", err)
	}
	meta.Status = StatusApproved
	meta.ApprovedRevision = revision
	meta.ApprovedAt = now.Format(time.RFC3339)
	meta.UpdatedAt = meta.ApprovedAt
	if err := SaveMetadata(runPath, meta); err != nil {
		return "", Metadata{}, err
	}
	return sourcePath, meta, nil
}

func AppendMessage(runPath string, message Message, now time.Time) error {
	if strings.TrimSpace(message.Role) == "" {
		return fmt.Errorf("prd message role is required")
	}
	if strings.TrimSpace(message.Content) == "" {
		return fmt.Errorf("prd message content is required")
	}
	if now.IsZero() {
		now = time.Now()
	}
	if message.Time == "" {
		message.Time = now.Format(time.RFC3339)
	}
	return artifacts.AppendNDJSON(MessagesPath(runPath), message)
}

func ListMessages(runPath string) ([]Message, error) {
	raw, err := artifacts.ReadNDJSON(MessagesPath(runPath), 1024*1024)
	if os.IsNotExist(err) {
		return []Message{}, nil
	}
	if err != nil {
		return nil, err
	}
	out := make([]Message, 0, len(raw))
	for _, item := range raw {
		var message Message
		if err := json.Unmarshal(item, &message); err != nil {
			return nil, err
		}
		out = append(out, message)
	}
	return out, nil
}

func LoadMetadata(runPath string) (Metadata, error) {
	var meta Metadata
	if err := artifacts.ReadJSON(MetadataPath(runPath), &meta, 1024*1024); err != nil {
		return Metadata{}, err
	}
	return meta, nil
}

func SaveMetadata(runPath string, meta Metadata) error {
	if strings.TrimSpace(meta.Status) == "" {
		meta.Status = StatusDraft
	}
	return artifacts.WriteJSON(MetadataPath(runPath), meta)
}

func nextRevisionID(runPath string) string {
	matches, _ := filepath.Glob(filepath.Join(RevisionsPath(runPath), "*.md"))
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
