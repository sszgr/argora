package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"argora/internal/agents"
	"argora/internal/config"
	"argora/internal/decisionflow"
	"argora/internal/decisions"
	"argora/internal/design"
	argoragit "argora/internal/git"
	"argora/internal/guides"
	"argora/internal/ideas"
	"argora/internal/intake"
	"argora/internal/integrator"
	"argora/internal/language"
	"argora/internal/memory"
	"argora/internal/planner"
	prdpkg "argora/internal/prd"
	"argora/internal/project"
	"argora/internal/proposals"
	"argora/internal/registry"
	"argora/internal/report"
	"argora/internal/reviewer"
	runpkg "argora/internal/run"
	"argora/internal/runintegration"
	"argora/internal/runner"
	"argora/internal/runsummary"
	"argora/internal/scheduler"
	"argora/internal/taskgraph"
	"argora/internal/tester"
	"argora/internal/trace"
	"argora/internal/ui"
	"argora/internal/web"
	"argora/internal/workqueue"

	"github.com/spf13/cobra"
)

var (
	Version   = "dev"
	Commit    = "unknown"
	BuildTime = "unknown"
)

func NewRootCommand(stdout, stderr io.Writer) *cobra.Command {
	printer := ui.New(stdout, stderr)

	root := &cobra.Command{
		Use:           "argora",
		Short:         "Argora is a multi-agent software engineering orchestrator.",
		SilenceUsage:  true,
		SilenceErrors: true,
	}
	root.SetOut(stdout)
	root.SetErr(stderr)

	root.AddCommand(newInitCommand(printer))
	root.AddCommand(newIdeasCommand(printer))
	root.AddCommand(newProposeCommand(printer))
	root.AddCommand(newIntakeCommand(printer))
	root.AddCommand(newAutoCommand(printer))
	root.AddCommand(newProposalsCommand(printer))
	root.AddCommand(newDesignCommand(printer))
	root.AddCommand(newApproveCommand(printer))
	root.AddCommand(newPRDCommand(printer))
	root.AddCommand(newPlanCommand(printer))
	root.AddCommand(newApproveTasksCommand(printer))
	root.AddCommand(newRunCommand(printer))
	root.AddCommand(newRunTaskCommand(printer))
	root.AddCommand(newReviewCommand(printer))
	root.AddCommand(newIntegrateCommand(printer))
	root.AddCommand(newSubmitCommand(printer))
	root.AddCommand(newReportCommand(printer))
	root.AddCommand(newMemoryCommand(printer))
	root.AddCommand(newContextCommand(printer))
	root.AddCommand(newValidationCommand(printer))
	root.AddCommand(newProjectsCommand(printer))
	root.AddCommand(newRunsCommand(printer))
	root.AddCommand(newDecisionsCommand(printer))
	root.AddCommand(newWorkCommand(printer))
	root.AddCommand(newStatusCommand(printer))
	root.AddCommand(newHistoryCommand(printer))
	root.AddCommand(newDoctorCommand(printer))
	root.AddCommand(newControlCommand(printer, "pause"))
	root.AddCommand(newControlCommand(printer, "resume"))
	root.AddCommand(newControlCommand(printer, "stop"))
	root.AddCommand(newWebCommand(printer))
	root.AddCommand(newVersionCommand(printer))
	return root
}

func newVersionCommand(printer ui.Printer) *cobra.Command {
	return &cobra.Command{
		Use:   "version",
		Short: "Print Argora version information.",
		RunE: func(cmd *cobra.Command, args []string) error {
			fmt.Fprintf(printer.Stdout(), "version: %s\n", Version)
			fmt.Fprintf(printer.Stdout(), "commit: %s\n", Commit)
			fmt.Fprintf(printer.Stdout(), "build_time: %s\n", BuildTime)
			return nil
		},
	}
}

func newWebCommand(printer ui.Printer) *cobra.Command {
	var addr string
	cmd := &cobra.Command{
		Use:   "web",
		Short: "Start the local Argora owner dashboard and control surface.",
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg, paths, entry, err := currentProjectContext()
			if err != nil {
				return err
			}
			if strings.TrimSpace(addr) == "" {
				addr = ":8080"
			}
			printer.Success("starting Argora local web console")
			printer.Info("addr: %s", addr)
			printer.Info("project: %s", entry.ID)
			printer.Info("memory: %s", projectMemoryPath(paths, entry))
			return web.ListenAndServe(addr, web.Options{
				Project:           entry,
				Paths:             paths,
				Config:            cfg,
				ProjectMemoryPath: projectMemoryPath(paths, entry),
				BranchPrefix:      cfg.Git.BranchPrefix,
				Hosted:            strings.TrimSpace(os.Getenv("ARGORA_CLOUD_PROJECT_ID")) != "",
			})
		},
	}
	cmd.Flags().StringVar(&addr, "addr", ":8080", "local address to listen on")
	return cmd
}

func newInitCommand(printer ui.Printer) *cobra.Command {
	var opts project.InitOptions

	cmd := &cobra.Command{
		Use:   "init [project-id]",
		Short: "Register the current git repository as an Argora project.",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) == 1 {
				if opts.ProjectID != "" && opts.ProjectID != args[0] {
					return fmt.Errorf("use either positional project id or --project-id, not both")
				}
				opts.ProjectID = args[0]
			}
			cfg, paths, err := config.LoadOrCreate()
			if err != nil {
				return err
			}

			result, err := project.Init(cmd.Context(), cfg, paths, opts)
			if err != nil {
				return err
			}
			projectConfigPath, err := config.EnsureProjectConfig(result.Entry.MemoryPath)
			if err != nil {
				return err
			}

			printer.Success("initialized project %q", result.Entry.ID)
			if result.GitInitialized {
				printer.Info("git: initialized repository with user.name=%q and user.email=%q", "argora", "argora@sszgr.com")
			}
			printer.Info("repo: %s", result.Entry.RepoPath)
			printer.Info("memory: %s", result.Entry.MemoryPath)
			printer.Info("config: %s", projectConfigPath)
			if opts.ExternalOnly {
				printer.Info("external-only: .argora.json was not written")
			} else {
				printer.Info("project file: %s", result.ProjectFilePath)
			}
			return nil
		},
	}

	cmd.Flags().BoolVar(&opts.ExternalOnly, "external-only", false, "register the project without writing .argora.json")
	cmd.Flags().StringVar(&opts.ProjectID, "project-id", "", "project id to use instead of deriving one from the repository name")
	cmd.Flags().StringVar(&opts.Name, "name", "", "project display name")
	return cmd
}

func newProposeCommand(printer ui.Printer) *cobra.Command {
	var skipIntake bool
	cmd := &cobra.Command{
		Use:   "propose <idea>",
		Short: "Create a run and sharpen the idea before proposal generation.",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			idea := strings.TrimSpace(args[0])
			if idea == "" {
				return fmt.Errorf("idea must not be empty")
			}
			cfg, paths, entry, err := currentProjectContext()
			if err != nil {
				return err
			}
			var record runpkg.Record
			if skipIntake {
				record, err = createProposalRun(cmd.Context(), printer, cfg, paths, entry, idea)
			} else {
				record, err = createIntakeRun(cmd.Context(), printer, cfg, paths, entry, idea)
			}
			if err == nil && !skipIntake {
				printer.Info("next: argora intake show %s", record.ID)
				printer.Info("then: argora intake answer %s --file answers.json  OR  argora intake default %s", record.ID, record.ID)
				printer.Info("then: argora intake propose %s", record.ID)
			}
			return err
		},
	}
	cmd.Flags().BoolVar(&skipIntake, "skip-intake", false, "skip idea intake and generate proposals immediately")
	return cmd
}

func newAutoCommand(printer ui.Printer) *cobra.Command {
	var skipRun bool
	cmd := &cobra.Command{
		Use:   "auto <idea>",
		Short: "Run an explicit test autopilot flow: propose, auto-select, plan, approve tasks, and execute.",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			idea := strings.TrimSpace(args[0])
			if idea == "" {
				return fmt.Errorf("idea must not be empty")
			}
			cfg, paths, entry, err := currentProjectContext()
			if err != nil {
				return err
			}
			record, err := runAutoWorkflow(cmd.Context(), printer, cfg, paths, entry, idea, skipRun)
			if err != nil {
				return err
			}
			printer.Success("auto workflow prepared run %q", record.ID)
			if skipRun {
				printer.Info("next: argora run %s", record.ID)
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&skipRun, "no-run", false, "stop after approving tasks instead of executing them")
	return cmd
}

func runAutoWorkflow(ctx context.Context, printer ui.Printer, cfg config.Config, paths config.Paths, entry registry.Project, idea string, skipRun bool) (runpkg.Record, error) {
	if !skipRun {
		if err := argoragit.RequireHeadCommit(ctx, entry.RepoPath); err != nil {
			return runpkg.Record{}, err
		}
	}
	record, err := createProposalRun(ctx, printer, cfg, paths, entry, idea)
	if err != nil {
		return runpkg.Record{}, err
	}
	selected, err := autoReviewAndApproveProposal(ctx, printer, cfg, entry, record)
	if err != nil {
		return record, err
	}
	printer.Success("auto-selected proposal %q", selected)
	if err := generateAndApprovePRDForRun(ctx, printer, cfg, entry, record); err != nil {
		return record, err
	}
	if err := generateTaskGraphForRun(ctx, printer, cfg, entry, record); err != nil {
		return record, err
	}
	if err := approveTasksForRun(printer, paths, entry, record); err != nil {
		return record, err
	}
	if skipRun {
		return record, nil
	}
	if err := executeApprovedRun(ctx, printer, cfg, paths, entry, record); err != nil {
		return record, err
	}
	return record, nil
}

func createProposalRun(ctx context.Context, printer ui.Printer, cfg config.Config, paths config.Paths, entry registry.Project, idea string) (runpkg.Record, error) {
	record, err := createRunOnly(paths, entry, idea)
	if err != nil {
		return runpkg.Record{}, err
	}
	if err := saveRunLanguageFromConfig(record, cfg, idea); err != nil {
		return runpkg.Record{}, err
	}
	if err := generateProposalsForExistingRun(ctx, printer, cfg, entry, record, idea); err != nil {
		return runpkg.Record{}, err
	}
	return record, nil
}

func createRunOnly(paths config.Paths, entry registry.Project, idea string) (runpkg.Record, error) {
	memoryPath := projectMemoryPath(paths, entry)
	record, err := runpkg.Create(runpkg.CreateOptions{
		ProjectMemoryPath: memoryPath,
		Idea:              idea,
	})
	if err != nil {
		return runpkg.Record{}, err
	}
	return record, nil
}

func saveRunLanguageFromConfig(record runpkg.Record, cfg config.Config, idea string) error {
	ownerLanguage, source := language.ResolveOwner(language.ResolveInput{
		ConfigOwner: cfg.Language.OwnerLanguage,
		Idea:        idea,
	})
	return language.Save(record.Path, language.Artifact{
		OwnerLanguage:       ownerLanguage,
		EngineeringLanguage: language.NormalizeEngineering(cfg.Language.EngineeringLanguage),
		Source:              source,
		CreatedAt:           time.Now().UTC().Format(time.RFC3339),
	})
}

func languageInstructionForRun(record runpkg.Record, cfg config.Config) string {
	if artifact, err := language.Load(record.Path); err == nil {
		return language.Instruction(artifact.OwnerLanguage, artifact.EngineeringLanguage)
	}
	return language.Instruction(cfg.Language.OwnerLanguage, cfg.Language.EngineeringLanguage)
}

func createIntakeRun(ctx context.Context, printer ui.Printer, cfg config.Config, paths config.Paths, entry registry.Project, idea string) (runpkg.Record, error) {
	record, err := createRunOnly(paths, entry, idea)
	if err != nil {
		return runpkg.Record{}, err
	}
	if err := saveRunLanguageFromConfig(record, cfg, idea); err != nil {
		return runpkg.Record{}, err
	}
	if err := generateIntakeForExistingRun(ctx, printer, cfg, entry, record, idea); err != nil {
		return record, err
	}
	printer.Success("created run %q", record.ID)
	printer.Info("run: %s", record.Path)
	printer.Info("events: %s", trace.EventsPath(record.Path))
	printer.Info("idea: %s", record.IdeaPath)
	printer.Info("intake: %s", record.IntakePath)
	return record, nil
}

func generateProposalsForExistingRun(ctx context.Context, printer ui.Printer, cfg config.Config, entry registry.Project, record runpkg.Record, idea string) error {
	intakeContext := ""
	if artifact, err := intake.Load(record.Path); err == nil {
		if !intake.Ready(artifact) {
			return fmt.Errorf("idea intake is %s; answer intake or use smart defaults before generating proposals", artifact.Status)
		}
		intakeContext = intake.ContextMarkdown(artifact)
	}
	prompt := planner.ProposalPromptWithIntakeAndLanguage(entry, idea, intakeContext, languageInstructionForRun(record, cfg))
	agent, adapterName, err := agents.SelectSmartAgent(workerConfig(cfg))
	if err != nil {
		return err
	}
	if err := runAgentWithTrace(ctx, printer, record, traceInvocationInput{
		Phase:      "proposals",
		Role:       "planner_proposals",
		Adapter:    adapterName,
		RepoRoot:   entry.RepoPath,
		OutputPath: record.ProposalPath,
		EventStart: "proposals_started",
		EventEnd:   "proposals_finished",
		Run: func(ctx context.Context, processTrace *agents.ProcessTrace) error {
			return agent.Generate(ctx, agents.CodexRequest{
				RepoRoot:     entry.RepoPath,
				Prompt:       prompt,
				OutputPath:   record.ProposalPath,
				ProcessTrace: processTrace,
			})
		},
	}); err != nil {
		return fmt.Errorf("%w; run was created at %s", err, record.Path)
	}
	if !fileExists(record.ProposalPath) {
		return fmt.Errorf("%s did not create proposals.md; run was created at %s", adapterName, record.Path)
	}
	workspace, err := proposals.InitializeFromSummary(record.Path, time.Now())
	if err != nil {
		return fmt.Errorf("create proposal workspace: %w", err)
	}

	printer.Success("generated proposals for run %q", record.ID)
	printer.Info("run: %s", record.Path)
	printer.Info("events: %s", trace.EventsPath(record.Path))
	printer.Info("agent logs: %s", trace.AgentLogsPath(record.Path))
	printer.Info("idea: %s", record.IdeaPath)
	printer.Info("proposals: %s", record.ProposalPath)
	printer.Info("proposal workspace: %s", record.ProposalWorkspace)
	printer.Info("proposal files: %d", len(workspace))
	return nil
}

func generateIntakeForExistingRun(ctx context.Context, printer ui.Printer, cfg config.Config, entry registry.Project, record runpkg.Record, idea string) error {
	outputPath := filepath.Join(record.Path, "intake.generated.json")
	_ = os.Remove(outputPath)
	prompt := planner.IntakePromptWithLanguage(entry, idea, languageInstructionForRun(record, cfg))
	agent, adapterName, err := agents.SelectSmartAgent(workerConfig(cfg))
	if err != nil {
		return err
	}
	if err := runAgentWithTrace(ctx, printer, record, traceInvocationInput{
		Phase:      "intake",
		Role:       "product_intake",
		Adapter:    adapterName,
		RepoRoot:   entry.RepoPath,
		OutputPath: outputPath,
		EventStart: "intake_started",
		EventEnd:   "intake_finished",
		Run: func(ctx context.Context, processTrace *agents.ProcessTrace) error {
			return agent.Generate(ctx, agents.CodexRequest{
				RepoRoot:     entry.RepoPath,
				Prompt:       prompt,
				OutputPath:   outputPath,
				ProcessTrace: processTrace,
			})
		},
	}); err != nil {
		return err
	}
	data, err := os.ReadFile(outputPath)
	if err != nil {
		return fmt.Errorf("%s did not create intake JSON: %w", adapterName, err)
	}
	artifact, err := intake.DecodeGenerated(record.ID, data, time.Now())
	if err != nil {
		return err
	}
	if err := intake.Save(record.Path, artifact); err != nil {
		return err
	}
	_ = trace.AppendEvent(record.Path, trace.Event{Type: "intake_ready", RunID: record.ID, Status: "draft", Message: record.IntakePath, ArtifactPaths: map[string]string{"intake": record.IntakePath, "intake_summary": intake.SummaryPath(record.Path)}})
	return nil
}

func autoReviewAndApproveProposal(ctx context.Context, printer ui.Printer, cfg config.Config, entry registry.Project, record runpkg.Record) (string, error) {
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
		prompt := planner.ProposalReviewPrompt(entry, record.ID, meta.ID, body)
		agent, adapterName, err := agents.SelectSmartAgent(workerConfig(cfg))
		if err != nil {
			return "", err
		}
		if err := runAgentWithTrace(ctx, printer, record, traceInvocationInput{
			Phase:      "proposal_review",
			Role:       "proposal_reviewer",
			Adapter:    adapterName,
			RepoRoot:   entry.RepoPath,
			OutputPath: reviewPath,
			EventStart: "proposal_review_started",
			EventEnd:   "proposal_review_finished",
			Run: func(ctx context.Context, processTrace *agents.ProcessTrace) error {
				return agent.Generate(ctx, agents.CodexRequest{RepoRoot: entry.RepoPath, Prompt: prompt, OutputPath: reviewPath, ProcessTrace: processTrace})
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
		if proposalRank(item.Verdict) > proposalRank(selected.Verdict) || proposalRank(item.Verdict) == proposalRank(selected.Verdict) && item.Confidence > selected.Confidence {
			selected = item
		}
	}
	if selected.Verdict == "reject" && len(candidates) > 1 {
		return "", fmt.Errorf("all generated proposals were rejected by auto review")
	}
	source, err := proposals.Approve(record.Path, selected.ID, "current", record.ApprovedPath, time.Now())
	if err != nil {
		return "", err
	}
	_ = trace.AppendEvent(record.Path, trace.Event{Type: "proposal_auto_selected", RunID: record.ID, Status: "approved", Message: selected.ID, ArtifactPaths: map[string]string{"approved_plan": record.ApprovedPath}})
	printer.Info("auto proposal source: %s", source)
	printer.Info("approved plan: %s", record.ApprovedPath)
	return selected.ID, nil
}

func proposalRank(verdict string) int {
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

func newPRDCommand(printer ui.Printer) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "prd",
		Short: "Generate, inspect, revise, and approve product requirements.",
	}
	cmd.AddCommand(newPRDGenerateCommand(printer))
	cmd.AddCommand(newPRDShowCommand(printer))
	cmd.AddCommand(newPRDReviseCommand(printer))
	cmd.AddCommand(newPRDApproveCommand(printer))
	return cmd
}

func newPRDGenerateCommand(printer ui.Printer) *cobra.Command {
	return &cobra.Command{
		Use:   "generate <run-id>",
		Short: "Generate prd.md from the approved proposal.",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg, paths, entry, record, err := currentRunContext(args[0])
			if err != nil {
				return err
			}
			result, err := generatePRDForRun(cmd.Context(), cfg, entry, record)
			if err != nil {
				return err
			}
			printer.Success("generated PRD for run %q", record.ID)
			printer.Info("revision: %s", result.Revision.ID)
			printer.Info("prd: %s", record.PRDPath)
			printer.Info("metadata: %s", prdpkg.MetadataPath(record.Path))
			printer.Info("project memory: %s", projectMemoryPath(paths, entry))
			return nil
		},
	}
}

func newPRDShowCommand(printer ui.Printer) *cobra.Command {
	var revision string
	cmd := &cobra.Command{
		Use:   "show <run-id>",
		Short: "Show the current or selected PRD revision.",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			_, _, _, record, err := currentRunContext(args[0])
			if err != nil {
				return err
			}
			body, path, meta, err := prdpkg.ShowRevision(record.Path, revision)
			if err != nil {
				return err
			}
			fmt.Fprintf(printer.Stdout(), "run: %s\n", record.ID)
			fmt.Fprintf(printer.Stdout(), "status: %s\n", meta.Status)
			fmt.Fprintf(printer.Stdout(), "current_revision: %s\n", meta.CurrentRevision)
			fmt.Fprintf(printer.Stdout(), "approved_revision: %s\n", emptyDash(meta.ApprovedRevision))
			fmt.Fprintf(printer.Stdout(), "path: %s\n\n", path)
			fmt.Fprint(printer.Stdout(), body)
			return nil
		},
	}
	cmd.Flags().StringVar(&revision, "revision", "current", "PRD revision to show")
	return cmd
}

