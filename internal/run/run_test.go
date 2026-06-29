package run

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestSlug(t *testing.T) {
	tests := map[string]string{
		"Add User Invite": "add-user-invite",
		"閭€璇?鐢ㄦ埛":         "idea",
		"hello---world":   "hello-world",
	}
	for input, want := range tests {
		if got := Slug(input); got != want {
			t.Fatalf("Slug(%q) = %q, want %q", input, got, want)
		}
	}
}

func TestNextIDCollision(t *testing.T) {
	root := t.TempDir()
	now := time.Date(2026, 5, 8, 14, 30, 0, 0, time.UTC)
	if err := os.MkdirAll(filepath.Join(root, "20260508-143000-run"), 0o755); err != nil {
		t.Fatal(err)
	}
	got, err := NextID(root, "user invite", now)
	if err != nil {
		t.Fatal(err)
	}
	if got != "20260508-143000-run-2" {
		t.Fatalf("NextID = %q", got)
	}
}

func TestRenderIdeaHasV1FriendlyPlaceholders(t *testing.T) {
	got := RenderIdea("Build a small thing.")
	if strings.Contains(got, "TODO:") {
		t.Fatalf("idea template should not contain TODO markers:\n%s", got)
	}
	for _, want := range []string{"Pending proposal generation", "decision gate"} {
		if !strings.Contains(got, want) {
			t.Fatalf("idea template missing %q:\n%s", want, got)
		}
	}
}

func TestRenderIdeaRepairsLikelyWindowsMojibake(t *testing.T) {
	want := "\u5b9e\u73b0\u4e00\u4e2a\u7b80\u5355\u7684 HTML \u968f\u673a\u540d\u8a00\u5361\u7247\u7f51\u9875\u5e94\u7528"
	mojibake := "\u7039\u70b5\u5e47\u6d93\u20ac\u6d93\ue046\u755d\u9357\u66e0\u6b91 HTML \u95c5\u5fd4\u6e80\u935a\u5d88\u2588\u9357\uff04\u5896\u7f03\u6226\u3009\u6434\u65c2\u6564"
	repaired := RenderIdea(mojibake)
	if !strings.Contains(repaired, want) {
		t.Fatalf("idea was not repaired:\n%s", repaired)
	}
}

func TestCreateWritesIdea(t *testing.T) {
	record, err := Create(CreateOptions{
		ProjectMemoryPath: t.TempDir(),
		Idea:              "add runs",
		Now:               time.Date(2026, 5, 8, 14, 30, 0, 0, time.UTC),
	})
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(record.IdeaPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "add runs") {
		t.Fatalf("idea.md missing idea:\n%s", string(data))
	}
}

func TestListAndShow(t *testing.T) {
	root := t.TempDir()
	created, err := Create(CreateOptions{
		ProjectMemoryPath: root,
		Idea:              "add runs",
		Now:               time.Date(2026, 5, 8, 14, 30, 0, 0, time.UTC),
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(created.ProposalPath, []byte("# Proposals\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	record, err := Show(root, created.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !record.HasProposals {
		t.Fatalf("expected proposals")
	}
	records, err := List(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(records) != 1 || records[0].ID != created.ID {
		t.Fatalf("records = %+v", records)
	}
}

func TestShowIgnoresInvalidTaskGraph(t *testing.T) {
	root := t.TempDir()
	created, err := Create(CreateOptions{
		ProjectMemoryPath: root,
		Idea:              "add runs",
		Now:               time.Date(2026, 5, 8, 14, 30, 0, 0, time.UTC),
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(created.TaskGraphPath, []byte("\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	record, err := Show(root, created.ID)
	if err != nil {
		t.Fatal(err)
	}
	if record.HasTaskGraph {
		t.Fatalf("invalid task graph must not be treated as ready")
	}
}

func TestApproveFromFile(t *testing.T) {
	root := t.TempDir()
	created, err := Create(CreateOptions{
		ProjectMemoryPath: root,
		Idea:              "add runs",
		Now:               time.Date(2026, 5, 8, 14, 30, 0, 0, time.UTC),
	})
	if err != nil {
		t.Fatal(err)
	}
	source := filepath.Join(t.TempDir(), "approved.md")
	if err := os.WriteFile(source, []byte("# Approved Plan\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	record, err := ApproveFromFile(root, created.ID, source)
	if err != nil {
		t.Fatal(err)
	}
	if !record.HasApprovedPlan {
		t.Fatalf("expected approved plan")
	}
}

func TestApproveFromFileRejectsEmptySource(t *testing.T) {
	root := t.TempDir()
	created, err := Create(CreateOptions{
		ProjectMemoryPath: root,
		Idea:              "add runs",
		Now:               time.Date(2026, 5, 8, 14, 30, 0, 0, time.UTC),
	})
	if err != nil {
		t.Fatal(err)
	}
	source := filepath.Join(t.TempDir(), "approved.md")
	if err := os.WriteFile(source, []byte("  \n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := ApproveFromFile(root, created.ID, source); err == nil {
		t.Fatalf("expected empty source error")
	}
}

func TestExtractProposalSection(t *testing.T) {
	md := `# Proposals

## Proposal A: Small

A body.

## Proposal B: Large

B body.

## Recommendation

Pick A.
`
	section, err := ExtractProposalSection(md, "A")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(section, "A body") || strings.Contains(section, "B body") {
		t.Fatalf("unexpected section:\n%s", section)
	}
	section, err = ExtractProposalSection(md, "Proposal B: Large")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(section, "B body") {
		t.Fatalf("unexpected section:\n%s", section)
	}

	numbered := `# Proposals

## Proposal 1: Single-File Game

One body.

## Proposal 2: Multi-File Game

Two body.
`
	section, err = ExtractProposalSection(numbered, "A")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(section, "One body") || strings.Contains(section, "Two body") {
		t.Fatalf("unexpected numbered section:\n%s", section)
	}
}

func TestApproveFromProposal(t *testing.T) {
	root := t.TempDir()
	created, err := Create(CreateOptions{
		ProjectMemoryPath: root,
		Idea:              "add runs",
		Now:               time.Date(2026, 5, 8, 14, 30, 0, 0, time.UTC),
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(created.ProposalPath, []byte("## Proposal A\n\nA body.\n\n## Proposal B\n\nB body.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	record, err := ApproveFromProposal(root, created.ID, "A")
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(record.ApprovedPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "A body") || strings.Contains(string(data), "B body") {
		t.Fatalf("unexpected approved plan:\n%s", string(data))
	}
}

func TestWriteTaskApproval(t *testing.T) {
	root := t.TempDir()
	created, err := Create(CreateOptions{
		ProjectMemoryPath: root,
		Idea:              "add runs",
		Now:               time.Date(2026, 5, 8, 14, 30, 0, 0, time.UTC),
	})
	if err != nil {
		t.Fatal(err)
	}
	approval, err := WriteTaskApproval(root, created.ID, time.Date(2026, 5, 8, 14, 30, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	if approval.Status != "approved" {
		t.Fatalf("status = %q", approval.Status)
	}
	if _, err := os.Stat(filepath.Join(created.Path, "tasks-approved.json")); err != nil {
		t.Fatal(err)
	}
}
