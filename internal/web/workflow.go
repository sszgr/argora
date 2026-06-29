package web

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"argora/internal/agents"
	"argora/internal/config"
	"argora/internal/decisions"
	argoragit "argora/internal/git"
	"argora/internal/guides"
	"argora/internal/intake"
	"argora/internal/language"
	"argora/internal/planner"
	prdpkg "argora/internal/prd"
	"argora/internal/proposals"
	"argora/internal/reviewer"
	runpkg "argora/internal/run"
	"argora/internal/runner"
	"argora/internal/scheduler"
	"argora/internal/taskgraph"
	"argora/internal/tester"
	"argora/internal/trace"
	"argora/internal/workqueue"
)

type webTraceInvocation struct {
	Phase      string
	Role       string
	TaskID     string
	Adapter    string
	RepoRoot   string
	OutputPath string
	EventStart string
	EventEnd   string
	Run        func(context.Context, *agents.ProcessTrace) error
}

func (s *Server) createProposalRun(ctx context.Context, idea string) (runpkg.Record, map[string]string, error) {
	record, err := s.createRunOnly(idea)
	if err != nil {
		return runpkg.Record{}, nil, err
	}
	artifacts, err := s.generateProposalsForRun(ctx, record, idea)
	return record, artifacts, err
}

func (s *Server) createRunOnly(idea string) (runpkg.Record, error) {
	record, err := runpkg.Create(runpkg.CreateOptions{ProjectMemoryPath: s.opts.ProjectMemoryPath, Idea: idea})
	if err != nil {
		return runpkg.Record{}, err
	}
	if err := s.saveRunLanguage(record, idea, "", ""); err != nil {
		return runpkg.Record{}, err
	}
	return record, nil
}

func (s *Server) createRunOnlyWithLanguage(idea, requestedOwnerLanguage, acceptLanguage string) (runpkg.Record, error) {
	record, err := runpkg.Create(runpkg.CreateOptions{ProjectMemoryPath: s.opts.ProjectMemoryPath, Idea: idea})
	if err != nil {
		return runpkg.Record{}, err
	}
	if err := s.saveRunLanguage(record, idea, requestedOwnerLanguage, acceptLanguage); err != nil {
		return runpkg.Record{}, err
	}
	return record, nil
}

func (s *Server) saveRunLanguage(record runpkg.Record, idea, requestedOwnerLanguage, acceptLanguage string) error {
	cfg := s.currentConfig()
	ownerLanguage, source := language.ResolveOwner(language.ResolveInput{
		ConfigOwner:    cfg.Language.OwnerLanguage,
		RequestOwner:   requestedOwnerLanguage,
		Idea:           idea,
		AcceptLanguage: acceptLanguage,
	})
	return language.Save(record.Path, language.Artifact{
		OwnerLanguage:       ownerLanguage,
		EngineeringLanguage: language.NormalizeEngineering(cfg.Language.EngineeringLanguage),
		Source:              source,
		CreatedAt:           time.Now().UTC().Format(time.RFC3339),
	})
}

func (s *Server) languageInstruction(record runpkg.Record) string {
	artifact, err := language.Load(record.Path)
	if err == nil {
		return language.Instruction(artifact.OwnerLanguage, artifact.EngineeringLanguage)
	}
	cfg := s.currentConfig()
	return language.Instruction(cfg.Language.OwnerLanguage, cfg.Language.EngineeringLanguage)
}

func (s *Server) runAutoWorkflow(ctx context.Context, idea string, noRun bool) (runpkg.Record, map[string]string, error) {
	record, artifacts, err := s.createProposalRun(ctx, idea)
	if err != nil {
		return record, artifacts, err
	}
	if artifacts == nil {
		artifacts = map[string]string{}
	}
	selected, err := s.autoReviewAndApproveProposal(ctx, record)
	if err != nil {
		return record, artifacts, err
	}
	artifacts["approved_proposal"] = selected
	artifacts["approved_plan"] = record.ApprovedPath
	prdResult, err := s.generatePRD(ctx, record)
	if err != nil {
		return record, artifacts, err
	}
	if _, _, err := prdpkg.Approve(record.Path, prdResult.Revision.ID, time.Now()); err != nil {
		return record, artifacts, err
	}
	artifacts["prd"] = record.PRDPath
	artifacts["approved_prd"] = record.ApprovedPRDPath
	artifacts["prd_revision"] = prdResult.Revision.ID
	taskArtifacts, err := s.generateTaskGraph(ctx, record, false)
	mergeArtifacts(artifacts, taskArtifacts)
	if err != nil {
		return record, artifacts, err
	}
	approvalArtifacts, err := s.approveTasks(record)
	mergeArtifacts(artifacts, approvalArtifacts)
	if err != nil {
		return record, artifacts, err
	}
	if noRun {
		return record, artifacts, nil
	}
	runArtifacts, err := s.runAllTasks(ctx, record)
	mergeArtifacts(artifacts, runArtifacts)
	return record, artifacts, err
}