func newPRDReviseCommand(printer ui.Printer) *cobra.Command {
	var sourceFile string
	cmd := &cobra.Command{
		Use:   "revise <run-id> [message]",
		Short: "Revise the PRD from an owner message or Markdown file.",
		Args:  cobra.RangeArgs(1, 2),
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg, _, entry, record, err := currentRunContext(args[0])
			if err != nil {
				return err
			}
			if strings.TrimSpace(sourceFile) != "" {
				revision, _, err := prdpkg.ReviseFromFile(record.Path, record.ID, sourceFile, approvedProposalSource(record), time.Now())
				if err != nil {
					return err
				}
				printer.Success("revised PRD for run %q", record.ID)
				printer.Info("revision: %s", revision.ID)
				printer.Info("prd: %s", record.PRDPath)
				return nil
			}
			if len(args) != 2 || strings.TrimSpace(args[1]) == "" {
				return fmt.Errorf("owner revision message or --file is required")
			}
			agent, adapterName, err := agents.SelectSmartAgent(workerConfig(cfg))
			if err != nil {
				return err
			}
			result, err := prdpkg.Service{}.Revise(cmd.Context(), prdpkg.RevisionRequest{
				AgentRequest: prdpkg.AgentRequest{
					Project:             entry,
					Run:                 record,
					Agent:               agent,
					AdapterName:         adapterName,
					Source:              approvedProposalSource(record),
					LanguageInstruction: languageInstructionForRun(record, cfg),
				},
				OwnerMessage: args[1],
			})
			if err != nil {
				return err
			}
			printer.Success("revised PRD for run %q", record.ID)
			printer.Info("revision: %s", result.Revision.ID)
			printer.Info("prd: %s", record.PRDPath)
			return nil
		},
	}
	cmd.Flags().StringVar(&sourceFile, "file", "", "read revised PRD Markdown from a file")
	return cmd
}

func newPRDApproveCommand(printer ui.Printer) *cobra.Command {
	var revision string
	cmd := &cobra.Command{
		Use:   "approve <run-id>",
		Short: "Approve one exact PRD revision into approved-prd.md.",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			_, _, _, record, err := currentRunContext(args[0])
			if err != nil {
				return err
			}
			source, meta, err := prdpkg.Approve(record.Path, revision, time.Now())
			if err != nil {
				return err
			}
			printer.Success("approved PRD for run %q", record.ID)
			printer.Info("revision: %s", meta.ApprovedRevision)
			printer.Info("source: %s", source)
			printer.Info("approved prd: %s", record.ApprovedPRDPath)
			return nil
		},
	}
	cmd.Flags().StringVar(&revision, "revision", "current", "PRD revision to approve")
	return cmd
}

func generateAndApprovePRDForRun(ctx context.Context, printer ui.Printer, cfg config.Config, entry registry.Project, record runpkg.Record) error {
	result, err := generatePRDForRun(ctx, cfg, entry, record)
	if err != nil {
		return err
	}
	if _, _, err := prdpkg.Approve(record.Path, result.Revision.ID, time.Now()); err != nil {
		return err
	}
	printer.Success("generated and approved PRD for run %q", record.ID)
	printer.Info("prd: %s", record.PRDPath)
	printer.Info("approved prd: %s", record.ApprovedPRDPath)
	return nil
}

func generatePRDForRun(ctx context.Context, cfg config.Config, entry registry.Project, record runpkg.Record) (prdpkg.AgentResult, error) {
	agent, adapterName, err := agents.SelectSmartAgent(workerConfig(cfg))
	if err != nil {
		return prdpkg.AgentResult{}, err
	}
	return prdpkg.Service{}.Generate(ctx, prdpkg.AgentRequest{
		Project:             entry,
		Run:                 record,
		Agent:               agent,
		AdapterName:         adapterName,
		Source:              approvedProposalSource(record),
		LanguageInstruction: languageInstructionForRun(record, cfg),
	})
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

func newIdeasCommand(printer ui.Printer) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "ideas",
		Short: "Capture, revise, and execute ideas before they become runs.",
	}
	cmd.AddCommand(newIdeasCreateCommand(printer))
	cmd.AddCommand(newIdeasListCommand(printer))
	cmd.AddCommand(newIdeasShowCommand(printer))
	cmd.AddCommand(newIdeasReviseCommand(printer))
	cmd.AddCommand(newIdeasProposeCommand(printer))
	return cmd
}

func newIdeasCreateCommand(printer ui.Printer) *cobra.Command {
	var title string
	cmd := &cobra.Command{
		Use:   "create <idea>",
		Short: "Create a draft idea without executing it.",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			_, paths, entry, err := currentProjectContext()
			if err != nil {
				return err
			}
			record, err := ideas.Create(projectMemoryPath(paths, entry), title, args[0], time.Now())
			if err != nil {
				return err
			}
			printer.Success("created idea %q", record.Metadata.ID)
			printer.Info("idea: %s", record.IdeaPath)
			printer.Info("workspace: %s", record.Path)
			return nil
		},
	}
	cmd.Flags().StringVar(&title, "title", "", "short title for the idea")
	return cmd
}

func newIdeasListCommand(printer ui.Printer) *cobra.Command {
	return &cobra.Command{
		Use:   "list",
		Short: "List draft ideas for the current project.",
		RunE: func(cmd *cobra.Command, args []string) error {
			_, paths, entry, err := currentProjectContext()
			if err != nil {
				return err
			}
			items, err := ideas.List(projectMemoryPath(paths, entry))
			if err != nil {
				return err
			}
			if len(items) == 0 {
				printer.Info("no ideas found")
				return nil
			}
			for _, item := range items {
				fmt.Fprintf(printer.Stdout(), "%s\t%s\t%s\t%s\n", item.Metadata.ID, item.Metadata.CurrentRevision, item.Metadata.Status, item.Metadata.Title)
			}
			return nil
		},
	}
}

func newIdeasShowCommand(printer ui.Printer) *cobra.Command {
	return &cobra.Command{
		Use:   "show <idea-id>",
		Short: "Show one idea.",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			_, paths, entry, err := currentProjectContext()
			if err != nil {
				return err
			}
			record, err := ideas.Show(projectMemoryPath(paths, entry), args[0])
			if err != nil {
				return err
			}
			text, err := ideas.Text(record)
			if err != nil {
				return err
			}
			fmt.Fprintf(printer.Stdout(), "id: %s\n", record.Metadata.ID)
			fmt.Fprintf(printer.Stdout(), "title: %s\n", record.Metadata.Title)
			fmt.Fprintf(printer.Stdout(), "revision: %s\n", record.Metadata.CurrentRevision)
			fmt.Fprintf(printer.Stdout(), "status: %s\n", record.Metadata.Status)
			fmt.Fprintf(printer.Stdout(), "path: %s\n\n", record.IdeaPath)
			fmt.Fprintln(printer.Stdout(), text)
			return nil
		},
	}
}

func newIdeasReviseCommand(printer ui.Printer) *cobra.Command {
	var sourceFile string
	cmd := &cobra.Command{
		Use:   "revise <idea-id> <idea>",
		Short: "Create a new idea revision.",
		Args:  cobra.RangeArgs(1, 2),
		RunE: func(cmd *cobra.Command, args []string) error {
			_, paths, entry, err := currentProjectContext()
			if err != nil {
				return err
			}
			text := ""
			if sourceFile != "" {
				data, err := os.ReadFile(sourceFile)
				if err != nil {
					return err
				}
				text = string(data)
			} else if len(args) == 2 {
				text = args[1]
			} else {
				return fmt.Errorf("idea text or --file is required")
			}
			record, err := ideas.Revise(projectMemoryPath(paths, entry), args[0], text, time.Now())
			if err != nil {
				return err
			}
			printer.Success("revised idea %q", record.Metadata.ID)
			printer.Info("revision: %s", record.Metadata.CurrentRevision)
			printer.Info("idea: %s", record.IdeaPath)
			return nil
		},
	}
	cmd.Flags().StringVar(&sourceFile, "file", "", "read revised idea text from a Markdown file")
	return cmd
}

func newIdeasProposeCommand(printer ui.Printer) *cobra.Command {
	var skipIntake bool
	cmd := &cobra.Command{
		Use:   "propose <idea-id>",
		Short: "Create a run from a saved idea and sharpen it before proposals.",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg, paths, entry, err := currentProjectContext()
			if err != nil {
				return err
			}
			ideaRecord, err := ideas.Show(projectMemoryPath(paths, entry), args[0])
			if err != nil {
				return err
			}
			text, err := ideas.Text(ideaRecord)
			if err != nil {
				return err
			}
			var record runpkg.Record
			if skipIntake {
				record, err = createProposalRun(cmd.Context(), printer, cfg, paths, entry, text)
			} else {
				record, err = createIntakeRun(cmd.Context(), printer, cfg, paths, entry, text)
			}
			if err != nil {
				return err
			}
			if err := runpkg.WriteSourceIdea(record, runpkg.SourceIdea{
				Type:         "saved",
				IdeaID:       ideaRecord.Metadata.ID,
				Revision:     ideaRecord.Metadata.CurrentRevision,
				Title:        ideaRecord.Metadata.Title,
				IdeaPath:     ideaRecord.IdeaPath,
				MetadataPath: filepath.Join(ideaRecord.Path, "metadata.json"),
			}); err != nil {
				return err
			}
			printer.Info("source idea: %s", ideaRecord.Metadata.ID)
			printer.Info("run: %s", record.Path)
			if !skipIntake {
				printer.Info("next: argora intake show %s", record.ID)
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&skipIntake, "skip-intake", false, "skip idea intake and generate proposals immediately")
	return cmd
}

func newIntakeCommand(printer ui.Printer) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "intake",
		Short: "Inspect and answer product-manager intake questions.",
	}
	cmd.AddCommand(newIntakeShowCommand(printer))
	cmd.AddCommand(newIntakeAnswerCommand(printer))
	cmd.AddCommand(newIntakeDefaultCommand(printer))
	cmd.AddCommand(newIntakeProposeCommand(printer))
	return cmd
}

func newIntakeShowCommand(printer ui.Printer) *cobra.Command {
	return &cobra.Command{
		Use:   "show <run-id>",
		Short: "Show idea intake questions for a run.",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			_, paths, entry, err := currentProjectContext()
			if err != nil {
				return err
			}
			record, err := runpkg.Show(projectMemoryPath(paths, entry), args[0])
			if err != nil {
				return err
			}
			artifact, err := intake.Load(record.Path)
			if err != nil {
				return fmt.Errorf("intake missing for run %q; generate it in Web or create a new run without --skip-intake", record.ID)
			}
			fmt.Fprintf(printer.Stdout(), "status: %s\n", artifact.Status)
			for _, q := range artifact.Questions {
				fmt.Fprintf(printer.Stdout(), "\n%s\t%s\n", q.ID, q.Label)
				if q.Reason != "" {
					fmt.Fprintf(printer.Stdout(), "  why: %s\n", q.Reason)
				}
				for _, choice := range q.Choices {
					marker := " "
					if choice.ID == q.RecommendedChoice {
						marker = "*"
					}
					fmt.Fprintf(printer.Stdout(), "  %s %s\t%s\n", marker, choice.ID, choice.Label)
				}
			}
			printer.Info("answer file shape: {\"answers\":[{\"question_id\":\"...\",\"value\":\"...\"}]}")
			return nil
		},
	}
}

func newIntakeAnswerCommand(printer ui.Printer) *cobra.Command {
	var sourceFile string
	cmd := &cobra.Command{
		Use:   "answer <run-id>",
		Short: "Record owner answers for idea intake.",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if sourceFile == "" {
				return fmt.Errorf("provide --file with intake answers JSON")
			}
			_, paths, entry, err := currentProjectContext()
			if err != nil {
				return err
			}
			record, err := runpkg.Show(projectMemoryPath(paths, entry), args[0])
			if err != nil {
				return err
			}
			answers, err := readIntakeAnswers(sourceFile)
			if err != nil {
				return err
			}
			artifact, err := intake.Load(record.Path)
			if err != nil {
				return err
			}
			updated, err := intake.AnswerQuestions(artifact, answers, time.Now())
			if err != nil {
				return err
			}
			if err := intake.Save(record.Path, updated); err != nil {
				return err
			}
			_ = trace.AppendEvent(record.Path, trace.Event{Type: "intake_answered", RunID: record.ID, Status: "completed", Message: record.IntakePath, ArtifactPaths: map[string]string{"intake": record.IntakePath}})
			printer.Success("recorded intake answers for run %q", record.ID)
			printer.Info("next: argora intake propose %s", record.ID)
			return nil
		},
	}
	cmd.Flags().StringVar(&sourceFile, "file", "", "JSON file containing intake answers")
	return cmd
}

func newIntakeDefaultCommand(printer ui.Printer) *cobra.Command {
	return &cobra.Command{
		Use:   "default <run-id>",
		Short: "Use Argora smart defaults for unanswered intake questions.",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			_, paths, entry, err := currentProjectContext()
			if err != nil {
				return err
			}
			record, err := runpkg.Show(projectMemoryPath(paths, entry), args[0])
			if err != nil {
				return err
			}
			artifact, err := intake.Load(record.Path)
			if err != nil {
				return err
			}
			updated, err := intake.Default(artifact, time.Now())
			if err != nil {
				return err
			}
			if err := intake.Save(record.Path, updated); err != nil {
				return err
			}
			_ = trace.AppendEvent(record.Path, trace.Event{Type: "intake_defaulted", RunID: record.ID, Status: "completed", Message: record.IntakePath, ArtifactPaths: map[string]string{"intake": record.IntakePath}})
			printer.Success("recorded smart defaults for run %q", record.ID)
			printer.Info("next: argora intake propose %s", record.ID)
			return nil
		},
	}
}

func newIntakeProposeCommand(printer ui.Printer) *cobra.Command {
	return &cobra.Command{
		Use:   "propose <run-id>",
		Short: "Generate proposals after idea intake is answered or defaulted.",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg, paths, entry, err := currentProjectContext()
			if err != nil {
				return err
			}
			record, err := runpkg.Show(projectMemoryPath(paths, entry), args[0])
			if err != nil {
				return err
			}
			idea := readOptional(record.IdeaPath)
			if strings.TrimSpace(idea) == "" {
				return fmt.Errorf("idea.md is empty for run %q", record.ID)
			}
			return generateProposalsForExistingRun(cmd.Context(), printer, cfg, entry, record, idea)
		},
	}
}

func readIntakeAnswers(path string) ([]intake.Answer, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var wrapped struct {
		Answers []intake.Answer `json:"answers"`
	}
	if err := json.Unmarshal(data, &wrapped); err == nil && wrapped.Answers != nil {
		return wrapped.Answers, nil
	}
	var answers []intake.Answer
	if err := json.Unmarshal(data, &answers); err != nil {
		return nil, fmt.Errorf("parse intake answers: %w", err)
	}
	return answers, nil
}

func newProposalsCommand(printer ui.Printer) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "proposals",
		Short: "Inspect, revise, review, and approve proposal workspace artifacts.",
	}
	cmd.AddCommand(newProposalsListCommand(printer))
	cmd.AddCommand(newProposalsShowCommand(printer))
	cmd.AddCommand(newProposalsReviseCommand(printer))
	cmd.AddCommand(newProposalsReviewCommand(printer))
	cmd.AddCommand(newProposalsApproveCommand(printer))
	return cmd
}

func newProposalsListCommand(printer ui.Printer) *cobra.Command {
	return &cobra.Command{
		Use:   "list <run-id>",
		Short: "List proposal workspace entries for a run.",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			_, paths, entry, err := currentProjectContext()
			if err != nil {
				return err
			}
			record, err := runpkg.Show(projectMemoryPath(paths, entry), args[0])
			if err != nil {
				return err
			}
			items, err := proposals.List(record.Path)
			if err != nil {
				return err
			}
			if len(items) == 0 {
				printer.Info("no proposal workspace entries")
				return nil
			}
			for _, item := range items {
				fmt.Fprintf(printer.Stdout(), "%s\t%s\t%s\t%s\n", item.Metadata.ID, item.Metadata.CurrentRevision, item.Metadata.Status, item.Metadata.Title)
			}
			return nil
		},
	}
}

