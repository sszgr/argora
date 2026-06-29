package web

import (
	"archive/zip"
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"argora/internal/config"
	"argora/internal/decisions"
	argoragit "argora/internal/git"
	"argora/internal/language"
	"argora/internal/memory"
	prdpkg "argora/internal/prd"
	"argora/internal/proposals"
	"argora/internal/registry"
	"argora/internal/reviewer"
	runpkg "argora/internal/run"
	"argora/internal/runintegration"
	"argora/internal/scheduler"
	"argora/internal/taskgraph"
	"argora/internal/tester"
	"argora/internal/trace"
	"argora/internal/workqueue"
)

func TestProjectAPI(t *testing.T) {
	server, _ := newTestServer(t)
	body := get(t, server, "/api/v1/project", http.StatusOK)
	if !strings.Contains(body, `"id": "argora"`) || !strings.Contains(body, `"memory_path"`) || !strings.Contains(body, `"project_config"`) {
		t.Fatalf("unexpected project response:\n%s", body)
	}
}

func TestHostedModeRedactsPathsAndRejectsAgentCommandChanges(t *testing.T) {
	server := httptest.NewServer(NewServer(Options{
		Hosted: true,
		Project: registry.Project{
			ID:       "prj-hosted",
			Name:     "Hosted Project",
			RepoPath: "/workspace/repo",
		},
		Paths: config.Paths{
			Home:         "/argora-home",
			ConfigPath:   "/argora-home/config.toml",
			RegistryPath: "/argora-home/registry.json",
			WorktreesDir: "/workspace/repo/.argora/worktrees",
		},
		ProjectMemoryPath: "/workspace/repo/.argora",
	}).Handler())
	defer server.Close()

	body := get(t, server, "/api/v1/project", http.StatusOK)
	if !strings.Contains(body, `"hosted": true`) {
		t.Fatalf("hosted project response missing mode:\n%s", body)
	}
	for _, leaked := range []string{"/workspace", "/argora-home", `"paths"`, `"repo_path"`, `"memory_path"`} {
		if strings.Contains(body, leaked) {
			t.Fatalf("hosted project response leaked %q:\n%s", leaked, body)
		}
	}
	for _, message := range []string{
		"agent failed: /workspace/repo/.argora/run.json",
		`agent failed: C:\workspace\repo\.argora\run.json`,
		"agent output referenced `/workspace/repo/.argora/run.json`",
	} {
		sanitized := sanitizeHostedValue(message).(string)
		if strings.Contains(sanitized, "workspace") || !strings.Contains(sanitized, "[redacted-path]") {
			t.Fatalf("hosted error was not sanitized: %q", sanitized)
		}
	}
	if sanitized := sanitizeHostedValue("/workspace/repo/.argora/run.json").(string); sanitized != "[redacted-path]" {
		t.Fatalf("hosted absolute path = %q", sanitized)
	}
	if sanitized := sanitizeHostedValue("routes: /api/v1/orders and /admin").(string); sanitized != "routes: /api/v1/orders and /admin" {
		t.Fatalf("hosted route text was unexpectedly sanitized: %q", sanitized)
	}
	if sanitized := sanitizeHostedValue("/api/v1/runs/run-1/branches").(string); sanitized != "/api/v1/runs/run-1/branches" {
		t.Fatalf("hosted API action was unexpectedly sanitized: %q", sanitized)
	}
	event := trace.Event{
		Message:       "review prompt `/workspace/repo/.argora/review.json`",
		ArtifactPaths: map[string]string{"review": "/workspace/repo/.argora/review.json"},
	}
	sanitizedEvent, err := json.Marshal(sanitizeHostedJSONValue(event))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(sanitizedEvent), "/workspace") || !strings.Contains(string(sanitizedEvent), "[redacted-path]") {
		t.Fatalf("hosted SSE event was not sanitized: %s", sanitizedEvent)
	}

	body = post(t, server, "/api/v1/config/agents", `{"default_agent":"custom"}`, http.StatusForbidden)
	if !strings.Contains(body, "managed by Argora Cloud") {
		t.Fatalf("unexpected hosted config rejection:\n%s", body)
	}
}

func TestHostedModeRedactsPlainTextAPIResponses(t *testing.T) {
	server := httptest.NewServer((&Server{opts: Options{Hosted: true}}).hostedMode(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		_, _ = w.Write([]byte("Final worktree: `/workspace/repo/.argora/worktrees/final`\n"))
	})))
	defer server.Close()

	body := get(t, server, "/api/v1/report", http.StatusOK)
	if strings.Contains(body, "/workspace") || !strings.Contains(body, "[redacted-path]") {
		t.Fatalf("hosted text response was not sanitized:\n%s", body)
	}
}

func TestHostedModePreservesZIPExports(t *testing.T) {
	body := []byte{'P', 'K', 3, 4, 0, 1, 2, 3}
	server := httptest.NewServer((&Server{opts: Options{Hosted: true}}).hostedMode(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/zip")
		w.Header().Set("Content-Disposition", `attachment; filename="snapshot.zip"`)
		_, _ = w.Write(body)
	})))
	t.Cleanup(server.Close)
	res, err := http.Get(server.URL + "/api/v1/runs/run-1/exports/integration.zip")
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	got, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, body) {
		t.Fatalf("hosted ZIP body = %#v, want %#v", got, body)
	}
}