func (s *Server) autoReviewAndApproveProposal(ctx context.Context, record runpkg.Record) (string, error) {
	items, err := proposals.List(record.Path)
	if err != nil {
		return "", err
	}
	if len(items) == 0 {
		return "", fmt.Errorf("no proposals were generated for run %q", record.ID)
	}
	type candidate struct {
		ID         string
		Verdict    string
		Confidence float64
	}
	candidates := make([]candidate, 0, len(items))
	for _, item := range items {
		body, _, meta, err := proposals.Show(record.Path, item.Metadata.ID, "current")
		if err != nil {
			return "", err
		}
		reviewDir := filepath.Join(record.ProposalWorkspace, meta.ID, "reviews")
		if err := os.MkdirAll(reviewDir, 0o755); err != nil {
			return "", err
		}
		reviewPath := filepath.Join(reviewDir, time.Now().Format("20060102T150405")+".json")
		prompt := planner.ProposalReviewPrompt(s.opts.Project, record.ID, meta.ID, body)
		agent, adapterName, err := agents.SelectSmartAgent(workerConfig(s.currentConfig()))
		if err != nil {
			return "", err
		}
		if err := s.runAgentWithTrace(ctx, record, webTraceInvocation{
			Phase:      "proposal_review",
			Role:       "proposal_reviewer",
			Adapter:    adapterName,
			RepoRoot:   s.opts.Project.RepoPath,
			OutputPath: reviewPath,
			EventStart: "proposal_review_started",
			EventEnd:   "proposal_review_finished",
			Run: func(ctx context.Context, processTrace *agents.ProcessTrace) error {
				return agent.Generate(ctx, agents.CodexRequest{RepoRoot: s.opts.Project.RepoPath, Prompt: prompt, OutputPath: reviewPath, ProcessTrace: processTrace})
			},
		}); err != nil {
			return "", err
		}
		review, err := proposals.LoadReview(reviewPath)
		if err != nil {
			return "", err
		}
		review.ProposalID = meta.ID
		review.Revision = meta.CurrentRevision
		if err := proposals.ValidateReview(review); err != nil {
			return "", err
		}
		if err := proposals.SaveReview(reviewPath, review); err != nil {
			return "", err
		}
		candidates = append(candidates, candidate{ID: meta.ID, Verdict: review.Verdict, Confidence: review.Confidence})
	}
	selected := candidates[0]
	for _, item := range candidates[1:] {
		if autoProposalRank(item.Verdict) > autoProposalRank(selected.Verdict) || autoProposalRank(item.Verdict) == autoProposalRank(selected.Verdict) && item.Confidence > selected.Confidence {
			selected = item
		}
	}
	if selected.Verdict == "reject" && len(candidates) > 1 {
		return "", fmt.Errorf("all generated proposals were rejected by auto review")
	}
	if _, err := proposals.Approve(record.Path, selected.ID, "current", record.ApprovedPath, time.Now()); err != nil {
		return "", err
	}
	_ = trace.AppendEvent(record.Path, trace.Event{Type: "proposal_auto_selected", RunID: record.ID, Status: "approved", Message: selected.ID, ArtifactPaths: map[string]string{"approved_plan": record.ApprovedPath}})
	return selected.ID, nil
}

func autoProposalRank(verdict string) int {
	switch verdict {
	case "pass":
		return 3
	case "revise":
		return 2
	case "reject":
		return 1
	default:
		return 0
	}
}

func mergeArtifacts(dst, src map[string]string) {
	if dst == nil || src == nil {
		return
	}
	for key, value := range src {
		dst[key] = value
	}
}

