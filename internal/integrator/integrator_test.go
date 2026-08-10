package integrator

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"argora/internal/registry"
	"argora/internal/reviewer"
	runpkg "argora/internal/run"
	"argora/internal/scheduler"
	"argora/internal/taskgraph"
	"argora/internal/tester"
)

func TestMergeOrderRespectsDependencies(t *testing.T) {
	graph := taskgraph.Graph{RunID: "run-1", Tasks: []taskgraph.Task{
		integrationTask("task-003", "task-002"),
		integrationTask("task-001"),
		integrationTask("task-002", "task-001"),
	}}
	order := MergeOrder(graph)
	if strings.Join(order, ",") != "task-001,task-002,task-003" {
		t.Fatalf("order = %v", order)
	}
}

func TestRenderIncludesBlockersAndOrder(t *testing.T) {
	report := Render(Result{
		Readiness:   ReadinessBlocked,
		FinalBranch: "argora/run-1/final",
		MergeOrder:  []string{"task-001"},
		Blockers:    []string{"task-001 is missing review output"},
		Tasks: []TaskIntegration{{
			ID:                 "task-001",
			BranchExists:       true,
			TaskStatus:         "completed",
			ValidationStatus:   "pass",
			ReviewVerdict:      "missing",
			RecommendedOrderNo: 1,
		}},
	})
	for _, want := range []string{"Readiness: blocked", "argora/run-1/final", "1. task-001", "task-001 is missing review output"} {
		if !strings.Contains(report, want) {
			t.Fatalf("report missing %q:\n%s", want, report)
		}
	}
}

func TestPrepareReadinessBlockedForMissingReview(t *testing.T) {
	repo := makeIntegratorRepo(t)
	projectPath := t.TempDir()
	record := makeIntegratorRun(t, projectPath, "run-1")
	graph := taskgraph.Graph{RunID: record.ID, Tasks: []taskgraph.Task{integrationTask("task-001")}}
	if err := taskgraph.Save(record.TaskGraphPath, graph); err != nil {
		t.Fatal(err)
	}
	writeStatus(t, record, "task-001", scheduler.TaskCompleted)
	writeTest(t, record, "task-001", "pass")
	run(t, repo, "git", "branch", "argora/run-1/task-001")

	result, err := Prepare(t.Context(), Options{
		Project:      registry.Project{ID: "argora", RepoPath: repo},
		Run:          record,
		BranchPrefix: "argora",
		WorktreesDir: filepath.Join(t.TempDir(), "worktrees"),
	})
	if err != nil {
		t.Fatal(err)
	}
	if result.Readiness != ReadinessBlocked || len(result.Blockers) == 0 {
		t.Fatalf("expected blocked result: %+v", result)
	}
	assertContains(t, result.Path, "missing review")
}

func TestPrepareReadinessReady(t *testing.T) {
	repo := makeIntegratorRepo(t)
	projectPath := t.TempDir()
	record := makeIntegratorRun(t, projectPath, "run-1")
	graph := taskgraph.Graph{RunID: record.ID, Tasks: []taskgraph.Task{integrationTask("task-001")}}
	if err := taskgraph.Save(record.TaskGraphPath, graph); err != nil {
		t.Fatal(err)
	}
	writeStatus(t, record, "task-001", scheduler.TaskCompleted)
	writeTest(t, record, "task-001", "pass")
	writeReview(t, record, "task-001", "pass")
	run(t, repo, "git", "branch", "argora/run-1/task-001")

	result, err := Prepare(t.Context(), Options{
		Project:      registry.Project{ID: "argora", RepoPath: repo},
		Run:          record,
		BranchPrefix: "argora",
		WorktreesDir: filepath.Join(t.TempDir(), "worktrees"),
	})
	if err != nil {
		t.Fatal(err)
	}
	if result.Readiness != ReadinessReady || len(result.Blockers) != 0 {
		t.Fatalf("expected ready result: %+v", result)
	}
	assertContains(t, result.Path, "Readiness: ready")
}

