package cli

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"argora/internal/project"
	"argora/internal/registry"
	"argora/internal/workqueue"
)

func TestInitCreatesProjectFiles(t *testing.T) {
	repo := makeRealRepo(t)
	home := t.TempDir()

	stdout, stderr, err := runCLI(t, repo, home, "init")
	if err != nil {
		t.Fatalf("init failed: %v\nstdout:%s\nstderr:%s", err, stdout, stderr)
	}
	if !strings.Contains(stdout, `initialized project "`) {
		t.Fatalf("stdout missing success message: %s", stdout)
	}

	file, err := project.ReadFile(project.ProjectFilePath(repo))
	if err != nil {
		t.Fatal(err)
	}
	if file.ProjectID != filepath.Base(repo) && file.ProjectID != "repo" {
		t.Fatalf("project id = %q", file.ProjectID)
	}

	assertExists(t, filepath.Join(home, "config.toml"))
	assertExists(t, filepath.Join(home, "registry.json"))
	assertExists(t, filepath.Join(repo, ".argora", "config.toml"))
	assertExists(t, filepath.Join(repo, ".argora", "overview.md"))
	assertExists(t, filepath.Join(repo, ".argora", "memory", "pending-updates.md"))
	assertExists(t, filepath.Join(repo, ".argora", "roles", "planner.md"))
	assertExists(t, filepath.Join(repo, ".argora", "roles", "worker.md"))
	assertExists(t, filepath.Join(repo, ".argora", "roles", "reviewer.md"))
}

func TestInitCreatesGitRepoWhenMissing(t *testing.T) {
	repo := t.TempDir()
	home := t.TempDir()

	stdout, stderr, err := runCLI(t, repo, home, "init", "demo-app")
	if err != nil {
		t.Fatalf("init failed: %v\nstdout:%s\nstderr:%s", err, stdout, stderr)
	}
	if !strings.Contains(stdout, `initialized project "demo-app"`) {
		t.Fatalf("stdout missing project id: %s", stdout)
	}
	if !strings.Contains(stdout, `user.name="argora"`) || !strings.Contains(stdout, `user.email="argora@sszgr.com"`) {
		t.Fatalf("stdout missing git initialization details: %s", stdout)
	}

	file, err := project.ReadFile(project.ProjectFilePath(repo))
	if err != nil {
		t.Fatal(err)
	}
	if file.ProjectID != "demo-app" {
		t.Fatalf("project id = %q", file.ProjectID)
	}
	if got := strings.TrimSpace(gitOutput(t, repo, "config", "--get", "user.name")); got != "argora" {
		t.Fatalf("git user.name = %q", got)
	}
	if got := strings.TrimSpace(gitOutput(t, repo, "config", "--get", "user.email")); got != "argora@sszgr.com" {
		t.Fatalf("git user.email = %q", got)
	}
	assertExists(t, filepath.Join(repo, ".git"))
	assertExists(t, filepath.Join(repo, ".argora", "config.toml"))
}

func TestVersionCommandPrintsBuildMetadata(t *testing.T) {
	repo := makeRepo(t)
	home := t.TempDir()

	stdout, stderr, err := runCLI(t, repo, home, "version")
	if err != nil {
		t.Fatalf("version failed: %v\nstdout:%s\nstderr:%s", err, stdout, stderr)
	}
	for _, want := range []string{"version: dev", "commit: unknown", "build_time: unknown"} {
		if !strings.Contains(stdout, want) {
			t.Fatalf("version output missing %q:\n%s", want, stdout)
		}
	}
	if strings.TrimSpace(stderr) != "" {
		t.Fatalf("version should not write stderr: %s", stderr)
	}
}

func TestRootHelpListsCoreV1Commands(t *testing.T) {
	repo := makeRepo(t)
	home := t.TempDir()

	stdout, stderr, err := runCLI(t, repo, home, "--help")
	if err != nil {
		t.Fatalf("help failed: %v\nstdout:%s\nstderr:%s", err, stdout, stderr)
	}
	for _, want := range []string{"ideas", "propose", "auto", "plan", "run", "integrate", "submit", "status", "history", "doctor", "decisions", "context", "validation", "web", "version"} {
		if !strings.Contains(stdout, want) {
			t.Fatalf("help output missing %q:\n%s", want, stdout)
		}
	}
	if strings.TrimSpace(stderr) != "" {
		t.Fatalf("help should not write stderr: %s", stderr)
	}
}

func TestValidationLintCommand(t *testing.T) {
	repo := makeRepo(t)
	home := t.TempDir()
	stdout, stderr, err := runCLI(t, repo, home, "validation", "lint", "go test ./...")
	if err != nil {
		t.Fatalf("validation lint failed: %v\nstdout:%s\nstderr:%s", err, stdout, stderr)
	}
	if !strings.Contains(stdout, "ok\tgo test ./...") || !strings.Contains(stdout, "shell=default_shell") {
		t.Fatalf("unexpected lint output:\n%s", stdout)
	}
	stdout, _, err = runCLI(t, repo, home, "validation", "lint", "git reset --hard HEAD")
	if err == nil || !strings.Contains(err.Error(), "validation command lint found errors") {
		t.Fatalf("expected lint error, got %v\nstdout:%s", err, stdout)
	}
	if !strings.Contains(stdout, "dangerous_fragment") {
		t.Fatalf("expected dangerous lint code:\n%s", stdout)
	}
}

func TestPRDCommandLifecycleAndPlanGate(t *testing.T) {
	repo := makeRepo(t)
	home := t.TempDir()
	runID := createRunWithFakeProposal(t, repo, home)
	if _, _, err := runCLI(t, repo, home, "approve", runID, "--proposal", "A"); err != nil {
		t.Fatal(err)
	}

	_, _, err := runCLI(t, repo, home, "plan", runID)
	if err == nil || !strings.Contains(err.Error(), "approved-prd.md is missing") {
		t.Fatalf("expected approved PRD gate, got %v", err)
	}
	stdout, stderr, err := runCLI(t, repo, home, "plan", runID, "--from-approved-plan")
	if err != nil {
		t.Fatalf("compat plan failed: %v\nstdout:%s\nstderr:%s", err, stdout, stderr)
	}
	assertExists(t, filepath.Join(repo, ".argora", "runs", runID, "task-graph.json"))

	stdout, stderr, err = runCLI(t, repo, home, "prd", "generate", runID)
	if err != nil {
		t.Fatalf("prd generate failed: %v\nstdout:%s\nstderr:%s", err, stdout, stderr)
	}
	if !strings.Contains(stdout, "generated PRD") || !strings.Contains(stdout, "revision: 001") {
		t.Fatalf("unexpected PRD generate stdout:\n%s", stdout)
	}
	runDir := filepath.Join(repo, ".argora", "runs", runID)
	assertFileContains(t, filepath.Join(runDir, "prd.md"), "Problem Statement")
	assertFileContains(t, filepath.Join(runDir, "prd", "metadata.json"), `"source_proposal_id": "proposal-a"`)
	assertGlobContains(t, filepath.Join(runDir, "agent-logs", "*.json"), `"role": "product"`)

	stdout, stderr, err = runCLI(t, repo, home, "prd", "show", runID)
	if err != nil {
		t.Fatalf("prd show failed: %v\nstdout:%s\nstderr:%s", err, stdout, stderr)
	}
	if !strings.Contains(stdout, "current_revision: 001") || !strings.Contains(stdout, "Problem Statement") {
		t.Fatalf("unexpected PRD show stdout:\n%s", stdout)
	}

	revisionSource := filepath.Join(t.TempDir(), "prd.md")
	if err := os.WriteFile(revisionSource, []byte("# PRD\n\nRevision from file.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	stdout, stderr, err = runCLI(t, repo, home, "prd", "revise", runID, "--file", revisionSource)
	if err != nil {
		t.Fatalf("prd revise failed: %v\nstdout:%s\nstderr:%s", err, stdout, stderr)
	}
	if !strings.Contains(stdout, "revision: 002") {
		t.Fatalf("unexpected PRD revise stdout:\n%s", stdout)
	}

	stdout, stderr, err = runCLI(t, repo, home, "prd", "approve", runID, "--revision", "002")
	if err != nil {
		t.Fatalf("prd approve failed: %v\nstdout:%s\nstderr:%s", err, stdout, stderr)
	}
	if !strings.Contains(stdout, "approved PRD") || !strings.Contains(stdout, "revision: 002") {
		t.Fatalf("unexpected PRD approve stdout:\n%s", stdout)
	}
	assertFileContains(t, filepath.Join(runDir, "approved-prd.md"), "Revision from file")
}

func TestContextShowPrintsLayeredContext(t *testing.T) {
	repo := makeRealRepo(t)
	home := t.TempDir()
	if _, _, err := runCLI(t, repo, home, "init"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "AGENTS.md"), []byte("# Agent Guide\n\nKeep context visible."), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, ".argora", "roles", "frontend.md"), []byte("# Frontend\n\nKeep UI grounded in the PRD."), 0o644); err != nil {
		t.Fatal(err)
	}

	stdout, stderr, err := runCLI(t, repo, home, "context", "show", "--role", "worker")
	if err != nil {
		t.Fatalf("context show failed: %v\nstdout:%s\nstderr:%s", err, stdout, stderr)
	}
	for _, want := range []string{"Argora context", "Global Argora Memory", "Repository Agent Guides", "Project Memory", "Role Memory: worker", "Keep context visible"} {
		if !strings.Contains(stdout, want) {
			t.Fatalf("context output missing %q:\n%s", want, stdout)
		}
	}

	stdout, stderr, err = runCLI(t, repo, home, "context", "show", "--role", "frontend")
	if err != nil {
		t.Fatalf("frontend context show failed: %v\nstdout:%s\nstderr:%s", err, stdout, stderr)
	}
	for _, want := range []string{"Role Memory: frontend", "Keep UI grounded in the PRD"} {
		if !strings.Contains(stdout, want) {
			t.Fatalf("frontend context output missing %q:\n%s", want, stdout)
		}
	}

	_, _, err = runCLI(t, repo, home, "context", "show", "--role", "unknown")
	if err == nil || !strings.Contains(err.Error(), "invalid role") {
		t.Fatalf("expected invalid role error, got %v", err)
	}
}

func TestWebHelp(t *testing.T) {
	repo := makeRepo(t)
	home := t.TempDir()

	stdout, stderr, err := runCLI(t, repo, home, "web", "--help")
	if err != nil {
		t.Fatalf("web help failed: %v\nstdout:%s\nstderr:%s", err, stdout, stderr)
	}
	for _, want := range []string{"Start the local Argora owner dashboard and control surface", "--addr"} {
		if !strings.Contains(stdout, want) {
			t.Fatalf("web help output missing %q:\n%s", want, stdout)
		}
	}
	if strings.TrimSpace(stderr) != "" {
		t.Fatalf("web help should not write stderr: %s", stderr)
	}
}

func TestInitExternalOnly(t *testing.T) {
	repo := makeRepo(t)
	home := t.TempDir()

	if _, _, err := runCLI(t, repo, home, "init", "--external-only", "--project-id", "argora", "--name", "Argora"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(project.ProjectFilePath(repo)); !os.IsNotExist(err) {
		t.Fatalf("project file exists or stat failed: %v", err)
	}
	assertExists(t, filepath.Join(repo, ".argora", "overview.md"))
}

func TestProjectsCurrentFromSubdirectory(t *testing.T) {
	repo := makeRepo(t)
	home := t.TempDir()

	if _, _, err := runCLI(t, repo, home, "init", "--project-id", "argora", "--name", "Argora"); err != nil {
		t.Fatal(err)
	}
	sub := filepath.Join(repo, "nested", "dir")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}

	stdout, stderr, err := runCLI(t, sub, home, "projects", "current")
	if err != nil {
		t.Fatalf("projects current failed: %v\nstdout:%s\nstderr:%s", err, stdout, stderr)
	}
	if !strings.Contains(stdout, "argora\tArgora") {
		t.Fatalf("unexpected stdout: %s", stdout)
	}
}