func (s *Server) generateProposalsForRun(ctx context.Context, record runpkg.Record, idea string) (map[string]string, error) {
	intakeContext := ""
	if artifact, err := intake.Load(record.Path); err == nil {
		if !intake.Ready(artifact) {
			return nil, fmt.Errorf("idea intake is %s; answer intake or use smart defaults before generating proposals", artifact.Status)
		}
		intakeContext = intake.ContextMarkdown(artifact)
	}
	prompt := planner.ProposalPromptWithIntakeAndLanguage(s.opts.Project, idea, intakeContext, s.languageInstruction(record))
	agent, adapterName, err := agents.SelectSmartAgent(workerConfig(s.currentConfig()))
	if err != nil {
		return nil, err
	}
	if err := s.runAgentWithTrace(ctx, record, webTraceInvocation{
		Phase:      "proposals",
		Role:       "planner_proposals",
		Adapter:    adapterName,
		RepoRoot:   s.opts.Project.RepoPath,
		OutputPath: record.ProposalPath,
		EventStart: "proposals_started",
		EventEnd:   "proposals_finished",
		Run: func(ctx context.Context, processTrace *agents.ProcessTrace) error {
			return agent.Generate(ctx, agents.CodexRequest{RepoRoot: s.opts.Project.RepoPath, Prompt: prompt, OutputPath: record.ProposalPath, ProcessTrace: processTrace})
		},
	}); err != nil {
		return nil, err
	}
	if !fileExists(record.ProposalPath) {
		return nil, fmt.Errorf("%s did not create proposals.md", adapterName)
	}
	workspace, err := proposals.InitializeFromSummary(record.Path, time.Now())
	if err != nil {
		return nil, fmt.Errorf("create proposal workspace: %w", err)
	}
	return map[string]string{
		"run":                record.Path,
		"events":             trace.EventsPath(record.Path),
		"agent_logs":         trace.AgentLogsPath(record.Path),
		"idea":               record.IdeaPath,
		"intake":             record.IntakePath,
		"proposals":          record.ProposalPath,
		"proposal_workspace": record.ProposalWorkspace,
		"proposal_count":     fmt.Sprintf("%d", len(workspace)),
	}, nil
}

func (s *Server) generateIntakeForRun(ctx context.Context, record runpkg.Record, idea string) (map[string]string, error) {
	outputPath := filepath.Join(record.Path, "intake.generated.json")
	_ = os.Remove(outputPath)
	prompt := planner.IntakePromptWithLanguage(s.opts.Project, idea, s.languageInstruction(record))
	agent, adapterName, err := agents.SelectSmartAgent(workerConfig(s.currentConfig()))
	if err != nil {
		return nil, err
	}
	if err := s.runAgentWithTrace(ctx, record, webTraceInvocation{
		Phase:      "intake",
		Role:       "product_intake",
		Adapter:    adapterName,
		RepoRoot:   s.opts.Project.RepoPath,
		OutputPath: outputPath,
		EventStart: "intake_started",
		EventEnd:   "intake_finished",
		Run: func(ctx context.Context, processTrace *agents.ProcessTrace) error {
			return agent.Generate(ctx, agents.CodexRequest{RepoRoot: s.opts.Project.RepoPath, Prompt: prompt, OutputPath: outputPath, ProcessTrace: processTrace})
		},
	}); err != nil {
		return nil, err
	}
	data, err := os.ReadFile(outputPath)
	if err != nil {
		return nil, fmt.Errorf("%s did not create intake JSON: %w", adapterName, err)
	}
	artifact, err := intake.DecodeGenerated(record.ID, data, time.Now())
	if err != nil {
		return nil, err
	}
	if err := intake.Save(record.Path, artifact); err != nil {
		return nil, err
	}
	_ = trace.AppendEvent(record.Path, trace.Event{
		Type:          "intake_ready",
		RunID:         record.ID,
		Status:        "draft",
		Message:       record.IntakePath,
		ArtifactPaths: map[string]string{"intake": record.IntakePath, "intake_summary": intake.SummaryPath(record.Path)},
	})
	return map[string]string{
		"run":            record.Path,
		"events":         trace.EventsPath(record.Path),
		"agent_logs":     trace.AgentLogsPath(record.Path),
		"idea":           record.IdeaPath,
		"intake":         record.IntakePath,
		"intake_summary": intake.SummaryPath(record.Path),
	}, nil
}

func (s *Server) generateTaskGraph(ctx context.Context, record runpkg.Record, fromApprovedPlan bool) (map[string]string, error) {
	planningInput, source, err := readPlanningInput(record, fromApprovedPlan)
	if err != nil {
		return nil, err
	}
	prompt := planner.TaskGraphPrompt(s.opts.Project, record.ID, planningInput)
	agent, adapterName, err := agents.SelectSmartAgent(workerConfig(s.currentConfig()))
	if err != nil {
		return nil, err
	}
	_ = os.Remove(record.TaskGraphPath)
	if err := s.runAgentWithTrace(ctx, record, webTraceInvocation{
		Phase:      "task_graph",
		Role:       "planner_taskgraph",
		Adapter:    adapterName,
		RepoRoot:   s.opts.Project.RepoPath,
		OutputPath: record.TaskGraphPath,
		EventStart: "task_graph_started",
		EventEnd:   "task_graph_finished",
		Run: func(ctx context.Context, processTrace *agents.ProcessTrace) error {
			return agent.Generate(ctx, agents.CodexRequest{RepoRoot: s.opts.Project.RepoPath, Prompt: prompt, OutputPath: record.TaskGraphPath, ProcessTrace: processTrace})
		},
	}); err != nil {
		_ = os.Remove(record.TaskGraphPath)
		return nil, err
	}
	graph, err := taskgraph.Load(record.TaskGraphPath)
	if err != nil {
		_ = os.Remove(record.TaskGraphPath)
		return nil, err
	}
	if err := taskgraph.Validate(graph, record.ID); err != nil {
		_ = os.Remove(record.TaskGraphPath)
		return nil, fmt.Errorf("invalid task graph: %w", err)
	}
	artifacts, err := materializeWorkQueue(record, graph, source)
	if err != nil {
		return nil, err
	}
	artifacts["task_graph"] = record.TaskGraphPath
	artifacts["planning_source"] = source
	artifacts["events"] = trace.EventsPath(record.Path)
	artifacts["agent_logs"] = trace.AgentLogsPath(record.Path)
	return artifacts, nil
}