func newProposalsShowCommand(printer ui.Printer) *cobra.Command {
	var revision string
	cmd := &cobra.Command{
		Use:   "show <run-id> <proposal-id>",
		Short: "Show a proposal revision.",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			_, paths, entry, err := currentProjectContext()
			if err != nil {
				return err
			}
			record, err := runpkg.Show(projectMemoryPath(paths, entry), args[0])
			if err != nil {
				return err
			}
			body, _, _, err := proposals.Show(record.Path, args[1], revision)
			if err != nil {
				return err
			}
			fmt.Fprint(printer.Stdout(), body)
			return nil
		},
	}
	cmd.Flags().StringVar(&revision, "revision", "current", "proposal revision to show")
	return cmd
}

func newProposalsReviseCommand(printer ui.Printer) *cobra.Command {
	var sourceFile string
	cmd := &cobra.Command{
		Use:   "revise <run-id> <proposal-id>",
		Short: "Add a new proposal revision from a Markdown file.",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			if strings.TrimSpace(sourceFile) == "" {
				return fmt.Errorf("provide --file for the revised proposal")
			}
			_, paths, entry, err := currentProjectContext()
			if err != nil {
				return err
			}
			record, err := runpkg.Show(projectMemoryPath(paths, entry), args[0])
			if err != nil {
				return err
			}
			data, err := os.ReadFile(sourceFile)
			if err != nil {
				return fmt.Errorf("read revised proposal: %w", err)
			}
			revision, proposalPath, err := proposals.AddRevision(record.Path, args[1], data, time.Now())
			if err != nil {
				return err
			}
			printer.Success("revised proposal %q", args[1])
			printer.Info("revision: %s", revision)
			printer.Info("proposal: %s", proposalPath)
			return nil
		},
	}
	cmd.Flags().StringVar(&sourceFile, "file", "", "Markdown file containing the revised proposal")
	return cmd
}

func newProposalsReviewCommand(printer ui.Printer) *cobra.Command {
	return &cobra.Command{
		Use:   "review <run-id> <proposal-id>",
		Short: "Review a proposal with the configured AI reviewer.",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg, paths, entry, err := currentProjectContext()
			if err != nil {
				return err
			}
			record, err := runpkg.Show(projectMemoryPath(paths, entry), args[0])
			if err != nil {
				return err
			}
			body, _, meta, err := proposals.Show(record.Path, args[1], "current")
			if err != nil {
				return err
			}
			reviewDir := filepath.Join(record.ProposalWorkspace, args[1], "reviews")
			if err := os.MkdirAll(reviewDir, 0o755); err != nil {
				return err
			}
			reviewPath := filepath.Join(reviewDir, time.Now().Format("20060102T150405")+".json")
			prompt := planner.ProposalReviewPrompt(entry, record.ID, meta.ID, body)
			agent, adapterName, err := agents.SelectSmartAgent(workerConfig(cfg))
			if err != nil {
				return err
			}
			if err := runAgentWithTrace(cmd.Context(), printer, record, traceInvocationInput{
				Phase:      "proposal_review",
				Role:       "proposal_reviewer",
				Adapter:    adapterName,
				RepoRoot:   entry.RepoPath,
				OutputPath: reviewPath,
				EventStart: "proposal_review_started",
				EventEnd:   "proposal_review_finished",
				Run: func(ctx context.Context, processTrace *agents.ProcessTrace) error {
					return agent.Generate(ctx, agents.CodexRequest{
						RepoRoot:     entry.RepoPath,
						Prompt:       prompt,
						OutputPath:   reviewPath,
						ProcessTrace: processTrace,
					})
				},
			}); err != nil {
				return err
			}
			review, err := proposals.LoadReview(reviewPath)
			if err != nil {
				_ = os.Remove(reviewPath)
				return err
			}
			review.ProposalID = meta.ID
			review.Revision = meta.CurrentRevision
			if err := proposals.ValidateReview(review); err != nil {
				_ = os.Remove(reviewPath)
				return err
			}
			if err := proposals.SaveReview(reviewPath, review); err != nil {
				return err
			}
			printer.Success("reviewed proposal %q", args[1])
			printer.Info("review: %s", reviewPath)
			return nil
		},
	}
}

func newProposalsApproveCommand(printer ui.Printer) *cobra.Command {
	var revision string
	cmd := &cobra.Command{
		Use:   "approve <run-id> <proposal-id>",
		Short: "Approve a proposal revision into approved-plan.md.",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			_, paths, entry, err := currentProjectContext()
			if err != nil {
				return err
			}
			record, err := runpkg.Show(projectMemoryPath(paths, entry), args[0])
			if err != nil {
				return err
			}
			source, err := proposals.Approve(record.Path, args[1], revision, record.ApprovedPath, time.Now())
			if err != nil {
				return err
			}
			printer.Success("approved proposal %q for run %q", args[1], record.ID)
			printer.Info("source: %s", source)
			printer.Info("approved plan: %s", record.ApprovedPath)
			return nil
		},
	}
	cmd.Flags().StringVar(&revision, "revision", "current", "proposal revision to approve")
	return cmd
}

func newDesignCommand(printer ui.Printer) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "design",
		Short: "Manage optional design profiles and static previews.",
	}
	cmd.AddCommand(newDesignListCommand(printer))
	cmd.AddCommand(newDesignShowCommand(printer))
	cmd.AddCommand(newDesignImportCommand(printer))
	cmd.AddCommand(newDesignSelectCommand(printer))
	cmd.AddCommand(newDesignPreviewCommand(printer))
	return cmd
}

func newDesignListCommand(printer ui.Printer) *cobra.Command {
	return &cobra.Command{
		Use:   "list",
		Short: "List built-in and project design profiles.",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			_, paths, entry, err := currentProjectContext()
			if err != nil {
				return err
			}
			items, err := design.List(projectMemoryPath(paths, entry))
			if err != nil {
				return err
			}
			for _, item := range items {
				origin := "project"
				if item.Builtin {
					origin = "builtin"
				}
				fmt.Fprintf(printer.Stdout(), "%s\t%s\t%s\t%s\n", item.ID, origin, item.Name, item.Summary)
			}
			return nil
		},
	}
}

func newDesignShowCommand(printer ui.Printer) *cobra.Command {
	return &cobra.Command{
		Use:   "show <profile-id>",
		Short: "Show a design profile DESIGN.md.",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			_, paths, entry, err := currentProjectContext()
			if err != nil {
				return err
			}
			_, content, err := design.Show(projectMemoryPath(paths, entry), args[0])
			if err != nil {
				return err
			}
			fmt.Fprint(printer.Stdout(), content)
			return nil
		},
	}
}

func newDesignImportCommand(printer ui.Printer) *cobra.Command {
	var id string
	var name string
	cmd := &cobra.Command{
		Use:   "import <design-md-path>",
		Short: "Import a project-local DESIGN.md profile.",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			_, paths, entry, err := currentProjectContext()
			if err != nil {
				return err
			}
			profile, err := design.Import(projectMemoryPath(paths, entry), id, name, args[0], time.Now())
			if err != nil {
				return err
			}
			printer.Success("imported design profile %q", profile.ID)
			printer.Info("profile: %s", profile.Path)
			printer.Info("preview: %s", profile.PreviewPath)
			return nil
		},
	}
	cmd.Flags().StringVar(&id, "id", "", "design profile id")
	cmd.Flags().StringVar(&name, "name", "", "design profile display name")
	return cmd
}

func newDesignSelectCommand(printer ui.Printer) *cobra.Command {
	return &cobra.Command{
		Use:   "select <run-id> <profile-id>",
		Short: "Select a design profile for a run.",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			_, paths, entry, err := currentProjectContext()
			if err != nil {
				return err
			}
			memoryPath := projectMemoryPath(paths, entry)
			record, err := runpkg.Show(memoryPath, args[0])
			if err != nil {
				return err
			}
			selection, err := design.Select(memoryPath, record.Path, args[1], time.Now())
			if err != nil {
				return err
			}
			_ = trace.AppendEvent(record.Path, trace.Event{Type: "design_profile_selected", RunID: record.ID, Status: "completed", Message: selection.ProfileID, ArtifactPaths: map[string]string{"design_profile": selection.Path}})
			printer.Success("selected design profile %q for run %q", selection.ProfileID, record.ID)
			printer.Info("DESIGN.md: %s", selection.Path)
			printer.Info("preview: %s", filepath.Join(record.Path, "design", "preview.html"))
			return nil
		},
	}
}

func newDesignPreviewCommand(printer ui.Printer) *cobra.Command {
	var out string
	cmd := &cobra.Command{
		Use:   "preview <profile-id>",
		Short: "Write a static HTML preview for a design profile.",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			_, paths, entry, err := currentProjectContext()
			if err != nil {
				return err
			}
			memoryPath := projectMemoryPath(paths, entry)
			if strings.TrimSpace(out) == "" {
				out = filepath.Join(memoryPath, "design", "previews", args[0]+".html")
			}
			if err := design.WritePreview(memoryPath, args[0], out); err != nil {
				return err
			}
			printer.Success("wrote design preview")
			printer.Info("preview: %s", out)
			return nil
		},
	}
	cmd.Flags().StringVar(&out, "out", "", "output HTML path")
	return cmd
}

func newApproveCommand(printer ui.Printer) *cobra.Command {
	var sourceFile string
	var proposal string

	cmd := &cobra.Command{
		Use:   "approve <run-id>",
		Short: "Approve a proposal and write approved-plan.md.",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if (sourceFile == "" && proposal == "") || (sourceFile != "" && proposal != "") {
				return fmt.Errorf("provide exactly one of --file or --proposal")
			}
			_, paths, entry, err := currentProjectContext()
			if err != nil {
				return err
			}
			memoryPath := projectMemoryPath(paths, entry)
			var record runpkg.Record
			if sourceFile != "" {
				record, err = runpkg.ApproveFromFile(memoryPath, args[0], sourceFile)
			} else {
				record, err = runpkg.ApproveFromProposal(memoryPath, args[0], proposal)
			}
			if err != nil {
				return err
			}
			printer.Success("approved run %q", record.ID)
			printer.Info("approved plan: %s", record.ApprovedPath)
			return nil
		},
	}
	cmd.Flags().StringVar(&sourceFile, "file", "", "copy an approved plan from a Markdown file")
	cmd.Flags().StringVar(&proposal, "proposal", "", "approve a proposal section from proposals.md")
	return cmd
}

func newPlanCommand(printer ui.Printer) *cobra.Command {
	var fromApprovedPlan bool
	cmd := &cobra.Command{
		Use:   "plan <run-id>",
		Short: "Generate and validate task-graph.json from approved-prd.md.",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg, paths, entry, err := currentProjectContext()
			if err != nil {
				return err
			}
			memoryPath := projectMemoryPath(paths, entry)
			record, err := runpkg.Show(memoryPath, args[0])
			if err != nil {
				return err
			}
			planningInput, source, err := readPlanningInput(record, fromApprovedPlan)
			if err != nil {
				return err
			}
			prompt := planner.TaskGraphPrompt(entry, record.ID, planningInput)
			agent, adapterName, err := agents.SelectSmartAgent(workerConfig(cfg))
			if err != nil {
				return err
			}
			_ = os.Remove(record.TaskGraphPath)
			if err := runAgentWithTrace(cmd.Context(), printer, record, traceInvocationInput{
				Phase:      "task_graph",
				Role:       "planner_taskgraph",
				Adapter:    adapterName,
				RepoRoot:   entry.RepoPath,
				OutputPath: record.TaskGraphPath,
				EventStart: "task_graph_started",
				EventEnd:   "task_graph_finished",
				Run: func(ctx context.Context, processTrace *agents.ProcessTrace) error {
					return agent.Generate(ctx, agents.CodexRequest{
						RepoRoot:     entry.RepoPath,
						Prompt:       prompt,
						OutputPath:   record.TaskGraphPath,
						ProcessTrace: processTrace,
					})
				},
			}); err != nil {
				_ = os.Remove(record.TaskGraphPath)
				return fmt.Errorf("%w; planning source remains at %s", err, source)
			}
			graph, err := taskgraph.Load(record.TaskGraphPath)
			if err != nil {
				_ = os.Remove(record.TaskGraphPath)
				return err
			}
			if err := taskgraph.Validate(graph, record.ID); err != nil {
				_ = os.Remove(record.TaskGraphPath)
				return fmt.Errorf("invalid task graph: %w", err)
			}
			queueArtifacts, err := materializeWorkQueue(record, graph, source)
			if err != nil {
				return err
			}
			printer.Success("generated task graph for run %q", record.ID)
			printer.Info("planning source: %s", source)
			printer.Info("events: %s", trace.EventsPath(record.Path))
			printer.Info("agent logs: %s", trace.AgentLogsPath(record.Path))
			printer.Info("task graph: %s", record.TaskGraphPath)
			printer.Info("work queue: %s", queueArtifacts["work_queue"])
			if decision := queueArtifacts["decision"]; decision != "" {
				printer.Info("decision: %s", decision)
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&fromApprovedPlan, "from-approved-plan", false, "compatibility mode: plan directly from approved-plan.md when approved-prd.md is not ready")
	return cmd
}

func generateTaskGraphForRun(ctx context.Context, printer ui.Printer, cfg config.Config, entry registry.Project, record runpkg.Record) error {
	planningInput, source, err := readPlanningInput(record, false)
	if err != nil {
		return err
	}
	prompt := planner.TaskGraphPrompt(entry, record.ID, planningInput)
	agent, adapterName, err := agents.SelectSmartAgent(workerConfig(cfg))
	if err != nil {
		return err
	}
	_ = os.Remove(record.TaskGraphPath)
	if err := runAgentWithTrace(ctx, printer, record, traceInvocationInput{
		Phase:      "task_graph",
		Role:       "planner_taskgraph",
		Adapter:    adapterName,
		RepoRoot:   entry.RepoPath,
		OutputPath: record.TaskGraphPath,
		EventStart: "task_graph_started",
		EventEnd:   "task_graph_finished",
		Run: func(ctx context.Context, processTrace *agents.ProcessTrace) error {
			return agent.Generate(ctx, agents.CodexRequest{
				RepoRoot:     entry.RepoPath,
				Prompt:       prompt,
				OutputPath:   record.TaskGraphPath,
				ProcessTrace: processTrace,
			})
		},
	}); err != nil {
		_ = os.Remove(record.TaskGraphPath)
		return fmt.Errorf("%w; planning source remains at %s", err, source)
	}
	graph, err := taskgraph.Load(record.TaskGraphPath)
	if err != nil {
		_ = os.Remove(record.TaskGraphPath)
		return err
	}
	if err := taskgraph.Validate(graph, record.ID); err != nil {
		_ = os.Remove(record.TaskGraphPath)
		return fmt.Errorf("invalid task graph: %w", err)
	}
	queueArtifacts, err := materializeWorkQueue(record, graph, source)
	if err != nil {
		return err
	}
	printer.Success("generated task graph for run %q", record.ID)
	printer.Info("planning source: %s", source)
	printer.Info("task graph: %s", record.TaskGraphPath)
	printer.Info("work queue: %s", queueArtifacts["work_queue"])
	if decision := queueArtifacts["decision"]; decision != "" {
		printer.Info("decision: %s", decision)
	}
	printer.Info("events: %s", trace.EventsPath(record.Path))
	printer.Info("agent logs: %s", trace.AgentLogsPath(record.Path))
	return nil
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
		return "", record.ApprovedPRDPath, fmt.Errorf("approved-prd.md is missing; run argora prd generate %s then argora prd approve %s, or pass --from-approved-plan for alpha compatibility", record.ID, record.ID)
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

func approveTasksForRun(printer ui.Printer, paths config.Paths, entry registry.Project, record runpkg.Record) error {
	memoryPath := projectMemoryPath(paths, entry)
	graph, err := taskgraph.Load(record.TaskGraphPath)
	if err != nil {
		return err
	}
	if err := taskgraph.Validate(graph, record.ID); err != nil {
		return fmt.Errorf("invalid task graph: %w", err)
	}
	if decision, ok, err := taskGraphRiskDecision(record, graph); err != nil {
		return err
	} else if ok {
		path, requested, err := ensureDecision(record.Path, decision)
		if err != nil {
			return err
		}
		if requested {
			_ = trace.AppendEvent(record.Path, trace.Event{Type: "decision_requested", RunID: record.ID, Status: scheduler.RunNeedsHumanDecision, Message: path})
		}
		writeDecisionRunStatus(record, graph)
		return fmt.Errorf("task graph needs human decision before approval: %s", path)
	}
	approval, err := runpkg.WriteTaskApproval(memoryPath, record.ID, time.Now())
	if err != nil {
		return err
	}
	printer.Success("approved tasks for run %q", approval.RunID)
	printer.Info("tasks approval: %s", record.TasksApprovedPath)
	return nil
}

func newApproveTasksCommand(printer ui.Printer) *cobra.Command {
	return &cobra.Command{
		Use:   "approve-tasks <run-id>",
		Short: "Approve a validated task graph without executing tasks.",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			_, paths, entry, err := currentProjectContext()
			if err != nil {
				return err
			}
			memoryPath := projectMemoryPath(paths, entry)
			record, err := runpkg.Show(memoryPath, args[0])
			if err != nil {
				return err
			}
			graph, err := taskgraph.Load(record.TaskGraphPath)
			if err != nil {
				return err
			}
			if err := taskgraph.Validate(graph, record.ID); err != nil {
				return fmt.Errorf("invalid task graph: %w", err)
			}
			if decision, ok, err := taskGraphRiskDecision(record, graph); err != nil {
				return err
			} else if ok {
				path, requested, err := ensureDecision(record.Path, decision)
				if err != nil {
					return err
				}
				if requested {
					_ = trace.AppendEvent(record.Path, trace.Event{Type: "decision_requested", RunID: record.ID, Status: scheduler.RunNeedsHumanDecision, Message: path})
				}
				writeDecisionRunStatus(record, graph)
				return fmt.Errorf("task graph needs human decision before approval: %s", path)
			}
			approval, err := runpkg.WriteTaskApproval(memoryPath, record.ID, time.Now())
			if err != nil {
				return err
			}
			printer.Success("approved tasks for run %q", approval.RunID)
			printer.Info("tasks approval: %s", record.TasksApprovedPath)
			return nil
		},
	}
}

func newRunCommand(printer ui.Printer) *cobra.Command {
	return &cobra.Command{
		Use:   "run <run-id>",
		Short: "Execute approved tasks with dependency-aware scheduling.",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg, paths, entry, err := currentProjectContext()
			if err != nil {
				return err
			}
			memoryPath := projectMemoryPath(paths, entry)
			record, err := runpkg.Show(memoryPath, args[0])
			if err != nil {
				return err
			}
			if !fileExists(record.TasksApprovedPath) {
				return fmt.Errorf("tasks are not approved for run %q", record.ID)
			}
			graph, err := taskgraph.Load(record.TaskGraphPath)
			if err != nil {
				return err
			}
			statusPath := filepath.Join(record.Path, "run-status.json")
			progress := ui.NewProgress(printer.Stderr(), ui.ProgressOptions{
				Phase:         "run",
				RunID:         record.ID,
				OutputPath:    statusPath,
				EventsPath:    trace.EventsPath(record.Path),
				AgentLogsPath: trace.AgentLogsPath(record.Path),
				Snapshot: func() string {
					return runStatusSnapshot(statusPath)
				},
			})
			progress.Start()
			integration := continuousIntegrationOptions(printer, cfg, paths, entry, record)
			status, err := scheduler.Run(cmd.Context(), scheduler.Options{
				Project:               entry,
				Run:                   record,
				Graph:                 graph,
				WorktreesDir:          paths.WorktreesDir,
				BranchPrefix:          cfg.Git.BranchPrefix,
				AgentConfig:           workerConfig(cfg),
				MaxParallel:           cfg.MaxParallelTasks,
				RetryCount:            1,
				TaskTimeout:           taskTimeout(cfg),
				StatusPath:            statusPath,
				ControlPath:           filepath.Join(record.Path, "run-control.json"),
				ReworkLimit:           1,
				ContinuousIntegration: true,
				IntegrationRepairer:   integration.Repairer,
				IntegrationValidator:  integration.Validator,
				IntegrationReviewer:   integration.Reviewer,
				Reviewer: func(ctx context.Context, opts scheduler.ReviewOptions) (scheduler.ReviewResult, error) {
					result, err := reviewTask(ctx, printer, cfg, paths, entry, record, opts.Task)
					if err != nil {
						return scheduler.ReviewResult{}, err
					}
					return scheduler.ReviewResult{
						Verdict: result.Review.Verdict,
						Summary: result.Review.Summary,
						Path:    result.JSONPath,
					}, nil
				},
			})
			if err != nil {
				progress.Done("fail")
			} else {
				progress.Done(status.Status)
			}
			if err != nil {
				return err
			}
			printer.Success("completed run %q", record.ID)
			printer.Info("status: %s", status.Status)
			printer.Info("events: %s", trace.EventsPath(record.Path))
			printer.Info("agent logs: %s", trace.AgentLogsPath(record.Path))
			printer.Info("run status: %s", filepath.Join(record.Path, "run-status.json"))
			return nil
		},
	}
}

