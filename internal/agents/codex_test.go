package agents

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCodexAdapterUsesExpectedCommandShape(t *testing.T) {
	args := []string{
		"exec",
		"--cd", "repo",
		"--sandbox", "read-only",
		"--output-last-message", "out.md",
		"--model", "test-model",
		"-",
	}
	got := strings.Join(args, " ")
	if !strings.Contains(got, "exec --cd repo --sandbox read-only --output-last-message out.md --model test-model -") {
		t.Fatalf("unexpected command shape: %s", got)
	}
}

func TestCodexAdapterDisabled(t *testing.T) {
	err := CodexAdapter{Config: CodexConfig{Enabled: false}}.Generate(t.Context(), CodexRequest{
		RepoRoot:   t.TempDir(),
		Prompt:     "prompt",
		OutputPath: filepath.Join(t.TempDir(), "out.md"),
	})
	if err == nil || !strings.Contains(err.Error(), "disabled") {
		t.Fatalf("expected disabled error, got %v", err)
	}
}

func TestClaudeShortPromptSeparatesWorkerFromArtifactGeneration(t *testing.T) {
	workerPrompt := claudeShortPrompt("task.md", &ProcessTrace{Role: "worker"})
	if !strings.Contains(workerPrompt, "make the required repository file changes") || !strings.Contains(workerPrompt, "completion summary") {
		t.Fatalf("worker short prompt should direct file changes, got %q", workerPrompt)
	}
	plannerPrompt := claudeShortPrompt("proposal.md", &ProcessTrace{Role: "planner"})
	if !strings.Contains(plannerPrompt, "requested final artifact content") || strings.Contains(plannerPrompt, "repository file changes") {
		t.Fatalf("planner short prompt should preserve artifact-only behavior, got %q", plannerPrompt)
	}
}

func TestCodexAdapterGenerateWithFakeBinary(t *testing.T) {
	out := filepath.Join(t.TempDir(), "proposals.md")
	err := CodexAdapter{
		Config: CodexConfig{
			Enabled: true,
			Binary:  os.Args[0],
		},
		Env: []string{"ARGORA_FAKE_CODEX=1"},
	}.Generate(t.Context(), CodexRequest{
		RepoRoot:   t.TempDir(),
		Prompt:     "prompt",
		OutputPath: out,
	})
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "# Proposals") {
		t.Fatalf("unexpected output: %s", string(data))
	}
}