func (s *Server) generatePRD(ctx context.Context, record runpkg.Record) (prdpkg.AgentResult, error) {
	agent, adapterName, err := agents.SelectSmartAgent(workerConfig(s.currentConfig()))
	if err != nil {
		return prdpkg.AgentResult{}, err
	}
	return prdpkg.Service{}.Generate(ctx, prdpkg.AgentRequest{
		Project:             s.opts.Project,
		Run:                 record,
		Agent:               agent,
		AdapterName:         adapterName,
		Source:              approvedProposalSource(record),
		LanguageInstruction: s.languageInstruction(record),
	})
}

func (s *Server) revisePRD(ctx context.Context, record runpkg.Record, message string) (prdpkg.AgentResult, error) {
	agent, adapterName, err := agents.SelectSmartAgent(workerConfig(s.currentConfig()))
	if err != nil {
		return prdpkg.AgentResult{}, err
	}
	return prdpkg.Service{}.Revise(ctx, prdpkg.RevisionRequest{
		AgentRequest: prdpkg.AgentRequest{
			Project:             s.opts.Project,
			Run:                 record,
			Agent:               agent,
			AdapterName:         adapterName,
			Source:              approvedProposalSource(record),
			LanguageInstruction: s.languageInstruction(record),
		},
		OwnerMessage: message,
	})
}

func (s *Server) reviseProposalAgent(ctx context.Context, record runpkg.Record, proposalID, message, streamPath string) (string, string, error) {
	currentContent, _, _, err := proposals.Show(record.Path, proposalID, "")
	if err != nil {
		return "", "", fmt.Errorf("read current proposal: %w", err)
	}
	prompt := planner.ProposalRevisePrompt(s.opts.Project, proposalID, currentContent, message)
	agent, adapterName, err := agents.SelectSmartAgent(workerConfig(s.currentConfig()))
	if err != nil {
		return "", "", err
	}
	outputPath := filepath.Join(record.Path, "proposal-revise-output.md")
	_ = os.Remove(outputPath)
	if strings.TrimSpace(streamPath) != "" {
		_ = os.MkdirAll(filepath.Dir(streamPath), 0o755)
		_ = os.WriteFile(streamPath, nil, 0o644)
	}
	if err := agent.Generate(ctx, agents.CodexRequest{
		RepoRoot:   s.opts.Project.RepoPath,
		Prompt:     prompt,
		OutputPath: outputPath,
		StreamPath: streamPath,
	}); err != nil {
		return "", "", fmt.Errorf("%s proposal revise: %w", adapterName, err)
	}
	data, err := os.ReadFile(outputPath)
	if err != nil {
		return "", "", fmt.Errorf("read revised proposal output: %w", err)
	}
	revision, _, err := proposals.AddRevision(record.Path, proposalID, data, time.Now())
	return revision, outputPath, err
}

func materializeWorkQueue(record runpkg.Record, graph taskgraph.Graph, planningSource string) (map[string]string, error) {
	queue, err := workqueue.FromTaskGraph(graph, workqueue.MaterializeOptions{
		SourceArtifact: filepath.Base(planningSource),
		CreatedBy:      "planner-agent",
	})
	if err != nil {
		return nil, err
	}
	queuePath := workqueue.Path(record.Path)
	if err := workqueue.Save(queuePath, queue); err != nil {
		return nil, err
	}
	artifacts := map[string]string{"work_queue": queuePath}
	if decision, ok, err := taskGraphRiskDecision(record, graph); err != nil {
		return artifacts, err
	} else if ok {
		path, requested, err := ensureDecision(record.Path, decision)
		if err != nil {
			return artifacts, err
		}
		artifacts["decision"] = path
		if requested {
			_ = trace.AppendEvent(record.Path, trace.Event{Type: "decision_requested", RunID: record.ID, Status: scheduler.RunNeedsHumanDecision, Message: path})
		}
	}
	return artifacts, nil
}

