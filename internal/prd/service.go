package prd

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"argora/internal/agents"
	"argora/internal/registry"
	runpkg "argora/internal/run"
	"argora/internal/trace"
)

type Service struct{}

type AgentRequest struct {
	Project             registry.Project
	Run                 runpkg.Record
	Agent               agents.SmartAgent
	AdapterName         string
	Source              SourceProposal
	LanguageInstruction string
	Now                 time.Time
}

type RevisionRequest struct {
	AgentRequest
	OwnerMessage string
}

type AgentResult struct {
	Revision       Revision
	Metadata       Metadata
	OutputPath     string
	InvocationPath string
}

func (s Service) Generate(ctx context.Context, req AgentRequest) (AgentResult, error) {
	approvedProposal, err := readRequired(req.Run.ApprovedPath, "approved proposal")
	if err != nil {
		return AgentResult{}, err
	}
	return s.runProductAgent(ctx, req, GenerationPromptWithLanguage(req.Project, req.Run.ID, approvedProposal, req.LanguageInstruction), "")
}

func (s Service) Revise(ctx context.Context, req RevisionRequest) (AgentResult, error) {
	ownerMessage := strings.TrimSpace(req.OwnerMessage)
	if ownerMessage == "" {
		return AgentResult{}, fmt.Errorf("owner revision message is required")
	}
	currentPRD, err := readRequired(CurrentPath(req.Run.Path), "current PRD")
	if err != nil {
		return AgentResult{}, err
	}
	if err := AppendMessage(req.Run.Path, Message{Role: "owner", Content: ownerMessage}, req.Now); err != nil {
		return AgentResult{}, err
	}
	return s.runProductAgent(ctx, req.AgentRequest, RevisionPromptWithLanguage(req.Project, req.Run.ID, currentPRD, ownerMessage, req.LanguageInstruction), ownerMessage)
}

func ReviseFromFile(runPath, runID, sourcePath string, source SourceProposal, now time.Time) (Revision, Metadata, error) {
	data, err := os.ReadFile(sourcePath)
	if err != nil {
		return Revision{}, Metadata{}, fmt.Errorf("read PRD revision file: %w", err)
	}
	return AddRevision(runPath, runID, data, source, now)
}

func (s Service) runProductAgent(ctx context.Context, req AgentRequest, prompt, ownerMessage string) (AgentResult, error) {
	if req.Agent == nil {
		return AgentResult{}, fmt.Errorf("product agent is required")
	}
	if strings.TrimSpace(req.AdapterName) == "" {
		req.AdapterName = "unknown"
	}
	if req.Now.IsZero() {
		req.Now = time.Now()
	}
	outputPath := filepath.Join(WorkspacePath(req.Run.Path), "agent-output", req.Now.Format("20060102T150405.000000000")+".md")
	if err := os.MkdirAll(filepath.Dir(outputPath), 0o755); err != nil {
		return AgentResult{}, fmt.Errorf("prepare PRD agent output directory: %w", err)
	}
	invocationID := trace.NewInvocationID("product", "")
	processTrace := &agents.ProcessTrace{
		RunPath:      req.Run.Path,
		RunID:        req.Run.ID,
		InvocationID: invocationID,
		Role:         "product",
		Adapter:      req.AdapterName,
	}
	started := req.Now
	_ = trace.AppendEvent(req.Run.Path, trace.Event{
		Type:    "prd_generation_started",
		RunID:   req.Run.ID,
		Status:  "running",
		Message: outputPath,
		ArtifactPaths: map[string]string{
			"output": outputPath,
		},
	})
	err := req.Agent.Generate(ctx, agents.CodexRequest{
		RepoRoot:     req.Project.RepoPath,
		Prompt:       prompt,
		OutputPath:   outputPath,
		ProcessTrace: processTrace,
	})
	finished := time.Now()
	status, summary := trace.StatusAndSummary(err)
	invocationPath, _ := trace.WriteInvocation(req.Run.Path, trace.Invocation{
		ID:             invocationID,
		Role:           "product",
		Adapter:        req.AdapterName,
		RepoRoot:       req.Project.RepoPath,
		Command:        processTrace.Command,
		Args:           processTrace.Args,
		Sandbox:        processTrace.Sandbox,
		PermissionMode: processTrace.PermissionMode,
		PromptPath:     processTrace.PromptPath,
		OutputPath:     outputPath,
		StdoutLogPath:  processTrace.StdoutLogPath,
		StderrLogPath:  processTrace.StderrLogPath,
		StartedAt:      started.Format(time.RFC3339Nano),
		FinishedAt:     finished.Format(time.RFC3339Nano),
		DurationMS:     finished.Sub(started).Milliseconds(),
		Status:         status,
		ExitCode:       processTrace.ExitCode,
		FailureKind:    processTrace.FailureKind,
		ErrorSummary:   summary,
		TokenUsage:     processTrace.TokenUsage,
	})
	if err != nil {
		_ = trace.AppendEvent(req.Run.Path, trace.Event{Type: "prd_generation_finished", RunID: req.Run.ID, Status: "fail", Message: summary})
		return AgentResult{OutputPath: outputPath, InvocationPath: invocationPath}, err
	}
	data, err := os.ReadFile(outputPath)
	if err != nil {
		_ = trace.AppendEvent(req.Run.Path, trace.Event{Type: "prd_generation_finished", RunID: req.Run.ID, Status: "fail", Message: err.Error()})
		return AgentResult{OutputPath: outputPath, InvocationPath: invocationPath}, fmt.Errorf("read generated PRD: %w", err)
	}
	revision, meta, err := AddRevision(req.Run.Path, req.Run.ID, data, req.Source, req.Now)
	if err != nil {
		_ = trace.AppendEvent(req.Run.Path, trace.Event{Type: "prd_generation_finished", RunID: req.Run.ID, Status: "fail", Message: err.Error()})
		return AgentResult{OutputPath: outputPath, InvocationPath: invocationPath}, err
	}
	if ownerMessage == "" {
		_ = AppendMessage(req.Run.Path, Message{Role: "product", Content: "Generated PRD revision " + revision.ID + ".", Revision: revision.ID}, req.Now)
	} else {
		_ = AppendMessage(req.Run.Path, Message{Role: "product", Content: "Generated PRD revision " + revision.ID + " from owner revision request.", Revision: revision.ID}, req.Now)
	}
	_ = trace.AppendEvent(req.Run.Path, trace.Event{
		Type:    "prd_generation_finished",
		RunID:   req.Run.ID,
		Status:  "completed",
		Message: revision.ID,
		ArtifactPaths: map[string]string{
			"prd":        CurrentPath(req.Run.Path),
			"revision":   revision.Path,
			"invocation": invocationPath,
		},
	})
	return AgentResult{Revision: revision, Metadata: meta, OutputPath: outputPath, InvocationPath: invocationPath}, nil
}

func readRequired(path, label string) (string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("read %s: %w", label, err)
	}
	text := strings.TrimSpace(string(data))
	if text == "" {
		return "", fmt.Errorf("%s is empty", label)
	}
	return text, nil
}
