package report

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"argora/internal/registry"
	"argora/internal/reviewer"
	runpkg "argora/internal/run"
	"argora/internal/scheduler"
	"argora/internal/taskgraph"
	"argora/internal/tester"
	"argora/internal/trace"
)

func TestGenerateIncludesStatusesReviewsWarningsAndMemory(t *testing.T) {
	projectPath := t.TempDir()
	runRecord := makeReportRun(t, projectPath, "2026-05-09-1000-test")
	graph := taskgraph.Graph{RunID: runRecord.ID, Tasks: []taskgraph.Task{
		reportTask("task-001", "medium"),
		reportTask("task-002", "high"),
	}}
	if err := taskgraph.Save(runRecord.TaskGraphPath, graph); err != nil {
		t.Fatal(err)
	}
	if err := scheduler.WriteStatus(filepath.Join(runRecord.Path, "run-status.json"), scheduler.Status{
		RunID:  runRecord.ID,
		Status: scheduler.RunCompleted,
		Tasks: []scheduler.TaskStatus{
			{ID: "task-001", Status: scheduler.TaskCompleted, Attempts: 1},
			{ID: "task-002", Status: scheduler.TaskCompleted, Attempts: 1},
		},
	}); err != nil {
		t.Fatal(err)
	}
	writeTest(t, runRecord, "task-001", "pass")
	writeTest(t, runRecord, "task-002", "pass")
	writeReview(t, runRecord, "task-001", "pass")
	if err := os.MkdirAll(filepath.Join(runRecord.Path, "results"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := trace.WriteInvocation(runRecord.Path, trace.Invocation{
		ID:       "log-worker",
		Role:     "worker",
		Adapter:  "codex",
		RepoRoot: projectPath,
		Status:   "pass",
		TokenUsage: &trace.TokenUsage{
			InputTokens:  120,
			OutputTokens: 30,
			TotalTokens:  150,
			Estimated:    true,
			Source:       "argora_estimate",
		},
	}); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(runRecord.Path, "results", "task-001-result.md"), []byte(`worker done
{"memory_update_suggestions":[{"target":"project/testing.md","type":"add","reason":"Document command","suggested_text":"Run go test ./...","confidence":"high"}]}
`), 0o644); err != nil {
		t.Fatal(err)
	}
	attemptDir := filepath.Join(runRecord.Path, "attempts", "task-001", "001")
	if err := os.MkdirAll(attemptDir, 0o755); err != nil {
		t.Fatal(err)
	}

	result, err := Generate(Options{
		Project:           registry.Project{ID: "argora", Name: "Argora"},
		ProjectMemoryPath: projectPath,
		Run:               runRecord,
		WorktreesDir:      filepath.Join(projectPath, "worktrees"),
		BranchPrefix:      "argora",
		Now:               time.Date(2026, 5, 9, 10, 0, 0, 0, time.UTC),
	})
	if err != nil {
		t.Fatal(err)
	}
	if result.MemoryAdded != 1 {
		t.Fatalf("memory added = %d, want 1", result.MemoryAdded)
	}
	data, err := os.ReadFile(result.Path)
	if err != nil {
		t.Fatal(err)
	}
	reportText := string(data)
	for _, want := range []string{"Task Attempts", attemptDir, "task-001", "pass", "task-002 is missing review output", "Token Usage", "| All agents | 120 | 30 | 150 | yes |", "Recommended Next Action", "Added pending suggestions: 1"} {
		if !strings.Contains(reportText, want) {
			t.Fatalf("report missing %q:\n%s", want, reportText)
		}
	}
}

func TestGenerateUsesIntegrationChangedFilesAndSubmittedRecommendation(t *testing.T) {
	projectPath := t.TempDir()
	runRecord := makeReportRun(t, projectPath, "2026-05-09-1100-submit")
	graph := taskgraph.Graph{RunID: runRecord.ID, Tasks: []taskgraph.Task{reportTask("task-001", "low")}}
	if err := taskgraph.Save(runRecord.TaskGraphPath, graph); err != nil {
		t.Fatal(err)
	}
	if err := scheduler.WriteStatus(filepath.Join(runRecord.Path, "run-status.json"), scheduler.Status{
		RunID:  runRecord.ID,
		Status: scheduler.RunCompleted,
		Tasks:  []scheduler.TaskStatus{{ID: "task-001", Status: scheduler.TaskAccepted, Attempts: 1}},
	}); err != nil {
		t.Fatal(err)
	}
	writeTest(t, runRecord, "task-001", "pass")
	writeReview(t, runRecord, "task-001", "pass")
	integrationReport := "# Integration Report\n\n" +
		"Readiness: ready\n\n" +
		"Final branch: `argora/run/final`\n\n" +
		"Final worktree: `tmp/final`\n\n" +
		"## Changed Files\n\n" +
		"### task-001\n\n" +
		"- index.html\n"
	if err := os.WriteFile(filepath.Join(runRecord.Path, "integration-report.md"), []byte(integrationReport), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := trace.AppendEvent(runRecord.Path, trace.Event{Type: "submit_finished", Status: "completed", Message: "abc123"}); err != nil {
		t.Fatal(err)
	}

	result, err := Generate(Options{
		Project:           registry.Project{ID: "web", Name: "Web"},
		ProjectMemoryPath: projectPath,
		Run:               runRecord,
		WorktreesDir:      filepath.Join(projectPath, "worktrees"),
		BranchPrefix:      "argora",
		Now:               time.Date(2026, 5, 9, 11, 0, 0, 0, time.UTC),
	})
	if err != nil {
		t.Fatal(err)
	}
	reportText := readReportFile(t, result.Path)
	for _, want := range []string{"- index.html", "Submit is complete", "completed abc123"} {
		if !strings.Contains(reportText, want) {
			t.Fatalf("report missing %q:\n%s", want, reportText)
		}
	}
	if strings.Contains(reportText, "decide whether to integrate accepted task branches") {
		t.Fatalf("report contains stale recommendation:\n%s", reportText)
	}
}

func TestLatestRunPicksNewest(t *testing.T) {
	projectPath := t.TempDir()
	makeReportRun(t, projectPath, "2026-05-09-0900-old")
	newest := makeReportRun(t, projectPath, "2026-05-09-1000-new")
	got, err := LatestRun(projectPath)
	if err != nil {
		t.Fatal(err)
	}
	if got.ID != newest.ID {
		t.Fatalf("latest = %s, want %s", got.ID, newest.ID)
	}
}

func readReportFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func makeReportRun(t *testing.T, projectPath, runID string) runpkg.Record {
	t.Helper()
	runPath := filepath.Join(projectPath, "runs", runID)
	if err := os.MkdirAll(runPath, 0o755); err != nil {
		t.Fatal(err)
	}
	record, err := runpkg.Show(projectPath, runID)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(record.IdeaPath, []byte("# Idea\n\nAdd reports.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(record.ApprovedPath, []byte("# Approved\n\nBuild reports.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return record
}

func reportTask(id, risk string) taskgraph.Task {
	return taskgraph.Task{
		ID:                 id,
		Title:              "Task " + id,
		Description:        "Do work.",
		AssignedAgent:      "backend-engineer",
		AcceptanceCriteria: []string{"Done"},
		ValidationCommands: []string{"go test ./..."},
		RiskLevel:          risk,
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
	if err := reviewer.SaveJSON(path, reviewer.Review{Verdict: verdict, Summary: "Looks good.", Confidence: 0.9}); err != nil {
		t.Fatal(err)
	}
}