func readPlanningInput(record runpkg.Record, fromApprovedPlan bool) (string, string, error) {
	source := record.ApprovedPRDPath
	if fromApprovedPlan {
		source = record.ApprovedPath
	} else if !fileExists(record.ApprovedPRDPath) {
		return "", record.ApprovedPRDPath, fmt.Errorf("approved-prd.md is missing; generate and approve a PRD first, or use the explicit alpha compatibility path")
	}
	data, err := os.ReadFile(source)
	if err != nil {
		return "", source, fmt.Errorf("read %s: %w", filepath.Base(source), err)
	}
	text := strings.TrimSpace(string(data))
	if text == "" {
		return "", source, fmt.Errorf("%s is empty", filepath.Base(source))
	}
	return text, source, nil
}

func approvedProposalSource(record runpkg.Record) prdpkg.SourceProposal {
	items, err := proposals.List(record.Path)
	if err != nil {
		return prdpkg.SourceProposal{Path: record.ApprovedPath}
	}
	for _, item := range items {
		if item.Metadata.Status == "approved" {
			revision := item.Metadata.CurrentRevision
			path := item.Path
			if revision != "" {
				path = filepath.Join(filepath.Dir(item.Path), "revisions", revision+".md")
			}
			return prdpkg.SourceProposal{ID: item.Metadata.ID, Revision: revision, Path: path}
		}
	}
	return prdpkg.SourceProposal{Path: record.ApprovedPath}
}

func (s *Server) approveTasks(record runpkg.Record) (map[string]string, error) {
	graph, err := taskgraph.Load(record.TaskGraphPath)
	if err != nil {
		return nil, err
	}
	if err := taskgraph.Validate(graph, record.ID); err != nil {
		return nil, fmt.Errorf("invalid task graph: %w", err)
	}
	if decision, ok, err := taskGraphRiskDecision(record, graph); err != nil {
		return nil, err
	} else if ok {
		path, requested, err := ensureDecision(record.Path, decision)
		if err != nil {
			return nil, err
		}
		if requested {
			_ = trace.AppendEvent(record.Path, trace.Event{Type: "decision_requested", RunID: record.ID, Status: scheduler.RunNeedsHumanDecision, Message: path})
		}
		writeDecisionRunStatus(record, graph)
		return map[string]string{"decision": path}, fmt.Errorf("task graph needs human decision before approval: %s", path)
	}
	now := time.Now()
	_, err = runpkg.WriteTaskApproval(s.opts.ProjectMemoryPath, record.ID, now)
	if err != nil {
		return nil, err
	}
	artifacts := map[string]string{"tasks_approval": record.TasksApprovedPath}
	if decision, ok, err := decisions.FindResolvedChoice(record.Path, decisions.TypeTaskGraphRisk); err != nil {
		return nil, err
	} else if ok && decision.ResolvedChoice == "approve" {
		if updated, err := workqueue.RecordTaskGraphApproval(workqueue.Path(record.Path), decisions.Path(record.Path, decision.ID), now); err != nil {
			return nil, err
		} else if updated {
			artifacts["work_queue"] = workqueue.Path(record.Path)
		}
	}
	return artifacts, nil
}

func (s *Server) runAllTasks(ctx context.Context, record runpkg.Record) (map[string]string, error) {
	if !fileExists(record.TasksApprovedPath) {
		return nil, fmt.Errorf("tasks are not approved for run %q", record.ID)
	}
	graph, err := taskgraph.Load(record.TaskGraphPath)
	if err != nil {
		return nil, err
	}
	cfg := s.currentConfig()
	integration := s.continuousIntegrationOptions(record)
	status, err := scheduler.Run(ctx, scheduler.Options{
		Project:               s.opts.Project,
		Run:                   record,
		Graph:                 graph,
		WorktreesDir:          s.opts.Paths.WorktreesDir,
		BranchPrefix:          s.branchPrefix(),
		AgentConfig:           workerConfig(cfg),
		MaxParallel:           cfg.MaxParallelTasks,
		RetryCount:            1,
		TaskTimeout:           taskTimeout(cfg),
		StatusPath:            filepath.Join(record.Path, "run-status.json"),
		ControlPath:           filepath.Join(record.Path, "run-control.json"),
		ReworkLimit:           1,
		ContinuousIntegration: true,
		IntegrationRepairer:   integration.Repairer,
		IntegrationValidator:  integration.Validator,
		IntegrationReviewer:   integration.Reviewer,
		Reviewer: func(ctx context.Context, opts scheduler.ReviewOptions) (scheduler.ReviewResult, error) {
			result, err := s.reviewTask(ctx, record, opts.Task)
			if err != nil {
				return scheduler.ReviewResult{}, err
			}
			return scheduler.ReviewResult{Verdict: result.Review.Verdict, Summary: result.Review.Summary, Path: result.JSONPath}, nil
		},
	})
	if err != nil {
		return nil, err
	}
	return map[string]string{"run_status": filepath.Join(record.Path, "run-status.json"), "status": status.Status, "events": trace.EventsPath(record.Path)}, nil
}