func TestPrepareListsCommittedTaskFiles(t *testing.T) {
	repo := makeIntegratorRepo(t)
	projectPath := t.TempDir()
	record := makeIntegratorRun(t, projectPath, "run-1")
	graph := taskgraph.Graph{RunID: record.ID, Tasks: []taskgraph.Task{integrationTask("task-001")}}
	if err := taskgraph.Save(record.TaskGraphPath, graph); err != nil {
		t.Fatal(err)
	}
	writeStatus(t, record, "task-001", scheduler.TaskCompleted)
	writeTest(t, record, "task-001", "pass")
	writeReview(t, record, "task-001", "pass")
	run(t, repo, "git", "checkout", "-b", "argora/run-1/task-001")
	if err := os.WriteFile(filepath.Join(repo, "index.html"), []byte("<h1>2048</h1>\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	run(t, repo, "git", "add", ".")
	run(t, repo, "git", "commit", "-m", "argora: complete task-001")
	run(t, repo, "git", "checkout", "main")

	result, err := Prepare(t.Context(), Options{
		Project:      registry.Project{ID: "argora", RepoPath: repo},
		Run:          record,
		BranchPrefix: "argora",
		WorktreesDir: filepath.Join(t.TempDir(), "worktrees"),
	})
	if err != nil {
		t.Fatal(err)
	}
	if result.Readiness != ReadinessReady {
		t.Fatalf("expected ready result: %+v", result)
	}
	if len(result.Tasks) != 1 || len(result.Tasks[0].ChangedFiles) != 1 || result.Tasks[0].ChangedFiles[0] != "index.html" {
		t.Fatalf("unexpected changed files: %+v", result.Tasks)
	}
	if result.FinalWorktree == "" {
		t.Fatalf("missing final worktree: %+v", result)
	}
	data, err := os.ReadFile(filepath.Join(result.FinalWorktree, "index.html"))
	if err != nil {
		t.Fatalf("expected materialized file in final worktree: %v", err)
	}
	if !strings.Contains(string(data), "2048") {
		t.Fatalf("unexpected final worktree content: %s", string(data))
	}
	if len(result.Tasks[0].AppliedCommits) != 1 {
		t.Fatalf("expected one applied commit: %+v", result.Tasks[0])
	}
	assertContains(t, result.Path, "index.html")
	assertContains(t, result.Path, "Final worktree")
}

func TestPrepareBlocksOnCherryPickConflict(t *testing.T) {
	repo := makeIntegratorRepo(t)
	projectPath := t.TempDir()
	record := makeIntegratorRun(t, projectPath, "run-1")
	graph := taskgraph.Graph{RunID: record.ID, Tasks: []taskgraph.Task{
		integrationTask("task-001"),
		integrationTask("task-002", "task-001"),
	}}
	if err := taskgraph.Save(record.TaskGraphPath, graph); err != nil {
		t.Fatal(err)
	}
	writeStatuses(t, record, map[string]string{
		"task-001": scheduler.TaskAccepted,
		"task-002": scheduler.TaskAccepted,
	})
	for _, taskID := range []string{"task-001", "task-002"} {
		writeTest(t, record, taskID, "pass")
		writeReview(t, record, taskID, "pass")
	}
	run(t, repo, "git", "checkout", "-b", "argora/run-1/task-001")
	if err := os.WriteFile(filepath.Join(repo, "shared.txt"), []byte("task one\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	run(t, repo, "git", "add", ".")
	run(t, repo, "git", "commit", "-m", "argora: complete task-001 attempt 1")
	run(t, repo, "git", "checkout", "main")
	run(t, repo, "git", "checkout", "-b", "argora/run-1/task-002")
	if err := os.WriteFile(filepath.Join(repo, "shared.txt"), []byte("task two\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	run(t, repo, "git", "add", ".")
	run(t, repo, "git", "commit", "-m", "argora: complete task-002 attempt 1")
	run(t, repo, "git", "checkout", "main")

	result, err := Prepare(t.Context(), Options{
		Project:      registry.Project{ID: "argora", RepoPath: repo},
		Run:          record,
		BranchPrefix: "argora",
		WorktreesDir: filepath.Join(t.TempDir(), "worktrees"),
	})
	if err != nil {
		t.Fatal(err)
	}
	if result.Readiness != ReadinessBlocked {
		t.Fatalf("expected blocked conflict result: %+v", result)
	}
	assertContains(t, result.Path, "cherry-pick")
	assertContains(t, result.Path, "Readiness: blocked")
}

func TestPrepareRepairsCherryPickConflict(t *testing.T) {
	repo := makeIntegratorRepo(t)
	projectPath := t.TempDir()
	record := makeIntegratorRun(t, projectPath, "run-1")
	graph := taskgraph.Graph{RunID: record.ID, Tasks: []taskgraph.Task{
		integrationTask("task-001"),
		integrationTask("task-002", "task-001"),
	}}
	if err := taskgraph.Save(record.TaskGraphPath, graph); err != nil {
		t.Fatal(err)
	}
	writeStatuses(t, record, map[string]string{
		"task-001": scheduler.TaskAccepted,
		"task-002": scheduler.TaskAccepted,
	})
	for _, taskID := range []string{"task-001", "task-002"} {
		writeTest(t, record, taskID, "pass")
		writeReview(t, record, taskID, "pass")
	}
	run(t, repo, "git", "checkout", "-b", "argora/run-1/task-001")
	if err := os.WriteFile(filepath.Join(repo, "shared.txt"), []byte("task one\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	run(t, repo, "git", "add", ".")
	run(t, repo, "git", "commit", "-m", "argora: complete task-001 attempt 1")
	run(t, repo, "git", "checkout", "main")
	run(t, repo, "git", "checkout", "-b", "argora/run-1/task-002")
	if err := os.WriteFile(filepath.Join(repo, "shared.txt"), []byte("task two\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	run(t, repo, "git", "add", ".")
	run(t, repo, "git", "commit", "-m", "argora: complete task-002 attempt 1")
	run(t, repo, "git", "checkout", "main")

	repairs := 0
	result, err := Prepare(t.Context(), Options{
		Project:      registry.Project{ID: "argora", RepoPath: repo},
		Run:          record,
		BranchPrefix: "argora",
		WorktreesDir: filepath.Join(t.TempDir(), "worktrees"),
		Repairer: func(ctx context.Context, req RepairRequest) error {
			repairs++
			if req.TaskID != "task-002" || req.FinalWorktree == "" {
				t.Fatalf("unexpected repair request: %+v", req)
			}
			return os.WriteFile(filepath.Join(req.FinalWorktree, "shared.txt"), []byte("task one\ntask two\n"), 0o644)
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if repairs != 1 {
		t.Fatalf("repairs = %d, want 1", repairs)
	}
	if result.Readiness != ReadinessReady {
		t.Fatalf("expected ready repaired integration: %+v", result)
	}
	data, err := os.ReadFile(filepath.Join(result.FinalWorktree, "shared.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(string(data)) != "task one\ntask two" {
		t.Fatalf("unexpected repaired content: %q", string(data))
	}
}

func integrationTask(id string, deps ...string) taskgraph.Task {
	return taskgraph.Task{
		ID:                 id,
		Title:              "Task " + id,
		Description:        "Do work.",
		AssignedAgent:      "backend-engineer",
		Dependencies:       deps,
		AcceptanceCriteria: []string{"Done"},
		ValidationCommands: []string{"go test ./..."},
		RiskLevel:          "low",
	}
}

func makeIntegratorRun(t *testing.T, projectPath, runID string) runpkg.Record {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(projectPath, "runs", runID), 0o755); err != nil {
		t.Fatal(err)
	}
	record, err := runpkg.Show(projectPath, runID)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(record.TasksApprovedPath, []byte(`{"run_id":"`+runID+`","status":"approved"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	return record
}

func writeStatus(t *testing.T, record runpkg.Record, taskID, status string) {
	t.Helper()
	writeStatuses(t, record, map[string]string{taskID: status})
}

func writeStatuses(t *testing.T, record runpkg.Record, statuses map[string]string) {
	t.Helper()
	var tasks []scheduler.TaskStatus
	for taskID, status := range statuses {
		tasks = append(tasks, scheduler.TaskStatus{
			ID:       taskID,
			Status:   status,
			Attempts: 1,
		})
	}
	if err := scheduler.WriteStatus(filepath.Join(record.Path, "run-status.json"), scheduler.Status{
		RunID:  record.ID,
		Tasks:  tasks,
		Status: scheduler.RunCompleted,
	}); err != nil {
		t.Fatal(err)
	}
}

func writeTest(t *testing.T, record runpkg.Record, taskID, status string) {
	t.Helper()
	path := filepath.Join(record.Path, "tests", taskID+"-test.json")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := tester.WriteJSON(path, tester.Result{TaskID: taskID, Status: status}); err != nil {
		t.Fatal(err)
	}
}

func writeReview(t *testing.T, record runpkg.Record, taskID, verdict string) {
	t.Helper()
	path := filepath.Join(record.Path, "reviews", taskID+"-review.json")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := reviewer.SaveJSON(path, reviewer.Review{Verdict: verdict, Summary: "ok", Confidence: 0.9}); err != nil {
		t.Fatal(err)
	}
}

func makeIntegratorRepo(t *testing.T) string {
	t.Helper()
	repo := t.TempDir()
	run(t, repo, "git", "init", "--initial-branch=main")
	run(t, repo, "git", "config", "user.email", "test@example.com")
	run(t, repo, "git", "config", "user.name", "Test User")
	if err := os.WriteFile(filepath.Join(repo, "README.md"), []byte("# Test\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	run(t, repo, "git", "add", ".")
	run(t, repo, "git", "commit", "-m", "init")
	return repo
}

func run(t *testing.T, dir, name string, args ...string) {
	t.Helper()
	cmd := exec.Command(name, args...)
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%s %v failed: %v\n%s", name, args, err, string(out))
	}
}

func assertContains(t *testing.T, path, want string) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), want) {
		t.Fatalf("%s missing %q:\n%s", path, want, string(data))
	}
}