func TestProjectsRemoveOnlyRemovesRegistryEntry(t *testing.T) {
	repo := makeRepo(t)
	home := t.TempDir()

	if _, _, err := runCLI(t, repo, home, "init", "--project-id", "argora"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := runCLI(t, repo, home, "projects", "remove", "argora"); err != nil {
		t.Fatal(err)
	}

	assertExists(t, filepath.Join(repo, ".argora", "overview.md"))
	data, err := os.ReadFile(filepath.Join(home, "registry.json"))
	if err != nil {
		t.Fatal(err)
	}
	var reg registry.Registry
	if err := json.Unmarshal(data, &reg); err != nil {
		t.Fatal(err)
	}
	if len(reg.Projects) != 0 {
		t.Fatalf("projects = %d, want 0", len(reg.Projects))
	}
}

func TestProposeCreatesRunWithFakeCodex(t *testing.T) {
	repo := makeRepo(t)
	home := t.TempDir()

	if _, _, err := runCLI(t, repo, home, "init", "--project-id", "argora", "--name", "Argora"); err != nil {
		t.Fatal(err)
	}
	writeFakeCodexConfig(t, home, false)

	stdout, stderr, err := runCLI(t, repo, home, "propose", "--skip-intake", "add user invites")
	if err != nil {
		t.Fatalf("propose failed: %v\nstdout:%s\nstderr:%s", err, stdout, stderr)
	}
	if !strings.Contains(stdout, "generated proposals") {
		t.Fatalf("stdout missing proposal generation: %s", stdout)
	}
	runsDir := filepath.Join(repo, ".argora", "runs")
	entries, err := os.ReadDir(runsDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 {
		t.Fatalf("runs = %d, want 1", len(entries))
	}
	runDir := filepath.Join(runsDir, entries[0].Name())
	assertExists(t, filepath.Join(runDir, "idea.md"))
	assertExists(t, filepath.Join(runDir, "proposals.md"))
	assertExists(t, filepath.Join(runDir, "proposals", "proposal-a", "proposal.md"))
}

func TestProposeDefaultsToIdeaIntake(t *testing.T) {
	repo := makeRepo(t)
	home := t.TempDir()

	if _, _, err := runCLI(t, repo, home, "init", "--project-id", "argora", "--name", "Argora"); err != nil {
		t.Fatal(err)
	}
	writeFakeCodexConfigModel(t, home, "intake")

	stdout, stderr, err := runCLI(t, repo, home, "propose", "add user invites")
	if err != nil {
		t.Fatalf("propose failed: %v\nstdout:%s\nstderr:%s", err, stdout, stderr)
	}
	if !strings.Contains(stdout, "intake:") || !strings.Contains(stdout, "argora intake show") {
		t.Fatalf("stdout missing intake next step: %s", stdout)
	}
	runID := latestRunID(t, filepath.Join(repo, ".argora", "runs"))
	runDir := filepath.Join(repo, ".argora", "runs", runID)
	assertExists(t, filepath.Join(runDir, "intake.json"))
	assertFileContains(t, filepath.Join(runDir, "intake.json"), `"status": "draft"`)
	if _, err := os.Stat(filepath.Join(runDir, "proposals.md")); err == nil {
		t.Fatalf("default propose should wait before proposals")
	}
}

func TestAutoRunsProposalPlanApprovalAndExecution(t *testing.T) {
	repo := makeRealRepo(t)
	home := t.TempDir()

	if _, _, err := runCLI(t, repo, home, "init", "--project-id", "argora", "--name", "Argora"); err != nil {
		t.Fatal(err)
	}
	writeFakeCodexConfig(t, home, false)

	stdout, stderr, err := runCLI(t, repo, home, "auto", "add user invites")
	if err != nil {
		runID := latestRunID(t, filepath.Join(repo, ".argora", "runs"))
		status := readFileIfExists(filepath.Join(repo, ".argora", "runs", runID, "run-status.json"))
		events := readFileIfExists(filepath.Join(repo, ".argora", "runs", runID, "events.ndjson"))
		schedulerError := readFileIfExists(filepath.Join(repo, ".argora", "runs", runID, "logs", "task-001", "001", "scheduler-error.log"))
		t.Fatalf("auto failed: %v\nscheduler-error:%s\nstatus:%s\nevents:%s\nstdout:%s\nstderr:%s", err, schedulerError, status, events, stdout, stderr)
	}
	if !strings.Contains(stdout, "auto-selected proposal") || !strings.Contains(stdout, "completed run") {
		t.Fatalf("unexpected auto stdout:\n%s", stdout)
	}
	runID := latestRunID(t, filepath.Join(repo, ".argora", "runs"))
	runDir := filepath.Join(repo, ".argora", "runs", runID)
	assertExists(t, filepath.Join(runDir, "approved-plan.md"))
	assertExists(t, filepath.Join(runDir, "task-graph.json"))
	assertExists(t, filepath.Join(runDir, "tasks-approved.json"))
	assertFileContains(t, filepath.Join(runDir, "run-status.json"), `"status": "completed"`)
	assertFileContains(t, filepath.Join(runDir, "events.ndjson"), "proposal_auto_selected")
	assertFileContains(t, filepath.Join(runDir, "events.ndjson"), "agent_process_finished")
	assertFileContains(t, filepath.Join(runDir, "events.ndjson"), "worker_finished")
	assertFileContains(t, filepath.Join(runDir, "results", "task-001-result.md"), "worker completed")
	assertFileContains(t, filepath.Join(runDir, "tests", "task-001-test.json"), `"status": "pass"`)
	assertFileContains(t, filepath.Join(runDir, "reviews", "task-001-review.json"), `"verdict": "pass"`)
	assertGlobCountAtLeast(t, filepath.Join(runDir, "agent-logs", "*.json"), 4)
	assertGlobContains(t, filepath.Join(runDir, "agent-logs", "*.json"), `"adapter": "codex"`)
	assertGlobContains(t, filepath.Join(runDir, "agent-logs", "*.json"), `"stdout_log_path"`)
	assertGlobContains(t, filepath.Join(runDir, "agent-logs", "*.json"), `"stderr_log_path"`)
	assertFileContains(t, filepath.Join(runDir, "run-status.json"), `"worktree"`)
}

func TestAutoRejectsRepositoryWithoutCommitsBeforePlanning(t *testing.T) {
	repo := t.TempDir()
	runCmd(t, repo, "git", "init")
	runCmd(t, repo, "git", "config", "user.email", "test@example.com")
	runCmd(t, repo, "git", "config", "user.name", "Test User")
	home := t.TempDir()
	if _, _, err := runCLI(t, repo, home, "init"); err != nil {
		t.Fatal(err)
	}
	writeFakeCodexConfig(t, home, false)

	stdout, stderr, err := runCLI(t, repo, home, "auto", "create a html game")
	if err == nil || !strings.Contains(err.Error(), "repository has no commits") {
		t.Fatalf("expected no commits error, got %v\nstdout:%s\nstderr:%s", err, stdout, stderr)
	}
	if strings.Contains(stderr, "progress: phase=proposals") {
		t.Fatalf("auto should fail before proposal generation in empty repo:\n%s", stderr)
	}
	if entries, readErr := os.ReadDir(filepath.Join(repo, ".argora", "runs")); readErr == nil && len(entries) != 0 {
		t.Fatalf("auto should not create run artifacts for empty repo, got %d", len(entries))
	}
}

func TestProposeCanUseClaudeAdapter(t *testing.T) {
	repo := makeRepo(t)
	home := t.TempDir()

	if _, _, err := runCLI(t, repo, home, "init", "--project-id", "argora", "--name", "Argora"); err != nil {
		t.Fatal(err)
	}
	writeFakeClaudeConfig(t, home)

	stdout, stderr, err := runCLI(t, repo, home, "propose", "--skip-intake", "add user invites")
	if err != nil {
		t.Fatalf("propose failed: %v\nstdout:%s\nstderr:%s", err, stdout, stderr)
	}
	if !strings.Contains(stderr, "adapter=claude") {
		t.Fatalf("stderr missing claude adapter progress: %s", stderr)
	}
	runsDir := filepath.Join(repo, ".argora", "runs")
	entries, err := os.ReadDir(runsDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 {
		t.Fatalf("runs = %d, want 1", len(entries))
	}
	assertGlobContains(t, filepath.Join(runsDir, entries[0].Name(), "agent-logs", "*.json"), `"adapter": "claude"`)
}

func TestProjectConfigOverridesGlobalAgent(t *testing.T) {
	repo := makeRepo(t)
	home := t.TempDir()

	if _, _, err := runCLI(t, repo, home, "init", "--project-id", "argora", "--name", "Argora"); err != nil {
		t.Fatal(err)
	}
	writeFakeCodexConfig(t, home, false)
	t.Setenv("ARGORA_FAKE_CODEX_CLI", "0")
	t.Setenv("ARGORA_FAKE_CLAUDE_CLI", "1")
	projectConfig := fmt.Sprintf(`default_agent = "claude"

[agents.claude]
enabled = true
binary = %q
model = "sonnet"
permission_mode = "plan"
`, os.Args[0])
	if err := os.WriteFile(filepath.Join(repo, ".argora", "config.toml"), []byte(projectConfig), 0o644); err != nil {
		t.Fatal(err)
	}

	_, stderr, err := runCLI(t, repo, home, "propose", "--skip-intake", "add user invites")
	if err != nil {
		t.Fatalf("propose failed: %v\nstderr:%s", err, stderr)
	}
	if !strings.Contains(stderr, "adapter=claude") {
		t.Fatalf("stderr missing project-local claude adapter progress: %s", stderr)
	}
}

func TestIdeasWorkspaceCreateReviseAndPropose(t *testing.T) {
	repo := makeRepo(t)
	home := t.TempDir()
	if _, _, err := runCLI(t, repo, home, "init", "--project-id", "argora", "--name", "Argora"); err != nil {
		t.Fatal(err)
	}

	longIdea := "这是一个很长的想法，可能还在反复构思，并且不应该直接进入 run 文件夹名称。"
	stdout, stderr, err := runCLI(t, repo, home, "ideas", "create", longIdea, "--title", "Todo concept")
	if err != nil {
		t.Fatalf("ideas create failed: %v\nstdout:%s\nstderr:%s", err, stdout, stderr)
	}
	if !strings.Contains(stdout, "created idea") || !strings.Contains(stdout, "workspace:") {
		t.Fatalf("unexpected create stdout: %s", stdout)
	}
	listOut, _, err := runCLI(t, repo, home, "ideas", "list")
	if err != nil {
		t.Fatal(err)
	}
	fields := strings.Fields(listOut)
	if len(fields) == 0 || !strings.HasPrefix(fields[0], "idea-") {
		t.Fatalf("unexpected ideas list: %s", listOut)
	}
	ideaID := fields[0]
	showOut, _, err := runCLI(t, repo, home, "ideas", "show", ideaID)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(showOut, longIdea) || !strings.Contains(showOut, "revision: 001") {
		t.Fatalf("unexpected idea show: %s", showOut)
	}
	reviseOut, _, err := runCLI(t, repo, home, "ideas", "revise", ideaID, "最终形成的想法：实现一个简单 todo 应用。")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(reviseOut, "revision: 002") {
		t.Fatalf("unexpected revise stdout: %s", reviseOut)
	}
	assertExists(t, filepath.Join(repo, ".argora", "ideas", ideaID, "revisions", "002.md"))

	writeFakeCodexConfig(t, home, false)
	proposeOut, proposeErr, err := runCLI(t, repo, home, "ideas", "propose", "--skip-intake", ideaID)
	if err != nil {
		t.Fatalf("ideas propose failed: %v\nstdout:%s\nstderr:%s", err, proposeOut, proposeErr)
	}
	if !strings.Contains(proposeOut, "source idea: "+ideaID) || !strings.Contains(proposeOut, "generated proposals") {
		t.Fatalf("unexpected ideas propose stdout: %s", proposeOut)
	}
	runsDir := filepath.Join(repo, ".argora", "runs")
	entries, err := os.ReadDir(runsDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || !strings.Contains(entries[0].Name(), "-run") || strings.Contains(entries[0].Name(), "todo") {
		t.Fatalf("run folder should be stable and idea-independent: %v", entries)
	}
	assertFileContains(t, filepath.Join(runsDir, entries[0].Name(), "source-idea.json"), `"idea_id": "`+ideaID+`"`)
}

func TestProposalWorkspaceReviseAndApprove(t *testing.T) {
	repo := makeRepo(t)
	home := t.TempDir()
	runID := createRunWithFakeProposal(t, repo, home)
	revisionSource := filepath.Join(t.TempDir(), "proposal.md")
	if err := os.WriteFile(revisionSource, []byte("## Proposal A: Revised\n\nRevised plan body.\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	stdout, stderr, err := runCLI(t, repo, home, "proposals", "revise", runID, "proposal-a", "--file", revisionSource)
	if err != nil {
		t.Fatalf("revise failed: %v\nstdout:%s\nstderr:%s", err, stdout, stderr)
	}
	if !strings.Contains(stdout, "revision: 002") {
		t.Fatalf("unexpected revise stdout: %s", stdout)
	}
	stdout, stderr, err = runCLI(t, repo, home, "proposals", "approve", runID, "proposal-a", "--revision", "002")
	if err != nil {
		t.Fatalf("approve proposal failed: %v\nstdout:%s\nstderr:%s", err, stdout, stderr)
	}
	assertFileContains(t, filepath.Join(repo, ".argora", "runs", runID, "approved-plan.md"), "Revised plan body")
	writeFakeCodexConfigModel(t, home, "review-pass")
	stdout, stderr, err = runCLI(t, repo, home, "proposals", "review", runID, "proposal-a")
	if err != nil {
		t.Fatalf("review proposal failed: %v\nstdout:%s\nstderr:%s", err, stdout, stderr)
	}
	matches, _ := filepath.Glob(filepath.Join(repo, ".argora", "runs", runID, "proposals", "proposal-a", "reviews", "*.json"))
	if len(matches) == 0 {
		t.Fatalf("expected proposal review json")
	}
}

func TestProposalReviewRejectsInvalidJSON(t *testing.T) {
	repo := makeRepo(t)
	home := t.TempDir()
	runID := createRunWithFakeProposal(t, repo, home)
	writeFakeCodexConfigModel(t, home, "invalid-proposal-review-json")

	_, _, err := runCLI(t, repo, home, "proposals", "review", runID, "proposal-a")
	if err == nil || !strings.Contains(err.Error(), "proposal review") {
		t.Fatalf("expected invalid proposal review error, got %v", err)
	}
}

func TestProposeFailsWhenProjectNotRegistered(t *testing.T) {
	repo := makeRepo(t)
	home := t.TempDir()

	stdout, stderr, err := runCLI(t, repo, home, "propose", "add user invites")
	if err == nil {
		t.Fatalf("expected error\nstdout:%s\nstderr:%s", stdout, stderr)
	}
	if !strings.Contains(err.Error(), "not registered") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestProposeKeepsIdeaWhenCodexFails(t *testing.T) {
	repo := makeRepo(t)
	home := t.TempDir()

	if _, _, err := runCLI(t, repo, home, "init", "--project-id", "argora"); err != nil {
		t.Fatal(err)
	}
	writeFakeCodexConfig(t, home, true)

	_, _, err := runCLI(t, repo, home, "propose", "add user invites")
	if err == nil {
		t.Fatalf("expected propose error")
	}
	runsDir := filepath.Join(repo, ".argora", "runs")
	entries, readErr := os.ReadDir(runsDir)
	if readErr != nil {
		t.Fatal(readErr)
	}
	if len(entries) != 1 {
		t.Fatalf("runs = %d, want 1", len(entries))
	}
	assertExists(t, filepath.Join(runsDir, entries[0].Name(), "idea.md"))
	if _, statErr := os.Stat(filepath.Join(runsDir, entries[0].Name(), "proposals.md")); !os.IsNotExist(statErr) {
		t.Fatalf("proposals.md should not exist after failed codex: %v", statErr)
	}
}

func TestRunsListAndShowFromSubdirectory(t *testing.T) {
	repo := makeRepo(t)
	home := t.TempDir()

	if _, _, err := runCLI(t, repo, home, "init", "--project-id", "argora"); err != nil {
		t.Fatal(err)
	}
	writeFakeCodexConfig(t, home, false)
	if _, _, err := runCLI(t, repo, home, "propose", "--skip-intake", "add user invites"); err != nil {
		t.Fatal(err)
	}
	sub := filepath.Join(repo, "nested")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}

	listOut, listErrOut, err := runCLI(t, sub, home, "runs", "list")
	if err != nil {
		t.Fatalf("runs list failed: %v\nstdout:%s\nstderr:%s", err, listOut, listErrOut)
	}
	if !strings.Contains(listOut, "add user invites") {
		t.Fatalf("runs list missing summary: %s", listOut)
	}
	if !strings.Contains(listOut, "tokens:") {
		t.Fatalf("runs list missing token total: %s", listOut)
	}
	runID := strings.Fields(listOut)[0]

	showOut, showErrOut, err := runCLI(t, sub, home, "runs", "show", runID)
	if err != nil {
		t.Fatalf("runs show failed: %v\nstdout:%s\nstderr:%s", err, showOut, showErrOut)
	}
	if !strings.Contains(showOut, "proposals: true") {
		t.Fatalf("runs show missing proposals status: %s", showOut)
	}
	for _, want := range []string{"events:", "agent_logs:", "run_status:"} {
		if !strings.Contains(showOut, want) {
			t.Fatalf("runs show missing %q: %s", want, showOut)
		}
	}
}

func TestApproveFileCreatesApprovedPlan(t *testing.T) {
	repo := makeRepo(t)
	home := t.TempDir()
	runID := createRunWithFakeProposal(t, repo, home)
	source := filepath.Join(t.TempDir(), "approved.md")
	if err := os.WriteFile(source, []byte("# Approved Plan\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	stdout, stderr, err := runCLI(t, repo, home, "approve", runID, "--file", source)
	if err != nil {
		t.Fatalf("approve --file failed: %v\nstdout:%s\nstderr:%s", err, stdout, stderr)
	}
	assertExists(t, filepath.Join(repo, ".argora", "runs", runID, "approved-plan.md"))
}

func TestApproveProposalExtractsExpectedSection(t *testing.T) {
	repo := makeRepo(t)
	home := t.TempDir()
	runID := createRunWithFakeProposal(t, repo, home)

	stdout, stderr, err := runCLI(t, repo, home, "approve", runID, "--proposal", "A")
	if err != nil {
		t.Fatalf("approve --proposal failed: %v\nstdout:%s\nstderr:%s", err, stdout, stderr)
	}
	data, err := os.ReadFile(filepath.Join(repo, ".argora", "runs", runID, "approved-plan.md"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "Small plan") || strings.Contains(string(data), "Large plan") {
		t.Fatalf("unexpected approved plan:\n%s", string(data))
	}
}

func TestPlanCreatesTaskGraphWithFakeCodex(t *testing.T) {
	repo := makeRepo(t)
	home := t.TempDir()
	runID := createApprovedRun(t, repo, home)

	stdout, stderr, err := runCLI(t, repo, home, "plan", runID)
	if err != nil {
		t.Fatalf("plan failed: %v\nstdout:%s\nstderr:%s", err, stdout, stderr)
	}
	assertExists(t, filepath.Join(repo, ".argora", "runs", runID, "task-graph.json"))
	assertExists(t, filepath.Join(repo, ".argora", "runs", runID, "work-queue.json"))
	assertFileContains(t, filepath.Join(repo, ".argora", "runs", runID, "work-queue.json"), `"source_artifact": "approved-prd.md"`)
	if !strings.Contains(stderr, "progress: phase=task_graph status=started") {
		t.Fatalf("stderr missing plan start progress:\n%s", stderr)
	}
	if !strings.Contains(stderr, "task-graph.json") || !strings.Contains(stderr, "events.ndjson") || !strings.Contains(stderr, "agent-logs") || !strings.Contains(stdout, "work-queue.json") {
		t.Fatalf("stderr missing plan artifact paths:\n%s", stderr)
	}
}

func TestPlanCreatesHighRiskQueueDecisionGate(t *testing.T) {
	repo := makeRepo(t)
	home := t.TempDir()
	runID := createApprovedRun(t, repo, home)
	writeFakeCodexConfigModel(t, home, "high-risk")

	stdout, stderr, err := runCLI(t, repo, home, "plan", runID)
	if err != nil {
		t.Fatalf("plan failed: %v\nstdout:%s\nstderr:%s", err, stdout, stderr)
	}
	runDir := filepath.Join(repo, ".argora", "runs", runID)
	assertFileContains(t, filepath.Join(runDir, "work-queue.json"), `"risk_level": "high"`)
	assertExists(t, filepath.Join(runDir, "decisions", "task-graph-risk.json"))
	if !strings.Contains(stdout, "decision:") || !strings.Contains(stdout, "task-graph-risk.json") {
		t.Fatalf("stdout missing high-risk decision path:\n%s", stdout)
	}
}

func TestWorkCommandListsHealthAndRecoversQueue(t *testing.T) {
	repo := makeRepo(t)
	home := t.TempDir()
	runID := createApprovedRun(t, repo, home)
	if stdout, stderr, err := runCLI(t, repo, home, "plan", runID); err != nil {
		t.Fatalf("plan failed: %v\nstdout:%s\nstderr:%s", err, stdout, stderr)
	}
	runDir := filepath.Join(repo, ".argora", "runs", runID)
	queuePath := filepath.Join(runDir, "work-queue.json")
	listOut, _, err := runCLI(t, repo, home, "work", "list", runID)
	if err != nil {
		t.Fatalf("work list failed: %v", err)
	}
	if !strings.Contains(listOut, "task-001") || !strings.Contains(listOut, "next action: run_queue") {
		t.Fatalf("unexpected work list:\n%s", listOut)
	}
	healthOut, _, err := runCLI(t, repo, home, "work", "health", runID)
	if err != nil {
		t.Fatalf("work health failed: %v", err)
	}
	if !strings.Contains(healthOut, "claimable: 1") || !strings.Contains(healthOut, "stale claimed: 0") || !strings.Contains(healthOut, "validation warnings: 0") {
		t.Fatalf("unexpected work health:\n%s", healthOut)
	}

	queue, err := workqueue.Load(queuePath)
	if err != nil {
		t.Fatal(err)
	}
	queue, _, err = workqueue.ApplyTransition(queue, "task-001", workqueue.Transition{Status: workqueue.StatusClaimed, ClaimedBy: "worker-1"})
	if err != nil {
		t.Fatal(err)
	}
	queue, _, err = workqueue.ApplyTransition(queue, "task-001", workqueue.Transition{Status: workqueue.StatusInProgress})
	if err != nil {
		t.Fatal(err)
	}
	if err := workqueue.Save(queuePath, queue); err != nil {
		t.Fatal(err)
	}
	healthOut, _, err = runCLI(t, repo, home, "work", "health", runID)
	if err != nil {
		t.Fatalf("work health stale failed: %v", err)
	}
	if !strings.Contains(healthOut, "next action: recover_queue") || !strings.Contains(healthOut, "stale claimed: 1") {
		t.Fatalf("unexpected stale health:\n%s", healthOut)
	}
	recoverOut, _, err := runCLI(t, repo, home, "work", "recover", runID)
	if err != nil {
		t.Fatalf("work recover failed: %v\n%s", err, recoverOut)
	}
	if !strings.Contains(recoverOut, "recovered work queue") || !strings.Contains(recoverOut, "task-001") {
		t.Fatalf("unexpected recover output:\n%s", recoverOut)
	}
	assertFileContains(t, queuePath, `"status": "blocked"`)
	assertFileContains(t, queuePath, `"blocker": "work was in progress`)
}

func TestWorkAddAppendsFollowUpItem(t *testing.T) {
	repo := makeRepo(t)
	home := t.TempDir()
	runID := createApprovedRun(t, repo, home)
	if stdout, stderr, err := runCLI(t, repo, home, "plan", runID); err != nil {
		t.Fatalf("plan failed: %v\nstdout:%s\nstderr:%s", err, stdout, stderr)
	}
	stdout, _, err := runCLI(t, repo, home,
		"work", "add", runID,
		"--source-work", "task-001",
		"--type", "rework_task",
		"--title", "Tighten validation",
		"--description", "Add a narrower validation command.",
		"--role", "tester",
		"--risk", "low",
		"--allowed-file", "internal/tester/**",
		"--acceptance", "Validation is explicit",
		"--validation", "go test ./internal/tester",
	)
	if err != nil {
		t.Fatalf("work add failed: %v\n%s", err, stdout)
	}
	if !strings.Contains(stdout, `added work item "task-001-rework-task-001"`) {
		t.Fatalf("unexpected work add output:\n%s", stdout)
	}
	queuePath := filepath.Join(repo, ".argora", "runs", runID, "work-queue.json")
	assertFileContains(t, queuePath, `"id": "task-001-rework-task-001"`)
	assertFileContains(t, queuePath, `"source_work_id": "task-001"`)
	assertFileContains(t, queuePath, `"assigned_role": "tester"`)
}

func TestWorkCommandControlsQueue(t *testing.T) {
	repo := makeRepo(t)
	home := t.TempDir()
	runID := createApprovedRun(t, repo, home)
	if stdout, stderr, err := runCLI(t, repo, home, "plan", runID); err != nil {
		t.Fatalf("plan failed: %v\nstdout:%s\nstderr:%s", err, stdout, stderr)
	}
	queuePath := filepath.Join(repo, ".argora", "runs", runID, "work-queue.json")
	stdout, _, err := runCLI(t, repo, home, "work", "pause", runID)
	if err != nil {
		t.Fatalf("work pause failed: %v\n%s", err, stdout)
	}
	if !strings.Contains(stdout, "paused work queue") {
		t.Fatalf("unexpected pause output:\n%s", stdout)
	}
	assertFileContains(t, queuePath, `"paused": true`)
	assertFileContains(t, queuePath, `"status": "paused"`)

	stdout, _, err = runCLI(t, repo, home, "work", "resume", runID)
	if err != nil {
		t.Fatalf("work resume failed: %v\n%s", err, stdout)
	}
	if !strings.Contains(stdout, "resumed work queue") {
		t.Fatalf("unexpected resume output:\n%s", stdout)
	}
	assertFileContains(t, queuePath, `"paused": false`)
	assertFileContains(t, queuePath, `"status": "ready"`)

	stdout, _, err = runCLI(t, repo, home, "work", "stop", runID)
	if err != nil {
		t.Fatalf("work stop failed: %v\n%s", err, stdout)
	}
	if !strings.Contains(stdout, "stopped work queue") {
		t.Fatalf("unexpected stop output:\n%s", stdout)
	}
	assertFileContains(t, queuePath, `"stopped": true`)
	assertFileContains(t, queuePath, `"status": "stopped"`)

	_, _, err = runCLI(t, repo, home, "work", "resume", runID)
	if err == nil || !strings.Contains(err.Error(), "cannot resume stopped work queue") {
		t.Fatalf("expected stopped queue resume error, got %v", err)
	}

	queue, err := workqueue.Load(queuePath)
	if err != nil {
		t.Fatal(err)
	}
	queue.Stopped = false
	if err := workqueue.Save(queuePath, queue); err != nil {
		t.Fatal(err)
	}

	stdout, _, err = runCLI(t, repo, home, "work", "cancel", runID, "task-001", "--reason", "owner changed direction")
	if err != nil {
		t.Fatalf("work cancel failed: %v\n%s", err, stdout)
	}
	if !strings.Contains(stdout, `cancelled work item "task-001"`) {
		t.Fatalf("unexpected cancel output:\n%s", stdout)
	}
	assertFileContains(t, queuePath, `"status": "cancelled"`)
	assertFileContains(t, queuePath, `"skip_reason": "owner changed direction"`)

	stdout, _, err = runCLI(t, repo, home, "work", "clear", runID)
	if err != nil {
		t.Fatalf("work clear failed: %v\n%s", err, stdout)
	}
	if !strings.Contains(stdout, "cleared work queue") || !strings.Contains(stdout, "task-001") {
		t.Fatalf("unexpected clear output:\n%s", stdout)
	}
	assertFileContains(t, queuePath, `"status": "draft"`)
	assertFileContains(t, queuePath, `"items": []`)
}

func TestPlanFailsWithoutApprovedPRD(t *testing.T) {
	repo := makeRepo(t)
	home := t.TempDir()
	runID := createRunWithFakeProposal(t, repo, home)

	_, _, err := runCLI(t, repo, home, "plan", runID)
	if err == nil || !strings.Contains(err.Error(), "approved-prd.md") {
		t.Fatalf("expected missing approved PRD error, got %v", err)
	}
}

func TestPlanFailsOnInvalidTaskGraphJSON(t *testing.T) {
	repo := makeRepo(t)
	home := t.TempDir()
	runID := createApprovedRun(t, repo, home)
	writeFakeCodexConfigModel(t, home, "invalid-json")

	_, _, err := runCLI(t, repo, home, "plan", runID)
	if err == nil {
		t.Fatalf("expected invalid JSON error")
	}
	if _, statErr := os.Stat(filepath.Join(repo, ".argora", "runs", runID, "task-graph.json")); !os.IsNotExist(statErr) {
		t.Fatalf("invalid task graph should be removed: %v", statErr)
	}
}

func TestApproveTasksWritesMarkerAfterValidTaskGraph(t *testing.T) {
	repo := makeRepo(t)
	home := t.TempDir()
	runID := createApprovedRun(t, repo, home)

	if _, _, err := runCLI(t, repo, home, "approve-tasks", runID); err == nil {
		t.Fatalf("approve-tasks should fail before task graph exists")
	}
	if _, _, err := runCLI(t, repo, home, "plan", runID); err != nil {
		t.Fatal(err)
	}
	stdout, stderr, err := runCLI(t, repo, home, "approve-tasks", runID)
	if err != nil {
		t.Fatalf("approve-tasks failed: %v\nstdout:%s\nstderr:%s", err, stdout, stderr)
	}
	assertExists(t, filepath.Join(repo, ".argora", "runs", runID, "tasks-approved.json"))
}

func TestRunTaskFailsWithoutTaskApproval(t *testing.T) {
	repo := makeRealRepo(t)
	home := t.TempDir()
	runID := createPlannedRun(t, repo, home)

	_, _, err := runCLI(t, repo, home, "run-task", runID, "task-001")
	if err == nil || !strings.Contains(err.Error(), "not approved") {
		t.Fatalf("expected tasks approval error, got %v", err)
	}
}

func TestRunTaskFailsForUnknownTask(t *testing.T) {
	repo := makeRealRepo(t)
	home := t.TempDir()
	runID := createApprovedTaskGraphRun(t, repo, home)

	_, _, err := runCLI(t, repo, home, "run-task", runID, "task-missing")
	if err == nil || !strings.Contains(err.Error(), "not found") {
		t.Fatalf("expected unknown task error, got %v", err)
	}
}

func TestRunTaskExecutesFakeCodexAllowedChange(t *testing.T) {
	repo := makeRealRepo(t)
	home := t.TempDir()
	runID := createApprovedTaskGraphRun(t, repo, home)
	writeFakeCodexConfigModel(t, home, "worker-allowed")

	stdout, stderr, err := runCLI(t, repo, home, "run-task", runID, "task-001")
	if err != nil {
		t.Fatalf("run-task failed: %v\nstdout:%s\nstderr:%s", err, stdout, stderr)
	}
	if !strings.Contains(stdout, "events:") || !strings.Contains(stdout, "agent logs:") || !strings.Contains(stdout, "test result:") {
		t.Fatalf("stdout missing observability paths: %s", stdout)
	}
	runDir := filepath.Join(repo, ".argora", "runs", runID)
	assertExists(t, filepath.Join(runDir, "tasks", "task-001.md"))
	assertExists(t, filepath.Join(runDir, "results", "task-001-result.md"))
	assertExists(t, filepath.Join(runDir, "tests", "task-001-test.json"))
	assertExists(t, filepath.Join(runDir, "tests", "task-001-test.md"))
	assertExists(t, filepath.Join(runDir, "events.ndjson"))
	assertFileContains(t, filepath.Join(runDir, "events.ndjson"), "worker_finished")
	assertFileContains(t, filepath.Join(runDir, "events.ndjson"), "validation_finished")
	assertGlobContains(t, filepath.Join(runDir, "agent-logs", "*.json"), `"role": "worker"`)
}

func TestRunTaskFailsOnForbiddenChange(t *testing.T) {
	repo := makeRealRepo(t)
	home := t.TempDir()
	runID := createApprovedTaskGraphRun(t, repo, home)
	writeFakeCodexConfigModel(t, home, "worker-forbidden")

	_, _, err := runCLI(t, repo, home, "run-task", runID, "task-001")
	if err == nil || !strings.Contains(err.Error(), "forbidden") {
		t.Fatalf("expected forbidden change error, got %v", err)
	}
	assertExists(t, filepath.Join(repo, ".argora", "runs", runID, "tests", "task-001-test.json"))
}

func TestRunTaskFailsOnValidationFailure(t *testing.T) {
	repo := makeRealRepo(t)
	home := t.TempDir()
	runID := createApprovedTaskGraphRunWithModel(t, repo, home, "validation-fail")
	writeFakeCodexConfigModel(t, home, "worker-allowed")

	_, _, err := runCLI(t, repo, home, "run-task", runID, "task-001")
	if err == nil || !strings.Contains(err.Error(), "validation status is fail") {
		t.Fatalf("expected validation failure, got %v", err)
	}
}

func TestRunTaskWithCustomWorkerAllowedChange(t *testing.T) {
	repo := makeRealRepo(t)
	home := t.TempDir()
	runID := createApprovedTaskGraphRun(t, repo, home)
	writeFakeCustomConfig(t, home, "allowed")

	stdout, stderr, err := runCLI(t, repo, home, "run-task", runID, "task-001")
	if err != nil {
		t.Fatalf("run-task custom command failed: %v\nstdout:%s\nstderr:%s", err, stdout, stderr)
	}
	runDir := filepath.Join(repo, ".argora", "runs", runID)
	assertFileContains(t, filepath.Join(runDir, "results", "task-001-result.md"), "custom command worker completed")
	assertExists(t, filepath.Join(runDir, "tests", "task-001-test.json"))
}

func TestRunTaskWithCustomWorkerFailure(t *testing.T) {
	repo := makeRealRepo(t)
	home := t.TempDir()
	runID := createApprovedTaskGraphRun(t, repo, home)
	writeFakeCustomConfig(t, home, "fail")

	_, _, err := runCLI(t, repo, home, "run-task", runID, "task-001")
	if err == nil || !strings.Contains(err.Error(), "custom command worker failed") {
		t.Fatalf("expected custom command worker failure, got %v", err)
	}
}

func TestRunFailsWithoutTaskApproval(t *testing.T) {
	repo := makeRealRepo(t)
	home := t.TempDir()
	runID := createPlannedRun(t, repo, home)

	_, _, err := runCLI(t, repo, home, "run", runID)
	if err == nil || !strings.Contains(err.Error(), "not approved") {
		t.Fatalf("expected task approval error, got %v", err)
	}
}

func TestRunExecutesIndependentTasks(t *testing.T) {
	repo := makeRealRepo(t)
	home := t.TempDir()
	runID := createApprovedTaskGraphRunWithModel(t, repo, home, "multi")
	writeFakeCodexConfigModel(t, home, "worker-allowed")

	stdout, stderr, err := runCLI(t, repo, home, "run", runID)
	if err != nil {
		t.Fatalf("run failed: %v\nstdout:%s\nstderr:%s", err, stdout, stderr)
	}
	runDir := filepath.Join(repo, ".argora", "runs", runID)
	assertExists(t, filepath.Join(runDir, "tests", "task-001-test.json"))
	assertExists(t, filepath.Join(runDir, "tests", "task-002-test.json"))
	if !strings.Contains(stderr, "progress: phase=run status=started") || !strings.Contains(stderr, "run-status.json") {
		t.Fatalf("stderr missing run progress:\n%s", stderr)
	}
	status := readRunStatus(t, filepath.Join(runDir, "run-status.json"))
	if status.Status != "completed" {
		t.Fatalf("expected completed status, got %+v", status)
	}
}

func TestRunEmitsLiveProgressSnapshots(t *testing.T) {
	repo := makeRealRepo(t)
	home := t.TempDir()
	runID := createApprovedTaskGraphRunWithModel(t, repo, home, "multi")
	writeFakeCodexConfigModel(t, home, "worker-slow")
	t.Setenv("ARGORA_PROGRESS_INTERVAL_MS", "10")

	stdout, stderr, err := runCLI(t, repo, home, "run", runID)
	if err != nil {
		t.Fatalf("run failed: %v\nstdout:%s\nstderr:%s", err, stdout, stderr)
	}
	if !strings.Contains(stderr, "progress: phase=run status=running") {
		t.Fatalf("stderr missing live heartbeat:\n%s", stderr)
	}
	if !strings.Contains(stderr, "run_status=") || !strings.Contains(stderr, "running=") || !strings.Contains(stderr, "completed=") {
		t.Fatalf("stderr missing run status snapshot:\n%s", stderr)
	}
}

func TestStatusAndHistoryCommands(t *testing.T) {
	repo := makeRealRepo(t)
	home := t.TempDir()
	runID := createApprovedTaskGraphRun(t, repo, home)
	writeFakeCodexConfigModel(t, home, "worker-allowed")
	if _, _, err := runCLI(t, repo, home, "run", runID); err != nil {
		t.Fatal(err)
	}

	stdout, stderr, err := runCLI(t, repo, home, "status", runID)
	if err != nil {
		t.Fatalf("status failed: %v\nstdout:%s\nstderr:%s", err, stdout, stderr)
	}
	if !strings.Contains(stdout, "status: completed") || !strings.Contains(stdout, "task-001") || !strings.Contains(stdout, "integration report:") {
		t.Fatalf("unexpected status stdout: %s", stdout)
	}
	stdout, stderr, err = runCLI(t, repo, home, "history", runID)
	if err != nil {
		t.Fatalf("history failed: %v\nstdout:%s\nstderr:%s", err, stdout, stderr)
	}
	if !strings.Contains(stdout, "proposals:") || !strings.Contains(stdout, "attempts:") || !strings.Contains(stdout, "integration:") || !strings.Contains(stdout, "submit:") || !strings.Contains(stdout, "events:") {
		t.Fatalf("unexpected history stdout: %s", stdout)
	}
}

func TestDoctorProjectAndRunReadiness(t *testing.T) {
	repo := makeRealRepo(t)
	home := t.TempDir()
	runID := createReadyIntegrationRun(t, repo, home)

	projectOut, projectErr, err := runCLI(t, repo, home, "doctor")
	if err != nil {
		t.Fatalf("doctor project failed: %v\nstdout:%s\nstderr:%s", err, projectOut, projectErr)
	}
	if !strings.Contains(projectOut, "scope: project") || !strings.Contains(projectOut, "memory:") || !strings.Contains(projectOut, "latest="+runID) {
		t.Fatalf("unexpected project doctor output: %s", projectOut)
	}

	runOut, runErr, err := runCLI(t, repo, home, "doctor", runID)
	if err != nil {
		t.Fatalf("doctor run failed: %v\nstdout:%s\nstderr:%s", err, runOut, runErr)
	}
	for _, want := range []string{"scope: run", "overall: blocked", "task graph valid", "integration ready", "decision pending: final-submit", "next: argora decisions show " + runID + " final-submit"} {
		if !strings.Contains(runOut, want) {
			t.Fatalf("doctor run output missing %q:\n%s", want, runOut)
		}
	}
}

func TestDoctorShowsSubmittedRunReady(t *testing.T) {
	repo := makeRealRepo(t)
	home := t.TempDir()
	runID := createReadyIntegrationRun(t, repo, home)
	if _, _, err := runCLI(t, repo, home, "decisions", "resolve", runID, "final-submit", "--choice", "submit"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := runCLI(t, repo, home, "submit", runID); err != nil {
		t.Fatal(err)
	}
	if _, _, err := runCLI(t, repo, home, "report", runID); err != nil {
		t.Fatal(err)
	}

	stdout, stderr, err := runCLI(t, repo, home, "doctor", runID)
	if err != nil {
		t.Fatalf("doctor submitted failed: %v\nstdout:%s\nstderr:%s", err, stdout, stderr)
	}
	if !strings.Contains(stdout, "overall: ok") || !strings.Contains(stdout, "submit completed") || !strings.Contains(stdout, "final report found") {
		t.Fatalf("unexpected submitted doctor output: %s", stdout)
	}
}

func TestStatusWorksBeforeRunStarts(t *testing.T) {
	repo := makeRealRepo(t)
	home := t.TempDir()
	runID := createApprovedTaskGraphRun(t, repo, home)

	stdout, stderr, err := runCLI(t, repo, home, "status", runID)
	if err != nil {
		t.Fatalf("status before run failed: %v\nstdout:%s\nstderr:%s", err, stdout, stderr)
	}
	if !strings.Contains(stdout, "status: not_started") || !strings.Contains(stdout, "task graph:") {
		t.Fatalf("unexpected status stdout: %s", stdout)
	}
}

func TestControlCommandsWriteDurableStateAndHistoryEvents(t *testing.T) {
	repo := makeRealRepo(t)
	home := t.TempDir()
	runID := createApprovedTaskGraphRun(t, repo, home)
	runDir := filepath.Join(repo, ".argora", "runs", runID)
	controlPath := filepath.Join(runDir, "run-control.json")

	for _, tc := range []struct {
		command string
		want    string
	}{
		{command: "pause", want: `"paused"`},
		{command: "resume", want: `""`},
		{command: "stop", want: `"stopped"`},
	} {
		stdout, stderr, err := runCLI(t, repo, home, tc.command, runID)
		if err != nil {
			t.Fatalf("%s failed: %v\nstdout:%s\nstderr:%s", tc.command, err, stdout, stderr)
		}
		assertFileContains(t, controlPath, `"status": `+tc.want)
	}
	assertFileContains(t, filepath.Join(runDir, "events.ndjson"), "run_control_updated")
}

func TestRunUsesCustomWorkerForScheduledTasks(t *testing.T) {
	repo := makeRealRepo(t)
	home := t.TempDir()
	runID := createApprovedTaskGraphRunWithModel(t, repo, home, "multi")
	writeFakeCustomConfig(t, home, "allowed")

	stdout, stderr, err := runCLI(t, repo, home, "run", runID)
	if err != nil {
		t.Fatalf("run custom command failed: %v\nstdout:%s\nstderr:%s", err, stdout, stderr)
	}
	runDir := filepath.Join(repo, ".argora", "runs", runID)
	assertFileContains(t, filepath.Join(runDir, "results", "task-001-result.md"), "custom command worker completed")
	assertFileContains(t, filepath.Join(runDir, "results", "task-002-result.md"), "custom command worker completed")
}

func TestRunRetriesFailedTaskOnce(t *testing.T) {
	repo := makeRealRepo(t)
	home := t.TempDir()
	runID := createApprovedTaskGraphRun(t, repo, home)
	writeFakeCodexConfigModel(t, home, "worker-retry")

	_, _, err := runCLI(t, repo, home, "run", runID)
	if err != nil {
		t.Fatalf("run should succeed after retry: %v", err)
	}
	status := readRunStatus(t, filepath.Join(repo, ".argora", "runs", runID, "run-status.json"))
	if len(status.Tasks) != 1 || status.Tasks[0].Attempts != 2 || status.Tasks[0].Status != "accepted" {
		t.Fatalf("unexpected retry status: %+v", status)
	}
}

func TestRunBlocksDownstreamAfterFailedDependency(t *testing.T) {
	repo := makeRealRepo(t)
	home := t.TempDir()
	runID := createApprovedTaskGraphRunWithModel(t, repo, home, "dependency-fail")
	writeFakeCodexConfigModel(t, home, "worker-allowed")

	_, _, err := runCLI(t, repo, home, "run", runID)
	if err == nil || !strings.Contains(err.Error(), "failed") {
		t.Fatalf("expected failed run, got %v", err)
	}
	status := readRunStatus(t, filepath.Join(repo, ".argora", "runs", runID, "run-status.json"))
	if status.Status != "failed" || status.Tasks[0].Status != "failed" || status.Tasks[1].Status != "blocked" {
		t.Fatalf("unexpected dependency failure status: %+v", status)
	}
}

func TestRunRecordsBoundaryViolationAsBlocked(t *testing.T) {
	repo := makeRealRepo(t)
	home := t.TempDir()
	runID := createApprovedTaskGraphRun(t, repo, home)
	writeFakeCodexConfigModel(t, home, "worker-forbidden")

	_, _, err := runCLI(t, repo, home, "run", runID)
	if err == nil || !strings.Contains(err.Error(), "blocked") {
		t.Fatalf("expected blocked run, got %v", err)
	}
	status := readRunStatus(t, filepath.Join(repo, ".argora", "runs", runID, "run-status.json"))
	if status.Status != "blocked" || status.Tasks[0].Status != "blocked" {
		t.Fatalf("unexpected blocked status: %+v", status)
	}
}

func TestReviewFailsWhenWorktreeMissing(t *testing.T) {
	repo := makeRealRepo(t)
	home := t.TempDir()
	runID := createApprovedTaskGraphRun(t, repo, home)

	_, _, err := runCLI(t, repo, home, "review", runID, "--task", "task-001")
	if err == nil || !strings.Contains(err.Error(), "worktree") {
		t.Fatalf("expected missing worktree error, got %v", err)
	}
}

func TestReviewFailsWhenValidationOutputMissing(t *testing.T) {
	repo := makeRealRepo(t)
	home := t.TempDir()
	runID := createExecutedRun(t, repo, home)
	testPath := filepath.Join(repo, ".argora", "runs", runID, "tests", "task-001-test.json")
	if err := os.Remove(testPath); err != nil {
		t.Fatal(err)
	}

	_, _, err := runCLI(t, repo, home, "review", runID, "--task", "task-001")
	if err == nil || !strings.Contains(err.Error(), "test result") {
		t.Fatalf("expected missing validation error, got %v", err)
	}
}

func TestReviewCreatesJSONAndMarkdown(t *testing.T) {
	repo := makeRealRepo(t)
	home := t.TempDir()
	runID := createExecutedRun(t, repo, home)
	writeFakeCodexConfigModel(t, home, "review-pass")

	stdout, stderr, err := runCLI(t, repo, home, "review", runID, "--task", "task-001")
	if err != nil {
		t.Fatalf("review failed: %v\nstdout:%s\nstderr:%s", err, stdout, stderr)
	}
	runDir := filepath.Join(repo, ".argora", "runs", runID)
	assertExists(t, filepath.Join(runDir, "reviews", "task-001-review.json"))
	assertExists(t, filepath.Join(runDir, "reviews", "task-001-review.md"))
}

func TestReviewWithoutTaskReviewsAllTasks(t *testing.T) {
	repo := makeRealRepo(t)
	home := t.TempDir()
	runID := createApprovedTaskGraphRunWithModel(t, repo, home, "multi")
	writeFakeCodexConfigModel(t, home, "worker-allowed")
	if _, _, err := runCLI(t, repo, home, "run", runID); err != nil {
		t.Fatal(err)
	}
	writeFakeCodexConfigModel(t, home, "review-pass")

	stdout, stderr, err := runCLI(t, repo, home, "review", runID)
	if err != nil {
		t.Fatalf("review all failed: %v\nstdout:%s\nstderr:%s", err, stdout, stderr)
	}
	if !strings.Contains(stdout, "reviewed 2 task(s)") || !strings.Contains(stdout, "reviews:") {
		t.Fatalf("unexpected stdout: %s", stdout)
	}
	if !strings.Contains(stdout, "events:") || !strings.Contains(stdout, "agent logs:") {
		t.Fatalf("stdout missing observability paths: %s", stdout)
	}
	runDir := filepath.Join(repo, ".argora", "runs", runID)
	assertExists(t, filepath.Join(runDir, "reviews", "task-001-review.json"))
	assertExists(t, filepath.Join(runDir, "reviews", "task-002-review.json"))
	assertFileContains(t, filepath.Join(runDir, "events.ndjson"), "review_finished")
}

func TestReviewWithoutTaskFailsAfterRecordingEarlierReviews(t *testing.T) {
	repo := makeRealRepo(t)
	home := t.TempDir()
	runID := createApprovedTaskGraphRunWithModel(t, repo, home, "multi")
	writeFakeCodexConfigModel(t, home, "worker-allowed")
	if _, _, err := runCLI(t, repo, home, "run", runID); err != nil {
		t.Fatal(err)
	}
	runDir := filepath.Join(repo, ".argora", "runs", runID)
	if err := os.Remove(filepath.Join(runDir, "tests", "task-002-test.json")); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(runDir, "reviews", "task-002-review.json")); err != nil {
		t.Fatal(err)
	}
	writeFakeCodexConfigModel(t, home, "review-pass")

	_, _, err := runCLI(t, repo, home, "review", runID)
	if err == nil || !strings.Contains(err.Error(), "created 1 review(s) before failure") || !strings.Contains(err.Error(), "task-002-test.json") {
		t.Fatalf("expected partial review failure, got %v", err)
	}
	assertExists(t, filepath.Join(runDir, "reviews", "task-001-review.json"))
	if _, statErr := os.Stat(filepath.Join(runDir, "reviews", "task-002-review.json")); !os.IsNotExist(statErr) {
		t.Fatalf("task-002 review should not exist: %v", statErr)
	}
}

func TestReviewFailsOnInvalidJSON(t *testing.T) {
	repo := makeRealRepo(t)
	home := t.TempDir()
	runID := createExecutedRun(t, repo, home)
	writeFakeCodexConfigModel(t, home, "invalid-review-json")

	_, _, err := runCLI(t, repo, home, "review", runID, "--task", "task-001")
	if err == nil {
		t.Fatalf("expected invalid review json error")
	}
}

func TestReviewFailsOnInvalidVerdict(t *testing.T) {
	repo := makeRealRepo(t)
	home := t.TempDir()
	runID := createExecutedRun(t, repo, home)
	writeFakeCodexConfigModel(t, home, "invalid-verdict")

	_, _, err := runCLI(t, repo, home, "review", runID, "--task", "task-001")
	if err == nil || !strings.Contains(err.Error(), "verdict") {
		t.Fatalf("expected invalid verdict error, got %v", err)
	}
}

func runCLI(t *testing.T, dir, home string, args ...string) (string, string, error) {
	t.Helper()
	t.Setenv("ARGORA_HOME", home)
	oldWd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = os.Chdir(oldWd)
	})

	var stdout, stderr bytes.Buffer
	cmd := NewRootCommand(&stdout, &stderr)
	cmd.SetArgs(args)
	err = cmd.Execute()
	return stdout.String(), stderr.String(), err
}

func latestRunID(t *testing.T, runsDir string) string {
	t.Helper()
	entries, err := os.ReadDir(runsDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) == 0 {
		t.Fatalf("no runs found in %s", runsDir)
	}
	latest := entries[0].Name()
	for _, entry := range entries[1:] {
		if entry.Name() > latest {
			latest = entry.Name()
		}
	}
	return latest
}

func readFileIfExists(path string) string {
	data, err := os.ReadFile(path)
	if err != nil {
		return err.Error()
	}
	return string(data)
}

func writeFakeCodexConfig(t *testing.T, home string, fail bool) {
	t.Helper()
	model := ""
	if fail {
		model = "fail"
	}
	writeFakeCodexConfigModel(t, home, model)
}

func writeFakeCodexConfigModel(t *testing.T, home, model string) {
	t.Helper()
	t.Setenv("ARGORA_FAKE_CODEX_CLI", "1")
	content := fmt.Sprintf(`default_agent = "codex"
max_parallel_tasks = 3
default_task_timeout_minutes = 45
require_plan_approval = true
require_task_approval = true
require_review = true
require_tests = true

[paths]
projects_dir = %q
worktrees_dir = %q

[git]
branch_prefix = "argora"

[memory]
auto_apply = false

[agents.codex]
enabled = true
binary = %q
model = %q

[agents.custom]
enabled = false
command = ""
`, filepath.Join(home, "projects"), filepath.Join(home, "worktrees"), os.Args[0], model)
	if err := os.WriteFile(filepath.Join(home, "config.toml"), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func writeFakeClaudeConfig(t *testing.T, home string) {
	t.Helper()
	t.Setenv("ARGORA_FAKE_CLAUDE_CLI", "1")
	content := fmt.Sprintf(`default_agent = "claude"
max_parallel_tasks = 3
default_task_timeout_minutes = 45
require_plan_approval = true
require_task_approval = true
require_review = true
require_tests = true

[paths]
projects_dir = %q
worktrees_dir = %q

[git]
branch_prefix = "argora"

[memory]
auto_apply = false

[agents.codex]
enabled = false
binary = "codex"
model = ""

[agents.claude]
enabled = true
binary = %q
model = "sonnet"
permission_mode = "plan"

[agents.custom]
enabled = false
command = ""
`, filepath.Join(home, "projects"), filepath.Join(home, "worktrees"), os.Args[0])
	if err := os.WriteFile(filepath.Join(home, "config.toml"), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func writeFakeCustomConfig(t *testing.T, home, mode string) {
	t.Helper()
	t.Setenv("ARGORA_FAKE_CUSTOM_WORKER", "1")
	content := fmt.Sprintf(`default_agent = "custom"
max_parallel_tasks = 3
default_task_timeout_minutes = 45
require_plan_approval = true
require_task_approval = true
require_review = true
require_tests = true

[paths]
projects_dir = %q
worktrees_dir = %q

[git]
branch_prefix = "argora"

[memory]
auto_apply = false

[agents.codex]
enabled = true
binary = %q
model = ""

[agents.custom]
enabled = true
command = %q
`, filepath.Join(home, "projects"), filepath.Join(home, "worktrees"), os.Args[0], fmt.Sprintf("%s custom-worker %s", os.Args[0], mode))
	if err := os.WriteFile(filepath.Join(home, "config.toml"), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestReportCreatesFinalReportWithMissingReviewWarning(t *testing.T) {
	repo := makeRealRepo(t)
	home := t.TempDir()
	runID := createExecutedRun(t, repo, home)

	stdout, stderr, err := runCLI(t, repo, home, "report", runID)
	if err != nil {
		t.Fatalf("report failed: %v\nstdout:%s\nstderr:%s", err, stdout, stderr)
	}
	if !strings.Contains(stdout, "events:") {
		t.Fatalf("stdout missing events path: %s", stdout)
	}
	reportPath := filepath.Join(repo, ".argora", "runs", runID, "final-report.md")
	assertExists(t, reportPath)
	assertFileContains(t, filepath.Join(repo, ".argora", "runs", runID, "events.ndjson"), "report_generated")
	assertFileContains(t, filepath.Join(repo, ".argora", "runs", runID, "events.ndjson"), "final_report")
	assertFileContains(t, reportPath, "task-001 is missing review output")
}

func TestReportIncludesReviewVerdict(t *testing.T) {
	repo := makeRealRepo(t)
	home := t.TempDir()
	runID := createExecutedRun(t, repo, home)
	writeFakeCodexConfigModel(t, home, "review-pass")
	if _, _, err := runCLI(t, repo, home, "review", runID, "--task", "task-001"); err != nil {
		t.Fatal(err)
	}

	if _, _, err := runCLI(t, repo, home, "report", runID); err != nil {
		t.Fatal(err)
	}
	assertFileContains(t, filepath.Join(repo, ".argora", "runs", runID, "final-report.md"), "| task-001 | Add run support | unknown | 0 | pass | pass |")
}

func TestReportExtractsMemorySuggestionAndMemoryCommandsWorkFromSubdirectory(t *testing.T) {
	repo := makeRealRepo(t)
	home := t.TempDir()
	runID := createExecutedRun(t, repo, home)
	resultPath := filepath.Join(repo, ".argora", "runs", runID, "results", "task-001-result.md")
	if err := os.WriteFile(resultPath, []byte(`worker completed
{"memory_update_suggestions":[{"target":"project/testing.md","type":"add","reason":"Document Go test","suggested_text":"Run go test ./...","confidence":"high"}]}
`), 0o644); err != nil {
		t.Fatal(err)
	}

	if _, _, err := runCLI(t, repo, home, "report", runID); err != nil {
		t.Fatal(err)
	}
	pendingPath := filepath.Join(repo, ".argora", "memory", "pending-updates.json")
	assertFileContains(t, pendingPath, "mem-001")
	sub := filepath.Join(repo, "nested", "memory")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	listOut, _, err := runCLI(t, sub, home, "memory", "list")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(listOut, "mem-001") || !strings.Contains(listOut, "pending") {
		t.Fatalf("unexpected memory list output: %s", listOut)
	}
	if _, _, err := runCLI(t, sub, home, "memory", "accept", "mem-001"); err != nil {
		t.Fatal(err)
	}
	assertFileContains(t, pendingPath, "accepted")
	if _, _, err := runCLI(t, sub, home, "memory", "reject", "mem-001"); err != nil {
		t.Fatal(err)
	}
	assertFileContains(t, pendingPath, "rejected")
}

func TestReportLatestUsesNewestRun(t *testing.T) {
	repo := makeRealRepo(t)
	home := t.TempDir()
	oldRun := createExecutedRun(t, repo, home)
	newRun := createExecutedRun(t, repo, home)
	if oldRun == newRun {
		t.Fatalf("expected distinct runs")
	}

	stdout, stderr, err := runCLI(t, repo, home, "report", "latest")
	if err != nil {
		t.Fatalf("report latest failed: %v\nstdout:%s\nstderr:%s", err, stdout, stderr)
	}
	if !strings.Contains(stdout, newRun) {
		t.Fatalf("report latest output should mention newest run %s: %s", newRun, stdout)
	}
	assertExists(t, filepath.Join(repo, ".argora", "runs", newRun, "final-report.md"))
}

func TestIntegrateFailsWithoutTaskApproval(t *testing.T) {
	repo := makeRealRepo(t)
	home := t.TempDir()
	runID := createPlannedRun(t, repo, home)

	_, _, err := runCLI(t, repo, home, "integrate", runID)
	if err == nil || !strings.Contains(err.Error(), "not approved") {
		t.Fatalf("expected task approval error, got %v", err)
	}
}

func TestIntegrateCreatesFinalBranchAndBlockedReportWithoutReview(t *testing.T) {
	repo := makeRealRepo(t)
	home := t.TempDir()
	runID := createApprovedTaskGraphRun(t, repo, home)
	writeFakeCodexConfigModel(t, home, "worker-allowed")
	if _, _, err := runCLI(t, repo, home, "run", runID); err != nil {
		t.Fatal(err)
	}
	reviewPath := filepath.Join(repo, ".argora", "runs", runID, "reviews", "task-001-review.json")
	if err := os.Remove(reviewPath); err != nil {
		t.Fatal(err)
	}

	stdout, stderr, err := runCLI(t, repo, home, "integrate", runID)
	if err != nil {
		t.Fatalf("integrate failed: %v\nstdout:%s\nstderr:%s", err, stdout, stderr)
	}
	if !strings.Contains(stdout, "readiness: blocked") {
		t.Fatalf("expected blocked readiness: %s", stdout)
	}
	if !strings.Contains(stdout, "events:") {
		t.Fatalf("stdout missing events path: %s", stdout)
	}
	reportPath := filepath.Join(repo, ".argora", "runs", runID, "integration-report.md")
	assertFileContains(t, reportPath, "Readiness: blocked")
	assertFileContains(t, reportPath, "missing review")
	assertFileContains(t, filepath.Join(repo, ".argora", "runs", runID, "events.ndjson"), "integration_prepared")
	assertFileContains(t, filepath.Join(repo, ".argora", "runs", runID, "events.ndjson"), "integration_report")
	runCmd(t, repo, "git", "rev-parse", "--verify", "refs/heads/argora/"+runID+"/final")
}

func TestIntegrateReadyAfterPassingReviewAndDoesNotMerge(t *testing.T) {
	repo := makeRealRepo(t)
	home := t.TempDir()
	runID := createApprovedTaskGraphRun(t, repo, home)
	writeFakeCodexConfigModel(t, home, "worker-allowed")
	if _, _, err := runCLI(t, repo, home, "run", runID); err != nil {
		t.Fatal(err)
	}
	writeFakeCodexConfigModel(t, home, "review-pass")
	if _, _, err := runCLI(t, repo, home, "review", runID, "--task", "task-001"); err != nil {
		t.Fatal(err)
	}

	stdout, stderr, err := runCLI(t, repo, home, "integrate", runID)
	if err != nil {
		t.Fatalf("integrate failed: %v\nstdout:%s\nstderr:%s", err, stdout, stderr)
	}
	if !strings.Contains(stdout, "readiness: ready") {
		t.Fatalf("expected ready readiness: %s", stdout)
	}
	reportPath := filepath.Join(repo, ".argora", "runs", runID, "integration-report.md")
	assertFileContains(t, reportPath, "Readiness: ready")
	if _, err := os.Stat(filepath.Join(repo, "internal", "run", "task-001.txt")); !os.IsNotExist(err) {
		t.Fatalf("integrate should not merge task file into repo, stat err=%v", err)
	}
	assertExists(t, filepath.Join(repo, ".argora", "runs", runID, "decisions", "final-submit.json"))
	listOut, _, err := runCLI(t, repo, home, "decisions", "list", runID)
	if err != nil {
		t.Fatalf("decisions list failed: %v", err)
	}
	if !strings.Contains(listOut, "final-submit") || !strings.Contains(listOut, "pending") {
		t.Fatalf("decisions list missing final-submit: %s", listOut)
	}
}

func TestHighRiskTaskGraphCreatesHumanDecisionGate(t *testing.T) {
	repo := makeRealRepo(t)
	home := t.TempDir()
	runID := createPlannedRun(t, repo, home)
	graphPath := filepath.Join(repo, ".argora", "runs", runID, "task-graph.json")
	data, err := os.ReadFile(graphPath)
	if err != nil {
		t.Fatal(err)
	}
	data = []byte(strings.Replace(string(data), `"risk_level": "medium"`, `"risk_level": "high"`, 1))
	if err := os.WriteFile(graphPath, data, 0o644); err != nil {
		t.Fatal(err)
	}

	_, _, err = runCLI(t, repo, home, "approve-tasks", runID)
	if err == nil || !strings.Contains(err.Error(), "needs human decision") {
		t.Fatalf("expected human decision gate, got %v", err)
	}
	decisionPath := filepath.Join(repo, ".argora", "runs", runID, "decisions", "task-graph-risk.json")
	assertExists(t, decisionPath)
	showOut, _, err := runCLI(t, repo, home, "decisions", "show", runID, "task-graph-risk")
	if err != nil {
		t.Fatalf("decisions show failed: %v", err)
	}
	for _, want := range []string{"Approve high-risk task graph", "approve", "confidence:", "evidence:", "after choice:", "impact:"} {
		if !strings.Contains(showOut, want) {
			t.Fatalf("decision show missing %q: %s", want, showOut)
		}
	}
	if !strings.Contains(showOut, "task-graph.json") {
		t.Fatalf("unexpected decision show: %s", showOut)
	}
	resolveOut, _, err := runCLI(t, repo, home, "decisions", "resolve", runID, "task-graph-risk", "--choice", "approve")
	if err != nil {
		t.Fatalf("decisions resolve failed: %v\nstdout:%s", err, resolveOut)
	}
	assertExists(t, filepath.Join(repo, ".argora", "runs", runID, "tasks-approved.json"))
}

func TestSubmitRequiresFinalSubmitDecision(t *testing.T) {
	repo := makeRealRepo(t)
	home := t.TempDir()
	runID := createReadyIntegrationRun(t, repo, home)

	_, _, err := runCLI(t, repo, home, "submit", runID)
	if err == nil || !strings.Contains(err.Error(), "final-submit decision") {
		t.Fatalf("expected pending final-submit decision error, got %v", err)
	}
	if _, _, err := runCLI(t, repo, home, "decisions", "resolve", runID, "final-submit", "--choice", "review"); err != nil {
		t.Fatal(err)
	}
	_, _, err = runCLI(t, repo, home, "submit", runID)
	if err == nil || !strings.Contains(err.Error(), "choice=review") {
		t.Fatalf("expected review choice rejection, got %v", err)
	}

	rejectRunID := createReadyIntegrationRun(t, repo, home)
	if _, _, err := runCLI(t, repo, home, "decisions", "resolve", rejectRunID, "final-submit", "--choice", "reject"); err != nil {
		t.Fatal(err)
	}
	_, _, err = runCLI(t, repo, home, "submit", rejectRunID)
	if err == nil || !strings.Contains(err.Error(), "choice=reject") {
		t.Fatalf("expected reject choice rejection, got %v", err)
	}
}

func TestSubmitMergesFinalBranchAfterOwnerApproval(t *testing.T) {
	repo := makeRealRepo(t)
	home := t.TempDir()
	runID := createReadyIntegrationRun(t, repo, home)
	if _, _, err := runCLI(t, repo, home, "decisions", "resolve", runID, "final-submit", "--choice", "submit"); err != nil {
		t.Fatal(err)
	}

	stdout, stderr, err := runCLI(t, repo, home, "submit", runID)
	if err != nil {
		t.Fatalf("submit failed: %v\nstdout:%s\nstderr:%s", err, stdout, stderr)
	}
	if !strings.Contains(stdout, "submitted run") || !strings.Contains(stdout, "target branch") {
		t.Fatalf("unexpected submit stdout: %s", stdout)
	}
	if _, err := os.Stat(filepath.Join(repo, "internal", "run", "task-001.txt")); err != nil {
		t.Fatalf("expected submitted file in project repo: %v", err)
	}
	log := gitOutput(t, repo, "log", "--oneline", "-1")
	if !strings.Contains(log, "argora: submit "+runID) {
		t.Fatalf("missing submit merge commit:\n%s", log)
	}
	assertFileContains(t, filepath.Join(repo, ".argora", "runs", runID, "events.ndjson"), "submit_started")
	assertFileContains(t, filepath.Join(repo, ".argora", "runs", runID, "events.ndjson"), "submit_finished")
}

func TestSubmitRejectsDirtyWorktree(t *testing.T) {
	repo := makeRealRepo(t)
	home := t.TempDir()
	runID := createReadyIntegrationRun(t, repo, home)
	if _, _, err := runCLI(t, repo, home, "decisions", "resolve", runID, "final-submit", "--choice", "submit"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "dirty.txt"), []byte("do not overwrite\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	_, _, err := runCLI(t, repo, home, "submit", runID)
	if err == nil || !strings.Contains(err.Error(), "not clean") {
		t.Fatalf("expected dirty worktree rejection, got %v", err)
	}
	if _, err := os.Stat(filepath.Join(repo, "internal", "run", "task-001.txt")); !os.IsNotExist(err) {
		t.Fatalf("submit should not merge files into dirty repo: %v", err)
	}
}

func TestV1AcceptanceSingleTaskSubmitAndReport(t *testing.T) {
	repo := makeRealRepo(t)
	home := t.TempDir()
	runID := createReadyIntegrationRun(t, repo, home)
	runDir := filepath.Join(repo, ".argora", "runs", runID)

	assertExists(t, filepath.Join(runDir, "proposals", "proposal-a", "proposal.md"))
	assertExists(t, filepath.Join(runDir, "source-idea.json"))
	assertExists(t, filepath.Join(runDir, "task-graph.json"))
	assertExists(t, filepath.Join(runDir, "attempts", "task-001", "001", "review.json"))
	assertFileContains(t, filepath.Join(runDir, "integration-report.md"), "Readiness: ready")
	assertFileContains(t, filepath.Join(runDir, "integration-report.md"), "Final worktree")
	statusOut, _, err := runCLI(t, repo, home, "status", runID)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(statusOut, "run status:") || !strings.Contains(statusOut, "integration report:") || !strings.Contains(statusOut, "events:") {
		t.Fatalf("status output missing diagnostic paths: %s", statusOut)
	}
	if !strings.Contains(statusOut, "next owner action:") || !strings.Contains(statusOut, "allowed owner actions:") {
		t.Fatalf("status output missing owner recommendation: %s", statusOut)
	}
	historyOut, _, err := runCLI(t, repo, home, "history", runID)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(historyOut, "proposals:") || !strings.Contains(historyOut, "attempts:") || !strings.Contains(historyOut, "Final worktree:") || !strings.Contains(historyOut, "events:") {
		t.Fatalf("history output missing continuation context: %s", historyOut)
	}
	if _, _, err := runCLI(t, repo, home, "decisions", "resolve", runID, "final-submit", "--choice", "submit"); err != nil {
		t.Fatal(err)
	}
	submitOut, _, err := runCLI(t, repo, home, "submit", runID)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(submitOut, "merged branch:") || !strings.Contains(submitOut, "target branch:") || !strings.Contains(submitOut, "commit:") {
		t.Fatalf("submit output missing merge details: %s", submitOut)
	}
	reportOut, _, err := runCLI(t, repo, home, "report", runID)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(reportOut, "report:") || !strings.Contains(reportOut, "memory suggestions added:") {
		t.Fatalf("report output missing artifact path: %s", reportOut)
	}
	assertExists(t, filepath.Join(repo, "internal", "run", "task-001.txt"))
	assertFileContains(t, filepath.Join(runDir, "final-report.md"), "Final Report")
	assertFileContains(t, filepath.Join(runDir, "final-report.md"), "## Integration")
	assertFileContains(t, filepath.Join(runDir, "final-report.md"), "## Submit")
}

func createRunWithFakeProposal(t *testing.T, repo, home string) string {
	t.Helper()
	if _, _, err := runCLI(t, repo, home, "init", "--project-id", "argora", "--name", "Argora"); err != nil {
		t.Fatal(err)
	}
	writeFakeCodexConfig(t, home, false)
	if _, _, err := runCLI(t, repo, home, "propose", "--skip-intake", "add user invites"); err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(filepath.Join(repo, ".argora", "runs"))
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) == 0 {
		t.Fatalf("runs = 0, want at least 1")
	}
	names := make([]string, 0, len(entries))
	for _, entry := range entries {
		if _, err := os.Stat(filepath.Join(repo, ".argora", "runs", entry.Name(), "proposals.md")); err == nil {
			names = append(names, entry.Name())
		}
	}
	sort.Strings(names)
	if len(names) == 0 {
		t.Fatalf("no run with proposals.md found")
	}
	return names[len(names)-1]
}

func createApprovedRun(t *testing.T, repo, home string) string {
	t.Helper()
	runID := createRunWithFakeProposal(t, repo, home)
	if _, _, err := runCLI(t, repo, home, "approve", runID, "--proposal", "A"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := runCLI(t, repo, home, "prd", "generate", runID); err != nil {
		t.Fatal(err)
	}
	if _, _, err := runCLI(t, repo, home, "prd", "approve", runID); err != nil {
		t.Fatal(err)
	}
	return runID
}

func createPlannedRun(t *testing.T, repo, home string) string {
	t.Helper()
	runID := createApprovedRun(t, repo, home)
	if _, _, err := runCLI(t, repo, home, "plan", runID); err != nil {
		t.Fatal(err)
	}
	return runID
}

func createApprovedTaskGraphRun(t *testing.T, repo, home string) string {
	t.Helper()
	return createApprovedTaskGraphRunWithModel(t, repo, home, "")
}

func createApprovedTaskGraphRunWithModel(t *testing.T, repo, home, model string) string {
	t.Helper()
	runID := createApprovedRun(t, repo, home)
	writeFakeCodexConfigModel(t, home, model)
	if _, _, err := runCLI(t, repo, home, "plan", runID); err != nil {
		t.Fatal(err)
	}
	if _, _, err := runCLI(t, repo, home, "approve-tasks", runID); err != nil {
		t.Fatal(err)
	}
	return runID
}

func createExecutedRun(t *testing.T, repo, home string) string {
	t.Helper()
	runID := createApprovedTaskGraphRun(t, repo, home)
	writeFakeCodexConfigModel(t, home, "worker-allowed")
	if _, _, err := runCLI(t, repo, home, "run-task", runID, "task-001"); err != nil {
		t.Fatal(err)
	}
	return runID
}

func createReadyIntegrationRun(t *testing.T, repo, home string) string {
	t.Helper()
	runID := createApprovedTaskGraphRun(t, repo, home)
	writeFakeCodexConfigModel(t, home, "worker-allowed")
	if _, _, err := runCLI(t, repo, home, "run", runID); err != nil {
		t.Fatal(err)
	}
	writeFakeCodexConfigModel(t, home, "review-pass")
	if _, _, err := runCLI(t, repo, home, "review", runID, "--task", "task-001"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := runCLI(t, repo, home, "integrate", runID); err != nil {
		t.Fatal(err)
	}
	return runID
}

func makeRepo(t *testing.T) string {
	t.Helper()
	repo := filepath.Join(t.TempDir(), "repo")
	if err := os.MkdirAll(filepath.Join(repo, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	return repo
}

func makeRealRepo(t *testing.T) string {
	t.Helper()
	repo := t.TempDir()
	runCmd(t, repo, "git", "init")
	runCmd(t, repo, "git", "config", "user.email", "test@example.com")
	runCmd(t, repo, "git", "config", "user.name", "Test User")
	if err := os.MkdirAll(filepath.Join(repo, "internal", "run"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "README.md"), []byte("# Test\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "internal", "run", "base.txt"), []byte("base\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runCmd(t, repo, "git", "add", ".")
	runCmd(t, repo, "git", "commit", "-m", "init")
	return repo
}

func runCmd(t *testing.T, dir, name string, args ...string) {
	t.Helper()
	cmd := exec.Command(name, args...)
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%s %v failed: %v\n%s", name, args, err, string(out))
	}
}

func gitOutput(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v failed: %v\n%s", args, err, string(out))
	}
	return string(out)
}

func assertExists(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("%s does not exist: %v", path, err)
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

func assertGlobContains(t *testing.T, pattern, want string) {
	t.Helper()
	matches, err := filepath.Glob(pattern)
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range matches {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(data), want) {
			return
		}
	}
	t.Fatalf("%s did not contain %q in any matched file: %v", pattern, want, matches)
}

func assertGlobCountAtLeast(t *testing.T, pattern string, want int) {
	t.Helper()
	matches, err := filepath.Glob(pattern)
	if err != nil {
		t.Fatal(err)
	}
	if len(matches) < want {
		t.Fatalf("%s matched %d files, want at least %d: %v", pattern, len(matches), want, matches)
	}
}

type cliRunStatus struct {
	Status string `json:"status"`
	Tasks  []struct {
		ID            string            `json:"id"`
		Status        string            `json:"status"`
		Attempts      int               `json:"attempts"`
		Error         string            `json:"error"`
		LastEventAt   string            `json:"last_event_at"`
		DurationMS    int64             `json:"duration_ms"`
		ArtifactPaths map[string]string `json:"artifact_paths"`
	} `json:"tasks"`
}

func readRunStatus(t *testing.T, path string) cliRunStatus {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read run status: %v", err)
	}
	var status cliRunStatus
	if err := json.Unmarshal(data, &status); err != nil {
		t.Fatalf("parse run status: %v", err)
	}
	return status
}

func TestMain(m *testing.M) {
	if os.Getenv("ARGORA_FAKE_CUSTOM_WORKER") == "1" && len(os.Args) > 1 && os.Args[1] == "custom-worker" {
		fakeCustomWorkerMain()
		return
	}
	if os.Getenv("ARGORA_FAKE_CODEX_CLI") == "1" {
		fakeCodexMain()
		return
	}
	if os.Getenv("ARGORA_FAKE_CLAUDE_CLI") == "1" {
		fakeClaudeMain()
		return
	}
	os.Exit(m.Run())
}

func fakeCustomWorkerMain() {
	mode := "allowed"
	if len(os.Args) > 2 {
		mode = os.Args[2]
	}
	prompt, _ := io.ReadAll(os.Stdin)
	if mode == "fail" {
		_, _ = fmt.Fprintln(os.Stderr, "custom command worker boom")
		os.Exit(7)
	}
	taskID := "task"
	if firstLine, _, ok := strings.Cut(string(prompt), "\n"); ok {
		fields := strings.Fields(firstLine)
		if len(fields) >= 3 && fields[0] == "#" && fields[1] == "Task" {
			taskID = strings.TrimSuffix(fields[2], ":")
		}
	}
	_ = os.MkdirAll(filepath.Join("internal", "run"), 0o755)
	_ = os.WriteFile(filepath.Join("internal", "run", "custom-"+mode+"-"+taskID+".txt"), []byte("changed\n"+string(prompt)), 0o644)
	_, _ = fmt.Fprintln(os.Stdout, "custom command worker completed")
	os.Exit(0)
}

func fakeCodexMain() {
	args := os.Args[1:]
	mode := ""
	workdir := ""
	for _, arg := range args {
		if arg == "fail" || arg == "intake" || arg == "invalid-json" || arg == "validation-fail" || arg == "multi" || arg == "dependency-fail" || arg == "high-risk" || arg == "worker-allowed" || arg == "worker-forbidden" || arg == "worker-retry" || arg == "worker-slow" || arg == "review-pass" || arg == "invalid-review-json" || arg == "invalid-verdict" || arg == "invalid-proposal-review-json" || arg == "invalid-proposal-verdict" {
			mode = arg
		}
	}
	for i, arg := range args {
		if arg == "--cd" && i+1 < len(args) {
			workdir = args[i+1]
		}
	}
	for i, arg := range args {
		if arg == "--output-last-message" && i+1 < len(args) {
			if mode == "fail" {
				os.Exit(2)
			}
			outputPath := args[i+1]
			if filepath.Base(outputPath) == "intake.generated.json" {
				_ = os.WriteFile(outputPath, []byte(fakeIntakeJSON()), 0o644)
				os.Exit(0)
			}
			if filepath.Base(outputPath) == "task-graph.json" {
				if mode == "invalid-json" {
					_ = os.WriteFile(outputPath, []byte("{"), 0o644)
				} else {
					runID := filepath.Base(filepath.Dir(outputPath))
					if mode == "multi" || mode == "dependency-fail" {
						taskOneValidation := "git status --short"
						taskTwoDeps := ""
						if mode == "dependency-fail" {
							taskOneValidation = "git diff --definitely-not-a-real-option"
							taskTwoDeps = `"task-001"`
						}
						_ = os.WriteFile(outputPath, []byte(fmt.Sprintf(`{
  "run_id": %q,
  "tasks": [
    {
      "id": "task-001",
      "title": "Add first run support",
      "description": "Implement first small task.",
      "assigned_agent": "backend-engineer",
      "dependencies": [],
      "allowed_files": ["internal/run/**"],
      "forbidden_files": ["src/auth/**"],
      "acceptance_criteria": ["Task one is represented"],
      "validation_commands": [%q],
      "risk_level": "medium"
    },
    {
      "id": "task-002",
      "title": "Add second run support",
      "description": "Implement second small task.",
      "assigned_agent": "backend-engineer",
      "dependencies": [%s],
      "allowed_files": ["internal/run/**"],
      "forbidden_files": ["src/auth/**"],
      "acceptance_criteria": ["Task two is represented"],
      "validation_commands": ["git status --short"],
      "risk_level": "medium"
    }
  ]
}
`, runID, taskOneValidation, taskTwoDeps)), 0o644)
						os.Exit(0)
					}
					validationCommand := "git status --short"
					if mode == "validation-fail" {
						validationCommand = "git diff --definitely-not-a-real-option"
					}
					riskLevel := "medium"
					if mode == "high-risk" {
						riskLevel = "high"
					}
					_ = os.WriteFile(outputPath, []byte(fmt.Sprintf(`{
  "run_id": %q,
  "tasks": [
    {
      "id": "task-001",
      "title": "Add run support",
      "description": "Implement a small task.",
      "assigned_agent": "backend-engineer",
      "dependencies": [],
      "allowed_files": ["internal/run/**"],
      "forbidden_files": ["src/auth/**"],
      "acceptance_criteria": ["Task is represented"],
      "validation_commands": [%q],
      "risk_level": %q
    }
  ]
}
`, runID, validationCommand, riskLevel)), 0o644)
				}
				os.Exit(0)
			}
			if strings.HasSuffix(filepath.Base(outputPath), "-result.md") {
				taskID := strings.TrimSuffix(filepath.Base(outputPath), "-result.md")
				if mode == "worker-slow" {
					time.Sleep(120 * time.Millisecond)
				}
				if mode == "worker-retry" {
					marker := filepath.Join(os.Getenv("ARGORA_HOME"), "retry-"+taskID)
					if _, err := os.Stat(marker); os.IsNotExist(err) {
						_ = os.WriteFile(marker, []byte("failed once\n"), 0o644)
						os.Exit(2)
					}
				}
				switch mode {
				case "worker-forbidden":
					_ = os.MkdirAll(filepath.Join(workdir, "src", "auth"), 0o755)
					_ = os.WriteFile(filepath.Join(workdir, "src", "auth", "token.go"), []byte("package auth\n"), 0o644)
				default:
					_ = os.MkdirAll(filepath.Join(workdir, "internal", "run"), 0o755)
					_ = os.WriteFile(filepath.Join(workdir, "internal", "run", taskID+".txt"), []byte("changed\n"), 0o644)
				}
				_ = os.WriteFile(outputPath, []byte("worker completed\n"), 0o644)
				os.Exit(0)
			}
			if strings.HasSuffix(filepath.Base(outputPath), "-review.json") {
				switch mode {
				case "invalid-review-json":
					_ = os.WriteFile(outputPath, []byte("{"), 0o644)
				case "invalid-verdict":
					_ = os.WriteFile(outputPath, []byte(`{"verdict":"maybe","summary":"bad","confidence":0.5}`), 0o644)
				default:
					_ = os.WriteFile(outputPath, []byte(`{
  "verdict": "pass",
  "summary": "Implementation satisfies the task requirements.",
  "blocking_issues": [],
  "non_blocking_issues": [],
  "security_concerns": [],
  "test_concerns": [],
  "confidence": 0.86
}`), 0o644)
				}
				os.Exit(0)
			}
			if filepath.Ext(outputPath) == ".json" && strings.Contains(filepath.ToSlash(outputPath), "/proposals/") {
				switch mode {
				case "invalid-proposal-review-json":
					_ = os.WriteFile(outputPath, []byte("{"), 0o644)
				case "invalid-proposal-verdict":
					_ = os.WriteFile(outputPath, []byte(`{"verdict":"maybe","summary":"bad","risks":[],"revision_suggestions":[],"confidence":0.82}`), 0o644)
				default:
					_ = os.WriteFile(outputPath, []byte(`{"verdict":"pass","summary":"Proposal is actionable.","risks":[],"revision_suggestions":[],"confidence":0.82}`), 0o644)
				}
				os.Exit(0)
			}
			if strings.Contains(filepath.ToSlash(outputPath), "/prd/agent-output/") {
				_ = os.MkdirAll(filepath.Dir(outputPath), 0o755)
				_ = os.WriteFile(outputPath, []byte(`# PRD

## Problem Statement

Owners need a product contract before planning.

## Target Users

- Software owners

## Goals

- Make scope explicit.

## Functional Requirements

- Capture approved behavior.

## Non-Functional Requirements

- Keep artifacts durable.

## Acceptance Criteria

- PRD can be approved.

## UX And API Expectations

- Owner can inspect the PRD.

## Edge Cases

- Missing PRD blocks planning.

## Out Of Scope

- Runtime queue execution.

## Test Plan

- Run PRD lifecycle tests.

## Release Notes

- Product layer is available.

## Open Questions

- None.

## Implementation Readiness Recommendation

Ready for planning.
`), 0o644)
				os.Exit(0)
			}
			_ = os.WriteFile(outputPath, []byte("# Proposals\n\n## Proposal A: Small plan\n\nSmall plan body.\n\n## Proposal B: Large plan\n\nLarge plan body.\n"), 0o644)
			os.Exit(0)
		}
	}
	os.Exit(3)
}

func fakeClaudeMain() {
	stdin, _ := io.ReadAll(os.Stdin)
	prompt := strings.Join(os.Args[1:], " ") + "\n" + string(stdin)
	if !strings.Contains(prompt, "Argora instruction prompt") {
		_, _ = fmt.Fprintln(os.Stderr, "missing proposal prompt")
		os.Exit(4)
	}
	if strings.Contains(prompt, "sharpen the owner's rough idea") {
		_, _ = fmt.Fprint(os.Stdout, fakeIntakeJSON())
		os.Exit(0)
	}
	_, _ = fmt.Fprint(os.Stdout, "# Proposals\n\n## Proposal A: Claude plan\n\nClaude plan body.\n")
	os.Exit(0)
}

func fakeIntakeJSON() string {
	return `{
  "questions": [
    {
      "id": "primary-user",
      "label": "Who is the primary user?",
      "reason": "This affects the proposal scope.",
      "type": "single_select",
      "choices": [
        {"id": "consumers", "label": "Consumers"},
        {"id": "internal-team", "label": "Internal team"}
      ],
      "recommended_choice": "consumers",
      "material_to_direction": true
    },
    {
      "id": "success-action",
      "label": "What is the first version's success action?",
      "reason": "This anchors acceptance criteria.",
      "type": "single_select",
      "choices": [
        {"id": "browse", "label": "Browse information"},
        {"id": "manage", "label": "Manage data"}
      ],
      "recommended_choice": "browse",
      "material_to_direction": true
    },
    {
      "id": "external-services",
      "label": "Which external services are needed?",
      "reason": "This affects risk and delivery gates.",
      "type": "multi_select",
      "choices": [
        {"id": "mock-only", "label": "Use mocks"},
        {"id": "payments", "label": "Payments"}
      ],
      "recommended_choice": "mock-only",
      "material_to_direction": true
    }
  ]
}`
}