func (s *Server) runOneTask(ctx context.Context, record runpkg.Record, taskID string) (map[string]string, error) {
	if !fileExists(record.TasksApprovedPath) {
		return nil, fmt.Errorf("tasks are not approved for run %q", record.ID)
	}
	graph, err := taskgraph.Load(record.TaskGraphPath)
	if err != nil {
		return nil, err
	}
	if err := taskgraph.Validate(graph, record.ID); err != nil {
		return nil, fmt.Errorf("invalid task graph: %w", err)
	}
	task, ok := taskgraph.FindTask(graph, taskID)
	if !ok {
		return nil, fmt.Errorf("task %q was not found", taskID)
	}
	cfg := s.currentConfig()
	result, err := runner.RunTask(ctx, runner.Options{
		Project:        s.opts.Project,
		Run:            record,
		Task:           task,
		WorktreesDir:   s.opts.Paths.WorktreesDir,
		BranchPrefix:   s.branchPrefix(),
		AgentConfig:    workerConfig(cfg),
		TaskTimeout:    taskTimeout(cfg),
		ReviewFeedback: previousValidationFeedback(record.Path, task.ID),
	})
	if err != nil {
		return nil, err
	}
	return map[string]string{"branch": result.Branch, "worktree": result.WorktreePath, "validation": result.TestResult.Status, "test_result": filepath.Join(record.Path, "tests", task.ID+"-test.json")}, nil
}

func previousValidationFeedback(runPath, taskID string) string {
	data, err := os.ReadFile(filepath.Join(runPath, "tests", taskID+"-test.json"))
	if err != nil {
		return ""
	}
	var result tester.Result
	if err := json.Unmarshal(data, &result); err != nil || result.Status == "pass" {
		return ""
	}
	return tester.ValidationFeedback(result)
}

func (s *Server) retryTaskValidation(ctx context.Context, record runpkg.Record, taskID string) (map[string]string, error) {
	graph, err := taskgraph.Load(record.TaskGraphPath)
	if err != nil {
		return nil, err
	}
	task, ok := taskgraph.FindTask(graph, taskID)
	if !ok {
		return nil, fmt.Errorf("task %q was not found", taskID)
	}
	worktreePath := argoragit.WorktreePath(s.opts.Paths.WorktreesDir, s.opts.Project.ID, record.ID, task.ID)
	if info, err := os.Stat(worktreePath); err != nil {
		return nil, fmt.Errorf("task worktree is missing: %w", err)
	} else if !info.IsDir() {
		return nil, fmt.Errorf("task worktree is not a directory: %s", worktreePath)
	}
	result := tester.Run(ctx, task.ID, worktreePath, task.ValidationCommands)
	testJSONPath := filepath.Join(record.Path, "tests", task.ID+"-test.json")
	testMarkdownPath := filepath.Join(record.Path, "tests", task.ID+"-test.md")
	if err := os.MkdirAll(filepath.Dir(testJSONPath), 0o755); err != nil {
		return nil, err
	}
	if err := tester.WriteJSON(testJSONPath, result); err != nil {
		return nil, err
	}
	if err := tester.WriteMarkdown(testMarkdownPath, result); err != nil {
		return nil, err
	}
	_ = trace.AppendEvent(record.Path, trace.Event{Type: "validation_retried", RunID: record.ID, TaskID: task.ID, Status: result.Status, Message: result.FailureReason, ArtifactPaths: map[string]string{"test_result": testJSONPath, "test_markdown": testMarkdownPath}})
	if result.Status != "pass" {
		return map[string]string{"test_result": testJSONPath, "test_markdown": testMarkdownPath, "validation": result.Status}, fmt.Errorf("validation retry status is %s: %s", result.Status, emptyDash(result.FailureReason))
	}
	return map[string]string{"test_result": testJSONPath, "test_markdown": testMarkdownPath, "validation": result.Status}, nil
}

func (s *Server) retryTaskReview(ctx context.Context, record runpkg.Record, taskID string) (map[string]string, error) {
	graph, err := taskgraph.Load(record.TaskGraphPath)
	if err != nil {
		return nil, err
	}
	task, ok := taskgraph.FindTask(graph, taskID)
	if !ok {
		return nil, fmt.Errorf("task %q was not found", taskID)
	}
	result, err := s.reviewTask(ctx, record, task)
	if err != nil {
		return nil, err
	}
	return map[string]string{"review": result.JSONPath, "review_json": result.JSONPath, "verdict": result.Review.Verdict}, nil
}

type reviewTaskResult struct {
	Review   reviewer.Review
	JSONPath string
}

