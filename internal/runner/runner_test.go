package runner

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"argora/internal/agents"
	argoragit "argora/internal/git"
	"argora/internal/registry"
	runpkg "argora/internal/run"
	"argora/internal/taskgraph"
)

func TestCheckBoundaries(t *testing.T) {
	if err := CheckBoundaries([]string{"src/app.go"}, []string{"src/**"}, nil); err != nil {
		t.Fatal(err)
	}
	if err := CheckBoundaries([]string{"src/app.go"}, []string{"docs/**"}, nil); err == nil {
		t.Fatalf("expected allowed file error")
	}
	if err := CheckBoundaries([]string{"src/auth/token.go"}, []string{"src/**"}, []string{"src/auth/**"}); err == nil {
		t.Fatalf("expected forbidden file error")
	}
	if err := CheckBoundaries([]string{"README.md"}, nil, nil); err != nil {
		t.Fatal(err)
	}
	if err := CheckBoundaries([]string{"src/app/globals.css"}, []string{"*"}, nil); err != nil {
		t.Fatalf("repository wildcard should allow nested files: %v", err)
	}
	if err := CheckBoundaries([]string{"src/app/api/orders/[id]/route.test.ts"}, []string{"src/app/api/orders/[id]/route.test.ts"}, nil); err != nil {
		t.Fatalf("literal dynamic route path should be allowed: %v", err)
	}
}

func TestTaskErrorStatus(t *testing.T) {
	if got := ErrorStatus(FailedError(errors.New("validation failed"))); got != ErrorStatusFailed {
		t.Fatalf("failed status = %s", got)
	}
	if got := ErrorStatus(BlockedError(errors.New("worker unavailable"))); got != ErrorStatusBlocked {
		t.Fatalf("blocked status = %s", got)
	}
	wrapped := fmt.Errorf("task failed: %w", BlockedError(errors.New("forbidden file")))
	if got := ErrorStatus(wrapped); got != ErrorStatusBlocked {
		t.Fatalf("wrapped status = %s", got)
	}
	if got := ErrorStatus(errors.New("plain error")); got != ErrorStatusFailed {
		t.Fatalf("plain status = %s", got)
	}
}

