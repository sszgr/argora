package prd

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"argora/internal/agents"
	"argora/internal/registry"
	runpkg "argora/internal/run"
	"argora/internal/trace"
)

type fakeProductAgent struct {
	t          *testing.T
	output     string
	lastPrompt string
}

func (a *fakeProductAgent) Generate(_ context.Context, req agents.CodexRequest) error {
	a.lastPrompt = req.Prompt
	if req.ProcessTrace != nil {
		req.ProcessTrace.Command = "fake-product"
		req.ProcessTrace.Args = []string{"generate"}
		req.ProcessTrace.StdoutLogPath, _ = trace.WriteAgentProcessLog(req.ProcessTrace.RunPath, req.ProcessTrace.InvocationID, "stdout", []byte("fake stdout"))
		req.ProcessTrace.StderrLogPath, _ = trace.WriteAgentProcessLog(req.ProcessTrace.RunPath, req.ProcessTrace.InvocationID, "stderr", nil)
	}
	if err := os.MkdirAll(filepath.Dir(req.OutputPath), 0o755); err != nil {
		a.t.Fatal(err)
	}
	return os.WriteFile(req.OutputPath, []byte(a.output), 0o644)
}

func (a *fakeProductAgent) RunWorker(context.Context, agents.CodexRequest) error {
	return nil
}

func TestProductServiceGenerateCreatesPRDRevisionAndTrace(t *testing.T) {
	home := t.TempDir()
	repo := t.TempDir()
	memoryPath := filepath.Join(repo, ".argora")
	t.Setenv("ARGORA_HOME", home)
	mustWritePRDTest(t, filepath.Join(memoryPath, "roles", "product.md"), "Product role guidance.")
	record, err := runpkg.Create(runpkg.CreateOptions{ProjectMemoryPath: memoryPath, Idea: "ship a useful console", Now: time.Date(2026, 5, 21, 12, 0, 0, 0, time.UTC)})
	if err != nil {
		t.Fatal(err)
	}
	mustWritePRDTest(t, record.ApprovedPath, "# Approved Proposal\n\nBuild the smallest useful owner console.")

	agent := &fakeProductAgent{t: t, output: "# PRD\n\n## Problem Statement\n\nOwners need clarity.\n\n## Open Questions\n\n- None."}
	result, err := Service{}.Generate(context.Background(), AgentRequest{
		Project:     registry.Project{ID: "argora", Name: "Argora", RepoPath: repo, MemoryPath: memoryPath},
		Run:         record,
		Agent:       agent,
		AdapterName: "fake",
		Source:      SourceProposal{ID: "proposal-b", Revision: "003", Path: "proposals/proposal-b/revisions/003.md"},
		Now:         time.Date(2026, 5, 21, 12, 1, 0, 0, time.UTC),
	})
	if err != nil {
		t.Fatal(err)
	}
	if result.Revision.ID != "001" || result.Metadata.SourceProposalID != "proposal-b" {
		t.Fatalf("unexpected result: %+v", result)
	}
	assertFileContains(t, CurrentPath(record.Path), "Owners need clarity")
	assertFileContains(t, result.InvocationPath, `"role": "product"`)
	assertFileContains(t, trace.EventsPath(record.Path), "prd_generation_finished")
	if !strings.Contains(agent.lastPrompt, "Approved proposal") || !strings.Contains(agent.lastPrompt, "Product role guidance") {
		t.Fatalf("prompt missing approved proposal or product context:\n%s", agent.lastPrompt)
	}
	messages, err := ListMessages(record.Path)
	if err != nil {
		t.Fatal(err)
	}
	if len(messages) != 1 || messages[0].Role != "product" || messages[0].Revision != "001" {
		t.Fatalf("unexpected messages: %+v", messages)
	}
}

func TestProductServiceReviseFromOwnerMessageAndFile(t *testing.T) {
	repo := t.TempDir()
	memoryPath := filepath.Join(repo, ".argora")
	record, err := runpkg.Create(runpkg.CreateOptions{ProjectMemoryPath: memoryPath, Idea: "revise a PRD", Now: time.Date(2026, 5, 21, 13, 0, 0, 0, time.UTC)})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := AddRevision(record.Path, record.ID, []byte("# PRD\n\nOriginal scope."), SourceProposal{}, time.Now()); err != nil {
		t.Fatal(err)
	}

	agent := &fakeProductAgent{t: t, output: "# PRD\n\nNarrowed scope."}
	result, err := Service{}.Revise(context.Background(), RevisionRequest{
		AgentRequest: AgentRequest{
			Project:     registry.Project{ID: "argora", Name: "Argora", RepoPath: repo, MemoryPath: memoryPath},
			Run:         record,
			Agent:       agent,
			AdapterName: "fake",
			Now:         time.Date(2026, 5, 21, 13, 1, 0, 0, time.UTC),
		},
		OwnerMessage: "Please narrow this to a single happy path.",
	})
	if err != nil {
		t.Fatal(err)
	}
	if result.Revision.ID != "002" {
		t.Fatalf("expected revision 002, got %+v", result.Revision)
	}
	assertFileContains(t, CurrentPath(record.Path), "Narrowed scope")
	if !strings.Contains(agent.lastPrompt, "Owner message") || !strings.Contains(agent.lastPrompt, "single happy path") {
		t.Fatalf("revision prompt missing owner message:\n%s", agent.lastPrompt)
	}
	messages, err := ListMessages(record.Path)
	if err != nil {
		t.Fatal(err)
	}
	if len(messages) != 2 || messages[0].Role != "owner" || messages[1].Role != "product" {
		t.Fatalf("unexpected revision messages: %+v", messages)
	}

	sourcePath := filepath.Join(t.TempDir(), "prd.md")
	mustWritePRDTest(t, sourcePath, "# PRD\n\nRevision from a file.")
	revision, _, err := ReviseFromFile(record.Path, record.ID, sourcePath, SourceProposal{}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if revision.ID != "003" {
		t.Fatalf("expected file revision 003, got %+v", revision)
	}
	assertFileContains(t, CurrentPath(record.Path), "Revision from a file")
}

func mustWritePRDTest(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}