func (s *Server) reviewTask(ctx context.Context, record runpkg.Record, task taskgraph.Task) (reviewTaskResult, error) {
	worktreePath := argoragit.WorktreePath(s.opts.Paths.WorktreesDir, s.opts.Project.ID, record.ID, task.ID)
	if info, err := os.Stat(worktreePath); err != nil {
		return reviewTaskResult{}, fmt.Errorf("task worktree is missing: %w", err)
	} else if !info.IsDir() {
		return reviewTaskResult{}, fmt.Errorf("task worktree is not a directory: %s", worktreePath)
	}
	testPath := filepath.Join(record.Path, "tests", task.ID+"-test.json")
	testResult, err := loadTestResult(testPath)
	if err != nil {
		return reviewTaskResult{}, err
	}
	diff, err := argoragit.Diff(ctx, worktreePath)
	if err != nil {
		return reviewTaskResult{}, err
	}
	if strings.TrimSpace(diff) == "" {
		branch := argoragit.BranchName(s.branchPrefix(), record.ID, task.ID)
		diff, err = argoragit.BranchDiff(ctx, s.opts.Project.RepoPath, branch)
		if err != nil {
			return reviewTaskResult{}, err
		}
	}
	prompt := reviewer.Prompt(reviewer.PromptInput{
		Task:         task,
		TaskPrompt:   readOptional(filepath.Join(record.Path, "tasks", task.ID+".md")),
		WorkerResult: readOptional(filepath.Join(record.Path, "results", task.ID+"-result.md")),
		TestResult:   testResult,
		Diff:         diff,
		GuideContext: guides.BuildContext(s.opts.Project, "reviewer"),
	})
	reviewJSONPath := filepath.Join(record.Path, "reviews", task.ID+"-review.json")
	reviewMarkdownPath := filepath.Join(record.Path, "reviews", task.ID+"-review.md")
	if err := os.MkdirAll(filepath.Dir(reviewJSONPath), 0o755); err != nil {
		return reviewTaskResult{}, fmt.Errorf("create reviews dir: %w", err)
	}
	agent, adapterName, err := agents.SelectSmartAgent(workerConfig(s.currentConfig()))
	if err != nil {
		return reviewTaskResult{}, err
	}
	_ = trace.AppendEvent(record.Path, trace.Event{Type: "review_started", RunID: record.ID, TaskID: task.ID, Status: "running", Message: reviewJSONPath})
	if err := s.runAgentWithTrace(ctx, record, webTraceInvocation{
		Phase:      "review",
		Role:       "reviewer",
		TaskID:     task.ID,
		Adapter:    adapterName,
		RepoRoot:   worktreePath,
		OutputPath: reviewJSONPath,
		EventStart: "review_agent_started",
		EventEnd:   "review_agent_finished",
		Run: func(ctx context.Context, processTrace *agents.ProcessTrace) error {
			return agent.Generate(ctx, agents.CodexRequest{RepoRoot: worktreePath, Prompt: prompt, OutputPath: reviewJSONPath, ProcessTrace: processTrace})
		},
	}); err != nil {
		_ = trace.AppendEvent(record.Path, trace.Event{Type: "review_finished", RunID: record.ID, TaskID: task.ID, Status: "fail", Message: err.Error()})
		return reviewTaskResult{}, err
	}
	review, err := reviewer.Load(reviewJSONPath)
	if err != nil {
		_ = os.Remove(reviewJSONPath)
		_ = trace.AppendEvent(record.Path, trace.Event{Type: "review_finished", RunID: record.ID, TaskID: task.ID, Status: "fail", Message: err.Error()})
		return reviewTaskResult{}, err
	}
	if err := reviewer.Validate(review); err != nil {
		_ = os.Remove(reviewJSONPath)
		_ = trace.AppendEvent(record.Path, trace.Event{Type: "review_finished", RunID: record.ID, TaskID: task.ID, Status: "fail", Message: err.Error()})
		return reviewTaskResult{}, err
	}
	if err := reviewer.SaveJSON(reviewJSONPath, review); err != nil {
		return reviewTaskResult{}, err
	}
	if err := reviewer.WriteMarkdown(reviewMarkdownPath, review); err != nil {
		return reviewTaskResult{}, err
	}
	_ = trace.AppendEvent(record.Path, trace.Event{Type: "review_finished", RunID: record.ID, TaskID: task.ID, Status: review.Verdict, Message: review.Summary, ArtifactPaths: map[string]string{"review_json": reviewJSONPath, "review_md": reviewMarkdownPath}})
	return reviewTaskResult{Review: review, JSONPath: reviewJSONPath}, nil
}