func TestPrepareNPMDependenciesRunsForNewAndChangedLockfile(t *testing.T) {
	worktree := t.TempDir()
	runDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(worktree, "package.json"), []byte(`{"name":"test"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	lockPath := filepath.Join(worktree, "package-lock.json")
	if err := os.WriteFile(lockPath, []byte(`{"lockfileVersion":3}`), 0o644); err != nil {
		t.Fatal(err)
	}
	original := dependencyBootstrapCommand
	t.Cleanup(func() { dependencyBootstrapCommand = original })
	calls := 0
	dependencyBootstrapCommand = func(ctx context.Context, name string, args ...string) *exec.Cmd {
		calls++
		return exec.CommandContext(ctx, os.Args[0], "-test.run=TestDependencyBootstrapHelper")
	}
	t.Setenv("GO_WANT_DEPENDENCY_BOOTSTRAP_HELPER", "1")
	run := runpkg.Record{ID: "run-1", Path: runDir}
	first, err := prepareNPMDependencies(context.Background(), run, "task-001", 1, worktree, "")
	if err != nil {
		t.Fatal(err)
	}
	if calls != 1 {
		t.Fatalf("bootstrap calls = %d, want 1", calls)
	}
	if err := os.Mkdir(filepath.Join(worktree, "node_modules"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := prepareNPMDependencies(context.Background(), run, "task-001", 1, worktree, first); err != nil {
		t.Fatal(err)
	}
	if calls != 1 {
		t.Fatalf("unchanged lockfile should not bootstrap again: %d", calls)
	}
	if err := os.WriteFile(lockPath, []byte(`{"lockfileVersion":3,"changed":true}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := prepareNPMDependencies(context.Background(), run, "task-001", 1, worktree, first); err != nil {
		t.Fatal(err)
	}
	if calls != 2 {
		t.Fatalf("changed lockfile bootstrap calls = %d, want 2", calls)
	}
	assertRunnerFileContains(t, filepath.Join(runDir, "events.ndjson"), "dependency_bootstrap_finished")
}

func TestDependencyBootstrapHelper(t *testing.T) {
	if os.Getenv("GO_WANT_DEPENDENCY_BOOTSTRAP_HELPER") != "1" {
		return
	}
	os.Exit(0)
}

func TestBootstrapNPMDependenciesPreparesExternalValidationWorktree(t *testing.T) {
	worktree := t.TempDir()
	runDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(worktree, "package.json"), []byte(`{"name":"test"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(worktree, "package-lock.json"), []byte(`{"lockfileVersion":3}`), 0o644); err != nil {
		t.Fatal(err)
	}
	original := dependencyBootstrapCommand
	t.Cleanup(func() { dependencyBootstrapCommand = original })
	calls := 0
	dependencyBootstrapCommand = func(ctx context.Context, name string, args ...string) *exec.Cmd {
		calls++
		return exec.CommandContext(ctx, os.Args[0], "-test.run=TestDependencyBootstrapHelper")
	}
	t.Setenv("GO_WANT_DEPENDENCY_BOOTSTRAP_HELPER", "1")
	if err := BootstrapNPMDependencies(context.Background(), runpkg.Record{ID: "run-1", Path: runDir}, "task-001", worktree); err != nil {
		t.Fatal(err)
	}
	if calls != 1 {
		t.Fatalf("bootstrap calls = %d, want 1", calls)
	}
	assertRunnerFileContains(t, filepath.Join(runDir, "events.ndjson"), `"type":"dependency_bootstrap_finished"`)
}

func TestPromptRequiresRepositoryFileChanges(t *testing.T) {
	prompt := Prompt(runnerTask([]string{"go test ./..."}))
	for _, want := range []string{
		"Modify the repository files in this working directory",
		"do not merely describe the desired changes",
		"only after the file changes are made",
	} {
		if !strings.Contains(prompt, want) {
			t.Fatalf("prompt missing %q:\n%s", want, prompt)
		}
	}
}

func TestRunTaskClassifiesValidationFailureAsFailed(t *testing.T) {
	repo := makeRunnerRepo(t)
	runDir := t.TempDir()

	_, err := RunTask(context.Background(), Options{
		Project:      registry.Project{ID: "argora", RepoPath: repo},
		Run:          runpkg.Record{ID: "2026-05-09-1000-test", Path: runDir},
		Task:         runnerTask([]string{fakeRunnerValidationCommand("fail")}),
		WorktreesDir: filepath.Join(t.TempDir(), "worktrees"),
		BranchPrefix: "argora",
		AgentConfig:  fakeRunnerAgentConfig("write"),
	})
	if got := ErrorStatus(err); got != ErrorStatusFailed {
		t.Fatalf("expected failed validation status, got %s: %v", got, err)
	}
	assertRunnerFileContains(t, filepath.Join(runDir, "attempts", "task-001", "001", "validation.json"), `"status": "fail"`)
	assertRunnerFileContains(t, filepath.Join(runDir, "attempts", "task-001", "001", "task.md"), "Task task-001")
}

func TestRunTaskWritesTraceArtifactsOnSuccess(t *testing.T) {
	repo := makeRunnerRepo(t)
	runDir := t.TempDir()

	_, err := RunTask(context.Background(), Options{
		Project:      registry.Project{ID: "argora", RepoPath: repo},
		Run:          runpkg.Record{ID: "2026-05-09-1000-test", Path: runDir},
		Task:         runnerTask([]string{fakeRunnerValidationCommand("pass")}),
		WorktreesDir: filepath.Join(t.TempDir(), "worktrees"),
		BranchPrefix: "argora",
		AgentConfig:  fakeRunnerAgentConfig("write"),
		Attempt:      2,
	})
	if err != nil {
		t.Fatal(err)
	}
	assertRunnerFileContains(t, filepath.Join(runDir, "events.ndjson"), "worker_finished")
	assertRunnerFileContains(t, filepath.Join(runDir, "events.ndjson"), "agent_process_started")
	assertRunnerFileContains(t, filepath.Join(runDir, "events.ndjson"), "agent_process_finished")
	assertRunnerFileContains(t, filepath.Join(runDir, "events.ndjson"), "validation_finished")
	assertRunnerFileContains(t, filepath.Join(runDir, "events.ndjson"), `"attempt":2`)
	logs, err := filepath.Glob(filepath.Join(runDir, "agent-logs", "*.json"))
	if err != nil {
		t.Fatal(err)
	}
	if len(logs) != 1 {
		t.Fatalf("agent logs = %d, want 1", len(logs))
	}
	assertRunnerFileContains(t, logs[0], `"role": "worker"`)
	assertRunnerFileContains(t, logs[0], `"stdout_log_path"`)
	assertRunnerFileContains(t, logs[0], `"stderr_log_path"`)
	assertRunnerFileContains(t, filepath.Join(runDir, "events.ndjson"), "task_branch_commit")
	files, err := argoragit.BranchChangedFiles(context.Background(), repo, argoragit.BranchName("argora", "2026-05-09-1000-test", "task-001"))
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != 1 || files[0] != "internal/run/task-001.txt" {
		t.Fatalf("branch changed files = %#v", files)
	}
	subject := gitOutput(t, repo, "log", "-1", "--pretty=%s", argoragit.BranchName("argora", "2026-05-09-1000-test", "task-001"))
	if strings.TrimSpace(subject) != "feat(run): add thing" {
		t.Fatalf("commit subject = %q", subject)
	}
}

func TestRunTaskClassifiesBoundaryViolationAsBlocked(t *testing.T) {
	repo := makeRunnerRepo(t)
	runDir := t.TempDir()

	task := runnerTask([]string{fakeRunnerValidationCommand("pass")})
	_, err := RunTask(context.Background(), Options{
		Project:      registry.Project{ID: "argora", RepoPath: repo},
		Run:          runpkg.Record{ID: "2026-05-09-1000-test", Path: runDir},
		Task:         task,
		WorktreesDir: filepath.Join(t.TempDir(), "worktrees"),
		BranchPrefix: "argora",
		AgentConfig:  fakeRunnerAgentConfig("forbidden"),
	})
	if got := ErrorStatus(err); got != ErrorStatusBlocked {
		t.Fatalf("expected blocked boundary status, got %s: %v", got, err)
	}
	amendmentPath := filepath.Join(runDir, "task-graph-amendments", "task-001-attempt-001.json")
	assertRunnerFileContains(t, amendmentPath, `"requested_files": [`)
	assertRunnerFileContains(t, amendmentPath, `"src/auth/token.go"`)
	assertRunnerFileContains(t, amendmentPath, `"status": "queue_review_required"`)
	assertRunnerFileContains(t, filepath.Join(runDir, "events.ndjson"), "task_boundary_amendment_proposed")
	assertRunnerFileContains(t, filepath.Join(runDir, "events.ndjson"), "task_blocked")
}

func TestRunTaskClassifiesWorkerTimeoutAsBlocked(t *testing.T) {
	repo := makeRunnerRepo(t)
	runDir := t.TempDir()

	_, err := RunTask(context.Background(), Options{
		Project:      registry.Project{ID: "argora", RepoPath: repo},
		Run:          runpkg.Record{ID: "2026-05-09-1000-test", Path: runDir},
		Task:         runnerTask([]string{fakeRunnerValidationCommand("pass")}),
		WorktreesDir: filepath.Join(t.TempDir(), "worktrees"),
		BranchPrefix: "argora",
		AgentConfig:  fakeRunnerAgentConfig("sleep"),
		TaskTimeout:  10 * time.Millisecond,
	})
	if got := ErrorStatus(err); got != ErrorStatusBlocked {
		t.Fatalf("expected blocked worker timeout status, got %s: %v", got, err)
	}
}

func TestRunTaskStoresLongWorkerErrorInLogArtifact(t *testing.T) {
	repo := makeRunnerRepo(t)
	runDir := t.TempDir()

	_, err := RunTask(context.Background(), Options{
		Project:      registry.Project{ID: "argora", RepoPath: repo},
		Run:          runpkg.Record{ID: "2026-05-09-1000-test", Path: runDir},
		Task:         runnerTask([]string{fakeRunnerValidationCommand("pass")}),
		WorktreesDir: filepath.Join(t.TempDir(), "worktrees"),
		BranchPrefix: "argora",
		AgentConfig:  fakeRunnerAgentConfig("fail-long"),
	})
	if got := ErrorStatus(err); got != ErrorStatusFailed {
		t.Fatalf("expected failed worker status, got %s: %v", got, err)
	}
	events := readRunnerFile(t, filepath.Join(runDir, "events.ndjson"))
	if strings.Contains(events, "LONGERR-"+strings.Repeat("x", 1200)) {
		t.Fatalf("events should not contain full worker stderr")
	}
	if !strings.Contains(events, `"error_log"`) {
		t.Fatalf("events missing error log path:\n%s", events)
	}
	logs, err := filepath.Glob(filepath.Join(runDir, "logs", "task-001", "001", "worker-error.log"))
	if err != nil {
		t.Fatal(err)
	}
	if len(logs) != 1 {
		t.Fatalf("worker error logs = %d", len(logs))
	}
	assertRunnerFileContains(t, logs[0], "LONGERR-"+strings.Repeat("x", 1200))
	agentLogs, err := filepath.Glob(filepath.Join(runDir, "agent-logs", "*.json"))
	if err != nil {
		t.Fatal(err)
	}
	if len(agentLogs) != 1 {
		t.Fatalf("agent logs = %d", len(agentLogs))
	}
	assertRunnerFileContains(t, agentLogs[0], `"error_log_path"`)
}

func TestRunTaskClassifiesValidationTimeoutAsBlocked(t *testing.T) {
	repo := makeRunnerRepo(t)
	runDir := t.TempDir()

	_, err := RunTask(context.Background(), Options{
		Project:      registry.Project{ID: "argora", RepoPath: repo},
		Run:          runpkg.Record{ID: "2026-05-09-1000-test", Path: runDir},
		Task:         runnerTask([]string{fakeRunnerValidationCommand("sleep")}),
		WorktreesDir: filepath.Join(t.TempDir(), "worktrees"),
		BranchPrefix: "argora",
		AgentConfig:  fakeRunnerAgentConfig("write"),
		TaskTimeout:  10 * time.Millisecond,
	})
	if got := ErrorStatus(err); got != ErrorStatusBlocked {
		t.Fatalf("expected blocked validation timeout status, got %s: %v", got, err)
	}
}

func TestRunTaskValidationResultIncludesCommandTiming(t *testing.T) {
	repo := makeRunnerRepo(t)
	runDir := t.TempDir()

	_, err := RunTask(context.Background(), Options{
		Project:      registry.Project{ID: "argora", RepoPath: repo},
		Run:          runpkg.Record{ID: "2026-05-09-1000-test", Path: runDir},
		Task:         runnerTask([]string{fakeRunnerValidationCommand("pass")}),
		WorktreesDir: filepath.Join(t.TempDir(), "worktrees"),
		BranchPrefix: "argora",
		AgentConfig:  fakeRunnerAgentConfig("write"),
	})
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(runDir, "tests", "task-001-test.json"))
	if err != nil {
		t.Fatal(err)
	}
	var result struct {
		Commands []struct {
			StartedAt  string `json:"started_at"`
			FinishedAt string `json:"finished_at"`
			DurationMS int64  `json:"duration_ms"`
		} `json:"commands"`
	}
	if err := json.Unmarshal(data, &result); err != nil {
		t.Fatal(err)
	}
	if len(result.Commands) != 1 || result.Commands[0].StartedAt == "" || result.Commands[0].FinishedAt == "" {
		t.Fatalf("missing command timing: %+v", result.Commands)
	}
}

func TestPromptIncludesTaskDetails(t *testing.T) {
	prompt := Prompt(taskgraph.Task{
		ID:                 "task-001",
		Title:              "Add thing",
		Description:        "Do the thing.",
		AcceptanceCriteria: []string{"Thing works"},
		ValidationCommands: []string{"go test ./..."},
		AllowedFiles:       []string{"src/**"},
		ForbiddenFiles:     []string{"src/auth/**"},
	})
	for _, want := range []string{"task-001", "Thing works", "go test ./...", "memory_update_suggestions"} {
		if !strings.Contains(prompt, want) {
			t.Fatalf("prompt missing %q:\n%s", want, prompt)
		}
	}
}

func TestPromptIncludesGuideContext(t *testing.T) {
	prompt := PromptWithFeedbackAndGuides(runnerTask([]string{"go test ./..."}), "", "Keep changes surgical.")
	if !strings.Contains(prompt, "Argora context") || !strings.Contains(prompt, "Keep changes surgical.") {
		t.Fatalf("prompt missing guide context:\n%s", prompt)
	}
}

func TestTaskCommitMessageUsesConventionalCommits(t *testing.T) {
	tests := []struct {
		name    string
		task    taskgraph.Task
		changed []string
		want    string
	}{
		{
			name:    "feature scoped from internal package",
			task:    taskgraph.Task{ID: "task-001", Title: "Add project registration", AssignedAgent: "backend-engineer"},
			changed: []string{"internal/project/project.go"},
			want:    "feat(project): add project registration\n\nArgora-Task-ID: task-001",
		},
		{
			name:    "docs from markdown files",
			task:    taskgraph.Task{ID: "task-002", Title: "Update setup guide"},
			changed: []string{"README.md", "docs/internal/spec.md"},
			want:    "docs(docs): update setup guide\n\nArgora-Task-ID: task-002",
		},
		{
			name:    "fix from task language",
			task:    taskgraph.Task{ID: "task-003", Title: "Fix stale run recovery"},
			changed: []string{"internal/scheduler/scheduler.go"},
			want:    "fix(scheduler): fix stale run recovery\n\nArgora-Task-ID: task-003",
		},
		{
			name:    "mixed files fallback scope",
			task:    taskgraph.Task{ID: "task-004", Title: "Refresh release checks"},
			changed: []string{"internal/web/server.go", "web/src/ui/App.tsx"},
			want:    "chore(web): refresh release checks\n\nArgora-Task-ID: task-004",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := taskCommitMessage(tt.task, tt.changed); got != tt.want {
				t.Fatalf("message = %q, want %q", got, tt.want)
			}
		})
	}
}

func runnerTask(validation []string) taskgraph.Task {
	return taskgraph.Task{
		ID:                 "task-001",
		Title:              "Add thing",
		Description:        "Do the thing.",
		AssignedAgent:      "backend-engineer",
		AllowedFiles:       []string{"internal/run/**"},
		ForbiddenFiles:     []string{"src/auth/**"},
		AcceptanceCriteria: []string{"Thing works"},
		ValidationCommands: validation,
		RiskLevel:          "low",
	}
}

func fakeRunnerAgentConfig(mode string) agents.WorkerConfig {
	return agents.WorkerConfig{
		DefaultAgent: "codex",
		Codex: agents.CodexConfig{
			Enabled: true,
			Binary:  os.Args[0],
			Model:   "worker-" + mode,
		},
	}
}

func fakeRunnerValidationCommand(mode string) string {
	switch mode {
	case "fail":
		return "git diff --definitely-not-a-real-option"
	case "sleep":
		if os.PathSeparator == '\\' {
			return "ping -n 3 127.0.0.1 >NUL"
		}
		return "sleep 2"
	default:
		return "git status --short"
	}
}

func makeRunnerRepo(t *testing.T) string {
	t.Helper()
	repo := t.TempDir()
	runRunnerCmd(t, repo, "git", "init")
	runRunnerCmd(t, repo, "git", "config", "user.email", "test@example.com")
	runRunnerCmd(t, repo, "git", "config", "user.name", "Test User")
	if err := os.WriteFile(filepath.Join(repo, "README.md"), []byte("# Test\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runRunnerCmd(t, repo, "git", "add", ".")
	runRunnerCmd(t, repo, "git", "commit", "-m", "init")
	return repo
}

func runRunnerCmd(t *testing.T, dir, name string, args ...string) {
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

func assertRunnerFileContains(t *testing.T, path, want string) {
	t.Helper()
	data := readRunnerFile(t, path)
	if !strings.Contains(data, want) {
		t.Fatalf("%s missing %q:\n%s", path, want, data)
	}
}

func readRunnerFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestMain(m *testing.M) {
	if len(os.Args) > 1 && os.Args[1] == "exec" {
		fakeRunnerCodex()
		return
	}
	os.Exit(m.Run())
}

func fakeRunnerCodex() {
	mode := ""
	workdir := ""
	outputPath := ""
	for i, arg := range os.Args {
		switch arg {
		case "--model":
			if i+1 < len(os.Args) {
				mode = os.Args[i+1]
			}
		case "--cd":
			if i+1 < len(os.Args) {
				workdir = os.Args[i+1]
			}
		case "--output-last-message":
			if i+1 < len(os.Args) {
				outputPath = os.Args[i+1]
			}
		}
	}
	switch mode {
	case "worker-sleep":
		time.Sleep(time.Second)
	case "worker-fail-long":
		_, _ = os.Stderr.WriteString("LONGERR-" + strings.Repeat("x", 1200))
		os.Exit(2)
	case "worker-forbidden":
		_ = os.MkdirAll(filepath.Join(workdir, "src", "auth"), 0o755)
		_ = os.WriteFile(filepath.Join(workdir, "src", "auth", "token.go"), []byte("package auth\n"), 0o644)
	case "worker-write":
		_ = os.MkdirAll(filepath.Join(workdir, "internal", "run"), 0o755)
		_ = os.WriteFile(filepath.Join(workdir, "internal", "run", "task-001.txt"), []byte("changed\n"), 0o644)
	}
	if outputPath != "" {
		_ = os.WriteFile(outputPath, []byte("worker completed\n"), 0o644)
	}
	os.Exit(0)
}