func executeApprovedRun(ctx context.Context, printer ui.Printer, cfg config.Config, paths config.Paths, entry registry.Project, record runpkg.Record) error {
	if !fileExists(record.TasksApprovedPath) {
		return fmt.Errorf("tasks are not approved for run %q", record.ID)
	}
	if err := argoragit.RequireHeadCommit(ctx, entry.RepoPath); err != nil {
		return err
	}
	graph, err := taskgraph.Load(record.TaskGraphPath)
	if err != nil {
		return err
	}
	statusPath := filepath.Join(record.Path, "run-status.json")
	progress := ui.NewProgress(printer.Stderr(), ui.ProgressOptions{
		Phase:         "run",
		RunID:         record.ID,
		OutputPath:    statusPath,
		EventsPath:    trace.EventsPath(record.Path),
		AgentLogsPath: trace.AgentLogsPath(record.Path),
		Snapshot: func() string {
			return runStatusSnapshot(statusPath)
		},
	})
	progress.Start()
	integration := continuousIntegrationOptions(printer, cfg, paths, entry, record)
	status, err := scheduler.Run(ctx, scheduler.Options{
		Project:               entry,
		Run:                   record,
		Graph:                 graph,
		WorktreesDir:          paths.WorktreesDir,
		BranchPrefix:          cfg.Git.BranchPrefix,
		AgentConfig:           workerConfig(cfg),
		MaxParallel:           cfg.MaxParallelTasks,
		RetryCount:            1,
		TaskTimeout:           taskTimeout(cfg),
		StatusPath:            statusPath,
		ControlPath:           filepath.Join(record.Path, "run-control.json"),
		ReworkLimit:           1,
		ContinuousIntegration: true,
		IntegrationRepairer:   integration.Repairer,
		IntegrationValidator:  integration.Validator,
		IntegrationReviewer:   integration.Reviewer,
		Reviewer: func(ctx context.Context, opts scheduler.ReviewOptions) (scheduler.ReviewResult, error) {
			result, err := reviewTask(ctx, printer, cfg, paths, entry, record, opts.Task)
			if err != nil {
				return scheduler.ReviewResult{}, err
			}
			return scheduler.ReviewResult{
				Verdict: result.Review.Verdict,
				Summary: result.Review.Summary,
				Path:    result.JSONPath,
			}, nil
		},
	})
	if err != nil {
		progress.Done("fail")
		return err
	}
	progress.Done(status.Status)
	printer.Success("completed run %q", record.ID)
	printer.Info("status: %s", status.Status)
	printer.Info("events: %s", trace.EventsPath(record.Path))
	printer.Info("agent logs: %s", trace.AgentLogsPath(record.Path))
	printer.Info("run status: %s", statusPath)
	return nil
}

func newRunTaskCommand(printer ui.Printer) *cobra.Command {
	return &cobra.Command{
		Use:   "run-task <run-id> <task-id>",
		Short: "Execute one approved task in an isolated git worktree.",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg, paths, entry, err := currentProjectContext()
			if err != nil {
				return err
			}
			memoryPath := projectMemoryPath(paths, entry)
			record, err := runpkg.Show(memoryPath, args[0])
			if err != nil {
				return err
			}
			if !fileExists(record.TasksApprovedPath) {
				return fmt.Errorf("tasks are not approved for run %q", record.ID)
			}
			graph, err := taskgraph.Load(record.TaskGraphPath)
			if err != nil {
				return err
			}
			if err := taskgraph.Validate(graph, record.ID); err != nil {
				return fmt.Errorf("invalid task graph: %w", err)
			}
			task, ok := taskgraph.FindTask(graph, args[1])
			if !ok {
				return fmt.Errorf("task %q was not found", args[1])
			}
			progress := ui.NewProgress(printer.Stderr(), ui.ProgressOptions{
				Phase:         "run_task",
				RunID:         record.ID,
				OutputPath:    filepath.Join(record.Path, "tests", task.ID+"-test.json"),
				EventsPath:    trace.EventsPath(record.Path),
				AgentLogsPath: trace.AgentLogsPath(record.Path),
				Snapshot: func() string {
					return latestTaskEventSnapshot(record.Path, task.ID)
				},
			})
			progress.Start()
			result, err := runner.RunTask(cmd.Context(), runner.Options{
				Project:      entry,
				Run:          record,
				Task:         task,
				WorktreesDir: paths.WorktreesDir,
				BranchPrefix: cfg.Git.BranchPrefix,
				AgentConfig:  workerConfig(cfg),
				TaskTimeout:  taskTimeout(cfg),
			})
			if err != nil {
				progress.Done("fail")
			} else {
				progress.Done(result.TestResult.Status)
			}
			if err != nil {
				return err
			}
			printer.Success("completed task %q", task.ID)
			printer.Info("branch: %s", result.Branch)
			printer.Info("worktree: %s", result.WorktreePath)
			printer.Info("validation: %s", result.TestResult.Status)
			printer.Info("events: %s", trace.EventsPath(record.Path))
			printer.Info("agent logs: %s", trace.AgentLogsPath(record.Path))
			printer.Info("test result: %s", filepath.Join(record.Path, "tests", task.ID+"-test.json"))
			return nil
		},
	}
}

func newReviewCommand(printer ui.Printer) *cobra.Command {
	var taskID string
	cmd := &cobra.Command{
		Use:   "review <run-id>",
		Short: "Review completed tasks.",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg, paths, entry, err := currentProjectContext()
			if err != nil {
				return err
			}
			memoryPath := projectMemoryPath(paths, entry)
			record, err := runpkg.Show(memoryPath, args[0])
			if err != nil {
				return err
			}
			graph, err := taskgraph.Load(record.TaskGraphPath)
			if err != nil {
				return err
			}
			if err := taskgraph.Validate(graph, record.ID); err != nil {
				return fmt.Errorf("invalid task graph: %w", err)
			}

			if strings.TrimSpace(taskID) != "" {
				task, ok := taskgraph.FindTask(graph, taskID)
				if !ok {
					return fmt.Errorf("task %q was not found", taskID)
				}
				result, err := reviewTask(cmd.Context(), printer, cfg, paths, entry, record, task)
				if err != nil {
					return err
				}
				printer.Success("reviewed task %q", task.ID)
				printer.Info("verdict: %s", result.Review.Verdict)
				printer.Info("events: %s", trace.EventsPath(record.Path))
				printer.Info("agent logs: %s", trace.AgentLogsPath(record.Path))
				printer.Info("review: %s", result.JSONPath)
				return nil
			}

			reviewed := 0
			var firstErr error
			for _, task := range graph.Tasks {
				if _, err := reviewTask(cmd.Context(), printer, cfg, paths, entry, record, task); err != nil {
					if firstErr == nil {
						firstErr = fmt.Errorf("review %s: %w", task.ID, err)
					}
					continue
				}
				reviewed++
			}
			reviewsDir := filepath.Join(record.Path, "reviews")
			if firstErr != nil {
				return fmt.Errorf("created %d review(s) before failure; reviews dir: %s; %w", reviewed, reviewsDir, firstErr)
			}
			printer.Success("reviewed %d task(s)", reviewed)
			printer.Info("events: %s", trace.EventsPath(record.Path))
			printer.Info("agent logs: %s", trace.AgentLogsPath(record.Path))
			printer.Info("reviews: %s", reviewsDir)
			return nil
		},
	}
	cmd.Flags().StringVar(&taskID, "task", "", "task id to review")
	return cmd
}

type reviewTaskResult struct {
	Review   reviewer.Review
	JSONPath string
}

func reviewTask(ctx context.Context, printer ui.Printer, cfg config.Config, paths config.Paths, entry registry.Project, record runpkg.Record, task taskgraph.Task) (reviewTaskResult, error) {
	worktreePath := argoragit.WorktreePath(paths.WorktreesDir, entry.ID, record.ID, task.ID)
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
		branch := argoragit.BranchName(cfg.Git.BranchPrefix, record.ID, task.ID)
		branchDiff, err := argoragit.BranchDiff(ctx, entry.RepoPath, branch)
		if err != nil {
			return reviewTaskResult{}, err
		}
		diff = branchDiff
	}
	prompt := reviewer.Prompt(reviewer.PromptInput{
		Task:         task,
		TaskPrompt:   readOptional(filepath.Join(record.Path, "tasks", task.ID+".md")),
		WorkerResult: readOptional(filepath.Join(record.Path, "results", task.ID+"-result.md")),
		TestResult:   testResult,
		Diff:         diff,
		GuideContext: guides.BuildContext(entry, "reviewer"),
	})
	reviewJSONPath := filepath.Join(record.Path, "reviews", task.ID+"-review.json")
	reviewMarkdownPath := filepath.Join(record.Path, "reviews", task.ID+"-review.md")
	if err := os.MkdirAll(filepath.Dir(reviewJSONPath), 0o755); err != nil {
		return reviewTaskResult{}, fmt.Errorf("create reviews dir: %w", err)
	}
	agent, adapterName, err := agents.SelectSmartAgent(workerConfig(cfg))
	if err != nil {
		return reviewTaskResult{}, err
	}
	_ = trace.AppendEvent(record.Path, trace.Event{
		Type:    "review_started",
		RunID:   record.ID,
		TaskID:  task.ID,
		Status:  "running",
		Message: reviewJSONPath,
	})
	if err := runAgentWithTrace(ctx, printer, record, traceInvocationInput{
		Phase:      "review",
		Role:       "reviewer",
		TaskID:     task.ID,
		Adapter:    adapterName,
		RepoRoot:   worktreePath,
		OutputPath: reviewJSONPath,
		EventStart: "review_agent_started",
		EventEnd:   "review_agent_finished",
		Run: func(ctx context.Context, processTrace *agents.ProcessTrace) error {
			return agent.Generate(ctx, agents.CodexRequest{
				RepoRoot:     worktreePath,
				Prompt:       prompt,
				OutputPath:   reviewJSONPath,
				ProcessTrace: processTrace,
			})
		},
	}); err != nil {
		_ = trace.AppendEvent(record.Path, trace.Event{
			Type:    "review_finished",
			RunID:   record.ID,
			TaskID:  task.ID,
			Status:  "fail",
			Message: err.Error(),
		})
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
	_ = trace.AppendEvent(record.Path, trace.Event{
		Type:    "review_finished",
		RunID:   record.ID,
		TaskID:  task.ID,
		Status:  review.Verdict,
		Message: review.Summary,
		ArtifactPaths: map[string]string{
			"review_json": reviewJSONPath,
			"review_md":   reviewMarkdownPath,
		},
	})
	return reviewTaskResult{Review: review, JSONPath: reviewJSONPath}, nil
}

func newReportCommand(printer ui.Printer) *cobra.Command {
	return &cobra.Command{
		Use:   "report <run-id|latest>",
		Short: "Generate a final report for a run.",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg, paths, entry, err := currentProjectContext()
			if err != nil {
				return err
			}
			memoryPath := projectMemoryPath(paths, entry)
			var record runpkg.Record
			if args[0] == "latest" {
				record, err = report.LatestRun(memoryPath)
			} else {
				record, err = runpkg.Show(memoryPath, args[0])
			}
			if err != nil {
				return err
			}
			result, err := report.Generate(report.Options{
				Project:           entry,
				ProjectMemoryPath: memoryPath,
				Run:               record,
				WorktreesDir:      paths.WorktreesDir,
				BranchPrefix:      cfg.Git.BranchPrefix,
			})
			if err != nil {
				return err
			}
			_ = trace.AppendEvent(record.Path, trace.Event{
				Type:    "report_generated",
				RunID:   record.ID,
				Status:  "completed",
				Message: result.Path,
				ArtifactPaths: map[string]string{
					"final_report": result.Path,
				},
			})
			printer.Success("generated report for run %q", record.ID)
			printer.Info("events: %s", trace.EventsPath(record.Path))
			printer.Info("report: %s", result.Path)
			printer.Info("memory suggestions added: %d", result.MemoryAdded)
			if len(result.UnresolvedIssues) > 0 {
				printer.Info("unresolved issues: %d", len(result.UnresolvedIssues))
			}
			for _, warning := range result.MemoryWarnings {
				printer.Warn("%s", warning)
			}
			return nil
		},
	}
}

func newIntegrateCommand(printer ui.Printer) *cobra.Command {
	return &cobra.Command{
		Use:   "integrate <run-id>",
		Short: "Prepare integration output for a run without merging task branches.",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg, paths, entry, err := currentProjectContext()
			if err != nil {
				return err
			}
			record, err := runpkg.Show(projectMemoryPath(paths, entry), args[0])
			if err != nil {
				return err
			}
			if !fileExists(record.TasksApprovedPath) {
				return fmt.Errorf("tasks are not approved for run %q", record.ID)
			}
			result, err := integrator.Prepare(cmd.Context(), integrator.Options{
				Project:      entry,
				Run:          record,
				BranchPrefix: cfg.Git.BranchPrefix,
				WorktreesDir: paths.WorktreesDir,
				Repairer:     integrationRepairer(printer, cfg, record),
			})
			if err != nil {
				return err
			}
			_ = trace.AppendEvent(record.Path, trace.Event{
				Type:    "integration_prepared",
				RunID:   record.ID,
				Status:  result.Readiness,
				Message: result.Path,
				ArtifactPaths: map[string]string{
					"integration_report": result.Path,
				},
			})
			if result.Readiness == integrator.ReadinessReady {
				decision := finalSubmitDecision(record, result)
				path, requested, err := ensureDecision(record.Path, decision)
				if err != nil {
					return err
				}
				if requested {
					_ = trace.AppendEvent(record.Path, trace.Event{Type: "decision_requested", RunID: record.ID, Status: scheduler.RunNeedsHumanDecision, Message: path})
				}
				refreshRunStatusDecisions(record.Path)
			}
			printer.Success("prepared integration for run %q", record.ID)
			printer.Info("events: %s", trace.EventsPath(record.Path))
			printer.Info("readiness: %s", result.Readiness)
			printer.Info("final branch: %s", result.FinalBranch)
			if result.FinalWorktree != "" {
				printer.Info("final worktree: %s", result.FinalWorktree)
			}
			printer.Info("integration report: %s", result.Path)
			if len(result.Blockers) > 0 {
				printer.Info("blockers: %d", len(result.Blockers))
			}
			return nil
		},
	}
}