func (s *Server) runAgentWithTrace(ctx context.Context, record runpkg.Record, input webTraceInvocation) error {
	started := time.Now()
	invocationID := trace.NewInvocationID(input.Role, input.TaskID)
	processTrace := &agents.ProcessTrace{
		RunPath:      record.Path,
		RunID:        record.ID,
		InvocationID: invocationID,
		Role:         input.Role,
		TaskID:       input.TaskID,
		Adapter:      input.Adapter,
	}
	_ = trace.AppendEvent(record.Path, trace.Event{Type: input.EventStart, RunID: record.ID, TaskID: input.TaskID, Status: "running", Message: input.OutputPath})
	err := input.Run(ctx, processTrace)
	finished := time.Now()
	status, summary := trace.StatusAndSummary(err)
	invocationPath, _ := trace.WriteInvocation(record.Path, trace.Invocation{
		ID:             invocationID,
		Role:           input.Role,
		TaskID:         input.TaskID,
		Adapter:        input.Adapter,
		RepoRoot:       input.RepoRoot,
		Command:        processTrace.Command,
		Args:           processTrace.Args,
		Sandbox:        processTrace.Sandbox,
		PermissionMode: processTrace.PermissionMode,
		PromptPath:     processTrace.PromptPath,
		OutputPath:     input.OutputPath,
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
	artifacts := map[string]string{"output": input.OutputPath}
	if invocationPath != "" {
		artifacts["agent_invocation"] = invocationPath
	}
	_ = trace.AppendEvent(record.Path, trace.Event{Type: input.EventEnd, RunID: record.ID, TaskID: input.TaskID, Status: status, Message: summary, ArtifactPaths: artifacts})
	return err
}

func taskGraphRiskDecision(record runpkg.Record, graph taskgraph.Graph) (decisions.Decision, bool, error) {
	if resolved, ok, err := decisions.FindResolvedChoice(record.Path, decisions.TypeTaskGraphRisk); err != nil {
		return decisions.Decision{}, false, err
	} else if ok {
		if resolved.ResolvedChoice == "approve" {
			return decisions.Decision{}, false, nil
		}
		return decisions.Decision{}, false, fmt.Errorf("task graph risk decision was resolved with %q", resolved.ResolvedChoice)
	}
	var risky []string
	for _, task := range graph.Tasks {
		if strings.EqualFold(strings.TrimSpace(task.RiskLevel), "high") {
			risky = append(risky, task.ID)
		}
	}
	if len(risky) == 0 {
		return decisions.Decision{}, false, nil
	}
	return decisions.Decision{
		ID:                "task-graph-risk",
		Type:              decisions.TypeTaskGraphRisk,
		Title:             "Approve high-risk task graph",
		Reason:            "Task graph contains high-risk task(s): " + strings.Join(risky, ", "),
		RecommendedChoice: "review",
		Confidence:        0.9,
		Choices: []decisions.Choice{
			{ID: "approve", Label: "Approve", Description: "Allow Argora to execute the high-risk task graph."},
			{ID: "review", Label: "Review", Description: "Pause execution while the owner revises or inspects the task graph."},
			{ID: "stop", Label: "Stop", Description: "Do not execute this task graph."},
		},
		Impact: "Execution cannot start until the owner resolves this decision.",
		ImpactByChoice: map[string]string{
			"approve": "Argora may execute high-risk tasks that can affect architecture, data, security, product scope, or hard-to-revert behavior.",
			"review":  "Execution remains paused while the owner inspects or revises the task graph.",
			"stop":    "Execution remains blocked until the plan is changed or the decision is superseded.",
		},
		EvidenceArtifacts:   []string{record.TaskGraphPath, record.ApprovedPath},
		AfterChoiceBehavior: "approve allows task execution; review or stop keeps the run blocked",
		CreatedBy:           "argora",
		Phase:               "approve-tasks",
		BlocksRun:           true,
	}, true, nil
}

func writeDecisionRunStatus(record runpkg.Record, graph taskgraph.Graph) {
	pending, err := decisions.PendingList(record.Path)
	if err != nil {
		return
	}
	status := scheduler.Status{RunID: record.ID, Status: scheduler.RunNeedsHumanDecision, Phase: scheduler.RunNeedsHumanDecision, LastEventAt: time.Now().Format(time.RFC3339Nano), PendingDecisions: pending}
	for _, task := range graph.Tasks {
		status.Tasks = append(status.Tasks, scheduler.TaskStatus{ID: task.ID, Status: scheduler.TaskPending, Phase: "queued"})
	}
	_ = scheduler.WriteStatus(filepath.Join(record.Path, "run-status.json"), status)
}

func taskTimeout(cfg config.Config) time.Duration {
	if cfg.DefaultTaskTimeoutMinutes <= 0 {
		return 0
	}
	return time.Duration(cfg.DefaultTaskTimeoutMinutes) * time.Minute
}

func loadTestResult(path string) (tester.Result, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return tester.Result{}, fmt.Errorf("read validation result: %w", err)
	}
	var result tester.Result
	if err := json.Unmarshal(data, &result); err != nil {
		return tester.Result{}, fmt.Errorf("parse validation result: %w", err)
	}
	return result, nil
}