func TestPreviousValidationFeedbackReturnsFailedValidationReason(t *testing.T) {
	runPath := t.TempDir()
	testsPath := filepath.Join(runPath, "tests")
	if err := os.MkdirAll(testsPath, 0o755); err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(tester.Result{
		Status:        "fail",
		FailureReason: "build could not resolve next-auth/jwt",
		Commands: []tester.CommandResult{{
			Command:       "npm test",
			ExitCode:      1,
			StdoutSummary: "playwright assertion detail",
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(testsPath, "task-003-test.json"), data, 0o644); err != nil {
		t.Fatal(err)
	}
	got := previousValidationFeedback(runPath, "task-003")
	for _, want := range []string{"build could not resolve next-auth/jwt", "Failed command stdout:\nplaywright assertion detail"} {
		if !strings.Contains(got, want) {
			t.Fatalf("feedback missing %q:\n%s", want, got)
		}
	}
}

func TestCapabilitiesAPI(t *testing.T) {
	server, _ := newTestServer(t)
	body := get(t, server, "/api/v1/capabilities", http.StatusOK)
	for _, want := range []string{`"version": "v1"`, `"submit_readiness"`, `"sse_sequence"`, `"validation_command_lint"`, `"custom_role": "worker_only"`} {
		if !strings.Contains(body, want) {
			t.Fatalf("capabilities missing %q:\n%s", want, body)
		}
	}
}

func TestValidationCommandLintAPI(t *testing.T) {
	server, _ := newTestServer(t)
	body := post(t, server, "/api/v1/validation/commands/lint", `{"commands":["go test ./...","git reset --hard HEAD","! grep secret README.md"]}`, http.StatusOK)
	for _, want := range []string{`"valid": false`, `"code": "dangerous_fragment"`, `"code": "fragile_shell_negation"`, `"shell_hint": "posix"`} {
		if !strings.Contains(body, want) {
			t.Fatalf("lint response missing %q:\n%s", want, body)
		}
	}
	body = post(t, server, "/api/v1/validation/commands/lint", `{}`, http.StatusBadRequest)
	if !strings.Contains(body, "command or commands is required") {
		t.Fatalf("unexpected empty lint response:\n%s", body)
	}
}

func TestMissionControlOwnerActionAndEvidenceAPI(t *testing.T) {
	server, record := newTestServer(t)
	body := get(t, server, "/api/v1/mission-control", http.StatusOK)
	for _, want := range []string{`"ok": true`, `"owner_actions"`, `"recommendation"`, record.ID} {
		if !strings.Contains(body, want) {
			t.Fatalf("mission control missing %q:\n%s", want, body)
		}
	}
	body = get(t, server, "/api/v1/runs/"+record.ID+"/owner-next-action", http.StatusOK)
	for _, want := range []string{`"owner_next_action"`, `"label"`, `"allowed_actions"`} {
		if !strings.Contains(body, want) {
			t.Fatalf("owner next action missing %q:\n%s", want, body)
		}
	}
	body = get(t, server, "/api/v1/runs/"+record.ID+"/evidence", http.StatusOK)
	for _, want := range []string{`"runtime"`, `"submit_readiness"`, `"agent_logs"`, `"artifacts"`} {
		if !strings.Contains(body, want) {
			t.Fatalf("evidence missing %q:\n%s", want, body)
		}
	}
}

func TestDecisionSummaryAPI(t *testing.T) {
	server, record := newTestServer(t)
	body := get(t, server, "/api/v1/runs/"+record.ID+"/decisions/summary", http.StatusOK)
	for _, want := range []string{`"ok": true`, `"pending": 1`, `"recommended"`, `"decisions_dir"`, `"final-submit"`} {
		if !strings.Contains(body, want) {
			t.Fatalf("decision summary missing %q:\n%s", want, body)
		}
	}
}

func TestPRDReadinessAPI(t *testing.T) {
	server, record := newTestServer(t)
	body := get(t, server, "/api/v1/runs/"+record.ID+"/prd/readiness", http.StatusOK)
	if !strings.Contains(body, `"readiness": "missing"`) || !strings.Contains(body, `"next_action": "generate_prd"`) {
		t.Fatalf("unexpected missing PRD readiness:\n%s", body)
	}
	if _, _, err := prdpkg.AddRevision(record.Path, record.ID, []byte("# PRD\n\n## Problem\n\nKnown.\n"), prdpkg.SourceProposal{}, time.Now()); err != nil {
		t.Fatal(err)
	}
	body = get(t, server, "/api/v1/runs/"+record.ID+"/prd/readiness", http.StatusOK)
	if !strings.Contains(body, `"readiness": "draft"`) || !strings.Contains(body, `"next_action": "approve_prd"`) {
		t.Fatalf("unexpected draft PRD readiness:\n%s", body)
	}
}

func TestDesignAPIAndWorkAlias(t *testing.T) {
	server, record := newTestServer(t)
	if err := os.WriteFile(record.ApprovedPRDPath, []byte("# PRD\n\nBuild a Web dashboard.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	body := get(t, server, "/api/v1/design/profiles", http.StatusOK)
	if !strings.Contains(body, `"id": "dense-devtool"`) {
		t.Fatalf("design profiles missing builtin:\n%s", body)
	}
	body = post(t, server, "/api/v1/runs/"+record.ID+"/design/profile", `{"profile_id":"dense-devtool"}`, http.StatusOK)
	if !strings.Contains(body, `"design_profile"`) {
		t.Fatalf("unexpected design profile select response:\n%s", body)
	}
	body = get(t, server, "/api/v1/runs/"+record.ID+"/design/preview", http.StatusOK)
	if !strings.Contains(body, "Dense Devtool Preview") {
		t.Fatalf("unexpected design profile preview:\n%s", body)
	}
	body = post(t, server, "/api/v1/runs/"+record.ID+"/design/generate", `{}`, http.StatusOK)
	if !strings.Contains(body, `"design"`) {
		t.Fatalf("unexpected design generate response:\n%s", body)
	}
	body = get(t, server, "/api/v1/runs/"+record.ID+"/design", http.StatusOK)
	if !strings.Contains(body, `"approved": false`) || !strings.Contains(body, `"relevant": true`) || !strings.Contains(body, `"profile_id": "dense-devtool"`) {
		t.Fatalf("unexpected design show response:\n%s", body)
	}
	body = post(t, server, "/api/v1/runs/"+record.ID+"/design/approve", `{}`, http.StatusOK)
	if !strings.Contains(body, `"approved_design"`) {
		t.Fatalf("unexpected design approve response:\n%s", body)
	}

	queue := workqueue.New(record.ID, []workqueue.Item{{
		ID:                 "work-001",
		Type:               "implementation_task",
		Title:              "Implement dashboard",
		Description:        "Do the dashboard work.",
		AssignedRole:       "worker",
		Status:             workqueue.StatusQueued,
		Priority:           50,
		SourceArtifact:     "approved-prd.md",
		CreatedBy:          "planner-agent",
		RiskLevel:          "medium",
		AcceptanceCriteria: []string{"done"},
		ValidationCommands: []string{"go test ./..."},
	}}, time.Now())
	if err := workqueue.Save(workqueue.Path(record.Path), queue); err != nil {
		t.Fatal(err)
	}
	body = get(t, server, "/api/v1/runs/"+record.ID+"/work", http.StatusOK)
	if !strings.Contains(body, `"items"`) || !strings.Contains(body, `"work-001"`) {
		t.Fatalf("unexpected work alias response:\n%s", body)
	}
	body = post(t, server, "/api/v1/runs/"+record.ID+"/work/work-001/priority", `{"priority":70}`, http.StatusOK)
	if !strings.Contains(body, `"priority": "70"`) {
		t.Fatalf("unexpected priority response:\n%s", body)
	}
}

func TestProjectAPIUsesEffectiveConfigWorktreesDir(t *testing.T) {
	memoryPath := t.TempDir()
	worktreesDir := filepath.Join(t.TempDir(), "project-worktrees")
	server := httptest.NewServer(NewServer(Options{
		Project: registry.Project{ID: "argora", Name: "Argora", RepoPath: t.TempDir(), MemoryPath: memoryPath},
		Paths: config.Paths{
			Home:         t.TempDir(),
			ConfigPath:   filepath.Join(t.TempDir(), "config.toml"),
			RegistryPath: filepath.Join(t.TempDir(), "registry.json"),
			ProjectsDir:  filepath.Dir(memoryPath),
			WorktreesDir: filepath.Join(t.TempDir(), "global-worktrees"),
		},
		Config: config.Config{
			DefaultAgent:              "codex",
			DefaultTaskTimeoutMinutes: 45,
			Paths:                     config.PathsConfig{WorktreesDir: worktreesDir},
			Git:                       config.GitConfig{BranchPrefix: "argora"},
		},
		ProjectMemoryPath: memoryPath,
		BranchPrefix:      "argora",
	}).Handler())
	defer server.Close()
	body := get(t, server, "/api/v1/project", http.StatusOK)
	escapedWorktreesDir := strings.ReplaceAll(worktreesDir, `\`, `\\`)
	if !strings.Contains(body, filepath.ToSlash(worktreesDir)) && !strings.Contains(body, escapedWorktreesDir) {
		t.Fatalf("project response did not expose effective worktrees dir:\n%s", body)
	}
}

func TestConfigAPIUpdatesProjectAgentConfig(t *testing.T) {
	server, record := newTestServer(t)
	body := get(t, server, "/api/v1/config", http.StatusOK)
	if !strings.Contains(body, `"default_agent": "codex"`) || !strings.Contains(body, `"path"`) {
		t.Fatalf("unexpected config response:\n%s", body)
	}

	body = post(t, server, "/api/v1/config/agents", `{
		"default_agent":"claude",
		"agents":{
			"codex":{"enabled":true,"binary":"codex"},
			"claude":{"enabled":true,"binary":"claude","model":"sonnet","permission_mode":"acceptEdits"},
			"custom":{"enabled":false,"command":""}
		}
	}`, http.StatusOK)
	if !strings.Contains(body, `"default_agent": "claude"`) || !strings.Contains(body, `"permission_mode": "acceptEdits"`) {
		t.Fatalf("unexpected config update response:\n%s", body)
	}

	cfg, err := config.Load(config.ProjectConfigPath(filepath.Dir(filepath.Dir(record.Path))))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.DefaultAgent != "claude" || !cfg.Agents.Claude.Enabled || cfg.Agents.Claude.Model != "sonnet" {
		t.Fatalf("project config was not saved: %+v", cfg)
	}

	body = post(t, server, "/api/v1/config/language", `{"owner_language":"zh-CN","engineering_language":"zh-CN"}`, http.StatusOK)
	if !strings.Contains(body, `"owner_language": "zh-CN"`) || !strings.Contains(body, `"engineering_language": "en-US"`) {
		t.Fatalf("unexpected language config response:\n%s", body)
	}
	cfg, err = config.Load(config.ProjectConfigPath(filepath.Dir(filepath.Dir(record.Path))))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Language.OwnerLanguage != "zh-CN" || cfg.Language.EngineeringLanguage != "en-US" {
		t.Fatalf("project language config was not saved: %+v", cfg.Language)
	}
}

func TestConfigAPIRejectsCustomOnlySmartConfiguration(t *testing.T) {
	server, _ := newTestServer(t)
	body := post(t, server, "/api/v1/config/agents", `{
		"default_agent":"custom",
		"agents":{
			"codex":{"enabled":false,"binary":""},
			"claude":{"enabled":false,"binary":""},
			"custom":{"enabled":true,"command":"tool worker"}
		}
	}`, http.StatusBadRequest)
	if !strings.Contains(body, "custom command is worker-only") {
		t.Fatalf("unexpected custom-only rejection:\n%s", body)
	}
}

func TestIdeasAPI(t *testing.T) {
	server, _ := newTestServer(t)
	body := post(t, server, "/api/v1/ideas", `{"title":"Ship web","text":"Build the owner console"}`, http.StatusCreated)
	if !strings.Contains(body, `"id": "idea-`) || !strings.Contains(body, `"title": "Ship web"`) {
		t.Fatalf("unexpected create idea response:\n%s", body)
	}
	body = get(t, server, "/api/v1/ideas", http.StatusOK)
	if !strings.Contains(body, `"Ship web"`) {
		t.Fatalf("unexpected ideas list:\n%s", body)
	}
}

func TestJobsAPIRecordsAsyncAction(t *testing.T) {
	server, record := newTestServer(t)
	body := post(t, server, "/api/v1/runs/"+record.ID+"/approve-tasks", `{}`, http.StatusAccepted)
	if !strings.Contains(body, `"id": "job-`) || !strings.Contains(body, `"type": "approve-tasks"`) {
		t.Fatalf("unexpected job response:\n%s", body)
	}
	body = get(t, server, "/api/v1/jobs", http.StatusOK)
	if !strings.Contains(body, `"approve-tasks"`) {
		t.Fatalf("jobs list missing async action:\n%s", body)
	}
}

func TestAutoRunAPIRequiresIdea(t *testing.T) {
	server, _ := newTestServer(t)
	body := post(t, server, "/api/v1/runs/auto", `{}`, http.StatusBadRequest)
	if !strings.Contains(body, `"idea is required"`) {
		t.Fatalf("unexpected auto validation response:\n%s", body)
	}
}

func TestMemoryAPI(t *testing.T) {
	memoryPath := t.TempDir()
	server := httptest.NewServer(NewServer(Options{
		Project:           registry.Project{ID: "argora", Name: "Argora", RepoPath: t.TempDir(), MemoryPath: memoryPath},
		Paths:             config.Paths{Home: t.TempDir(), ProjectsDir: filepath.Dir(memoryPath), WorktreesDir: filepath.Join(t.TempDir(), "worktrees")},
		ProjectMemoryPath: memoryPath,
		BranchPrefix:      "argora",
	}).Handler())
	defer server.Close()
	if _, _, err := memory.AddSuggestions(memoryPath, []memory.Suggestion{{
		Target: "project/testing.md", Type: "add", Reason: "Document command", SuggestedText: "Run go test ./...", Confidence: "high",
	}}, time.Now()); err != nil {
		t.Fatal(err)
	}
	body := get(t, server, "/api/v1/memory", http.StatusOK)
	if !strings.Contains(body, `"id": "mem-001"`) {
		t.Fatalf("memory list missing suggestion:\n%s", body)
	}
	body = post(t, server, "/api/v1/memory/mem-001/accept", `{}`, http.StatusOK)
	if !strings.Contains(body, `"status": "accepted"`) {
		t.Fatalf("memory accept failed:\n%s", body)
	}
}

func TestContextAndMemoryFilesAPI(t *testing.T) {
	home := t.TempDir()
	repo := t.TempDir()
	memoryPath := filepath.Join(repo, ".argora")
	t.Setenv("ARGORA_HOME", home)
	server := httptest.NewServer(NewServer(Options{
		Project:           registry.Project{ID: "argora", Name: "Argora", RepoPath: repo, MemoryPath: memoryPath},
		Paths:             config.Paths{Home: home, ProjectsDir: filepath.Dir(memoryPath), WorktreesDir: filepath.Join(t.TempDir(), "worktrees")},
		ProjectMemoryPath: memoryPath,
		BranchPrefix:      "argora",
	}).Handler())
	defer server.Close()

	body := get(t, server, "/api/v1/memory/files", http.StatusOK)
	for _, want := range []string{`"scope": "global"`, `"scope": "project"`, `"scope": "role"`, `"scope": "guide"`, `"AGENTS.md"`} {
		if !strings.Contains(body, want) {
			t.Fatalf("memory files response missing %q:\n%s", want, body)
		}
	}

	put(t, server, "/api/v1/memory/files/global/core", `{"content":"Global rule\n"}`, http.StatusOK)
	put(t, server, "/api/v1/memory/files/project/overview", `{"content":"Project overview\n"}`, http.StatusOK)
	put(t, server, "/api/v1/memory/files/role/worker", `{"content":"Worker rule\n"}`, http.StatusOK)
	put(t, server, "/api/v1/memory/files/role/frontend", `{"content":"Frontend rule\n"}`, http.StatusOK)
	put(t, server, "/api/v1/memory/files/guide/agents", `{"content":"# Agent Guide\n\nRepo rule\n"}`, http.StatusBadRequest)
	put(t, server, "/api/v1/memory/files/guide/agents", `{"content":"# Agent Guide\n\nRepo rule\n","confirm":true}`, http.StatusOK)

	body = get(t, server, "/api/v1/context?role=worker", http.StatusOK)
	for _, want := range []string{"Global rule", "Project overview", "Worker rule", "Repo rule"} {
		if !strings.Contains(body, want) {
			t.Fatalf("context response missing %q:\n%s", want, body)
		}
	}

	body = get(t, server, "/api/v1/context?role=frontend", http.StatusOK)
	for _, want := range []string{`"role": "frontend"`, "Frontend rule", `"id": "product"`, `"exists": false`} {
		if !strings.Contains(body, want) {
			t.Fatalf("frontend context response missing %q:\n%s", want, body)
		}
	}

	get(t, server, "/api/v1/context?role=unknown", http.StatusBadRequest)
	get(t, server, "/api/v1/memory/files/project/%2e%2e", http.StatusBadRequest)
	get(t, server, "/api/v1/memory/files/project/missing", http.StatusBadRequest)
}

func TestRunsAndRunDetailAPI(t *testing.T) {
	server, record := newTestServer(t)
	if _, err := trace.WriteInvocation(record.Path, trace.Invocation{
		ID:         "tokens-001",
		Role:       "worker",
		Adapter:    "codex",
		OutputPath: filepath.Join(record.Path, "results", "task-001-result.md"),
		StartedAt:  time.Now().Format(time.RFC3339Nano),
		FinishedAt: time.Now().Format(time.RFC3339Nano),
		Status:     "completed",
		TokenUsage: &trace.TokenUsage{InputTokens: 100, OutputTokens: 50, TotalTokens: 150, Source: "test"},
	}); err != nil {
		t.Fatal(err)
	}
	body := get(t, server, "/api/v1/runs", http.StatusOK)
	if !strings.Contains(body, record.ID) || !strings.Contains(body, `"status": "completed"`) || !strings.Contains(body, `"total_tokens": 150`) {
		t.Fatalf("unexpected runs response:\n%s", body)
	}

	body = get(t, server, "/api/v1/runs/"+record.ID, http.StatusOK)
	for _, want := range []string{`"status_snapshot"`, `"pending_decisions_detail"`, `"integration"`, `"final_worktree"`, `"language"`, `"missing": true`} {
		if !strings.Contains(body, want) {
			t.Fatalf("run detail missing %q:\n%s", want, body)
		}
	}
	if !strings.Contains(body, `"next_action": "resolve_final_submit"`) || !strings.Contains(body, `"final-submit owner decision is pending"`) {
		t.Fatalf("run detail should prioritize pending final-submit decision:\n%s", body)
	}
}

func TestRunLanguageArtifactAppearsInRunDetail(t *testing.T) {
	memoryPath := t.TempDir()
	s := NewServer(Options{
		Project: registry.Project{ID: "argora", Name: "Argora", RepoPath: t.TempDir(), MemoryPath: memoryPath},
		Paths: config.Paths{
			Home:         t.TempDir(),
			ConfigPath:   filepath.Join(t.TempDir(), "config.toml"),
			RegistryPath: filepath.Join(t.TempDir(), "registry.json"),
			ProjectsDir:  filepath.Dir(memoryPath),
			WorktreesDir: filepath.Join(t.TempDir(), "worktrees"),
		},
		Config: config.Config{
			DefaultAgent:              "codex",
			DefaultTaskTimeoutMinutes: 45,
			Paths:                     config.PathsConfig{WorktreesDir: filepath.Join(t.TempDir(), "worktrees")},
			Git:                       config.GitConfig{BranchPrefix: "argora"},
			Language:                  config.LanguageConfig{OwnerLanguage: "auto", EngineeringLanguage: "en-US"},
			Agents:                    config.Default().Agents,
		},
		ProjectMemoryPath: memoryPath,
		BranchPrefix:      "argora",
	})
	record, err := s.createRunOnlyWithLanguage("做一个后台工具", "", "")
	if err != nil {
		t.Fatal(err)
	}
	artifact, err := language.Load(record.Path)
	if err != nil {
		t.Fatal(err)
	}
	if artifact.OwnerLanguage != language.ZhCN || artifact.Source != "idea" {
		t.Fatalf("language artifact = %+v", artifact)
	}

	server := httptest.NewServer(s.Handler())
	t.Cleanup(server.Close)
	body := get(t, server, "/api/v1/runs/"+record.ID, http.StatusOK)
	for _, want := range []string{`"language"`, `"owner_language": "zh-CN"`, `"engineering_language": "en-US"`, `"source": "idea"`} {
		if !strings.Contains(body, want) {
			t.Fatalf("run detail missing %q:\n%s", want, body)
		}
	}
}

func TestPreviewStartListAndStop(t *testing.T) {
	server, record := newTestServer(t)
	command := "sleep 2"
	if runtime.GOOS == "windows" {
		command = "ping -n 3 127.0.0.1 >NUL"
	}
	body := post(t, server, "/api/v1/runs/"+record.ID+"/preview/start", fmt.Sprintf(`{"root":"repo","command":%q}`, command), http.StatusAccepted)
	var started struct {
		Preview PreviewSession `json:"preview"`
	}
	if err := json.Unmarshal([]byte(body), &started); err != nil {
		t.Fatal(err)
	}
	if started.Preview.ID == "" || started.Preview.Status != "running" || started.Preview.URL == "" {
		t.Fatalf("unexpected preview start response:\n%s", body)
	}
	if !strings.HasPrefix(started.Preview.URL, "http://") || !strings.Contains(started.Preview.URL, fmt.Sprintf(":%d/", started.Preview.Port)) {
		t.Fatalf("preview URL should point directly at its port, got %q", started.Preview.URL)
	}
	body = get(t, server, "/api/v1/runs/"+record.ID+"/preview", http.StatusOK)
	if !strings.Contains(body, started.Preview.ID) || !strings.Contains(body, `"root": "repo"`) {
		t.Fatalf("preview list missing session:\n%s", body)
	}
	body = post(t, server, "/api/v1/runs/"+record.ID+"/preview/"+started.Preview.ID+"/stop", `{}`, http.StatusOK)
	if !strings.Contains(body, `"ok": true`) {
		t.Fatalf("unexpected preview stop response:\n%s", body)
	}
}

func TestPreviewPublicURLUsesForwardedOrConfiguredHost(t *testing.T) {
	req := httptest.NewRequest(http.MethodPost, "http://internal:8080/api/v1/runs/run-1/preview/start", nil)
	req.Header.Set("X-Forwarded-Host", "project.example.com")
	req.Header.Set("X-Forwarded-Proto", "https")
	if got := previewPublicURL(req, 18080); got != "https://project.example.com:18080/" {
		t.Fatalf("previewPublicURL = %q", got)
	}
	t.Setenv("ARGORA_PREVIEW_PUBLIC_HOST", "preview.example.com")
	t.Setenv("ARGORA_PREVIEW_PUBLIC_SCHEME", "http")
	if got := previewPublicURL(req, 18081); got != "http://preview.example.com:18081/" {
		t.Fatalf("configured previewPublicURL = %q", got)
	}
}

func TestPreviewPublicURLUsesTemplate(t *testing.T) {
	req := httptest.NewRequest(http.MethodPost, "http://internal:8080/api/v1/runs/run-1/preview/start", nil)
	t.Setenv("ARGORA_CLOUD_PROJECT_ID", "prj-test")
	t.Setenv("ARGORA_PREVIEW_PUBLIC_URL_TEMPLATE", "https://pv-{port}-{project_id}.example.com/")
	if got := previewPublicURL(req, 18080); got != "https://pv-18080-prj-test.example.com/" {
		t.Fatalf("templated previewPublicURL = %q", got)
	}
}

func TestPreviewPublicURLTemplateAllowsMissingProjectID(t *testing.T) {
	req := httptest.NewRequest(http.MethodPost, "http://internal:8080/api/v1/runs/run-1/preview/start", nil)
	t.Setenv("ARGORA_PREVIEW_PUBLIC_URL_TEMPLATE", "https://pv-{port}-{project_id}.example.com/")
	if got := previewPublicURL(req, 18080); got != "https://pv-18080-.example.com/" {
		t.Fatalf("templated previewPublicURL with missing project id = %q", got)
	}
}

func TestResolvePreviewConfigPrefersProjectJSON(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "argora.preview.json"), []byte(`{"command":"npm run preview -- --port $ARGORA_PREVIEW_PORT","env":{"NEXT_PUBLIC_ARGORA_PREVIEW":"1"}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	config, source, err := resolvePreviewConfig(dir)
	if err != nil {
		t.Fatal(err)
	}
	if source != "argora.preview.json" || config.Command != "npm run preview -- --port $ARGORA_PREVIEW_PORT" || config.Env["NEXT_PUBLIC_ARGORA_PREVIEW"] != "1" {
		t.Fatalf("unexpected preview config: source=%q config=%#v", source, config)
	}
}

func TestResolvePreviewConfigFallsBackToPackageDevScript(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "package.json"), []byte(`{"scripts":{"dev":"next dev"}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	config, source, err := resolvePreviewConfig(dir)
	if err != nil {
		t.Fatal(err)
	}
	if source != "package.json" || config.Command != "npm run dev -- --hostname $ARGORA_PREVIEW_HOST --port $ARGORA_PREVIEW_PORT" {
		t.Fatalf("unexpected package preview config: source=%q config=%#v", source, config)
	}
}

func TestResolvePreviewConfigDetectsNextDependency(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "package.json"), []byte(`{"scripts":{"dev":"framework dev"},"dependencies":{"next":"^15.3.1"}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	config, source, err := resolvePreviewConfig(dir)
	if err != nil {
		t.Fatal(err)
	}
	if source != "package.json" || config.Command != "npm run dev -- --hostname $ARGORA_PREVIEW_HOST --port $ARGORA_PREVIEW_PORT" {
		t.Fatalf("unexpected package preview config: source=%q config=%#v", source, config)
	}
}

func TestResolvePreviewConfigUsesGenericHostFallback(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "package.json"), []byte(`{"scripts":{"dev":"vite --host 0.0.0.0"}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	config, source, err := resolvePreviewConfig(dir)
	if err != nil {
		t.Fatal(err)
	}
	if source != "package.json" || config.Command != "npm run dev -- --host $ARGORA_PREVIEW_HOST --port $ARGORA_PREVIEW_PORT" {
		t.Fatalf("unexpected package preview config: source=%q config=%#v", source, config)
	}
}

func TestPreviewFailureIncludesOutputTails(t *testing.T) {
	server, record := newTestServer(t)
	command := "sh -c 'echo preview stdout; echo preview stderr >&2; exit 7'"
	if runtime.GOOS == "windows" {
		command = "cmd /C echo preview stdout && echo preview stderr 1>&2 && exit /B 7"
	}
	body := post(t, server, "/api/v1/runs/"+record.ID+"/preview/start", fmt.Sprintf(`{"root":"repo","command":%q}`, command), http.StatusAccepted)
	var started struct {
		Preview PreviewSession `json:"preview"`
	}
	if err := json.Unmarshal([]byte(body), &started); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	var listed struct {
		Previews []PreviewSession `json:"previews"`
	}
	for time.Now().Before(deadline) {
		body = get(t, server, "/api/v1/runs/"+record.ID+"/preview", http.StatusOK)
		if err := json.Unmarshal([]byte(body), &listed); err != nil {
			t.Fatal(err)
		}
		for _, session := range listed.Previews {
			if session.ID == started.Preview.ID && session.Status == "failed" {
				if !strings.Contains(session.StdoutTail, "preview stdout") || !strings.Contains(session.StderrTail, "preview stderr") {
					t.Fatalf("missing output tails: %+v", session)
				}
				return
			}
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("preview did not fail with output tails: %+v", listed.Previews)
}

func TestCleanupPreviewArtifactsRemovesNextBuildDir(t *testing.T) {
	dir := t.TempDir()
	nextDir := filepath.Join(dir, ".next")
	if err := os.MkdirAll(nextDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(nextDir, "stale.js"), []byte("stale"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := cleanupPreviewArtifacts(dir, "npm run dev -- next dev --hostname 0.0.0.0"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(nextDir); !os.IsNotExist(err) {
		t.Fatalf(".next should be removed, stat err=%v", err)
	}
}

func TestCleanupPreviewArtifactsKeepsGenericBuildDir(t *testing.T) {
	dir := t.TempDir()
	nextDir := filepath.Join(dir, ".next")
	if err := os.MkdirAll(nextDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := cleanupPreviewArtifacts(dir, "npm run dev -- --host 0.0.0.0"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(nextDir); err != nil {
		t.Fatalf(".next should remain for generic preview command: %v", err)
	}
}

func TestPreviewFeedbackCreateListAndTriageWork(t *testing.T) {
	server, record := newTestServer(t)
	queue := workqueue.New(record.ID, []workqueue.Item{{
		ID:                 "base",
		Type:               "implementation_task",
		Title:              "Base",
		Description:        "Base work.",
		AssignedRole:       "worker",
		Status:             workqueue.StatusAccepted,
		SourceArtifact:     "approved-prd.md",
		CreatedBy:          "planner-agent",
		RiskLevel:          "low",
		AcceptanceCriteria: []string{"done"},
		ValidationCommands: []string{"go test ./..."},
		Evidence:           []workqueue.Evidence{{Type: "review", Path: "reviews/base.json"}},
	}}, time.Now())
	if err := workqueue.Save(workqueue.Path(record.Path), queue); err != nil {
		t.Fatal(err)
	}
	body := post(t, server, "/api/v1/runs/"+record.ID+"/preview/feedback", `{"root":"integration","preview_id":"preview-1","message":"Make the checkout button clearer"}`, http.StatusCreated)
	var created struct {
		Feedback PreviewFeedback `json:"feedback"`
	}
	if err := json.Unmarshal([]byte(body), &created); err != nil {
		t.Fatal(err)
	}
	if created.Feedback.ID == "" || created.Feedback.RecommendedAction != "follow_up_work" || created.Feedback.UISchema == nil {
		t.Fatalf("feedback = %+v", created.Feedback)
	}
	body = get(t, server, "/api/v1/runs/"+record.ID+"/preview/feedback?root=integration&limit=1", http.StatusOK)
	if !strings.Contains(body, created.Feedback.ID) || !strings.Contains(body, `"count": 1`) {
		t.Fatalf("feedback list missing item:\n%s", body)
	}
	body = post(t, server, "/api/v1/runs/"+record.ID+"/preview/feedback/"+created.Feedback.ID+"/triage", `{"action":"follow_up_work"}`, http.StatusOK)
	if !strings.Contains(body, `"status": "work_queued"`) || !strings.Contains(body, `"derived_work_id"`) {
		t.Fatalf("triage response:\n%s", body)
	}
	loaded, err := workqueue.Load(workqueue.Path(record.Path))
	if err != nil {
		t.Fatal(err)
	}
	if len(loaded.Items) != 2 || loaded.Items[1].Type != "preview_feedback" {
		t.Fatalf("queue = %+v", loaded)
	}
}

func TestPreviewFeedbackTriageDecision(t *testing.T) {
	server, record := newTestServer(t)
	body := post(t, server, "/api/v1/runs/"+record.ID+"/preview/feedback", `{"root":"integration","message":"Change auth and payment scope"}`, http.StatusCreated)
	var created struct {
		Feedback PreviewFeedback `json:"feedback"`
	}
	if err := json.Unmarshal([]byte(body), &created); err != nil {
		t.Fatal(err)
	}
	if created.Feedback.RecommendedAction != "owner_decision_required" {
		t.Fatalf("feedback = %+v", created.Feedback)
	}
	body = post(t, server, "/api/v1/runs/"+record.ID+"/preview/feedback/"+created.Feedback.ID+"/triage", `{}`, http.StatusOK)
	if !strings.Contains(body, `"status": "decision_requested"`) || !strings.Contains(body, `"decision_id"`) {
		t.Fatalf("triage response:\n%s", body)
	}
	pending, err := decisions.PendingList(record.Path)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, item := range pending {
		if item.Type == decisions.TypeHighRiskWork {
			found = true
		}
	}
	if !found {
		t.Fatalf("pending decisions = %+v", pending)
	}
}

func TestRunRuntimeDetectsStaleRunningAndRecover(t *testing.T) {
	server, record := newTestServer(t)
	status := scheduler.Status{
		RunID:  record.ID,
		Status: scheduler.RunRunning,
		Phase:  "worker",
		Tasks: []scheduler.TaskStatus{{
			ID:       "task-001",
			Status:   scheduler.TaskRunning,
			Phase:    "worker",
			Attempts: 1,
		}},
	}
	data, _ := json.Marshal(status)
	if err := os.WriteFile(filepath.Join(record.Path, "run-status.json"), data, 0o644); err != nil {
		t.Fatal(err)
	}

	body := get(t, server, "/api/v1/runs/"+record.ID, http.StatusOK)
	if !strings.Contains(body, `"stale_running": true`) || !strings.Contains(body, `"next_action": "recover"`) {
		t.Fatalf("run detail did not expose recovery state:\n%s", body)
	}

	body = post(t, server, "/api/v1/runs/"+record.ID+"/recover", `{}`, http.StatusOK)
	if !strings.Contains(body, `"run recovered`) {
		t.Fatalf("unexpected recover response:\n%s", body)
	}
	body = get(t, server, "/api/v1/runs/"+record.ID, http.StatusOK)
	if !strings.Contains(body, `"status": "interrupted"`) || !strings.Contains(body, `"interrupted_tasks":`) {
		t.Fatalf("recover did not mark interrupted task:\n%s", body)
	}
}

func TestTaskRetryRejectsAcceptedTask(t *testing.T) {
	server, record := newTestServer(t)
	status := scheduler.Status{
		RunID:  record.ID,
		Status: scheduler.RunCompleted,
		Phase:  "completed",
		Tasks: []scheduler.TaskStatus{{
			ID:     "task-001",
			Status: scheduler.TaskAccepted,
		}},
	}
	data, _ := json.Marshal(status)
	if err := os.WriteFile(filepath.Join(record.Path, "run-status.json"), data, 0o644); err != nil {
		t.Fatal(err)
	}

	body := post(t, server, "/api/v1/runs/"+record.ID+"/tasks/task-001/retry", `{}`, http.StatusBadRequest)
	if !strings.Contains(body, `"task \"task-001\" cannot be retried`) {
		t.Fatalf("unexpected retry rejection:\n%s", body)
	}
}

func TestPrepareTaskRetryResumesCompletedTaskWithStaleBlockedQueueAtReview(t *testing.T) {
	server, record := newTestServer(t)
	defer server.Close()
	graph := taskgraph.Graph{RunID: record.ID, Tasks: []taskgraph.Task{{
		ID:                 "task-001",
		Title:              "Document smoke test",
		Description:        "Write smoke test notes",
		AssignedAgent:      "worker",
		AcceptanceCriteria: []string{"notes exist"},
		ValidationCommands: []string{"git status --short"},
		RiskLevel:          "low",
	}}}
	queue, err := workqueue.FromTaskGraph(graph, workqueue.MaterializeOptions{SourceArtifact: "approved-prd.md"})
	if err != nil {
		t.Fatal(err)
	}
	queue.Items[0].Status = workqueue.StatusBlocked
	queue.Items[0].Blocker = "repository has no commits"
	queue.Status = workqueue.QueueBlocked
	if err := workqueue.Save(workqueue.Path(record.Path), queue); err != nil {
		t.Fatal(err)
	}
	status := scheduler.Status{RunID: record.ID, Status: scheduler.RunCompleted, Tasks: []scheduler.TaskStatus{{
		ID:     "task-001",
		Status: scheduler.TaskCompleted,
	}}}
	if err := scheduler.WriteStatus(filepath.Join(record.Path, "run-status.json"), status); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(record.Path, "tests"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := tester.WriteJSON(filepath.Join(record.Path, "tests", "task-001-test.json"), tester.Result{TaskID: "task-001", Status: "pass"}); err != nil {
		t.Fatal(err)
	}

	reviewOnly, err := NewServer(Options{}).prepareTaskRetry(record, "task-001")
	if err != nil {
		t.Fatal(err)
	}
	if !reviewOnly {
		t.Fatal("expected completed task retry to resume at review")
	}
	loaded, err := workqueue.Load(workqueue.Path(record.Path))
	if err != nil {
		t.Fatal(err)
	}
	if loaded.Items[0].Status != workqueue.StatusInProgress || loaded.Items[0].Blocker != "" {
		t.Fatalf("queue item was not restarted cleanly: %+v", loaded.Items[0])
	}
}

func TestTaskRetryRejectsSubmittedRun(t *testing.T) {
	server, record := newTestServer(t)
	status := scheduler.Status{
		RunID:  record.ID,
		Status: scheduler.RunFailed,
		Phase:  "failed",
		Tasks: []scheduler.TaskStatus{{
			ID:     "task-001",
			Status: scheduler.TaskFailed,
		}},
	}
	data, _ := json.Marshal(status)
	if err := os.WriteFile(filepath.Join(record.Path, "run-status.json"), data, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := trace.AppendEvent(record.Path, trace.Event{Type: "submit_finished", RunID: record.ID, Status: "completed", Message: "abc123"}); err != nil {
		t.Fatal(err)
	}

	body := post(t, server, "/api/v1/runs/"+record.ID+"/tasks/task-001/retry", `{}`, http.StatusBadRequest)
	if !strings.Contains(body, "already been submitted") {
		t.Fatalf("unexpected submitted retry rejection:\n%s", body)
	}
}

func TestAgentCheckAPI(t *testing.T) {
	server, _ := newTestServer(t)
	binary := filepath.ToSlash(os.Args[0])
	body := post(t, server, "/api/v1/config/agents", `{
		"default_agent":"codex",
		"agents":{
			"codex":{"enabled":true,"binary":"`+binary+`"},
			"claude":{"enabled":false,"binary":""},
			"custom":{"enabled":true,"command":"`+binary+`"}
		}
	}`, http.StatusOK)
	if !strings.Contains(body, `"default_agent": "codex"`) {
		t.Fatalf("config setup failed:\n%s", body)
	}
	body = post(t, server, "/api/v1/config/agents/custom/check", `{}`, http.StatusOK)
	if !strings.Contains(body, `"ok": true`) || !strings.Contains(body, `"agent": "custom"`) {
		t.Fatalf("unexpected agent check response:\n%s", body)
	}
}

func TestAgentCheckOutputTruncation(t *testing.T) {
	output, truncated := summarizeAgentCheckOutput(strings.Repeat("x", trace.SummaryLimit+20))
	if !truncated || !strings.Contains(output, "truncated") {
		t.Fatalf("expected truncated agent check output, got truncated=%v output=%q", truncated, output)
	}
}

func TestProposalApprovePostRoute(t *testing.T) {
	server, record := newTestServer(t)
	if _, err := proposals.InitializeFromSummary(record.Path, time.Now()); err != nil {
		t.Fatal(err)
	}
	body := post(t, server, "/api/v1/runs/"+record.ID+"/proposals/proposal-a/approve", `{}`, http.StatusOK)
	if !strings.Contains(body, `"proposal approved"`) || !strings.Contains(body, `"approved_plan"`) {
		t.Fatalf("unexpected approve response:\n%s", body)
	}
	data, err := os.ReadFile(record.ApprovedPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "Proposal") {
		t.Fatalf("approved plan was not written:\n%s", string(data))
	}
}

func TestPRDWebAPIContentLifecycleAndPlanGate(t *testing.T) {
	server, record := newTestServer(t)
	body := get(t, server, "/api/v1/runs/"+record.ID+"/prd", http.StatusOK)
	if !strings.Contains(body, `"missing": true`) || !strings.Contains(body, `"revisions": []`) {
		t.Fatalf("unexpected missing PRD response:\n%s", body)
	}

	body = post(t, server, "/api/v1/runs/"+record.ID+"/prd/revise", `{"content":"# PRD\n\nWeb content revision."}`, http.StatusOK)
	if !strings.Contains(body, `"PRD revised"`) || !strings.Contains(body, `"revision": "001"`) {
		t.Fatalf("unexpected PRD revise response:\n%s", body)
	}
	body = get(t, server, "/api/v1/runs/"+record.ID+"/prd", http.StatusOK)
	if !strings.Contains(body, `"current_revision": "001"`) || !strings.Contains(body, "Web content revision") {
		t.Fatalf("unexpected PRD show response:\n%s", body)
	}
	body = post(t, server, "/api/v1/runs/"+record.ID+"/prd/approve", `{"revision":"001"}`, http.StatusOK)
	if !strings.Contains(body, `"PRD approved"`) || !strings.Contains(body, `"approved_prd"`) {
		t.Fatalf("unexpected PRD approve response:\n%s", body)
	}
	assertFileContains(t, record.ApprovedPRDPath, "Web content revision")
}

func TestWebPlanRequiresApprovedPRD(t *testing.T) {
	server := NewServer(Options{
		Project:           registry.Project{ID: "argora", Name: "Argora", RepoPath: t.TempDir(), MemoryPath: t.TempDir()},
		Paths:             config.Paths{Home: t.TempDir(), WorktreesDir: filepath.Join(t.TempDir(), "worktrees")},
		ProjectMemoryPath: t.TempDir(),
		BranchPrefix:      "argora",
	})
	record, err := runpkg.Create(runpkg.CreateOptions{ProjectMemoryPath: server.opts.ProjectMemoryPath, Idea: "Build dashboard"})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(record.ApprovedPath, []byte("# Approved Plan\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err = server.generateTaskGraph(context.Background(), record, false)
	if err == nil || !strings.Contains(err.Error(), "approved-prd.md is missing") {
		t.Fatalf("expected approved PRD blocker, got %v", err)
	}
}

func TestWorkQueueAPIShowsAndRecoversQueue(t *testing.T) {
	server, record := newTestServer(t)
	graph := taskgraph.Graph{RunID: record.ID, Tasks: []taskgraph.Task{{
		ID:                 "task-001",
		Title:              "Build queue API",
		Description:        "Expose queue state.",
		AssignedAgent:      "backend-engineer",
		AllowedFiles:       []string{"internal/web/**"},
		AcceptanceCriteria: []string{"queue API responds"},
		ValidationCommands: []string{"go test ./internal/web"},
		RiskLevel:          "medium",
	}}}
	queue, err := workqueue.FromTaskGraph(graph, workqueue.MaterializeOptions{SourceArtifact: "approved-prd.md"})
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
	if err := workqueue.Save(workqueue.Path(record.Path), queue); err != nil {
		t.Fatal(err)
	}

	body := get(t, server, "/api/v1/runs/"+record.ID+"/work-queue", http.StatusOK)
	if !strings.Contains(body, `"missing": false`) || !strings.Contains(body, `"stale_claimed_count": 1`) || !strings.Contains(body, `"recommended_next_action": "recover_queue"`) {
		t.Fatalf("unexpected queue body:\n%s", body)
	}
	body = post(t, server, "/api/v1/runs/"+record.ID+"/work-queue/recover", `{}`, http.StatusOK)
	if !strings.Contains(body, `"ok": true`) || !strings.Contains(body, `"changed_items": "task-001"`) {
		t.Fatalf("unexpected recover body:\n%s", body)
	}
	body = get(t, server, "/api/v1/runs/"+record.ID+"/work-queue", http.StatusOK)
	if !strings.Contains(body, `"status": "blocked"`) || !strings.Contains(body, `"blocked_count": 1`) {
		t.Fatalf("unexpected recovered queue body:\n%s", body)
	}
}

func TestWorkQueueAPIAddsFollowUpItem(t *testing.T) {
	server, record := newTestServer(t)
	graph := taskgraph.Graph{RunID: record.ID, Tasks: []taskgraph.Task{{
		ID:                 "task-001",
		Title:              "Build queue API",
		Description:        "Expose queue state.",
		AssignedAgent:      "backend-engineer",
		AllowedFiles:       []string{"internal/web/**"},
		AcceptanceCriteria: []string{"queue API responds"},
		ValidationCommands: []string{"go test ./internal/web"},
		RiskLevel:          "medium",
	}}}
	queue, err := workqueue.FromTaskGraph(graph, workqueue.MaterializeOptions{SourceArtifact: "approved-prd.md"})
	if err != nil {
		t.Fatal(err)
	}
	queue.Items[0].Status = workqueue.StatusAccepted
	queue.Items[0].Evidence = []workqueue.Evidence{{Type: "review", Path: "reviews/task-001-review.json"}}
	if err := workqueue.Save(workqueue.Path(record.Path), queue); err != nil {
		t.Fatal(err)
	}
	body := post(t, server, "/api/v1/runs/"+record.ID+"/work-queue/items", `{
		"type":"rework_task",
		"title":"Tighten validation",
		"description":"Add a stronger validation command.",
		"assigned_role":"tester",
		"source_work_id":"task-001",
		"risk_level":"low",
		"allowed_files":["internal/web/**"],
		"acceptance_criteria":["validation is explicit"],
		"validation_commands":["go test ./internal/web"]
	}`, http.StatusOK)
	if !strings.Contains(body, `"ok": true`) || !strings.Contains(body, `"work_id": "task-001-rework-task-001"`) {
		t.Fatalf("unexpected add item body:\n%s", body)
	}
	body = get(t, server, "/api/v1/runs/"+record.ID+"/work-queue", http.StatusOK)
	if !strings.Contains(body, `"id": "task-001-rework-task-001"`) || !strings.Contains(body, `"assigned_role": "tester"`) {
		t.Fatalf("unexpected queue body:\n%s", body)
	}
}

func TestWorkQueueAPIControlsQueue(t *testing.T) {
	server, record := newTestServer(t)
	graph := taskgraph.Graph{RunID: record.ID, Tasks: []taskgraph.Task{{
		ID:                 "task-001",
		Title:              "Build queue controls",
		Description:        "Expose owner queue control actions.",
		AssignedAgent:      "backend-engineer",
		AllowedFiles:       []string{"internal/web/**"},
		AcceptanceCriteria: []string{"queue controls respond"},
		ValidationCommands: []string{"go test ./internal/web"},
		RiskLevel:          "medium",
	}}}
	queue, err := workqueue.FromTaskGraph(graph, workqueue.MaterializeOptions{SourceArtifact: "approved-prd.md"})
	if err != nil {
		t.Fatal(err)
	}
	if err := workqueue.Save(workqueue.Path(record.Path), queue); err != nil {
		t.Fatal(err)
	}
	body := post(t, server, "/api/v1/runs/"+record.ID+"/work-queue/pause", `{}`, http.StatusOK)
	if !strings.Contains(body, `"ok": true`) || !strings.Contains(body, `"status": "paused"`) {
		t.Fatalf("unexpected pause body:\n%s", body)
	}
	body = post(t, server, "/api/v1/runs/"+record.ID+"/work-queue/resume", `{}`, http.StatusOK)
	if !strings.Contains(body, `"ok": true`) || !strings.Contains(body, `"status": "ready"`) {
		t.Fatalf("unexpected resume body:\n%s", body)
	}
	body = post(t, server, "/api/v1/runs/"+record.ID+"/work-queue/stop", `{}`, http.StatusOK)
	if !strings.Contains(body, `"ok": true`) || !strings.Contains(body, `"status": "stopped"`) {
		t.Fatalf("unexpected stop body:\n%s", body)
	}
	body = post(t, server, "/api/v1/runs/"+record.ID+"/work-queue/resume", `{}`, http.StatusBadRequest)
	if !strings.Contains(body, "cannot resume stopped work queue") {
		t.Fatalf("unexpected stopped resume body:\n%s", body)
	}
	queue, err = workqueue.Load(workqueue.Path(record.Path))
	if err != nil {
		t.Fatal(err)
	}
	queue.Stopped = false
	if err := workqueue.Save(workqueue.Path(record.Path), queue); err != nil {
		t.Fatal(err)
	}
	body = post(t, server, "/api/v1/runs/"+record.ID+"/work-queue/items/task-001/cancel", `{"reason":"owner changed direction"}`, http.StatusOK)
	if !strings.Contains(body, `"ok": true`) || !strings.Contains(body, `"work_id": "task-001"`) {
		t.Fatalf("unexpected cancel body:\n%s", body)
	}
	body = post(t, server, "/api/v1/runs/"+record.ID+"/work-queue/clear", `{}`, http.StatusOK)
	if !strings.Contains(body, `"ok": true`) || !strings.Contains(body, `"removed_items": "task-001"`) {
		t.Fatalf("unexpected clear body:\n%s", body)
	}
	body = get(t, server, "/api/v1/runs/"+record.ID+"/work-queue", http.StatusOK)
	if !strings.Contains(body, `"items": []`) || !strings.Contains(body, `"status": "draft"`) {
		t.Fatalf("unexpected cleared queue body:\n%s", body)
	}
}

func TestEventsAPISkipsMalformedLines(t *testing.T) {
	server, record := newTestServer(t)
	path := trace.EventsPath(record.Path)
	if err := os.WriteFile(path, []byte("{bad\n"+`{"type":"ok","run_id":"`+record.ID+`","status":"completed"}`+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	body := get(t, server, "/api/v1/runs/"+record.ID+"/events", http.StatusOK)
	if !strings.Contains(body, `"skipped": 1`) || !strings.Contains(body, `"type": "ok"`) {
		t.Fatalf("unexpected events response:\n%s", body)
	}
}

func TestEventsAPILimitReturnsLatestEvents(t *testing.T) {
	server, record := newTestServer(t)
	path := trace.EventsPath(record.Path)
	data := strings.Join([]string{
		`{"type":"first","run_id":"` + record.ID + `","status":"completed"}`,
		`{"type":"second","run_id":"` + record.ID + `","status":"completed"}`,
		`{"type":"third","run_id":"` + record.ID + `","status":"completed"}`,
	}, "\n") + "\n"
	if err := os.WriteFile(path, []byte(data), 0o644); err != nil {
		t.Fatal(err)
	}
	body := get(t, server, "/api/v1/runs/"+record.ID+"/events?limit=2", http.StatusOK)
	if strings.Contains(body, `"type": "first"`) || !strings.Contains(body, `"type": "second"`) || !strings.Contains(body, `"type": "third"`) {
		t.Fatalf("unexpected limited events response:\n%s", body)
	}
}

func TestRunStreamSendsAppendedEvents(t *testing.T) {
	server, record := newTestServer(t)
	since := time.Now().Format(time.RFC3339Nano)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, server.URL+"/api/v1/runs/"+record.ID+"/stream?since="+url.QueryEscape(since), nil)
	if err != nil {
		t.Fatal(err)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		data, _ := io.ReadAll(res.Body)
		t.Fatalf("status = %d; body:\n%s", res.StatusCode, string(data))
	}
	if ct := res.Header.Get("Content-Type"); !strings.Contains(ct, "text/event-stream") {
		t.Fatalf("content-type = %q", ct)
	}
	if err := trace.AppendEvent(record.Path, trace.Event{Type: "tail_event", RunID: record.ID, Status: "completed", Message: "stream ok"}); err != nil {
		t.Fatal(err)
	}
	scanner := bufio.NewScanner(res.Body)
	deadline := time.After(3 * time.Second)
	for {
		select {
		case <-deadline:
			t.Fatal("timed out waiting for stream event")
		default:
		}
		if !scanner.Scan() {
			if err := scanner.Err(); err != nil {
				t.Fatal(err)
			}
			continue
		}
		line := scanner.Text()
		if strings.Contains(line, `"type":"tail_event"`) || strings.Contains(line, `"type": "tail_event"`) {
			cancel()
			return
		}
	}
}

func TestRunStreamCursorSkipsEarlierEvents(t *testing.T) {
	server, record := newTestServer(t)
	if err := trace.AppendEvent(record.Path, trace.Event{Type: "after_cursor", RunID: record.ID, Status: "completed"}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, server.URL+"/api/v1/runs/"+record.ID+"/stream?cursor=1", nil)
	if err != nil {
		t.Fatal(err)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	scanner := bufio.NewScanner(res.Body)
	deadline := time.After(3 * time.Second)
	sawID := false
	for {
		select {
		case <-deadline:
			t.Fatal("timed out waiting for stream cursor event")
		default:
		}
		if !scanner.Scan() {
			continue
		}
		line := scanner.Text()
		if strings.Contains(line, "id: 2") {
			sawID = true
		}
		if strings.Contains(line, `"type":"after_cursor"`) || strings.Contains(line, `"type": "after_cursor"`) {
			cancel()
			if !sawID {
				t.Fatalf("stream event was missing sequence id")
			}
			return
		}
		if strings.Contains(line, `"type":"run_completed"`) || strings.Contains(line, `"type": "run_completed"`) {
			t.Fatalf("cursor did not skip first event: %s", line)
		}
	}
}

func TestRunStreamWaitsWhenEventsFileMissing(t *testing.T) {
	server, record := newTestServer(t)
	if err := os.Remove(trace.EventsPath(record.Path)); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, server.URL+"/api/v1/runs/"+record.ID+"/stream", nil)
	if err != nil {
		t.Fatal(err)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", res.StatusCode)
	}
	cancel()
}

func TestHistoryAPI(t *testing.T) {
	server, record, _ := newIntegrationTestServer(t)
	body := get(t, server, "/api/v1/runs/"+record.ID+"/history", http.StatusOK)
	for _, want := range []string{`"run_id": "` + record.ID + `"`, `"attempts": 1`, `"events"`, `"integration"`, `"artifacts"`} {
		if !strings.Contains(body, want) {
			t.Fatalf("history missing %q:\n%s", want, body)
		}
	}
}

func TestMissingEventsAndReportAreGraceful(t *testing.T) {
	server, record := newTestServer(t)
	_ = os.Remove(trace.EventsPath(record.Path))
	_ = os.Remove(filepath.Join(record.Path, "final-report.md"))

	body := get(t, server, "/api/v1/runs/"+record.ID+"/events", http.StatusOK)
	if !strings.Contains(body, `"missing": true`) {
		t.Fatalf("events should report missing:\n%s", body)
	}
	body = get(t, server, "/api/v1/runs/"+record.ID+"/report", http.StatusOK)
	if !strings.Contains(body, `"missing": true`) {
		t.Fatalf("report should report missing:\n%s", body)
	}
}

func TestRunFilesTreeAndContentAPIs(t *testing.T) {
	server, record, repoRoot := newIntegrationTestServer(t)
	post(t, server, "/api/v1/runs/"+record.ID+"/integrate", `{}`, http.StatusOK)
	body := get(t, server, "/api/v1/runs/"+record.ID+"/files/tree?root=repo", http.StatusOK)
	if !strings.Contains(body, `"README.md"`) || strings.Contains(body, `".git"`) || !strings.Contains(body, `"root_path"`) || !strings.Contains(body, `"skipped"`) {
		t.Fatalf("unexpected repo tree:\n%s", body)
	}
	body = get(t, server, "/api/v1/runs/"+record.ID+"/files/content?root=repo&path=README.md", http.StatusOK)
	if !strings.Contains(body, "# Test") {
		t.Fatalf("unexpected repo content:\n%s", body)
	}
	body = get(t, server, "/api/v1/runs/"+record.ID+"/files/tree?root=run", http.StatusOK)
	if !strings.Contains(body, `"run-status.json"`) {
		t.Fatalf("unexpected run tree:\n%s", body)
	}
	taskWorktree := argoragit.WorktreePath(filepath.Join(filepath.Dir(repoRoot), "worktrees"), "argora", record.ID, "task-001")
	if err := os.MkdirAll(taskWorktree, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(taskWorktree, "task.txt"), []byte("task worktree\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(taskWorktree, ".git"), []byte("gitdir: ../repo/.git/worktrees/task-001\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	body = get(t, server, "/api/v1/runs/"+record.ID+"/files/tree?root=task-worktree:task-001", http.StatusOK)
	if strings.Contains(body, `".git"`) || !strings.Contains(body, `"skipped": 1`) {
		t.Fatalf("task worktree tree should hide .git file:\n%s", body)
	}
	body = get(t, server, "/api/v1/runs/"+record.ID+"/files/content?root=task-worktree:task-001&path=task.txt", http.StatusOK)
	if !strings.Contains(body, "task worktree") {
		t.Fatalf("unexpected task worktree content:\n%s", body)
	}
}

func TestRunFilesRejectUnsafeOrUnreadableContent(t *testing.T) {
	server, record, _ := newIntegrationTestServer(t)
	get(t, server, "/api/v1/runs/"+record.ID+"/files/tree?root=missing", http.StatusBadRequest)
	get(t, server, "/api/v1/runs/"+record.ID+"/files/content?root=run&path="+url.QueryEscape("../escape.txt"), http.StatusBadRequest)
	if err := os.WriteFile(filepath.Join(record.Path, "binary.bin"), []byte{0, 1, 2, 3}, 0o644); err != nil {
		t.Fatal(err)
	}
	get(t, server, "/api/v1/runs/"+record.ID+"/files/content?root=run&path=binary.bin", http.StatusUnsupportedMediaType)
	large := filepath.Join(record.Path, "large.txt")
	file, err := os.Create(large)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := file.Write(make([]byte, maxFileContentBytes+1)); err != nil {
		_ = file.Close()
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
	get(t, server, "/api/v1/runs/"+record.ID+"/files/content?root=run&path=large.txt", http.StatusRequestEntityTooLarge)
}

func TestRunFilesRejectSymlinkEscape(t *testing.T) {
	server, record := newTestServer(t)
	outside := filepath.Join(t.TempDir(), "outside.txt")
	if err := os.WriteFile(outside, []byte("secret"), 0o644); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(record.Path, "outside-link.txt")
	if err := os.Symlink(outside, link); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	get(t, server, "/api/v1/runs/"+record.ID+"/files/content?root=run&path=outside-link.txt", http.StatusBadRequest)
}

func TestAgentLogsAPIs(t *testing.T) {
	server, record := newTestServer(t)
	invocationPath, err := trace.WriteInvocation(record.Path, trace.Invocation{
		ID:            "log-001",
		Role:          "planner",
		Adapter:       "claude",
		RepoRoot:      record.Path,
		OutputPath:    record.ProposalPath,
		StdoutLogPath: filepath.Join(record.Path, "logs", "agent", "log-001", "stdout.log"),
		StderrLogPath: filepath.Join(record.Path, "logs", "agent", "log-001", "stderr.log"),
		DurationMS:    42,
		Status:        "pass",
		ErrorSummary:  "",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := trace.WriteInvocation(record.Path, trace.Invocation{
		ID:           "log-002",
		Role:         "worker",
		TaskID:       "task-001",
		Adapter:      "codex",
		RepoRoot:     record.Path,
		DurationMS:   10,
		Status:       "fail",
		ExitCode:     1,
		FailureKind:  "nonzero_exit",
		ErrorSummary: "agent failed",
	}); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(trace.AgentLogsPath(record.Path), "bad.json"), []byte("{bad"), 0o644); err != nil {
		t.Fatal(err)
	}
	body := get(t, server, "/api/v1/runs/"+record.ID+"/agent-logs", http.StatusOK)
	if !strings.Contains(body, `"id": "log-001"`) || !strings.Contains(body, `"stdout_log_path"`) || !strings.Contains(body, `"failure_kind": "nonzero_exit"`) || !strings.Contains(body, `"invalid": 1`) || !strings.Contains(body, `"failed_count": 2`) || !strings.Contains(body, `"by_task"`) {
		t.Fatalf("unexpected agent log list:\n%s", body)
	}
	body = get(t, server, "/api/v1/runs/"+record.ID+"/agent-logs/log-001", http.StatusOK)
	if !strings.Contains(body, `"adapter": "claude"`) || !strings.Contains(body, filepath.Base(invocationPath)) || !strings.Contains(body, `"output_artifact"`) {
		t.Fatalf("unexpected agent log detail:\n%s", body)
	}
	get(t, server, "/api/v1/runs/"+record.ID+"/agent-logs/missing", http.StatusNotFound)
}

func TestDashboardServesHTML(t *testing.T) {
	server, _ := newTestServer(t)
	body := get(t, server, "/", http.StatusOK)
	for _, want := range []string{"Argora Local Console", "/api/v1/runs", "/history", "/pause", "/integrate", "/decisions/", "Final Report", "Submit"} {
		if !strings.Contains(body, want) {
			t.Fatalf("dashboard missing %q:\n%s", want, body)
		}
	}
}

func TestControlActionAPI(t *testing.T) {
	server, record := newTestServer(t)
	body := post(t, server, "/api/v1/runs/"+record.ID+"/pause", `{}`, http.StatusOK)
	if !strings.Contains(body, `"ok": true`) {
		t.Fatalf("unexpected dashboard:\n%s", body)
	}
	control, err := scheduler.LoadControl(filepath.Join(record.Path, "run-control.json"))
	if err != nil {
		t.Fatal(err)
	}
	if control.Status != scheduler.RunPaused {
		t.Fatalf("control status = %q, want paused", control.Status)
	}
	body = post(t, server, "/api/v1/runs/"+record.ID+"/resume", `{}`, http.StatusOK)
	if !strings.Contains(body, `"run_id": "`+record.ID+`"`) {
		t.Fatalf("unexpected resume body:\n%s", body)
	}
	control, err = scheduler.LoadControl(filepath.Join(record.Path, "run-control.json"))
	if err != nil {
		t.Fatal(err)
	}
	if control.Status != "" {
		t.Fatalf("resume control status = %q, want empty", control.Status)
	}
	events, _, err := loadEvents(trace.EventsPath(record.Path))
	if err != nil {
		t.Fatal(err)
	}
	if !hasEvent(events, "run_control_updated", "resume") {
		t.Fatalf("resume event missing: %#v", events)
	}
}

func TestDecisionResolveActionAPI(t *testing.T) {
	server, record := newTestServer(t)
	body := post(t, server, "/api/v1/runs/"+record.ID+"/decisions/final-submit/resolve", `{"choice":"submit","note":"ok"}`, http.StatusOK)
	if !strings.Contains(body, `"decision resolved"`) {
		t.Fatalf("unexpected resolve body:\n%s", body)
	}
	decision, _, err := decisions.LoadByID(record.Path, "final-submit")
	if err != nil {
		t.Fatal(err)
	}
	if decision.Status != decisions.StatusResolved || decision.ResolvedChoice != "submit" {
		t.Fatalf("decision = %#v", decision)
	}
}

func TestReportActionAPI(t *testing.T) {
	server, record, _ := newIntegrationTestServer(t)
	_ = os.Remove(filepath.Join(record.Path, "final-report.md"))
	body := post(t, server, "/api/v1/runs/"+record.ID+"/report", `{}`, http.StatusOK)
	if !strings.Contains(body, `"final_report"`) {
		t.Fatalf("unexpected report body:\n%s", body)
	}
	if !fileExists(filepath.Join(record.Path, "final-report.md")) {
		t.Fatalf("final report was not written")
	}
}

func TestIntegrateActionAPI(t *testing.T) {
	server, record, repoRoot := newIntegrationTestServer(t)
	body := post(t, server, "/api/v1/runs/"+record.ID+"/integrate", `{}`, http.StatusOK)
	if !strings.Contains(body, `"integration prepared"`) || !strings.Contains(body, `"final_worktree"`) {
		t.Fatalf("unexpected integrate body:\n%s", body)
	}
	reportData, err := os.ReadFile(filepath.Join(record.Path, "integration-report.md"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(reportData), "Readiness: ready") || !strings.Contains(string(reportData), "index.html") {
		t.Fatalf("unexpected integration report:\n%s", reportData)
	}
	exists, err := argoragit.BranchExists(context.Background(), repoRoot, argoragit.FinalBranchName("argora", record.ID))
	if err != nil {
		t.Fatal(err)
	}
	if !exists {
		t.Fatalf("final branch was not created")
	}
}

func TestSubmitActionAPI(t *testing.T) {
	server, record, repoRoot := newIntegrationTestServer(t)
	post(t, server, "/api/v1/runs/"+record.ID+"/integrate", `{}`, http.StatusOK)

	body := get(t, server, "/api/v1/runs/"+record.ID+"/submit/readiness", http.StatusOK)
	if !strings.Contains(body, `"readiness": "blocked"`) || !strings.Contains(body, "final-submit decision must be resolved") {
		t.Fatalf("unexpected blocked readiness:\n%s", body)
	}

	body = post(t, server, "/api/v1/runs/"+record.ID+"/submit", `{}`, http.StatusBadRequest)
	if !strings.Contains(body, `"ok": false`) || !strings.Contains(body, "final-submit decision must be resolved") {
		t.Fatalf("pending submit should fail with JSON error:\n%s", body)
	}

	post(t, server, "/api/v1/runs/"+record.ID+"/decisions/final-submit/resolve", `{"choice":"submit"}`, http.StatusOK)
	body = get(t, server, "/api/v1/runs/"+record.ID+"/submit/readiness", http.StatusOK)
	if !strings.Contains(body, `"ready": true`) || !strings.Contains(body, `"worktree_clean": true`) {
		t.Fatalf("unexpected ready submit readiness:\n%s", body)
	}
	body = post(t, server, "/api/v1/runs/"+record.ID+"/submit", `{}`, http.StatusOK)
	if !strings.Contains(body, `"submitted final branch"`) || !strings.Contains(body, `"commit"`) {
		t.Fatalf("unexpected submit body:\n%s", body)
	}
	if !fileExists(filepath.Join(repoRoot, "index.html")) {
		t.Fatalf("submit did not merge generated file into project root")
	}
}

func TestTaskInspectionAPIs(t *testing.T) {
	server, record, _ := newIntegrationTestServer(t)
	body := get(t, server, "/api/v1/runs/"+record.ID+"/tasks/task-001/summary", http.StatusOK)
	if !strings.Contains(body, `"title": "Build page"`) || !strings.Contains(body, `"validation_summary"`) || !strings.Contains(body, `"review_summary"`) || !strings.Contains(body, `"worktree"`) {
		t.Fatalf("unexpected task summary body:\n%s", body)
	}
	body = get(t, server, "/api/v1/runs/"+record.ID+"/tasks/task-001/attempts", http.StatusOK)
	if !strings.Contains(body, `"id": "001"`) || !strings.Contains(body, `"worker-result.md"`) {
		t.Fatalf("unexpected attempts body:\n%s", body)
	}
	body = get(t, server, "/api/v1/runs/"+record.ID+"/tasks/task-001/validation", http.StatusOK)
	if !strings.Contains(body, `"missing": false`) || !strings.Contains(body, `"status": "pass"`) {
		t.Fatalf("unexpected validation body:\n%s", body)
	}
	body = get(t, server, "/api/v1/runs/"+record.ID+"/tasks/task-001/review", http.StatusOK)
	if !strings.Contains(body, `"verdict": "pass"`) {
		t.Fatalf("unexpected review body:\n%s", body)
	}
	body = get(t, server, "/api/v1/runs/"+record.ID+"/tasks/task-001/diff", http.StatusOK)
	if !strings.Contains(body, `"branch": "argora/`) || !strings.Contains(body, "index.html") {
		t.Fatalf("unexpected task diff body:\n%s", body)
	}
}

func TestBranchTreeAPIAndIntegrationFileRoot(t *testing.T) {
	server, record, repoRoot := newIntegrationTestServer(t)
	body := get(t, server, "/api/v1/runs/"+record.ID+"/branches", http.StatusOK)
	for _, want := range []string{`"id": "project-head"`, `"id": "integration"`, `"id": "task-001"`, `"id": "final"`, `"type": "based_on"`, `"readonly_actions"`, `/exports/task/task-001.zip`, `"graph":`, `"rows":`, `"subject":`} {
		if !strings.Contains(body, want) {
			t.Fatalf("branch tree missing %s:\n%s", want, body)
		}
	}

	worktreesDir := filepath.Join(filepath.Dir(repoRoot), "worktrees")
	state, err := runintegration.Ensure(context.Background(), runintegration.Options{
		Project:      registry.Project{ID: "argora", RepoPath: repoRoot},
		Run:          record,
		BranchPrefix: "argora",
		WorktreesDir: worktreesDir,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(state.Worktree, "integration.txt"), []byte("ready\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	body = get(t, server, "/api/v1/runs/"+record.ID+"/files/tree?root=integration", http.StatusOK)
	if !strings.Contains(body, `"name": "integration.txt"`) {
		t.Fatalf("integration tree missing file:\n%s", body)
	}
	body = get(t, server, "/api/v1/runs/"+record.ID+"/files/content?root=integration&path=../README.md", http.StatusBadRequest)
	if !strings.Contains(body, "path escapes root") {
		t.Fatalf("integration root should reject traversal:\n%s", body)
	}
}

func TestRunZIPExports(t *testing.T) {
	server, record, repoRoot := newIntegrationTestServer(t)
	get(t, server, "/api/v1/runs/"+record.ID+"/exports/integration.zip", http.StatusNotFound)
	get(t, server, "/api/v1/runs/"+record.ID+"/exports/task/not-a-task.zip", http.StatusNotFound)
	assertZIPContains(t, server.URL+"/api/v1/runs/"+record.ID+"/exports/task/task-001.zip", "index.html")

	state, err := runintegration.Ensure(context.Background(), runintegration.Options{
		Project:      registry.Project{ID: "argora", RepoPath: repoRoot},
		Run:          record,
		BranchPrefix: "argora",
		WorktreesDir: filepath.Join(filepath.Dir(repoRoot), "worktrees"),
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(state.Worktree, "untracked.txt"), []byte("not archived\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	assertZIPContains(t, server.URL+"/api/v1/runs/"+record.ID+"/exports/integration.zip", "README.md")
	assertZIPExcludes(t, server.URL+"/api/v1/runs/"+record.ID+"/exports/integration.zip", "untracked.txt")

	post(t, server, "/api/v1/runs/"+record.ID+"/integrate", `{}`, http.StatusOK)
	assertZIPContains(t, server.URL+"/api/v1/runs/"+record.ID+"/exports/final.zip", "README.md")
}

func TestRunHealthWorktreeHealthAndCleanupPreview(t *testing.T) {
	server, record, repoRoot := newIntegrationTestServer(t)
	post(t, server, "/api/v1/runs/"+record.ID+"/integrate", `{}`, http.StatusOK)
	body := get(t, server, "/api/v1/runs/"+record.ID+"/health", http.StatusOK)
	if !strings.Contains(body, `"runtime"`) || !strings.Contains(body, `"submit_readiness"`) || !strings.Contains(body, `"latest_event"`) {
		t.Fatalf("unexpected run health body:\n%s", body)
	}
	body = get(t, server, "/api/v1/runs/"+record.ID+"/worktrees/health", http.StatusOK)
	if !strings.Contains(body, `"role": "task"`) || !strings.Contains(body, `"role": "final"`) || !strings.Contains(body, `"branch_exists"`) {
		t.Fatalf("unexpected worktree health body:\n%s", body)
	}
	baseWorktree := filepath.Join(filepath.Dir(repoRoot), "worktrees", "argora", record.ID, "task-001-base")
	if err := os.MkdirAll(baseWorktree, 0o755); err != nil {
		t.Fatal(err)
	}
	body = get(t, server, "/api/v1/runs/"+record.ID+"/cleanup/preview", http.StatusOK)
	if !strings.Contains(body, `"readonly": true`) || !strings.Contains(body, `"orphan_worktrees": []`) {
		t.Fatalf("unexpected cleanup preview body:\n%s", body)
	}
}

func TestMissingTaskInspectionIsGraceful(t *testing.T) {
	server, record, _ := newIntegrationTestServer(t)
	body := get(t, server, "/api/v1/runs/"+record.ID+"/tasks/task-404/validation", http.StatusOK)
	if !strings.Contains(body, `"missing": true`) {
		t.Fatalf("missing validation should be graceful:\n%s", body)
	}
	body = get(t, server, "/api/v1/runs/"+record.ID+"/tasks/task-404/diff", http.StatusNotFound)
	if !strings.Contains(body, `"ok": false`) || !strings.Contains(body, "does not exist") {
		t.Fatalf("missing diff should be JSON error:\n%s", body)
	}
}

func TestFinalInspectionAndRepairAPIs(t *testing.T) {
	server, record, _ := newIntegrationTestServer(t)
	post(t, server, "/api/v1/runs/"+record.ID+"/integrate", `{}`, http.StatusOK)
	body := get(t, server, "/api/v1/runs/"+record.ID+"/final/diff", http.StatusOK)
	if !strings.Contains(body, `"branch": "argora/`) || !strings.Contains(body, "index.html") {
		t.Fatalf("unexpected final diff body:\n%s", body)
	}
	body = get(t, server, "/api/v1/runs/"+record.ID+"/final/files", http.StatusOK)
	if !strings.Contains(body, `"index.html"`) || !strings.Contains(body, `"files"`) {
		t.Fatalf("unexpected final files body:\n%s", body)
	}
	body = get(t, server, "/api/v1/runs/"+record.ID+"/integration/repairs", http.StatusOK)
	if !strings.Contains(body, `"repair.md"`) || !strings.Contains(body, `"integration_repair_finished"`) {
		t.Fatalf("unexpected repairs body:\n%s", body)
	}
}

func TestActionErrorsAreJSON(t *testing.T) {
	server, record := newTestServer(t)
	body := post(t, server, "/api/v1/runs/"+record.ID+"/decisions/final-submit/resolve", `{"choice":"missing"}`, http.StatusBadRequest)
	if !strings.Contains(body, `"ok": false`) || !strings.Contains(body, `"error"`) {
		t.Fatalf("unexpected error body:\n%s", body)
	}
}

func newTestServer(t *testing.T) (*httptest.Server, runpkg.Record) {
	t.Helper()
	memoryPath := t.TempDir()
	record, err := runpkg.Create(runpkg.CreateOptions{ProjectMemoryPath: memoryPath, Idea: "Build dashboard"})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(record.ProposalPath, []byte("# Proposal\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(record.ApprovedPath, []byte("# Approved\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(record.TaskGraphPath, []byte(`{"run_id":"`+record.ID+`","tasks":[]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	status := scheduler.Status{
		RunID:  record.ID,
		Status: scheduler.RunCompleted,
		Phase:  "completed",
		Tasks:  []scheduler.TaskStatus{},
	}
	statusData, err := json.Marshal(status)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(record.Path, "run-status.json"), statusData, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := trace.AppendEvent(record.Path, trace.Event{Type: "run_completed", RunID: record.ID, Status: "completed"}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := decisions.Request(record.Path, decisions.Decision{
		ID:     "final-submit",
		Type:   decisions.TypeFinalSubmit,
		Title:  "Submit",
		Reason: "Owner approval",
		Choices: []decisions.Choice{{
			ID:    "submit",
			Label: "Submit",
		}},
	}, time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(record.Path, "integration-report.md"), []byte("# Integration Report\n\nReadiness: ready\n\nFinal branch: `argora/run/final`\n\nFinal worktree: `C:/tmp/final`\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(record.Path, "final-report.md"), []byte("# Final Report\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	opts := Options{
		Project: registry.Project{
			ID:         "argora",
			Name:       "Argora",
			RepoPath:   t.TempDir(),
			MemoryPath: memoryPath,
		},
		Paths: config.Paths{
			Home:         t.TempDir(),
			ConfigPath:   filepath.Join(t.TempDir(), "config.toml"),
			RegistryPath: filepath.Join(t.TempDir(), "registry.json"),
			ProjectsDir:  filepath.Dir(memoryPath),
			WorktreesDir: filepath.Join(t.TempDir(), "worktrees"),
		},
		ProjectMemoryPath: memoryPath,
		BranchPrefix:      "argora",
	}
	return httptest.NewServer(NewServer(opts).Handler()), record
}

func newIntegrationTestServer(t *testing.T) (*httptest.Server, runpkg.Record, string) {
	t.Helper()
	repoRoot := newGitRepo(t)
	memoryPath := t.TempDir()
	worktreesDir := filepath.Join(filepath.Dir(repoRoot), "worktrees")
	record, err := runpkg.Create(runpkg.CreateOptions{ProjectMemoryPath: memoryPath, Idea: "Build webpage"})
	if err != nil {
		t.Fatal(err)
	}
	graph := taskgraph.Graph{RunID: record.ID, Tasks: []taskgraph.Task{{
		ID:                 "task-001",
		Title:              "Build page",
		Description:        "Create index.html",
		AssignedAgent:      "worker",
		AllowedFiles:       []string{"index.html"},
		AcceptanceCriteria: []string{"file exists"},
		ValidationCommands: []string{"git status --short"},
		RiskLevel:          "low",
	}}}
	if err := taskgraph.Save(record.TaskGraphPath, graph); err != nil {
		t.Fatal(err)
	}
	if _, err := runpkg.WriteTaskApproval(memoryPath, record.ID, time.Now()); err != nil {
		t.Fatal(err)
	}
	status := scheduler.Status{
		RunID:  record.ID,
		Status: scheduler.RunCompleted,
		Phase:  "completed",
		Tasks: []scheduler.TaskStatus{{
			ID:            "task-001",
			Status:        scheduler.TaskAccepted,
			Phase:         "accepted",
			Attempts:      1,
			ReviewVerdict: "pass",
			ArtifactPaths: map[string]string{},
		}},
	}
	statusData, _ := json.Marshal(status)
	if err := os.WriteFile(filepath.Join(record.Path, "run-status.json"), statusData, 0o644); err != nil {
		t.Fatal(err)
	}
	testResult := tester.Result{TaskID: "task-001", Status: "pass"}
	if err := os.MkdirAll(filepath.Join(record.Path, "tests"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := tester.WriteJSON(filepath.Join(record.Path, "tests", "task-001-test.json"), testResult); err != nil {
		t.Fatal(err)
	}
	attemptDir := filepath.Join(record.Path, "attempts", "task-001", "001")
	if err := os.MkdirAll(attemptDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(attemptDir, "worker-result.md"), []byte("worker ok\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(attemptDir, "validation.json"), []byte(`{"task_id":"task-001","status":"pass"}`+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(record.Path, "reviews"), 0o755); err != nil {
		t.Fatal(err)
	}
	reviewData, _ := json.MarshalIndent(reviewer.Review{Verdict: "pass", Summary: "ok", Confidence: 0.9}, "", "  ")
	if err := os.WriteFile(filepath.Join(record.Path, "reviews", "task-001-review.json"), append(reviewData, '\n'), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(attemptDir, "review.json"), append(reviewData, '\n'), 0o644); err != nil {
		t.Fatal(err)
	}
	repairDir := filepath.Join(record.Path, "integration-repairs")
	if err := os.MkdirAll(repairDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repairDir, "repair.md"), []byte("repair ok\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := trace.AppendEvent(record.Path, trace.Event{Type: "integration_repair_finished", RunID: record.ID, TaskID: "task-001", Status: "completed", Message: "repair.md"}); err != nil {
		t.Fatal(err)
	}
	createTaskBranch(t, repoRoot, record.ID)
	opts := Options{
		Project: registry.Project{
			ID:         "argora",
			Name:       "Argora",
			RepoPath:   repoRoot,
			MemoryPath: memoryPath,
		},
		Paths: config.Paths{
			Home:         t.TempDir(),
			ConfigPath:   filepath.Join(t.TempDir(), "config.toml"),
			RegistryPath: filepath.Join(t.TempDir(), "registry.json"),
			ProjectsDir:  filepath.Dir(memoryPath),
			WorktreesDir: worktreesDir,
		},
		ProjectMemoryPath: memoryPath,
		BranchPrefix:      "argora",
	}
	return httptest.NewServer(NewServer(opts).Handler()), record, repoRoot
}

func newGitRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	runGit(t, dir, "init")
	runGit(t, dir, "config", "user.email", "argora@example.test")
	runGit(t, dir, "config", "user.name", "Argora Test")
	if err := os.WriteFile(filepath.Join(dir, "README.md"), []byte("# Test\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit(t, dir, "add", "README.md")
	runGit(t, dir, "commit", "-m", "initial")
	return dir
}

func createTaskBranch(t *testing.T, repoRoot, runID string) {
	t.Helper()
	branch := argoragit.BranchName("argora", runID, "task-001")
	runGit(t, repoRoot, "checkout", "-b", branch)
	if err := os.WriteFile(filepath.Join(repoRoot, "index.html"), []byte("<!doctype html><title>Argora</title>\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit(t, repoRoot, "add", "index.html")
	runGit(t, repoRoot, "commit", "-m", "argora: complete task-001 attempt 1")
	runGit(t, repoRoot, "checkout", "-")
}

func get(t *testing.T, server *httptest.Server, path string, wantStatus int) string {
	t.Helper()
	res, err := http.Get(server.URL + path)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	data, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatal(err)
	}
	if res.StatusCode != wantStatus {
		t.Fatalf("status = %d, want %d; body:\n%s", res.StatusCode, wantStatus, string(data))
	}
	return string(data)
}

func assertZIPContains(t *testing.T, url, suffix string) {
	t.Helper()
	files := zipFiles(t, url)
	for _, name := range files {
		if strings.HasSuffix(name, "/"+suffix) {
			return
		}
	}
	t.Fatalf("ZIP %s files = %#v, want suffix %q", url, files, suffix)
}

func assertZIPExcludes(t *testing.T, url, suffix string) {
	t.Helper()
	files := zipFiles(t, url)
	for _, name := range files {
		if strings.HasSuffix(name, "/"+suffix) {
			t.Fatalf("ZIP %s files = %#v, did not expect suffix %q", url, files, suffix)
		}
	}
}

func zipFiles(t *testing.T, url string) []string {
	t.Helper()
	res, err := http.Get(url)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		data, _ := io.ReadAll(res.Body)
		t.Fatalf("GET %s status = %d, body = %s", url, res.StatusCode, data)
	}
	if got := res.Header.Get("Content-Type"); got != "application/zip" {
		t.Fatalf("GET %s content type = %q", url, got)
	}
	if got := res.Header.Get("X-Argora-Archive-Ref"); strings.TrimSpace(got) == "" {
		t.Fatalf("GET %s missing archive ref header", url)
	}
	data, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatal(err)
	}
	reader, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	files := make([]string, 0, len(reader.File))
	for _, file := range reader.File {
		files = append(files, file.Name)
	}
	return files
}

func post(t *testing.T, server *httptest.Server, path, body string, wantStatus int) string {
	t.Helper()
	res, err := http.Post(server.URL+path, "application/json", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	data, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatal(err)
	}
	if res.StatusCode != wantStatus {
		t.Fatalf("status = %d, want %d; body:\n%s", res.StatusCode, wantStatus, string(data))
	}
	return string(data)
}

func put(t *testing.T, server *httptest.Server, path, body string, wantStatus int) string {
	t.Helper()
	req, err := http.NewRequest(http.MethodPut, server.URL+path, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	data, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatal(err)
	}
	if res.StatusCode != wantStatus {
		t.Fatalf("status = %d, want %d; body:\n%s", res.StatusCode, wantStatus, string(data))
	}
	return string(data)
}

func assertFileContains(t *testing.T, path, want string) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	if !strings.Contains(string(data), want) {
		t.Fatalf("%s missing %q:\n%s", path, want, string(data))
	}
}

func runGit(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v failed: %v\n%s", args, err, output)
	}
}

func hasEvent(events []trace.Event, eventType, status string) bool {
	for _, event := range events {
		if event.Type == eventType && event.Status == status {
			return true
		}
	}
	return false
}