func newSubmitCommand(printer ui.Printer) *cobra.Command {
	return &cobra.Command{
		Use:   "submit <run-id>",
		Short: "Merge an owner-approved final branch into the current project branch.",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg, paths, entry, err := currentProjectContext()
			if err != nil {
				return err
			}
			record, err := runpkg.Show(projectMemoryPath(paths, entry), args[0])
			if err != nil {
				return err
			}
			if err := validateSubmitReady(cmd.Context(), record, entry, cfg.Git.BranchPrefix); err != nil {
				return err
			}
			finalBranch := argoragit.FinalBranchName(cfg.Git.BranchPrefix, record.ID)
			targetBranch, err := argoragit.CurrentBranch(cmd.Context(), entry.RepoPath)
			if err != nil {
				return err
			}
			_ = trace.AppendEvent(record.Path, trace.Event{Type: "submit_started", RunID: record.ID, Status: "running", Message: finalBranch})
			commit, err := argoragit.MergeBranch(cmd.Context(), entry.RepoPath, finalBranch, fmt.Sprintf("argora: submit %s", record.ID))
			if err != nil {
				_ = trace.AppendEvent(record.Path, trace.Event{Type: "submit_finished", RunID: record.ID, Status: "fail", Message: err.Error()})
				return err
			}
			_ = trace.AppendEvent(record.Path, trace.Event{Type: "submit_finished", RunID: record.ID, Status: "completed", Message: commit, Data: map[string]string{
				"final_branch":  finalBranch,
				"target_branch": targetBranch,
				"commit":        commit,
			}})
			printer.Success("submitted run %q", record.ID)
			printer.Info("merged branch: %s", finalBranch)
			printer.Info("target branch: %s", targetBranch)
			printer.Info("commit: %s", commit)
			return nil
		},
	}
}

func integrationRepairer(printer ui.Printer, cfg config.Config, record runpkg.Record) integrator.Repairer {
	return func(ctx context.Context, req integrator.RepairRequest) error {
		agent, adapter, err := agents.SelectSmartAgent(workerConfig(cfg))
		if err != nil {
			return err
		}
		outputPath := filepath.Join(record.Path, "integration-repairs", req.TaskID+"-"+time.Now().Format("20060102T150405")+".md")
		if err := os.MkdirAll(filepath.Dir(outputPath), 0o755); err != nil {
			return fmt.Errorf("create integration repair dir: %w", err)
		}
		prompt := integrationRepairPrompt(req)
		_ = trace.AppendEvent(record.Path, trace.Event{
			Type:    "integration_repair_started",
			RunID:   record.ID,
			TaskID:  req.TaskID,
			Status:  "running",
			Message: req.Error,
			ArtifactPaths: map[string]string{
				"final_worktree": req.FinalWorktree,
				"repair_output":  outputPath,
			},
		})
		progress := ui.NewProgress(printer.Stderr(), ui.ProgressOptions{
			Phase:      "integration_repair",
			RunID:      record.ID,
			Adapter:    adapter,
			OutputPath: outputPath,
			EventsPath: trace.EventsPath(record.Path),
		})
		progress.Start()
		started := time.Now()
		invocationID := trace.NewInvocationID("integration_repair", req.TaskID)
		processTrace := &agents.ProcessTrace{
			RunPath:      record.Path,
			RunID:        record.ID,
			InvocationID: invocationID,
			Role:         "integration_repair",
			TaskID:       req.TaskID,
			Adapter:      adapter,
		}
		err = agent.RunWorker(ctx, agents.CodexRequest{
			RepoRoot:     req.FinalWorktree,
			Prompt:       prompt,
			OutputPath:   outputPath,
			Sandbox:      "workspace-write",
			ProcessTrace: processTrace,
		})
		finished := time.Now()
		status, summary := trace.StatusAndSummary(err)
		invocationPath, _ := trace.WriteInvocation(record.Path, trace.Invocation{
			ID:             invocationID,
			Role:           "integration_repair",
			TaskID:         req.TaskID,
			Adapter:        adapter,
			RepoRoot:       req.FinalWorktree,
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
			progress.Done("fail")
			_ = trace.AppendEvent(record.Path, trace.Event{Type: "integration_repair_finished", RunID: record.ID, TaskID: req.TaskID, Status: "fail", Message: err.Error(), ArtifactPaths: map[string]string{"agent_invocation": invocationPath}})
			return err
		}
		progress.Done("completed")
		_ = trace.AppendEvent(record.Path, trace.Event{
			Type:    "integration_repair_finished",
			RunID:   record.ID,
			TaskID:  req.TaskID,
			Status:  "completed",
			Message: outputPath,
			ArtifactPaths: map[string]string{
				"repair_output":    outputPath,
				"agent_invocation": invocationPath,
			},
		})
		return nil
	}
}

func continuousIntegrationOptions(printer ui.Printer, cfg config.Config, paths config.Paths, entry registry.Project, record runpkg.Record) runintegration.Options {
	repair := integrationRepairer(printer, cfg, record)
	return runintegration.Options{
		Project:      entry,
		Run:          record,
		BranchPrefix: cfg.Git.BranchPrefix,
		WorktreesDir: paths.WorktreesDir,
		Repairer: func(ctx context.Context, req runintegration.RepairRequest) error {
			return repair(ctx, integrator.RepairRequest{
				Run:           req.Run,
				TaskID:        req.Task.ID,
				TaskTitle:     req.Task.Title,
				FinalBranch:   req.IntegrationBranch,
				FinalWorktree: req.IntegrationWorktree,
				TaskBranch:    req.TaskBranch,
				Commit:        req.Commit,
				Error:         req.Error,
			})
		},
		Validator: func(ctx context.Context, worktree string, task taskgraph.Task) error {
			if err := runner.BootstrapNPMDependencies(ctx, record, task.ID, worktree); err != nil {
				return err
			}
			result := tester.Run(ctx, task.ID, worktree, task.ValidationCommands)
			if result.Status != "pass" {
				return fmt.Errorf("validation status is %s: %s", result.Status, result.FailureReason)
			}
			return nil
		},
		Reviewer: func(ctx context.Context, worktree string, task taskgraph.Task) error {
			clean, err := argoragit.WorktreeClean(ctx, worktree)
			if err != nil {
				return err
			}
			if !clean {
				if _, commitErr := argoragit.CommitAll(ctx, worktree, fmt.Sprintf("chore(integration): auto-commit repair leftovers for %s\n\nArgora-Task-ID: %s", task.ID, task.ID)); commitErr != nil {
					return fmt.Errorf("integration repair for %s left uncommitted files and auto-commit failed: %w", task.ID, commitErr)
				}
			}
			_ = trace.AppendEvent(record.Path, trace.Event{Type: "integration_repair_review_finished", RunID: record.ID, TaskID: task.ID, Status: "pass", Message: "repair commit is clean after task validation"})
			return nil
		},
	}
}

func integrationRepairPrompt(req integrator.RepairRequest) string {
	return fmt.Sprintf(`You are the Argora Integration Repair Agent.

Argora is integrating accepted task branches into the final worktree. Resolve the reported conflict or post-merge validation/review failure directly in the final worktree, preserving the approved intent of all accepted tasks.

Run ID: %s
Task: %s %s
Final branch: %s
Final worktree: %s
Task branch: %s
Commit: %s

Conflict/error:
%s

Rules:
- Edit only the files needed to resolve the integration conflict.
- Remove all git conflict markers.
- Preserve already integrated upstream task behavior unless the conflict requires a compatible combination.
- Do not ask the human owner to run git commands.
- Do not run git cherry-pick, git commit, git merge, or git push. Argora will continue the cherry-pick after your edits.
- Write a short repair summary to the requested output file.
`, req.Run.ID, req.TaskID, req.TaskTitle, req.FinalBranch, req.FinalWorktree, req.TaskBranch, req.Commit, req.Error)
}

func newMemoryCommand(printer ui.Printer) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "memory",
		Short: "Manage pending Argora memory updates.",
	}
	cmd.AddCommand(newMemoryListCommand(printer))
	cmd.AddCommand(newMemorySetStatusCommand(printer, "accept", "accepted"))
	cmd.AddCommand(newMemorySetStatusCommand(printer, "reject", "rejected"))
	return cmd
}

func newMemoryListCommand(printer ui.Printer) *cobra.Command {
	return &cobra.Command{
		Use:   "list",
		Short: "List pending memory update suggestions.",
		RunE: func(cmd *cobra.Command, args []string) error {
			_, paths, entry, err := currentProjectContext()
			if err != nil {
				return err
			}
			store, err := memory.LoadStore(projectMemoryPath(paths, entry))
			if err != nil {
				return err
			}
			if len(store.Suggestions) == 0 {
				printer.Info("no memory suggestions")
				return nil
			}
			for _, suggestion := range store.Suggestions {
				fmt.Fprintf(printer.Stdout(), "%s\t%s\t%s\t%s\t%s\n", suggestion.ID, suggestion.Status, suggestion.Target, suggestion.Type, suggestion.Reason)
			}
			return nil
		},
	}
}

func newMemorySetStatusCommand(printer ui.Printer, use, status string) *cobra.Command {
	return &cobra.Command{
		Use:   use + " <memory-id>",
		Short: use + " a pending memory update suggestion.",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			_, paths, entry, err := currentProjectContext()
			if err != nil {
				return err
			}
			suggestion, err := memory.SetStatus(projectMemoryPath(paths, entry), args[0], status, time.Now())
			if err != nil {
				return err
			}
			printer.Success("%s memory suggestion %q", status, suggestion.ID)
			return nil
		},
	}
}

func newContextCommand(printer ui.Printer) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "context",
		Short: "Inspect the layered Argora context injected into agents.",
	}
	cmd.AddCommand(newContextShowCommand(printer))
	return cmd
}

func newValidationCommand(printer ui.Printer) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "validation",
		Short: "Inspect validation command safety and portability.",
	}
	cmd.AddCommand(newValidationLintCommand(printer))
	return cmd
}

func newValidationLintCommand(printer ui.Printer) *cobra.Command {
	var commands []string
	cmd := &cobra.Command{
		Use:   "lint <command>",
		Short: "Explain validation command guardrails without executing the command.",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			values := append([]string(nil), commands...)
			if len(args) == 1 {
				values = append(values, args[0])
			}
			if len(values) == 0 {
				return fmt.Errorf("command or --command is required")
			}
			results := taskgraph.LintValidationCommands(values)
			hasError := false
			for _, result := range results {
				status := result.Severity
				if status == "" {
					status = "ok"
				}
				fmt.Fprintf(printer.Stdout(), "%s\t%s\tshell=%s\tportable=%t\t%s\n", status, result.Command, result.ShellHint, result.Portable, result.Message)
				if result.Code != "" {
					fmt.Fprintf(printer.Stdout(), "code: %s\n", result.Code)
				}
				for _, warning := range result.Warnings {
					fmt.Fprintf(printer.Stdout(), "warning: %s\n", warning)
				}
				if !result.OK {
					hasError = true
				}
			}
			if hasError {
				return fmt.Errorf("validation command lint found errors")
			}
			return nil
		},
	}
	cmd.Flags().StringArrayVar(&commands, "command", nil, "validation command to lint; may be repeated")
	return cmd
}

func newContextShowCommand(printer ui.Printer) *cobra.Command {
	var role string
	cmd := &cobra.Command{
		Use:   "show",
		Short: "Print the context Argora builds for an agent role.",
		RunE: func(cmd *cobra.Command, args []string) error {
			_, _, entry, err := currentProjectContext()
			if err != nil {
				return err
			}
			role = strings.TrimSpace(role)
			if role == "" {
				role = "worker"
			}
			role = guides.NormalizeRole(role)
			if role == "" {
				return fmt.Errorf("invalid role: expected %s", strings.Join(guides.RoleIDs(), ", "))
			}
			context := guides.BuildContext(entry, role)
			if strings.TrimSpace(context) == "" {
				return fmt.Errorf("no context files found for role %q", role)
			}
			fmt.Fprintf(printer.Stdout(), "%s", guides.FormatForPrompt(context))
			return nil
		},
	}
	cmd.Flags().StringVar(&role, "role", "worker", "agent role context to show: "+strings.Join(guides.RoleIDs(), ", "))
	return cmd
}

func newProjectsCommand(printer ui.Printer) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "projects",
		Short: "Manage registered Argora projects.",
	}

	cmd.AddCommand(newProjectsListCommand(printer))
	cmd.AddCommand(newProjectsCurrentCommand(printer))
	cmd.AddCommand(newProjectsRemoveCommand(printer))
	return cmd
}

func newProjectsListCommand(printer ui.Printer) *cobra.Command {
	return &cobra.Command{
		Use:   "list",
		Short: "List registered projects.",
		RunE: func(cmd *cobra.Command, args []string) error {
			_, paths, err := config.LoadOrCreate()
			if err != nil {
				return err
			}
			reg, err := registry.LoadOrCreate(paths.RegistryPath)
			if err != nil {
				return err
			}
			if len(reg.Projects) == 0 {
				printer.Info("no projects registered")
				return nil
			}
			for _, entry := range reg.Projects {
				fmt.Fprintf(printer.Stdout(), "%s\t%s\t%s\t%s\n", entry.ID, entry.Name, entry.RepoPath, entry.MemoryPath)
			}
			return nil
		},
	}
}

func newRunsCommand(printer ui.Printer) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "runs",
		Short: "Inspect Argora runs for the current project.",
	}
	cmd.AddCommand(newRunsListCommand(printer))
	cmd.AddCommand(newRunsShowCommand(printer))
	return cmd
}

func newDecisionsCommand(printer ui.Printer) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "decisions",
		Short: "Inspect and resolve human decision gates.",
	}
	cmd.AddCommand(newDecisionsListCommand(printer))
	cmd.AddCommand(newDecisionsShowCommand(printer))
	cmd.AddCommand(newDecisionsResolveCommand(printer))
	return cmd
}

func newDecisionsListCommand(printer ui.Printer) *cobra.Command {
	return &cobra.Command{
		Use:   "list <run-id>",
		Short: "List decision gates for a run.",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			_, paths, entry, err := currentProjectContext()
			if err != nil {
				return err
			}
			record, err := runpkg.Show(projectMemoryPath(paths, entry), args[0])
			if err != nil {
				return err
			}
			items, err := decisions.List(record.Path)
			if err != nil {
				return err
			}
			if len(items) == 0 {
				printer.Info("no decisions found")
				return nil
			}
			for _, item := range items {
				fmt.Fprintf(printer.Stdout(), "%s\t%s\t%s\tblocks_run=%t\t%s\n", item.ID, item.Type, item.Status, item.BlocksRun, item.Title)
			}
			return nil
		},
	}
}

func newDecisionsShowCommand(printer ui.Printer) *cobra.Command {
	return &cobra.Command{
		Use:   "show <run-id> <decision-id>",
		Short: "Show a decision gate.",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			_, paths, entry, err := currentProjectContext()
			if err != nil {
				return err
			}
			record, err := runpkg.Show(projectMemoryPath(paths, entry), args[0])
			if err != nil {
				return err
			}
			decision, _, err := decisions.LoadByID(record.Path, args[1])
			if err != nil {
				return err
			}
			fmt.Fprintf(printer.Stdout(), "id: %s\n", decision.ID)
			fmt.Fprintf(printer.Stdout(), "type: %s\n", decision.Type)
			fmt.Fprintf(printer.Stdout(), "status: %s\n", decision.Status)
			fmt.Fprintf(printer.Stdout(), "title: %s\n", decision.Title)
			fmt.Fprintf(printer.Stdout(), "reason: %s\n", decision.Reason)
			fmt.Fprintf(printer.Stdout(), "impact: %s\n", emptyDash(decision.Impact))
			fmt.Fprintf(printer.Stdout(), "recommended: %s\n", emptyDash(decision.RecommendedChoice))
			if decision.Confidence > 0 {
				fmt.Fprintf(printer.Stdout(), "confidence: %.2f\n", decision.Confidence)
			}
			if decision.CreatedBy != "" {
				fmt.Fprintf(printer.Stdout(), "created_by: %s\n", decision.CreatedBy)
			}
			if decision.AfterChoiceBehavior != "" {
				fmt.Fprintf(printer.Stdout(), "after choice: %s\n", decision.AfterChoiceBehavior)
			}
			if len(decision.EvidenceArtifacts) > 0 {
				fmt.Fprintf(printer.Stdout(), "evidence:\n")
				for _, path := range decision.EvidenceArtifacts {
					if strings.TrimSpace(path) != "" {
						fmt.Fprintf(printer.Stdout(), "- %s\n", path)
					}
				}
			}
			fmt.Fprintf(printer.Stdout(), "choices:\n")
			for _, choice := range decision.Choices {
				fmt.Fprintf(printer.Stdout(), "- %s: %s -- %s\n", choice.ID, choice.Label, choice.Description)
				if impact := strings.TrimSpace(decision.ImpactByChoice[choice.ID]); impact != "" {
					fmt.Fprintf(printer.Stdout(), "  impact: %s\n", impact)
				}
			}
			if decision.ResolvedChoice != "" {
				fmt.Fprintf(printer.Stdout(), "resolved_choice: %s\n", decision.ResolvedChoice)
			}
			return nil
		},
	}
}

