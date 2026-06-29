package tester

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestRunPassFailBlocked(t *testing.T) {
	passCmd := "echo ok"
	pass := Run(t.Context(), "task-001", t.TempDir(), []string{passCmd})
	if pass.Status != "pass" || len(pass.Commands) != 1 || pass.Commands[0].ExitCode != 0 {
		t.Fatalf("unexpected pass result: %+v", pass)
	}
	if pass.Commands[0].Shell == "" {
		t.Fatalf("expected validation shell strategy to be recorded: %+v", pass)
	}

	failCmd := "exit 7"
	fail := Run(t.Context(), "task-001", t.TempDir(), []string{failCmd})
	if fail.Status != "fail" || fail.Commands[0].ExitCode == 0 {
		t.Fatalf("unexpected fail result: %+v", fail)
	}

	blocked := Run(t.Context(), "task-001", filepath.Join(t.TempDir(), "missing"), []string{"echo no"})
	if blocked.Status != "blocked" {
		t.Fatalf("unexpected blocked result: %+v", blocked)
	}
}

func TestFailureReasonIncludesStdoutAndStderr(t *testing.T) {
	got := failureReasonForCommand(CommandResult{
		Command:       "npm test",
		StdoutSummary: "assertion failed",
		StderrSummary: "upgrade notice",
	})
	for _, want := range []string{"command failed: npm test", "stdout:\nassertion failed", "stderr:\nupgrade notice"} {
		if !strings.Contains(got, want) {
			t.Fatalf("failure reason missing %q:\n%s", want, got)
		}
	}
}

func TestValidationFeedbackAddsLegacyCommandEvidenceOnce(t *testing.T) {
	command := CommandResult{
		Command:       "npm test",
		ExitCode:      1,
		StdoutSummary: "assertion failed",
		StderrSummary: "upgrade notice",
	}
	got := ValidationFeedback(Result{Status: "fail", FailureReason: "command failed: npm test", Commands: []CommandResult{command}})
	for _, want := range []string{"Failed command stdout:\nassertion failed", "Failed command stderr:\nupgrade notice"} {
		if !strings.Contains(got, want) {
			t.Fatalf("feedback missing %q:\n%s", want, got)
		}
	}
	got = ValidationFeedback(Result{Status: "fail", FailureReason: failureReasonForCommand(command), Commands: []CommandResult{command}})
	if strings.Count(got, "assertion failed") != 1 || strings.Count(got, "upgrade notice") != 1 {
		t.Fatalf("feedback duplicated command evidence:\n%s", got)
	}
}

func TestRunUsesPowerShellOnWindows(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("PowerShell validation shell is Windows-specific")
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "index.html"), []byte("<!DOCTYPE html>\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	result := Run(t.Context(), "task-001", dir, []string{"Test-Path .\\index.html"})
	if result.Status != "pass" {
		t.Fatalf("expected PowerShell validation command to pass: %+v", result)
	}
}

func TestWindowsShellInvocationDetection(t *testing.T) {
	for _, command := range []string{
		`cmd /C findstr /X /C:"hello" hello.txt`,
		`powershell -NoProfile -Command "Test-Path .\hello.txt"`,
		`pwsh -NoProfile -Command "Test-Path .\hello.txt"`,
	} {
		if !looksWindowsShellInvocation(command) {
			t.Fatalf("expected Windows shell invocation: %s", command)
		}
	}
	for _, command := range []string{`Test-Path .\hello.txt`, `grep -q hello hello.txt`, ``} {
		if looksWindowsShellInvocation(command) {
			t.Fatalf("did not expect Windows shell invocation: %s", command)
		}
	}
}

func TestWindowsValidationShellSelection(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("Windows validation shell selection is Windows-specific")
	}
	dir := t.TempDir()
	cmd, shell, err := windowsValidationCommand(t.Context(), dir, `cmd /C echo ok`)
	if err != nil {
		t.Fatal(err)
	}
	if shell != "windows_shell" || !strings.EqualFold(filepath.Base(cmd.Path), "cmd.exe") {
		t.Fatalf("unexpected explicit shell selection: shell=%s path=%s args=%v", shell, cmd.Path, cmd.Args)
	}
}

func TestRunUsesWSLForPOSIXCommandsOnWindows(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("WSL validation shell is Windows-specific")
	}
	if _, err := exec.LookPath("wsl"); err != nil {
		t.Skip("wsl is not available")
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "index.html"), []byte("<!DOCTYPE html>\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	result := Run(t.Context(), "task-001", dir, []string{"test -f index.html", "grep -q '<!DOCTYPE html>' index.html"})
	if result.Status != "pass" {
		t.Fatalf("expected POSIX validation commands to pass under WSL: %+v", result)
	}
}

func TestRunUsesWSLAfterChangingDirectoryBeforeCommandSubstitution(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("WSL validation shell is Windows-specific")
	}
	if _, err := exec.LookPath("wsl"); err != nil {
		t.Skip("wsl is not available")
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "index.html"), []byte("<script>\n</script>\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	result := Run(t.Context(), "task-001", dir, []string{"test $(grep -c '<script>' index.html) -eq 1"})
	if result.Status != "pass" {
		t.Fatalf("expected command substitution to run after cd into WSL workdir: %+v", result)
	}
}

func TestRunNormalizesPortableGrepWhitespace(t *testing.T) {
	if runtime.GOOS == "windows" {
		if _, err := exec.LookPath("wsl"); err != nil {
			t.Skip("wsl is not available")
		}
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "index.html"), []byte("<style>display: flex;</style>\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	result := Run(t.Context(), "task-001", dir, []string{`grep -q 'display:\s*flex' index.html`})
	if result.Status != "pass" {
		t.Fatalf("expected normalized grep whitespace command to pass: %+v", result)
	}
	if got := result.Commands[0].Command; !strings.Contains(got, `[[:space:]]*`) {
		t.Fatalf("expected command to be normalized, got %q", got)
	}
}

func TestWriteResults(t *testing.T) {
	dir := t.TempDir()
	result := Result{
		TaskID: "task-001",
		Status: "pass",
		Commands: []CommandResult{{
			Command:       "echo ok",
			ExitCode:      0,
			StdoutSummary: "ok",
		}},
	}
	jsonPath := filepath.Join(dir, "result.json")
	mdPath := filepath.Join(dir, "result.md")
	if err := WriteJSON(jsonPath, result); err != nil {
		t.Fatal(err)
	}
	if err := WriteMarkdown(mdPath, result); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(mdPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "Status: pass") {
		t.Fatalf("unexpected markdown:\n%s", string(data))
	}
}
