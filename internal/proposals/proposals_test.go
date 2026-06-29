package proposals

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestInitializeReviseAndApproveProposalWorkspace(t *testing.T) {
	runPath := t.TempDir()
	summary := "# Proposals\n\n## Proposal A: Small\n\nSmall body.\n\n## Proposal B: Large\n\nLarge body.\n"
	if err := os.WriteFile(filepath.Join(runPath, "proposals.md"), []byte(summary), 0o644); err != nil {
		t.Fatal(err)
	}

	items, err := InitializeFromSummary(runPath, time.Date(2026, 5, 11, 1, 2, 3, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 2 || items[0].Metadata.ID != "proposal-a" || items[1].Metadata.ID != "proposal-b" {
		t.Fatalf("unexpected proposals: %+v", items)
	}
	if _, err := os.Stat(filepath.Join(runPath, "proposals", "proposal-a", "revisions", "001.md")); err != nil {
		t.Fatal(err)
	}

	revision, _, err := AddRevision(runPath, "proposal-a", []byte("## Proposal A: Small revised\n\nNew body."), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if revision != "002" {
		t.Fatalf("revision = %s", revision)
	}

	approvedPath := filepath.Join(runPath, "approved-plan.md")
	source, err := Approve(runPath, "proposal-a", "002", approvedPath, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(approvedPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "New body") || !strings.Contains(source, "002.md") {
		t.Fatalf("unexpected approval source=%s body=%s", source, string(data))
	}
}