func newDecisionsResolveCommand(printer ui.Printer) *cobra.Command {
	var choice string
	var note string
	cmd := &cobra.Command{
		Use:   "resolve <run-id> <decision-id>",
		Short: "Resolve a decision gate with the owner's choice.",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			if strings.TrimSpace(choice) == "" {
				return fmt.Errorf("provide --choice")
			}
			_, paths, entry, err := currentProjectContext()
			if err != nil {
				return err
			}
			memoryPath := projectMemoryPath(paths, entry)
			record, err := runpkg.Show(memoryPath, args[0])
			if err != nil {
				return err
			}
			result, err := decisionflow.Resolve(decisionflow.ResolveInput{
				Record:            record,
				ProjectMemoryPath: memoryPath,
				DecisionID:        args[1],
				Choice:            choice,
				Note:              note,
			})
			if err != nil {
				return err
			}
			printer.Success("resolved decision %q", result.Decision.ID)
			printer.Info("choice: %s", choice)
			printer.Info("decision: %s", result.Path)
			if result.AppliedEffect != "" {
				printer.Info("applied effect: %s", result.AppliedEffect)
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&choice, "choice", "", "choice id to apply")
	cmd.Flags().StringVar(&note, "note", "", "optional resolution note")
	return cmd
}

func newStatusCommand(printer ui.Printer) *cobra.Command {
	return &cobra.Command{
		Use:   "status <run-id>",
		Short: "Print live run status.",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			_, paths, entry, err := currentProjectContext()
			if err != nil {
				return err
			}
			record, err := runpkg.Show(projectMemoryPath(paths, entry), args[0])
			if err != nil {
				return err
			}
			statusPath := filepath.Join(record.Path, "run-status.json")
			data, err := os.ReadFile(statusPath)
			if err != nil {
				fmt.Fprintf(printer.Stdout(), "run: %s\n", record.ID)
				fmt.Fprintf(printer.Stdout(), "status: not_started\n")
				writeOwnerRecommendation(printer.Stdout(), runsummary.Summarize(runsummary.Input{Record: record}))
				fmt.Fprintf(printer.Stdout(), "idea: %s\n", record.IdeaPath)
				fmt.Fprintf(printer.Stdout(), "proposals: %s\n", record.ProposalPath)
				fmt.Fprintf(printer.Stdout(), "approved plan: %s\n", record.ApprovedPath)
				fmt.Fprintf(printer.Stdout(), "task graph: %s\n", record.TaskGraphPath)
				fmt.Fprintf(printer.Stdout(), "run status: %s\n", statusPath)
				fmt.Fprintf(printer.Stdout(), "events: %s\n", trace.EventsPath(record.Path))
				return nil
			}
			var status scheduler.Status
			if err := json.Unmarshal(data, &status); err != nil {
				return fmt.Errorf("parse run status: %w", err)
			}
			fmt.Fprintf(printer.Stdout(), "run: %s\n", status.RunID)
			fmt.Fprintf(printer.Stdout(), "status: %s\n", status.Status)
			fmt.Fprintf(printer.Stdout(), "phase: %s\n", status.Phase)
			writeOwnerRecommendation(printer.Stdout(), runsummary.Summarize(runsummary.Input{Record: record, Status: status}))
			if len(status.ActiveTasks) > 0 {
				fmt.Fprintf(printer.Stdout(), "active: %s\n", strings.Join(status.ActiveTasks, ","))
			}
			if status.LastEventAt != "" {
				fmt.Fprintf(printer.Stdout(), "last event at: %s\n", status.LastEventAt)
			}
			writePendingDecisions(printer.Stdout(), status.PendingDecisions)
			writeSourceIdeaSummary(printer.Stdout(), record)
			for _, task := range status.Tasks {
				fmt.Fprintf(printer.Stdout(), "%s\t%s\t%s\tattempts=%d\treview=%s\t%s\n", task.ID, task.Status, task.Phase, task.Attempts, emptyDash(task.ReviewVerdict), task.Error)
				if logPath := task.ArtifactPaths["error_log"]; logPath != "" {
					fmt.Fprintf(printer.Stdout(), "%s\terror log: %s\n", task.ID, logPath)
				}
			}
			writeRunArtifactPaths(printer.Stdout(), record)
			fmt.Fprintf(printer.Stdout(), "run status: %s\n", statusPath)
			fmt.Fprintf(printer.Stdout(), "events: %s\n", trace.EventsPath(record.Path))
			return nil
		},
	}
}

func newWorkCommand(printer ui.Printer) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "work",
		Short: "Inspect and recover durable run work queues.",
	}
	cmd.AddCommand(newWorkListCommand(printer))
	cmd.AddCommand(newWorkHealthCommand(printer))
	cmd.AddCommand(newWorkRecoverCommand(printer))
	cmd.AddCommand(newWorkAddCommand(printer))
	cmd.AddCommand(newWorkPauseCommand(printer))
	cmd.AddCommand(newWorkResumeCommand(printer))
	cmd.AddCommand(newWorkStopCommand(printer))
	cmd.AddCommand(newWorkCancelCommand(printer))
	cmd.AddCommand(newWorkClearCommand(printer))
	return cmd
}

func newWorkListCommand(printer ui.Printer) *cobra.Command {
	return &cobra.Command{
		Use:   "list <run-id>",
		Short: "List work queue items for a run.",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			_, _, _, record, err := currentRunContext(args[0])
			if err != nil {
				return err
			}
			queue, err := workqueue.Load(workqueue.Path(record.Path))
			if err != nil {
				return err
			}
			health := workqueue.Inspect(queue, "")
			fmt.Fprintf(printer.Stdout(), "run: %s\n", queue.RunID)
			fmt.Fprintf(printer.Stdout(), "queue: %s\n", workqueue.Path(record.Path))
			fmt.Fprintf(printer.Stdout(), "status: %s\n", queue.Status)
			fmt.Fprintf(printer.Stdout(), "next action: %s\n", health.RecommendedNextAction)
			for _, item := range queue.Items {
				fmt.Fprintf(printer.Stdout(), "%s\t%s\t%s\trisk=%s\trole=%s\t%s\n", item.ID, item.Status, item.Type, item.RiskLevel, item.AssignedRole, item.Title)
				if item.Blocker != "" {
					fmt.Fprintf(printer.Stdout(), "%s\tblocker: %s\n", item.ID, item.Blocker)
				}
				if item.SkipReason != "" {
					fmt.Fprintf(printer.Stdout(), "%s\treason: %s\n", item.ID, item.SkipReason)
				}
			}
			return nil
		},
	}
}

func newWorkHealthCommand(printer ui.Printer) *cobra.Command {
	return &cobra.Command{
		Use:   "health <run-id>",
		Short: "Summarize work queue health for a run.",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			_, _, _, record, err := currentRunContext(args[0])
			if err != nil {
				return err
			}
			queue, err := workqueue.Load(workqueue.Path(record.Path))
			if err != nil {
				return err
			}
			health := workqueue.Inspect(queue, "")
			fmt.Fprintf(printer.Stdout(), "run: %s\n", queue.RunID)
			fmt.Fprintf(printer.Stdout(), "status: %s\n", health.Status)
			fmt.Fprintf(printer.Stdout(), "next action: %s\n", health.RecommendedNextAction)
			fmt.Fprintf(printer.Stdout(), "claimable: %d\n", health.ClaimableCount)
			fmt.Fprintf(printer.Stdout(), "blocked: %d\n", health.BlockedCount)
			fmt.Fprintf(printer.Stdout(), "stale claimed: %d\n", health.StaleClaimedCount)
			fmt.Fprintf(printer.Stdout(), "high risk waiting: %d\n", health.HighRiskWaitingCount)
			fmt.Fprintf(printer.Stdout(), "owner decisions: %d\n", health.OwnerDecisionCount)
			fmt.Fprintf(printer.Stdout(), "validation warnings: %d\n", health.ValidationWarningCount)
			fmt.Fprintf(printer.Stdout(), "validation errors: %d\n", health.ValidationErrorCount)
			if health.LatestActivityAt != "" {
				fmt.Fprintf(printer.Stdout(), "latest activity: %s\n", health.LatestActivityAt)
			}
			for _, warning := range health.ValidationWarnings {
				fmt.Fprintf(printer.Stdout(), "validation warning: %s\n", warning)
			}
			for _, validationErr := range health.ValidationErrors {
				fmt.Fprintf(printer.Stdout(), "validation error: %s\n", validationErr)
			}
			for _, blocker := range health.Blockers {
				fmt.Fprintf(printer.Stdout(), "blocker: %s\n", blocker)
			}
			return nil
		},
	}
}

func newWorkRecoverCommand(printer ui.Printer) *cobra.Command {
	return &cobra.Command{
		Use:   "recover <run-id>",
		Short: "Recover stale claimed or in-progress work after an interrupted run.",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			_, _, _, record, err := currentRunContext(args[0])
			if err != nil {
				return err
			}
			queuePath := workqueue.Path(record.Path)
			queue, err := workqueue.Load(queuePath)
			if err != nil {
				return err
			}
			queue, result, err := workqueue.RecoverStaleClaims(queue, "", time.Now())
			if err != nil {
				return err
			}
			if err := workqueue.Save(queuePath, queue); err != nil {
				return err
			}
			printer.Success("recovered work queue for run %q", record.ID)
			printer.Info("changed items: %s", strings.Join(result.ChangedItems, ","))
			printer.Info("work queue: %s", queuePath)
			return nil
		},
	}
}

func newWorkAddCommand(printer ui.Printer) *cobra.Command {
	var typ, title, description, role, sourceWork, risk string
	var dependsOn, allowedFiles, forbiddenFiles, acceptanceCriteria, validationCommands []string
	cmd := &cobra.Command{
		Use:   "add <run-id>",
		Short: "Append a bounded follow-up work item to a run queue.",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			_, _, _, record, err := currentRunContext(args[0])
			if err != nil {
				return err
			}
			queuePath := workqueue.Path(record.Path)
			queue, err := workqueue.Load(queuePath)
			if err != nil {
				return err
			}
			itemType := strings.TrimSpace(typ)
			if itemType == "" {
				itemType = "implementation_task"
			}
			item := workqueue.Item{
				ID:                 workqueue.NextFollowUpID(queue, sourceWork, itemType),
				Type:               itemType,
				Title:              strings.TrimSpace(title),
				Description:        strings.TrimSpace(description),
				AssignedRole:       strings.TrimSpace(role),
				Status:             workqueue.StatusQueued,
				DependsOn:          cleanValues(dependsOn),
				SourceArtifact:     "owner-follow-up",
				SourceWorkID:       strings.TrimSpace(sourceWork),
				CreatedBy:          "owner",
				RiskLevel:          strings.TrimSpace(risk),
				AllowedFiles:       cleanValues(allowedFiles),
				ForbiddenFiles:     cleanValues(forbiddenFiles),
				AcceptanceCriteria: cleanValues(acceptanceCriteria),
				ValidationCommands: cleanValues(validationCommands),
			}
			if item.SourceWorkID != "" && len(item.DependsOn) == 0 {
				item.DependsOn = []string{item.SourceWorkID}
			}
			queue, err = workqueue.AppendItems(queue, []workqueue.Item{item}, workqueue.AppendOptions{Now: time.Now()})
			if err != nil {
				return err
			}
			if err := workqueue.Save(queuePath, queue); err != nil {
				return err
			}
			printer.Success("added work item %q", item.ID)
			printer.Info("work queue: %s", queuePath)
			return nil
		},
	}
	cmd.Flags().StringVar(&typ, "type", "implementation_task", "work item type")
	cmd.Flags().StringVar(&title, "title", "", "work item title")
	cmd.Flags().StringVar(&description, "description", "", "work item description")
	cmd.Flags().StringVar(&role, "role", "worker", "assigned role")
	cmd.Flags().StringVar(&sourceWork, "source-work", "", "source work item id")
	cmd.Flags().StringVar(&risk, "risk", "medium", "risk level: low, medium, or high")
	cmd.Flags().StringArrayVar(&dependsOn, "depends-on", nil, "dependency work item id; may be repeated or comma-separated")
	cmd.Flags().StringArrayVar(&allowedFiles, "allowed-file", nil, "allowed file or glob; may be repeated or comma-separated")
	cmd.Flags().StringArrayVar(&forbiddenFiles, "forbidden-file", nil, "forbidden file or glob; may be repeated or comma-separated")
	cmd.Flags().StringArrayVar(&acceptanceCriteria, "acceptance", nil, "acceptance criterion; may be repeated")
	cmd.Flags().StringArrayVar(&validationCommands, "validation", nil, "validation command; may be repeated")
	_ = cmd.MarkFlagRequired("title")
	_ = cmd.MarkFlagRequired("description")
	_ = cmd.MarkFlagRequired("acceptance")
	_ = cmd.MarkFlagRequired("validation")
	return cmd
}

func newWorkPauseCommand(printer ui.Printer) *cobra.Command {
	return &cobra.Command{
		Use:   "pause <run-id>",
		Short: "Pause a run work queue.",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			record, queuePath, queue, err := loadRunWorkQueue(args[0])
			if err != nil {
				return err
			}
			queue, err = workqueue.Pause(queue)
			if err != nil {
				return err
			}
			if err := workqueue.Save(queuePath, queue); err != nil {
				return err
			}
			_ = trace.AppendEvent(record.Path, trace.Event{Type: "work_queue_paused", RunID: record.ID, Status: queue.Status, ArtifactPaths: map[string]string{"work_queue": queuePath}})
			printer.Success("paused work queue for run %q", record.ID)
			printer.Info("work queue: %s", queuePath)
			return nil
		},
	}
}

func newWorkResumeCommand(printer ui.Printer) *cobra.Command {
	return &cobra.Command{
		Use:   "resume <run-id>",
		Short: "Resume a paused run work queue.",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			record, queuePath, queue, err := loadRunWorkQueue(args[0])
			if err != nil {
				return err
			}
			queue, err = workqueue.Resume(queue)
			if err != nil {
				return err
			}
			if err := workqueue.Save(queuePath, queue); err != nil {
				return err
			}
			_ = trace.AppendEvent(record.Path, trace.Event{Type: "work_queue_resumed", RunID: record.ID, Status: queue.Status, ArtifactPaths: map[string]string{"work_queue": queuePath}})
			printer.Success("resumed work queue for run %q", record.ID)
			printer.Info("work queue: %s", queuePath)
			return nil
		},
	}
}

func newWorkStopCommand(printer ui.Printer) *cobra.Command {
	return &cobra.Command{
		Use:   "stop <run-id>",
		Short: "Stop a run work queue from claiming more work.",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			record, queuePath, queue, err := loadRunWorkQueue(args[0])
			if err != nil {
				return err
			}
			queue, err = workqueue.Stop(queue)
			if err != nil {
				return err
			}
			if err := workqueue.Save(queuePath, queue); err != nil {
				return err
			}
			_ = trace.AppendEvent(record.Path, trace.Event{Type: "work_queue_stopped", RunID: record.ID, Status: queue.Status, ArtifactPaths: map[string]string{"work_queue": queuePath}})
			printer.Success("stopped work queue for run %q", record.ID)
			printer.Info("work queue: %s", queuePath)
			return nil
		},
	}
}

func newWorkCancelCommand(printer ui.Printer) *cobra.Command {
	var reason string
	cmd := &cobra.Command{
		Use:   "cancel <run-id> <work-id>",
		Short: "Cancel one non-terminal work item.",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			record, queuePath, queue, err := loadRunWorkQueue(args[0])
			if err != nil {
				return err
			}
			queue, item, err := workqueue.CancelItem(queue, args[1], reason, time.Now())
			if err != nil {
				return err
			}
			if err := workqueue.Save(queuePath, queue); err != nil {
				return err
			}
			_ = trace.AppendEvent(record.Path, trace.Event{Type: "work_item_cancelled", RunID: record.ID, TaskID: item.ID, Status: item.Status, ArtifactPaths: map[string]string{"work_queue": queuePath}})
			printer.Success("cancelled work item %q", item.ID)
			printer.Info("work queue: %s", queuePath)
			return nil
		},
	}
	cmd.Flags().StringVar(&reason, "reason", "", "owner-visible cancellation reason")
	_ = cmd.MarkFlagRequired("reason")
	return cmd
}

func newWorkClearCommand(printer ui.Printer) *cobra.Command {
	var statuses []string
	cmd := &cobra.Command{
		Use:   "clear <run-id>",
		Short: "Remove skipped, cancelled, or not-needed work items from a queue.",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			record, queuePath, queue, err := loadRunWorkQueue(args[0])
			if err != nil {
				return err
			}
			queue, result, err := workqueue.ClearTerminalItems(queue, cleanValues(statuses))
			if err != nil {
				return err
			}
			if err := workqueue.Save(queuePath, queue); err != nil {
				return err
			}
			_ = trace.AppendEvent(record.Path, trace.Event{Type: "work_queue_cleared", RunID: record.ID, Status: queue.Status, ArtifactPaths: map[string]string{"work_queue": queuePath, "removed_items": strings.Join(result.RemovedItems, ",")}})
			printer.Success("cleared work queue for run %q", record.ID)
			printer.Info("removed items: %s", strings.Join(result.RemovedItems, ","))
			printer.Info("work queue: %s", queuePath)
			return nil
		},
	}
	cmd.Flags().StringArrayVar(&statuses, "status", nil, "terminal status to clear: skipped, cancelled, or not_needed; may be repeated")
	return cmd
}

func loadRunWorkQueue(runID string) (runpkg.Record, string, workqueue.Queue, error) {
	_, _, _, record, err := currentRunContext(runID)
	if err != nil {
		return runpkg.Record{}, "", workqueue.Queue{}, err
	}
	queuePath := workqueue.Path(record.Path)
	queue, err := workqueue.Load(queuePath)
	if err != nil {
		return runpkg.Record{}, "", workqueue.Queue{}, err
	}
	return record, queuePath, queue, nil
}

func cleanValues(values []string) []string {
	var out []string
	for _, value := range values {
		for _, part := range strings.Split(value, ",") {
			part = strings.TrimSpace(part)
			if part != "" {
				out = append(out, part)
			}
		}
	}
	return out
}

func newHistoryCommand(printer ui.Printer) *cobra.Command {
	return &cobra.Command{
		Use:   "history <run-id>",
		Short: "Summarize proposal, task, review, and event history for a run.",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			_, paths, entry, err := currentProjectContext()
			if err != nil {
				return err
			}
			record, err := runpkg.Show(projectMemoryPath(paths, entry), args[0])
			if err != nil {
				return err
			}
			fmt.Fprintf(printer.Stdout(), "run: %s\n", record.ID)
			fmt.Fprintf(printer.Stdout(), "idea: %s\n", record.IdeaPath)
			writeSourceIdeaSummary(printer.Stdout(), record)
			if items, err := proposals.List(record.Path); err == nil {
				fmt.Fprintf(printer.Stdout(), "proposals:\n")
				for _, item := range items {
					fmt.Fprintf(printer.Stdout(), "- %s revision=%s status=%s path=%s\n", item.Metadata.ID, item.Metadata.CurrentRevision, item.Metadata.Status, item.Path)
				}
			}
			fmt.Fprintf(printer.Stdout(), "approved plan: %s\n", record.ApprovedPath)
			fmt.Fprintf(printer.Stdout(), "task graph: %s\n", record.TaskGraphPath)
			if statusData, err := os.ReadFile(filepath.Join(record.Path, "run-status.json")); err == nil {
				var status scheduler.Status
				if json.Unmarshal(statusData, &status) == nil {
					fmt.Fprintf(printer.Stdout(), "tasks:\n")
					for _, task := range status.Tasks {
						fmt.Fprintf(printer.Stdout(), "- %s status=%s phase=%s attempts=%d review=%s\n", task.ID, task.Status, task.Phase, task.Attempts, emptyDash(task.ReviewVerdict))
						if task.Error != "" {
							fmt.Fprintf(printer.Stdout(), "  error: %s\n", task.Error)
						}
						if logPath := task.ArtifactPaths["error_log"]; logPath != "" {
							fmt.Fprintf(printer.Stdout(), "  error log: %s\n", logPath)
						}
					}
					writePendingDecisions(printer.Stdout(), status.PendingDecisions)
				}
			}
			writeIntegrationHistory(printer.Stdout(), record)
			writeSubmitHistory(printer.Stdout(), record)
			writeRunArtifactPaths(printer.Stdout(), record)
			matches, _ := filepath.Glob(filepath.Join(record.Path, "attempts", "*", "*"))
			if len(matches) > 0 {
				fmt.Fprintf(printer.Stdout(), "attempts:\n")
				for _, match := range matches {
					fmt.Fprintf(printer.Stdout(), "- %s\n", match)
				}
			}
			fmt.Fprintf(printer.Stdout(), "events: %s\n", trace.EventsPath(record.Path))
			return nil
		},
	}
}

