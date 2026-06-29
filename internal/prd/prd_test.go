package prd

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestPRDRevisionApprovalAndReadback(t *testing.T) {
	runPath := t.TempDir()
	now := time.Date(2026, 5, 21, 10, 0, 0, 0, time.UTC)

	revision, meta, err := AddRevision(runPath, "run-001", []byte("# PRD\n\nInitial product contract."), SourceProposal{
		ID:       "proposal-c",
		Revision: "002",
		Path:     filepath.Join(runPath, "proposals", "proposal-c", "revisions", "002.md"),
	}, now)
	if err != nil {
		t.Fatal(err)
	}
	if revision.ID != "001" || !revision.Current {
		t.Fatalf("unexpected revision: %+v", revision)
	}
	if meta.SourceProposalID != "proposal-c" || meta.SourceProposalRevision != "002" {
		t.Fatalf("metadata missing proposal source: %+v", meta)
	}
	assertFileContains(t, CurrentPath(runPath), "Initial product contract")

	revision, meta, err = AddRevision(runPath, "run-001", []byte("# PRD\n\nRevised product contract."), SourceProposal{}, now.Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if revision.ID != "002" || meta.CurrentRevision != "002" || meta.Status != StatusRevised {
		t.Fatalf("unexpected revised metadata: revision=%+v meta=%+v", revision, meta)
	}

	sourcePath, meta, err := Approve(runPath, "001", now.Add(2*time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Base(sourcePath) != "001.md" || meta.Status != StatusApproved || meta.ApprovedRevision != "001" {
		t.Fatalf("unexpected approval: source=%s meta=%+v", sourcePath, meta)
	}
	assertFileContains(t, ApprovedPath(runPath), "Initial product contract")

	revisions, meta, err := ListRevisions(runPath)
	if err != nil {
		t.Fatal(err)
	}
	if len(revisions) != 2 {
		t.Fatalf("expected 2 revisions, got %+v", revisions)
	}
	if !revisions[0].Approved || revisions[1].Approved {
		t.Fatalf("expected revision 001 to remain the approved revision: %+v", revisions)
	}
	if meta.ApprovedRevision != "001" {
		t.Fatalf("metadata approval did not survive readback: %+v", meta)
	}
}

func TestPRDMessagesRoundTripAndEmptyStates(t *testing.T) {
	runPath := t.TempDir()
	messages, err := ListMessages(runPath)
	if err != nil {
		t.Fatal(err)
	}
	if len(messages) != 0 {
		t.Fatalf("expected no messages, got %+v", messages)
	}
	if _, _, err := ListRevisions(runPath); err != nil {
		t.Fatal(err)
	}

	now := time.Date(2026, 5, 21, 11, 0, 0, 0, time.UTC)
	if err := AppendMessage(runPath, Message{Role: "owner", Content: "Please narrow the MVP.", Revision: "001"}, now); err != nil {
		t.Fatal(err)
	}
	if err := AppendMessage(runPath, Message{Role: "product", Content: "Narrowed to one happy path.", Revision: "002"}, now.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	messages, err = ListMessages(runPath)
	if err != nil {
		t.Fatal(err)
	}
	if len(messages) != 2 || messages[0].Role != "owner" || messages[1].Role != "product" {
		t.Fatalf("unexpected messages: %+v", messages)
	}
	if err := AppendMessage(runPath, Message{Role: "owner"}, now); err == nil {
		t.Fatalf("empty message content should be rejected")
	}
}

func TestPRDRejectsEmptyAndInvalidRevision(t *testing.T) {
	runPath := t.TempDir()
	if _, _, err := AddRevision(runPath, "run-001", []byte("   "), SourceProposal{}, time.Now()); err == nil {
		t.Fatalf("empty revision should be rejected")
	}
	if _, _, err := AddRevision(runPath, "run-001", []byte("# PRD"), SourceProposal{}, time.Now()); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := ShowRevision(runPath, "../bad"); err == nil {
		t.Fatalf("path-like revision id should be rejected")
	}
}

func assertFileContains(t *testing.T, path, want string) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), want) {
		t.Fatalf("%s missing %q:\n%s", path, want, string(data))
	}
}