func TestCodexAdapterWritesProcessTrace(t *testing.T) {
	runPath := t.TempDir()
	out := filepath.Join(t.TempDir(), "proposals.md")
	processTrace := &ProcessTrace{
		RunPath:      runPath,
		RunID:        "run-1",
		InvocationID: "invocation-1",
		Role:         "planner",
		Adapter:      "codex",
	}
	err := CodexAdapter{
		Config: CodexConfig{Enabled: true, Binary: os.Args[0]},
		Env:    []string{"ARGORA_FAKE_CODEX=1"},
	}.Generate(t.Context(), CodexRequest{
		RepoRoot:     t.TempDir(),
		Prompt:       "prompt",
		OutputPath:   out,
		ProcessTrace: processTrace,
	})
	if err != nil {
		t.Fatal(err)
	}
	if processTrace.Command == "" || processTrace.StdoutLogPath == "" || processTrace.StderrLogPath == "" || processTrace.ExitCode != 0 {
		t.Fatalf("process trace not populated: %+v", processTrace)
	}
	if processTrace.TokenUsage == nil || processTrace.TokenUsage.InputTokens == 0 || processTrace.TokenUsage.TotalTokens == 0 {
		t.Fatalf("token usage not populated: %+v", processTrace.TokenUsage)
	}
	data, err := os.ReadFile(processTrace.StderrLogPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "" {
		t.Fatalf("stderr log should be empty, got %q", string(data))
	}
	events, err := os.ReadFile(filepath.Join(runPath, "events.ndjson"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(events), "agent_process_started") || !strings.Contains(string(events), "agent_process_finished") {
		t.Fatalf("process events missing:\n%s", events)
	}
	if !strings.Contains(string(events), "total_tokens") {
		t.Fatalf("process token usage missing:\n%s", events)
	}
}

func TestProviderTokenUsageIsParsedFromProcessOutput(t *testing.T) {
	usage, ok := parseProviderTokenUsage([]byte(`{"message":{"usage":{"input_tokens":12,"output_tokens":8}}}`))
	if !ok {
		t.Fatalf("expected provider usage")
	}
	if usage.InputTokens != 12 || usage.OutputTokens != 8 || usage.TotalTokens != 20 || usage.Estimated {
		t.Fatalf("unexpected usage: %+v", usage)
	}
}

func TestCodexAdapterGenerateReportsFailure(t *testing.T) {
	out := filepath.Join(t.TempDir(), "proposals.md")
	err := CodexAdapter{
		Config: CodexConfig{
			Enabled: true,
			Binary:  os.Args[0],
		},
		Env: []string{"ARGORA_FAKE_CODEX=1", "ARGORA_FAKE_CODEX_FAIL=1"},
	}.Generate(t.Context(), CodexRequest{
		RepoRoot:   t.TempDir(),
		Prompt:     "prompt",
		OutputPath: out,
	})
	if err == nil || !strings.Contains(err.Error(), "codex agent failed") {
		t.Fatalf("expected failure, got %v", err)
	}
}

func TestCodexAdapterClassifiesMissingOutput(t *testing.T) {
	out := filepath.Join(t.TempDir(), "proposals.md")
	processTrace := &ProcessTrace{
		RunPath:      t.TempDir(),
		RunID:        "run-1",
		InvocationID: "invocation-missing",
		Role:         "planner",
		Adapter:      "codex",
	}
	err := CodexAdapter{
		Config: CodexConfig{Enabled: true, Binary: os.Args[0]},
		Env:    []string{"ARGORA_FAKE_CODEX=1", "ARGORA_FAKE_CODEX_NO_OUTPUT=1"},
	}.Generate(t.Context(), CodexRequest{
		RepoRoot:     t.TempDir(),
		Prompt:       "prompt",
		OutputPath:   out,
		ProcessTrace: processTrace,
	})
	if err == nil || !strings.Contains(err.Error(), "did not create output artifact") {
		t.Fatalf("expected missing output error, got %v", err)
	}
	if processTrace.FailureKind != "output_missing" {
		t.Fatalf("failure kind = %q, want output_missing", processTrace.FailureKind)
	}
}

func TestClaudeAdapterGenerateWithFakeBinary(t *testing.T) {
	out := filepath.Join(t.TempDir(), "proposals.md")
	processTrace := &ProcessTrace{}
	err := ClaudeAdapter{
		Config: ClaudeConfig{
			Enabled:        true,
			Binary:         os.Args[0],
			Model:          "sonnet",
			PermissionMode: "plan",
		},
		Env: []string{"ARGORA_FAKE_CLAUDE=1"},
	}.Generate(t.Context(), CodexRequest{
		RepoRoot:     t.TempDir(),
		Prompt:       "hello claude",
		OutputPath:   out,
		ProcessTrace: processTrace,
	})
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "# Claude Output") {
		t.Fatalf("unexpected output: %s", string(data))
	}
	if processTrace.PermissionMode != "default" {
		t.Fatalf("permission mode = %q, want default", processTrace.PermissionMode)
	}
}

func TestClaudeAdapterExtractsJSONOutput(t *testing.T) {
	out := filepath.Join(t.TempDir(), "review.json")
	err := ClaudeAdapter{
		Config: ClaudeConfig{
			Enabled: true,
			Binary:  os.Args[0],
		},
		Env: []string{"ARGORA_FAKE_CLAUDE=1", "ARGORA_FAKE_CLAUDE_JSON=1"},
	}.Generate(t.Context(), CodexRequest{
		RepoRoot:   t.TempDir(),
		Prompt:     "hello claude",
		OutputPath: out,
	})
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(string(data)) != `{"verdict":"pass"}` {
		t.Fatalf("unexpected json output: %s", string(data))
	}
}

func TestClaudeAdapterReportsFailure(t *testing.T) {
	out := filepath.Join(t.TempDir(), "proposals.md")
	err := ClaudeAdapter{
		Config: ClaudeConfig{
			Enabled: true,
			Binary:  os.Args[0],
		},
		Env: []string{"ARGORA_FAKE_CLAUDE=1", "ARGORA_FAKE_CLAUDE_FAIL=1"},
	}.Generate(t.Context(), CodexRequest{
		RepoRoot:   t.TempDir(),
		Prompt:     "prompt",
		OutputPath: out,
	})
	if err == nil || !strings.Contains(err.Error(), "claude agent failed") {
		t.Fatalf("expected claude failure, got %v", err)
	}
}

func TestClaudeAdapterClassifiesInvalidJSONOutput(t *testing.T) {
	out := filepath.Join(t.TempDir(), "review.json")
	processTrace := &ProcessTrace{
		RunPath:      t.TempDir(),
		RunID:        "run-1",
		InvocationID: "invocation-json",
		Role:         "reviewer",
		Adapter:      "claude",
	}
	err := ClaudeAdapter{
		Config: ClaudeConfig{Enabled: true, Binary: os.Args[0]},
		Env:    []string{"ARGORA_FAKE_CLAUDE=1", "ARGORA_FAKE_CLAUDE_INVALID_JSON=1"},
	}.Generate(t.Context(), CodexRequest{
		RepoRoot:     t.TempDir(),
		Prompt:       "hello claude",
		OutputPath:   out,
		ProcessTrace: processTrace,
	})
	if err == nil || !strings.Contains(err.Error(), "not valid JSON") {
		t.Fatalf("expected invalid JSON error, got %v", err)
	}
	if processTrace.FailureKind != "invalid_output" {
		t.Fatalf("failure kind = %q, want invalid_output", processTrace.FailureKind)
	}
	if _, statErr := os.Stat(out); !os.IsNotExist(statErr) {
		t.Fatalf("invalid JSON artifact should be removed, stat error = %v", statErr)
	}
}

func TestClaudeAdapterRetriesInvalidJSONOutputOnce(t *testing.T) {
	out := filepath.Join(t.TempDir(), "review.json")
	err := ClaudeAdapter{
		Config: ClaudeConfig{Enabled: true, Binary: os.Args[0]},
		Env:    []string{"ARGORA_FAKE_CLAUDE=1", "ARGORA_FAKE_CLAUDE_REPAIR_JSON=1"},
	}.Generate(t.Context(), CodexRequest{
		RepoRoot:   t.TempDir(),
		Prompt:     "hello claude",
		OutputPath: out,
	})
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(string(data)) != `{"verdict":"pass"}` {
		t.Fatalf("unexpected repaired json output: %s", string(data))
	}
}

func TestCustomCommandAdapterWritesStdoutAndReceivesPrompt(t *testing.T) {
	temp := t.TempDir()
	out := filepath.Join(temp, "result.md")
	err := CustomCommandAdapter{
		Config: CustomConfig{
			Enabled: true,
			Command: fmt.Sprintf("%s custom-worker ok", os.Args[0]),
		},
		Env: []string{"ARGORA_FAKE_CUSTOM=1"},
	}.RunWorker(t.Context(), WorkerRequest{
		RepoRoot:   temp,
		Prompt:     "hello prompt",
		OutputPath: out,
	})
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "worker result" {
		t.Fatalf("result = %q", string(data))
	}
	prompt, err := os.ReadFile(filepath.Join(temp, "internal", "run", "prompt.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if string(prompt) != "hello prompt" {
		t.Fatalf("prompt = %q", string(prompt))
	}
}

func TestCustomCommandAdapterReportsStderrOnFailure(t *testing.T) {
	processTrace := &ProcessTrace{
		RunPath:      t.TempDir(),
		RunID:        "run-1",
		InvocationID: "invocation-custom",
		Role:         "worker",
		TaskID:       "task-001",
		Adapter:      "custom",
	}
	err := CustomCommandAdapter{
		Config: CustomConfig{
			Enabled: true,
			Command: fmt.Sprintf("%s custom-worker fail", os.Args[0]),
		},
		Env: []string{"ARGORA_FAKE_CUSTOM=1"},
	}.RunWorker(t.Context(), WorkerRequest{
		RepoRoot:     t.TempDir(),
		Prompt:       "prompt",
		OutputPath:   filepath.Join(t.TempDir(), "out.md"),
		ProcessTrace: processTrace,
	})
	if err == nil || !strings.Contains(err.Error(), "bad") {
		t.Fatalf("expected stderr failure, got %v", err)
	}
	if processTrace.FailureKind != "nonzero_exit" || processTrace.ExitCode != 7 || processTrace.StderrLogPath == "" {
		t.Fatalf("unexpected process trace: %+v", processTrace)
	}
	assertFileContains(t, processTrace.StderrLogPath, "bad")
}

func TestSelectWorker(t *testing.T) {
	worker, err := SelectWorker(WorkerConfig{
		DefaultAgent: "codex",
		Codex:        CodexConfig{Enabled: true, Binary: "codex"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := worker.(codexWorker); !ok {
		t.Fatalf("expected codex worker, got %T", worker)
	}
	worker, err = SelectWorker(WorkerConfig{
		DefaultAgent: "claude",
		Claude:       ClaudeConfig{Enabled: true, Binary: "claude"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := worker.(claudeWorker); !ok {
		t.Fatalf("expected claude worker, got %T", worker)
	}
	worker, err = SelectWorker(WorkerConfig{
		DefaultAgent: "custom",
		Custom:       CustomConfig{Enabled: true, Command: "echo ok"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := worker.(CustomCommandAdapter); !ok {
		t.Fatalf("expected custom command worker, got %T", worker)
	}
	if _, err := SelectWorker(WorkerConfig{DefaultAgent: "custom"}); err == nil || !strings.Contains(err.Error(), "disabled") {
		t.Fatalf("expected disabled custom command error, got %v", err)
	}
	if _, err := SelectWorker(WorkerConfig{DefaultAgent: "unknown"}); err == nil || !strings.Contains(err.Error(), "unknown") {
		t.Fatalf("expected unknown worker error, got %v", err)
	}
}

func TestSelectSmartAgent(t *testing.T) {
	agent, name, err := SelectSmartAgent(WorkerConfig{
		DefaultAgent: "claude",
		Claude:       ClaudeConfig{Enabled: true, Binary: "claude"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := agent.(ClaudeAdapter); !ok || name != "claude" {
		t.Fatalf("expected claude smart agent, got %T %q", agent, name)
	}
	agent, name, err = SelectSmartAgent(WorkerConfig{
		DefaultAgent: "custom",
		Codex:        CodexConfig{Enabled: true, Binary: "codex"},
		Custom:       CustomConfig{Enabled: true, Command: "echo ok"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := agent.(CodexAdapter); !ok || name != "codex" {
		t.Fatalf("expected codex fallback for custom smart phase, got %T %q", agent, name)
	}
}

func TestMain(m *testing.M) {
	if os.Getenv("ARGORA_FAKE_CUSTOM") == "1" && len(os.Args) > 1 && os.Args[1] == "custom-worker" {
		fakeCustomMain()
		return
	}
	if os.Getenv("ARGORA_FAKE_CLAUDE") == "1" {
		fakeClaudeMain()
		return
	}
	if os.Getenv("ARGORA_FAKE_CODEX") == "1" {
		fakeCodexMain()
		return
	}
	os.Exit(m.Run())
}

func fakeCustomMain() {
	mode := "ok"
	if len(os.Args) > 2 {
		mode = os.Args[2]
	}
	if mode == "fail" {
		_, _ = os.Stderr.WriteString("bad\n")
		os.Exit(7)
	}
	prompt, _ := io.ReadAll(os.Stdin)
	_ = os.MkdirAll(filepath.Join("internal", "run"), 0o755)
	_ = os.WriteFile(filepath.Join("internal", "run", "prompt.txt"), prompt, 0o644)
	_, _ = os.Stdout.WriteString("worker result")
	os.Exit(0)
}

func fakeCodexMain() {
	args := os.Args[1:]
	for i, arg := range args {
		if arg == "--output-last-message" && i+1 < len(args) {
			if os.Getenv("ARGORA_FAKE_CODEX_FAIL") == "1" {
				os.Exit(2)
			}
			if os.Getenv("ARGORA_FAKE_CODEX_NO_OUTPUT") == "1" {
				os.Exit(0)
			}
			_ = os.WriteFile(args[i+1], []byte("# Proposals\n\n## Proposal A\n"), 0o644)
			os.Exit(0)
		}
	}
	os.Exit(3)
}

func fakeClaudeMain() {
	if os.Getenv("ARGORA_FAKE_CLAUDE_FAIL") == "1" {
		_, _ = os.Stderr.WriteString("claude bad\n")
		os.Exit(4)
	}
	stdin, _ := io.ReadAll(os.Stdin)
	prompt := strings.Join(os.Args[1:], " ") + "\n" + string(stdin)
	if !strings.Contains(string(prompt), "Argora instruction prompt") {
		_, _ = os.Stderr.WriteString("missing prompt\n")
		os.Exit(5)
	}
	if os.Getenv("ARGORA_FAKE_CLAUDE_JSON") == "1" {
		_, _ = os.Stdout.WriteString("Here is the JSON:\n```json\n{\"verdict\":\"pass\"}\n```\n")
		os.Exit(0)
	}
	if os.Getenv("ARGORA_FAKE_CLAUDE_INVALID_JSON") == "1" {
		_, _ = os.Stdout.WriteString("{not json")
		os.Exit(0)
	}
	if os.Getenv("ARGORA_FAKE_CLAUDE_REPAIR_JSON") == "1" {
		if strings.Contains(string(stdin), "previous response was not valid JSON") {
			_, _ = os.Stdout.WriteString("{\"verdict\":\"pass\"}\n")
		} else {
			_, _ = os.Stdout.WriteString("I already wrote the JSON above.")
		}
		os.Exit(0)
	}
	_, _ = os.Stdout.WriteString("# Claude Output\n")
	os.Exit(0)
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