func newDoctorCommand(printer ui.Printer) *cobra.Command {
	return &cobra.Command{
		Use:   "doctor [run-id]",
		Short: "Check project or run readiness and print the next useful action.",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg, paths, entry, err := currentProjectContext()
			if err != nil {
				fmt.Fprintf(printer.Stdout(), "overall: blocked\n")
				fmt.Fprintf(printer.Stdout(), "blocked: current project is not registered: %v\n", err)
				fmt.Fprintf(printer.Stdout(), "next: argora init\n")
				return nil
			}
			if len(args) == 0 {
				return printProjectDoctor(cmd.Context(), printer.Stdout(), cfg, paths, entry)
			}
			record, err := runpkg.Show(projectMemoryPath(paths, entry), args[0])
			if err != nil {
				return err
			}
			return printRunDoctor(cmd.Context(), printer.Stdout(), cfg, paths, entry, record)
		},
	}
}

func newControlCommand(printer ui.Printer, status string) *cobra.Command {
	return &cobra.Command{
		Use:   status + " <run-id>",
		Short: status + " a run cooperatively.",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			_, paths, entry, err := currentProjectContext()
			if err != nil {
				return err
			}
			record, err := runpkg.Show(projectMemoryPath(paths, entry), args[0])
			if err != nil {
				return err
			}
			controlStatus := status
			if status == "resume" {
				controlStatus = ""
			} else if status == "pause" {
				controlStatus = scheduler.RunPaused
			} else if status == "stop" {
				controlStatus = scheduler.RunStopped
			}
			if err := scheduler.WriteControl(filepath.Join(record.Path, "run-control.json"), scheduler.Control{Status: controlStatus}); err != nil {
				return err
			}
			_ = trace.AppendEvent(record.Path, trace.Event{Type: "run_control_updated", RunID: record.ID, Status: status})
			printer.Success("updated run %q control to %q", record.ID, status)
			printer.Info("control: %s", filepath.Join(record.Path, "run-control.json"))
			return nil
		},
	}
}

func newRunsListCommand(printer ui.Printer) *cobra.Command {
	return &cobra.Command{
		Use:   "list",
		Short: "List runs for the current project.",
		RunE: func(cmd *cobra.Command, args []string) error {
			_, paths, entry, err := currentProjectContext()
			if err != nil {
				return err
			}
			records, err := runpkg.List(projectMemoryPath(paths, entry))
			if err != nil {
				return err
			}
			if len(records) == 0 {
				printer.Info("no runs found")
				return nil
			}
			for _, record := range records {
				usage := trace.AggregateTokenUsage(record.Path)
				fmt.Fprintf(printer.Stdout(), "%s\t%s\t%s\n", record.ID, formatTokenTotal(usage), record.Summary)
			}
			return nil
		},
	}
}

func newRunsShowCommand(printer ui.Printer) *cobra.Command {
	return &cobra.Command{
		Use:   "show <run-id>",
		Short: "Show details for one run.",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			_, paths, entry, err := currentProjectContext()
			if err != nil {
				return err
			}
			record, err := runpkg.Show(projectMemoryPath(paths, entry), args[0])
			if err != nil {
				return err
			}
			fmt.Fprintf(printer.Stdout(), "id: %s\n", record.ID)
			fmt.Fprintf(printer.Stdout(), "path: %s\n", record.Path)
			fmt.Fprintf(printer.Stdout(), "summary: %s\n", record.Summary)
			fmt.Fprintf(printer.Stdout(), "proposals: %t\n", record.HasProposals)
			fmt.Fprintf(printer.Stdout(), "approved_plan: %t\n", record.HasApprovedPlan)
			fmt.Fprintf(printer.Stdout(), "task_graph: %t\n", record.HasTaskGraph)
			fmt.Fprintf(printer.Stdout(), "events: %s\n", trace.EventsPath(record.Path))
			fmt.Fprintf(printer.Stdout(), "agent_logs: %s\n", trace.AgentLogsPath(record.Path))
			fmt.Fprintf(printer.Stdout(), "run_status: %s\n", filepath.Join(record.Path, "run-status.json"))
			finalReportPath := filepath.Join(record.Path, "final-report.md")
			if fileExists(finalReportPath) {
				fmt.Fprintf(printer.Stdout(), "final_report: %s\n", finalReportPath)
			}
			return nil
		},
	}
}

type doctorCheck struct {
	Level   string
	Message string
	Next    string
}

func printProjectDoctor(ctx context.Context, w io.Writer, cfg config.Config, paths config.Paths, entry registry.Project) error {
	var checks []doctorCheck
	if _, err := os.Stat(filepath.Join(entry.RepoPath, ".git")); err == nil {
		checks = append(checks, doctorCheck{Level: "ok", Message: "git repository found"})
	} else if out, err := exec.CommandContext(ctx, "git", "-C", entry.RepoPath, "rev-parse", "--git-dir").CombinedOutput(); err == nil && strings.TrimSpace(string(out)) != "" {
		checks = append(checks, doctorCheck{Level: "ok", Message: "git repository found"})
	} else {
		checks = append(checks, doctorCheck{Level: "blocked", Message: "current project is not a git repository", Next: "run git init or move into a git repository"})
	}
	if fileExists(filepath.Join(entry.RepoPath, ".argora.json")) {
		checks = append(checks, doctorCheck{Level: "ok", Message: ".argora.json found"})
	} else {
		checks = append(checks, doctorCheck{Level: "warning", Message: ".argora.json missing; project may be registered externally", Next: "argora init"})
	}
	if info, err := os.Stat(projectMemoryPath(paths, entry)); err == nil && info.IsDir() {
		checks = append(checks, doctorCheck{Level: "ok", Message: "project memory found"})
	} else {
		checks = append(checks, doctorCheck{Level: "blocked", Message: "project memory is missing", Next: "argora init"})
	}
	addContextChecks(&checks, entry)
	if cfg.Agents.Codex.Enabled {
		if _, err := exec.LookPath(cfg.Agents.Codex.Binary); err == nil {
			checks = append(checks, doctorCheck{Level: "ok", Message: "codex binary is available"})
		} else {
			checks = append(checks, doctorCheck{Level: "warning", Message: fmt.Sprintf("codex binary %q was not found on PATH", cfg.Agents.Codex.Binary), Next: "install codex or update config.toml"})
		}
	}
	if cfg.Agents.Claude.Enabled {
		if _, err := exec.LookPath(cfg.Agents.Claude.Binary); err == nil {
			checks = append(checks, doctorCheck{Level: "ok", Message: "claude binary is available"})
		} else {
			checks = append(checks, doctorCheck{Level: "warning", Message: fmt.Sprintf("claude binary %q was not found on PATH", cfg.Agents.Claude.Binary), Next: "install Claude Code or update config.toml"})
		}
	}
	if !cfg.Agents.Codex.Enabled && !cfg.Agents.Claude.Enabled {
		checks = append(checks, doctorCheck{Level: "warning", Message: "no smart AI adapter is enabled", Next: "enable agents.codex or agents.claude for proposals, planning, and review"})
	}
	runs, err := runpkg.List(projectMemoryPath(paths, entry))
	if err == nil && len(runs) > 0 {
		checks = append(checks, doctorCheck{Level: "ok", Message: fmt.Sprintf("runs found: %d, latest=%s", len(runs), runs[0].ID), Next: fmt.Sprintf("argora doctor %s", runs[0].ID)})
	} else {
		checks = append(checks, doctorCheck{Level: "warning", Message: "no runs found", Next: "argora ideas create \"...\" or argora propose \"...\""})
	}
	printDoctorChecks(w, "project", checks)
	fmt.Fprintf(w, "project: %s\n", entry.ID)
	fmt.Fprintf(w, "repo: %s\n", entry.RepoPath)
	fmt.Fprintf(w, "memory: %s\n", projectMemoryPath(paths, entry))
	fmt.Fprintf(w, "worktrees: %s\n", paths.WorktreesDir)
	return nil
}

func addContextChecks(checks *[]doctorCheck, entry registry.Project) {
	status := guides.Inspect(entry)
	if len(status.GlobalMemoryFiles) > 0 {
		*checks = append(*checks, doctorCheck{Level: "ok", Message: fmt.Sprintf("global memory files found: %d", len(status.GlobalMemoryFiles))})
	} else {
		*checks = append(*checks, doctorCheck{Level: "warning", Message: "global memory files missing", Next: "run any argora command to initialize ~/.argora/memory"})
	}
	if len(status.RepoGuideFiles) > 0 {
		*checks = append(*checks, doctorCheck{Level: "ok", Message: "repo agent guides found: " + strings.Join(status.RepoGuideFiles, ", ")})
	} else {
		*checks = append(*checks, doctorCheck{Level: "warning", Message: "repo agent guides missing", Next: "add AGENTS.md or CLAUDE.md if this project needs repository-specific agent rules"})
	}
	if len(status.ProjectMemoryFiles) > 0 {
		*checks = append(*checks, doctorCheck{Level: "ok", Message: fmt.Sprintf("project memory files found: %d", len(status.ProjectMemoryFiles))})
	} else {
		*checks = append(*checks, doctorCheck{Level: "warning", Message: "project memory files missing", Next: "argora init"})
	}
	if len(status.RoleMemoryFiles) > 0 {
		*checks = append(*checks, doctorCheck{Level: "ok", Message: fmt.Sprintf("role memory files found: %d", len(status.RoleMemoryFiles))})
	} else {
		*checks = append(*checks, doctorCheck{Level: "warning", Message: "role memory files missing", Next: "argora init"})
	}
}

func printRunDoctor(ctx context.Context, w io.Writer, cfg config.Config, paths config.Paths, entry registry.Project, record runpkg.Record) error {
	var checks []doctorCheck
	addFileCheck := func(path, label, next string) {
		if fileExists(path) {
			checks = append(checks, doctorCheck{Level: "ok", Message: label + " found"})
		} else {
			checks = append(checks, doctorCheck{Level: "blocked", Message: label + " missing", Next: next})
		}
	}
	addFileCheck(record.ProposalPath, "proposals.md", "argora propose \"...\" or argora ideas propose <idea-id>")
	addFileCheck(record.ApprovedPath, "approved plan", "argora approve "+record.ID+" --proposal A")
	addFileCheck(record.TaskGraphPath, "task graph", "argora plan "+record.ID)
	if fileExists(record.TaskGraphPath) {
		if graph, err := taskgraph.Load(record.TaskGraphPath); err != nil {
			checks = append(checks, doctorCheck{Level: "blocked", Message: "task graph cannot be parsed: " + err.Error(), Next: "argora plan " + record.ID})
		} else if err := taskgraph.Validate(graph, record.ID); err != nil {
			checks = append(checks, doctorCheck{Level: "blocked", Message: "task graph is invalid: " + err.Error(), Next: "revise approved plan or rerun argora plan " + record.ID})
		} else {
			checks = append(checks, doctorCheck{Level: "ok", Message: fmt.Sprintf("task graph valid, tasks=%d", len(graph.Tasks))})
			addTaskHealthChecks(ctx, &checks, cfg, paths, entry, record, graph)
		}
	}
	addFileCheck(filepath.Join(record.Path, "run-status.json"), "run-status.json", "argora run "+record.ID)
	addIntegrationChecks(&checks, record)
	addDecisionChecks(&checks, record)
	addSubmitChecks(&checks, record, cfg.Git.BranchPrefix)
	if fileExists(filepath.Join(record.Path, "final-report.md")) {
		checks = append(checks, doctorCheck{Level: "ok", Message: "final report found"})
	} else {
		checks = append(checks, doctorCheck{Level: "warning", Message: "final report missing", Next: "argora report " + record.ID})
	}
	printDoctorChecks(w, "run", checks)
	fmt.Fprintf(w, "run: %s\n", record.ID)
	writeSourceIdeaSummary(w, record)
	writeRunArtifactPaths(w, record)
	fmt.Fprintf(w, "events: %s\n", trace.EventsPath(record.Path))
	return nil
}

func addTaskHealthChecks(ctx context.Context, checks *[]doctorCheck, cfg config.Config, paths config.Paths, entry registry.Project, record runpkg.Record, graph taskgraph.Graph) {
	status, _ := loadSchedulerStatus(filepath.Join(record.Path, "run-status.json"))
	statusByID := map[string]scheduler.TaskStatus{}
	for _, taskStatus := range status.Tasks {
		statusByID[taskStatus.ID] = taskStatus
	}
	for _, task := range graph.Tasks {
		taskStatus := statusByID[task.ID]
		if taskStatus.Status == scheduler.TaskAccepted || taskStatus.Status == scheduler.TaskCompleted {
			*checks = append(*checks, doctorCheck{Level: "ok", Message: fmt.Sprintf("%s accepted attempts=%d", task.ID, taskStatus.Attempts)})
		} else if taskStatus.Status == scheduler.TaskFailed || taskStatus.Status == scheduler.TaskBlocked {
			message := fmt.Sprintf("%s is %s: %s", task.ID, taskStatus.Status, taskStatus.Error)
			if logPath := taskStatus.ArtifactPaths["error_log"]; logPath != "" {
				message += " (log: " + logPath + ")"
			}
			*checks = append(*checks, doctorCheck{Level: "blocked", Message: message, Next: "argora history " + record.ID})
		} else {
			*checks = append(*checks, doctorCheck{Level: "warning", Message: fmt.Sprintf("%s is %s", task.ID, emptyDash(taskStatus.Status)), Next: "argora run " + record.ID})
		}
		branch := argoragit.BranchName(cfg.Git.BranchPrefix, record.ID, task.ID)
		if exists, err := argoragit.BranchExists(ctx, entry.RepoPath, branch); err == nil && exists {
			*checks = append(*checks, doctorCheck{Level: "ok", Message: task.ID + " task branch found"})
		} else {
			*checks = append(*checks, doctorCheck{Level: "warning", Message: task.ID + " task branch missing", Next: "argora run " + record.ID})
		}
		if result, err := loadTestResult(filepath.Join(record.Path, "tests", task.ID+"-test.json")); err == nil && result.Status == "pass" {
			*checks = append(*checks, doctorCheck{Level: "ok", Message: task.ID + " validation passed"})
		} else if err == nil {
			*checks = append(*checks, doctorCheck{Level: "blocked", Message: fmt.Sprintf("%s validation is %s", task.ID, result.Status), Next: "argora history " + record.ID})
		} else {
			*checks = append(*checks, doctorCheck{Level: "warning", Message: task.ID + " validation missing", Next: "argora run " + record.ID})
		}
		if review, err := reviewer.Load(filepath.Join(record.Path, "reviews", task.ID+"-review.json")); err == nil && (review.Verdict == "pass" || review.Verdict == "pass_with_notes") {
			*checks = append(*checks, doctorCheck{Level: "ok", Message: task.ID + " review passed"})
		} else if err == nil {
			*checks = append(*checks, doctorCheck{Level: "blocked", Message: fmt.Sprintf("%s review is %s", task.ID, review.Verdict), Next: "argora run " + record.ID})
		} else {
			*checks = append(*checks, doctorCheck{Level: "warning", Message: task.ID + " review missing", Next: "argora review " + record.ID + " --task " + task.ID})
		}
	}
}

func addIntegrationChecks(checks *[]doctorCheck, record runpkg.Record) {
	reportPath := filepath.Join(record.Path, "integration-report.md")
	text := readOptional(reportPath)
	if strings.Contains(text, "Readiness: ready") {
		*checks = append(*checks, doctorCheck{Level: "ok", Message: "integration ready"})
		return
	}
	if strings.Contains(text, "Readiness: blocked") {
		*checks = append(*checks, doctorCheck{Level: "blocked", Message: "integration blocked", Next: "inspect " + reportPath})
		return
	}
	*checks = append(*checks, doctorCheck{Level: "warning", Message: "integration report missing", Next: "argora integrate " + record.ID})
}

func addDecisionChecks(checks *[]doctorCheck, record runpkg.Record) {
	pending, err := decisions.PendingList(record.Path)
	if err != nil {
		*checks = append(*checks, doctorCheck{Level: "warning", Message: "decisions unreadable: " + err.Error()})
		return
	}
	for _, item := range pending {
		level := "warning"
		if item.BlocksRun || item.ID == "final-submit" {
			level = "blocked"
		}
		*checks = append(*checks, doctorCheck{Level: level, Message: fmt.Sprintf("decision pending: %s", item.ID), Next: fmt.Sprintf("argora decisions show %s %s", record.ID, item.ID)})
	}
}

func addSubmitChecks(checks *[]doctorCheck, record runpkg.Record, branchPrefix string) {
	finalBranch := argoragit.FinalBranchName(branchPrefix, record.ID)
	if event, ok := latestEvent(record.Path, "submit_finished"); ok && event.Status == "completed" {
		*checks = append(*checks, doctorCheck{Level: "ok", Message: "submit completed: " + event.Message})
		return
	}
	if decision, _, err := decisions.LoadByID(record.Path, "final-submit"); err == nil {
		if decision.Status == decisions.StatusResolved && decision.ResolvedChoice == "submit" {
			*checks = append(*checks, doctorCheck{Level: "warning", Message: "final-submit approved but not submitted", Next: "argora submit " + record.ID})
		}
		return
	}
	if strings.TrimSpace(readOptional(filepath.Join(record.Path, "integration-report.md"))) != "" {
		*checks = append(*checks, doctorCheck{Level: "warning", Message: "final-submit decision missing", Next: "argora integrate " + record.ID})
	}
	_ = finalBranch
}

func printDoctorChecks(w io.Writer, scope string, checks []doctorCheck) {
	overall := "ok"
	for _, check := range checks {
		if check.Level == "blocked" {
			overall = "blocked"
			break
		}
		if check.Level == "warning" && overall == "ok" {
			overall = "warning"
		}
	}
	fmt.Fprintf(w, "scope: %s\n", scope)
	fmt.Fprintf(w, "overall: %s\n", overall)
	for _, check := range checks {
		fmt.Fprintf(w, "%s: %s\n", check.Level, check.Message)
		if strings.TrimSpace(check.Next) != "" {
			fmt.Fprintf(w, "next: %s\n", check.Next)
		}
	}
}

func writeSourceIdeaSummary(w io.Writer, record runpkg.Record) {
	source, err := runpkg.LoadSourceIdea(record)
	if err != nil {
		fmt.Fprintf(w, "source idea: unknown\n")
		return
	}
	if source.Type == "saved" {
		fmt.Fprintf(w, "source idea: saved id=%s revision=%s title=%s\n", source.IdeaID, source.Revision, source.Title)
		if source.IdeaPath != "" {
			fmt.Fprintf(w, "source idea path: %s\n", source.IdeaPath)
		}
		return
	}
	fmt.Fprintf(w, "source idea: inline\n")
}

func writeRunArtifactPaths(w io.Writer, record runpkg.Record) {
	fmt.Fprintf(w, "approved plan: %s\n", record.ApprovedPath)
	fmt.Fprintf(w, "task graph: %s\n", record.TaskGraphPath)
	fmt.Fprintf(w, "integration report: %s\n", filepath.Join(record.Path, "integration-report.md"))
	fmt.Fprintf(w, "final report: %s\n", filepath.Join(record.Path, "final-report.md"))
}

func writeIntegrationHistory(w io.Writer, record runpkg.Record) {
	reportPath := filepath.Join(record.Path, "integration-report.md")
	text := readOptional(reportPath)
	if strings.TrimSpace(text) == "" {
		fmt.Fprintf(w, "integration: missing\n")
		fmt.Fprintf(w, "integration report: %s\n", reportPath)
		return
	}
	fmt.Fprintf(w, "integration:\n")
	for _, prefix := range []string{"Readiness:", "Final branch:", "Final worktree:"} {
		if line := firstLineWithPrefix(text, prefix); line != "" {
			fmt.Fprintf(w, "- %s\n", line)
		}
	}
	fmt.Fprintf(w, "integration report: %s\n", reportPath)
}

func writeSubmitHistory(w io.Writer, record runpkg.Record) {
	if event, ok := latestEvent(record.Path, "submit_finished"); ok {
		fmt.Fprintf(w, "submit: %s %s\n", event.Status, event.Message)
		if event.Data != nil {
			if commit := event.Data["commit"]; commit != "" {
				fmt.Fprintf(w, "submit commit: %s\n", commit)
			}
		}
		return
	}
	fmt.Fprintf(w, "submit: not_submitted\n")
}

func loadSchedulerStatus(path string) (scheduler.Status, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return scheduler.Status{}, err
	}
	var status scheduler.Status
	if err := json.Unmarshal(data, &status); err != nil {
		return scheduler.Status{}, err
	}
	return status, nil
}

func latestEvent(runPath, eventType string) (trace.Event, bool) {
	data, err := os.ReadFile(trace.EventsPath(runPath))
	if err != nil {
		return trace.Event{}, false
	}
	var latest trace.Event
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		var event trace.Event
		if err := json.Unmarshal([]byte(line), &event); err != nil {
			continue
		}
		if event.Type == eventType {
			latest = event
		}
	}
	return latest, latest.Type != ""
}

func firstLineWithPrefix(text, prefix string) string {
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, prefix) {
			return line
		}
	}
	return ""
}

func currentProjectContext() (config.Config, config.Paths, registry.Project, error) {
	cfg, paths, err := config.LoadOrCreate()
	if err != nil {
		return config.Config{}, config.Paths{}, registry.Project{}, err
	}
	reg, err := registry.LoadOrCreate(paths.RegistryPath)
	if err != nil {
		return config.Config{}, config.Paths{}, registry.Project{}, err
	}
	entry, err := project.Current(reg)
	if err != nil {
		return config.Config{}, config.Paths{}, registry.Project{}, err
	}
	memoryPath := projectMemoryPath(paths, entry)
	if _, err := config.EnsureProjectConfig(memoryPath); err != nil {
		return config.Config{}, config.Paths{}, registry.Project{}, err
	}
	projectCfg, _, err := config.LoadProject(memoryPath, cfg)
	if err != nil {
		return config.Config{}, config.Paths{}, registry.Project{}, err
	}
	projectPaths, err := config.ResolveProjectPaths(projectCfg, entry.RepoPath)
	if err != nil {
		return config.Config{}, config.Paths{}, registry.Project{}, err
	}
	projectPaths.ProjectsDir = paths.ProjectsDir
	return projectCfg, projectPaths, entry, nil
}

func currentRunContext(runID string) (config.Config, config.Paths, registry.Project, runpkg.Record, error) {
	cfg, paths, entry, err := currentProjectContext()
	if err != nil {
		return config.Config{}, config.Paths{}, registry.Project{}, runpkg.Record{}, err
	}
	record, err := runpkg.Show(projectMemoryPath(paths, entry), runID)
	if err != nil {
		return config.Config{}, config.Paths{}, registry.Project{}, runpkg.Record{}, err
	}
	return cfg, paths, entry, record, nil
}

func projectMemoryPath(_ config.Paths, entry registry.Project) string {
	if strings.TrimSpace(entry.MemoryPath) != "" {
		return entry.MemoryPath
	}
	if strings.TrimSpace(entry.RepoPath) != "" {
		return filepath.Join(entry.RepoPath, ".argora")
	}
	return filepath.Join(".argora")
}

func workerConfig(cfg config.Config) agents.WorkerConfig {
	return agents.WorkerConfig{
		DefaultAgent: cfg.DefaultAgent,
		Codex: agents.CodexConfig{
			Enabled: cfg.Agents.Codex.Enabled,
			Binary:  cfg.Agents.Codex.Binary,
			Model:   cfg.Agents.Codex.Model,
		},
		Claude: agents.ClaudeConfig{
			Enabled:        cfg.Agents.Claude.Enabled,
			Binary:         cfg.Agents.Claude.Binary,
			Model:          cfg.Agents.Claude.Model,
			PermissionMode: cfg.Agents.Claude.PermissionMode,
		},
		Custom: agents.CustomConfig{
			Enabled: cfg.Agents.Custom.Enabled,
			Command: cfg.Agents.Custom.Command,
		},
	}
}

type traceInvocationInput struct {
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

func runAgentWithTrace(ctx context.Context, printer ui.Printer, record runpkg.Record, input traceInvocationInput) error {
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
	phase := input.Phase
	if phase == "" {
		phase = input.Role
	}
	progress := ui.NewProgress(printer.Stderr(), ui.ProgressOptions{
		Phase:         phase,
		RunID:         record.ID,
		Adapter:       input.Adapter,
		OutputPath:    input.OutputPath,
		EventsPath:    trace.EventsPath(record.Path),
		AgentLogsPath: trace.AgentLogsPath(record.Path),
	})
	progress.Start()
	_ = trace.AppendEvent(record.Path, trace.Event{
		Type:    input.EventStart,
		RunID:   record.ID,
		TaskID:  input.TaskID,
		Status:  "running",
		Message: input.OutputPath,
	})
	err := input.Run(ctx, processTrace)
	finished := time.Now()
	status, summary := trace.StatusAndSummary(err)
	progress.Done(status)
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
	_ = trace.AppendEvent(record.Path, trace.Event{
		Type:          input.EventEnd,
		RunID:         record.ID,
		TaskID:        input.TaskID,
		Status:        status,
		Message:       summary,
		ArtifactPaths: artifacts,
	})
	return err
}

func taskTimeout(cfg config.Config) time.Duration {
	if cfg.DefaultTaskTimeoutMinutes <= 0 {
		return 0
	}
	return time.Duration(cfg.DefaultTaskTimeoutMinutes) * time.Minute
}

func fileExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

func loadTestResult(path string) (tester.Result, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return tester.Result{}, fmt.Errorf("read test result: %w", err)
	}
	var result tester.Result
	if err := json.Unmarshal(data, &result); err != nil {
		return tester.Result{}, fmt.Errorf("parse test result: %w", err)
	}
	return result, nil
}

func readOptional(path string) string {
	data, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	return string(data)
}

func runStatusSnapshot(path string) string {
	data, err := os.ReadFile(path)
	if err != nil {
		return "run_status=waiting"
	}
	var status scheduler.Status
	if err := json.Unmarshal(data, &status); err != nil {
		return "run_status=unreadable"
	}
	counts := map[string]int{}
	for _, task := range status.Tasks {
		counts[task.Status]++
	}
	return fmt.Sprintf("run_status=%s pending=%d running=%d accepted=%d completed=%d failed=%d blocked=%d",
		status.Status,
		counts[scheduler.TaskPending],
		counts[scheduler.TaskRunning],
		counts[scheduler.TaskAccepted],
		counts[scheduler.TaskCompleted],
		counts[scheduler.TaskFailed],
		counts[scheduler.TaskBlocked],
	)
}

func latestTaskEventSnapshot(runPath, taskID string) string {
	data, err := os.ReadFile(trace.EventsPath(runPath))
	if err != nil {
		return "event=waiting"
	}
	var latest trace.Event
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		var event trace.Event
		if err := json.Unmarshal([]byte(line), &event); err != nil {
			continue
		}
		if event.TaskID == taskID {
			latest = event
		}
	}
	if latest.Type == "" {
		return "event=waiting"
	}
	if latest.Status != "" {
		return fmt.Sprintf("event=%s status=%s", latest.Type, latest.Status)
	}
	return fmt.Sprintf("event=%s", latest.Type)
}

func writePendingDecisions(w io.Writer, pending []decisions.Pending) {
	if len(pending) == 0 {
		return
	}
	fmt.Fprintf(w, "pending decisions:\n")
	for _, item := range pending {
		fmt.Fprintf(w, "- %s type=%s blocks_run=%t recommended=%s reason=%s\n", item.ID, item.Type, item.BlocksRun, emptyDash(item.RecommendedChoice), item.Reason)
	}
}

func writeOwnerRecommendation(w io.Writer, runtime runsummary.Runtime) {
	if strings.TrimSpace(runtime.OwnerNextAction) == "" {
		return
	}
	fmt.Fprintf(w, "next owner action: %s\n", runtime.OwnerNextAction)
	if runtime.OwnerActionLabel != "" {
		fmt.Fprintf(w, "next owner label: %s\n", runtime.OwnerActionLabel)
	}
	if runtime.OwnerActionReason != "" {
		fmt.Fprintf(w, "next owner reason: %s\n", runtime.OwnerActionReason)
	}
	if runtime.RecommendedChoice != "" {
		fmt.Fprintf(w, "recommended choice: %s\n", runtime.RecommendedChoice)
	}
	if len(runtime.AllowedActions) > 0 {
		fmt.Fprintf(w, "allowed owner actions: %s\n", strings.Join(runtime.AllowedActions, ","))
	}
	if len(runtime.EvidenceLinks) > 0 {
		keys := make([]string, 0, len(runtime.EvidenceLinks))
		for key := range runtime.EvidenceLinks {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		for _, key := range keys {
			fmt.Fprintf(w, "evidence %s: %s\n", key, runtime.EvidenceLinks[key])
		}
	}
}

func ensureDecision(runPath string, decision decisions.Decision) (string, bool, error) {
	_, path, err := decisions.LoadByID(runPath, decision.ID)
	if err == nil {
		return path, false, nil
	}
	if !os.IsNotExist(err) {
		return "", false, err
	}
	_, path, err = decisions.Request(runPath, decision, time.Now())
	return path, true, err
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

func finalSubmitDecision(record runpkg.Record, result integrator.Result) decisions.Decision {
	return decisions.Decision{
		ID:                "final-submit",
		Type:              decisions.TypeFinalSubmit,
		Title:             "Submit final integration result",
		Reason:            "Integration is ready. The owner should decide whether to merge the final branch into the project main line.",
		RecommendedChoice: "review",
		Confidence:        0.85,
		Choices: []decisions.Choice{
			{ID: "submit", Label: "Submit", Description: "Approve the final branch for a later explicit merge/submit step."},
			{ID: "review", Label: "Review", Description: "Keep the final worktree available for owner inspection."},
			{ID: "reject", Label: "Reject", Description: "Do not submit this final result."},
		},
		Impact: fmt.Sprintf("Final branch %s is ready at %s. Argora will not merge main automatically.", result.FinalBranch, emptyDash(result.FinalWorktree)),
		ImpactByChoice: map[string]string{
			"submit": "Allows a later explicit argora submit to merge the final branch after safety checks pass.",
			"review": "Keeps final artifacts available for owner inspection without merging.",
			"reject": "Prevents submit for this final result.",
		},
		EvidenceArtifacts:   []string{result.Path, result.FinalWorktree},
		AfterChoiceBehavior: "submit enables argora submit; review keeps the run waiting; reject blocks submit",
		CreatedBy:           "integrator-agent",
		Phase:               "integrate",
		BlocksRun:           false,
	}
}

func validateSubmitReady(ctx context.Context, record runpkg.Record, project registry.Project, branchPrefix string) error {
	statusPath := filepath.Join(record.Path, "run-status.json")
	statusData, err := os.ReadFile(statusPath)
	if err != nil {
		return fmt.Errorf("read run status: %w", err)
	}
	var status scheduler.Status
	if err := json.Unmarshal(statusData, &status); err != nil {
		return fmt.Errorf("parse run status: %w", err)
	}
	if status.Status != scheduler.RunCompleted {
		return fmt.Errorf("run %q is %s, not completed", record.ID, status.Status)
	}
	reportData, err := os.ReadFile(filepath.Join(record.Path, "integration-report.md"))
	if err != nil {
		return fmt.Errorf("read integration report: %w", err)
	}
	if !strings.Contains(string(reportData), "Readiness: ready") {
		return fmt.Errorf("integration is not ready")
	}
	finalBranch := argoragit.FinalBranchName(branchPrefix, record.ID)
	exists, err := argoragit.BranchExists(ctx, project.RepoPath, finalBranch)
	if err != nil {
		return err
	}
	if !exists {
		return fmt.Errorf("final branch %q does not exist", finalBranch)
	}
	decision, _, err := decisions.LoadByID(record.Path, "final-submit")
	if err != nil {
		return fmt.Errorf("final-submit decision is required before submit: %w", err)
	}
	if decision.Status != decisions.StatusResolved || decision.ResolvedChoice != "submit" {
		return fmt.Errorf("final-submit decision must be resolved with choice submit; status=%s choice=%s", decision.Status, emptyDash(decision.ResolvedChoice))
	}
	return nil
}

func refreshRunStatusDecisions(runPath string) {
	statusPath := filepath.Join(runPath, "run-status.json")
	data, err := os.ReadFile(statusPath)
	if err != nil {
		return
	}
	var status scheduler.Status
	if err := json.Unmarshal(data, &status); err != nil {
		return
	}
	pending, err := decisions.PendingList(runPath)
	if err != nil {
		return
	}
	status.PendingDecisions = pending
	_ = scheduler.WriteStatus(statusPath, status)
}

func writeDecisionRunStatus(record runpkg.Record, graph taskgraph.Graph) {
	pending, err := decisions.PendingList(record.Path)
	if err != nil {
		return
	}
	status := scheduler.Status{
		RunID:            record.ID,
		Status:           scheduler.RunNeedsHumanDecision,
		Phase:            scheduler.RunNeedsHumanDecision,
		LastEventAt:      time.Now().Format(time.RFC3339Nano),
		PendingDecisions: pending,
	}
	for _, task := range graph.Tasks {
		status.Tasks = append(status.Tasks, scheduler.TaskStatus{
			ID:     task.ID,
			Status: scheduler.TaskPending,
			Phase:  "queued",
		})
	}
	_ = scheduler.WriteStatus(filepath.Join(record.Path, "run-status.json"), status)
}

func emptyDash(value string) string {
	if strings.TrimSpace(value) == "" {
		return "-"
	}
	return strings.TrimSpace(value)
}

func formatTokenTotal(usage trace.TokenUsageSummary) string {
	total := usage.TotalTokens
	switch {
	case total >= 1_000_000:
		return fmt.Sprintf("tokens: %.1fm", float64(total)/1_000_000)
	case total >= 1_000:
		return fmt.Sprintf("tokens: %.1fk", float64(total)/1_000)
	default:
		return fmt.Sprintf("tokens: %d", total)
	}
}

func newProjectsCurrentCommand(printer ui.Printer) *cobra.Command {
	return &cobra.Command{
		Use:   "current",
		Short: "Print the project registered for the current repository.",
		RunE: func(cmd *cobra.Command, args []string) error {
			_, paths, err := config.LoadOrCreate()
			if err != nil {
				return err
			}
			reg, err := registry.LoadOrCreate(paths.RegistryPath)
			if err != nil {
				return err
			}
			entry, err := project.Current(reg)
			if err != nil {
				return err
			}
			fmt.Fprintf(printer.Stdout(), "%s\t%s\t%s\t%s\n", entry.ID, entry.Name, entry.RepoPath, entry.MemoryPath)
			return nil
		},
	}
}

func newProjectsRemoveCommand(printer ui.Printer) *cobra.Command {
	return &cobra.Command{
		Use:   "remove <project-id>",
		Short: "Remove a project from the registry without deleting files.",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			_, paths, err := config.LoadOrCreate()
			if err != nil {
				return err
			}
			reg, err := registry.LoadOrCreate(paths.RegistryPath)
			if err != nil {
				return err
			}
			if !reg.Remove(args[0]) {
				return fmt.Errorf("project %q is not registered", args[0])
			}
			if err := reg.Save(paths.RegistryPath); err != nil {
				return err
			}
			printer.Success("removed project %q from registry", args[0])
			return nil
		},
	}
}
