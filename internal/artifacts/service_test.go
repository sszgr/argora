package artifacts

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	runpkg "argora/internal/run"
)

func TestSafeResolveRejectsTraversalAndAbsolutePaths(t *testing.T) {
	root := t.TempDir()
	if _, _, err := SafeResolve(root, "../escape.txt"); err == nil {
		t.Fatalf("expected traversal rejection")
	}
	if _, _, err := SafeResolve(root, filepath.Join(root, "file.txt")); err == nil {
		t.Fatalf("expected absolute path rejection")
	}
	target, rel, err := SafeResolve(root, "nested/file.txt")
	if err != nil {
		t.Fatal(err)
	}
	if rel != filepath.ToSlash(filepath.Join("nested", "file.txt")) {
		t.Fatalf("rel = %q", rel)
	}
	if !IsWithinRoot(root, target) {
		t.Fatalf("target should be inside root: %s", target)
	}
}

func TestSafeResolveRejectsSymlinkEscape(t *testing.T) {
	root := t.TempDir()
	outside := filepath.Join(t.TempDir(), "outside.txt")
	if err := os.WriteFile(outside, []byte("secret"), 0o644); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(root, "outside.txt")
	if err := os.Symlink(outside, link); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	if _, _, err := SafeResolve(root, "outside.txt"); err == nil {
		t.Fatalf("expected symlink escape rejection")
	}
}

func TestServiceResolvesRootsAndAgentLogs(t *testing.T) {
	svc := Service{RepoPath: t.TempDir(), ProjectID: "project", WorktreesDir: filepath.Join(t.TempDir(), "worktrees")}
	record := runpkg.Record{ID: "run-1", Path: filepath.Join(t.TempDir(), "run-1")}
	if root, err := svc.ResolveRoot(record, RunRoot); err != nil || root != record.Path {
		t.Fatalf("run root = %q err=%v", root, err)
	}
	if root, err := svc.ResolveRoot(record, RepoRoot); err != nil || root != svc.RepoPath {
		t.Fatalf("repo root = %q err=%v", root, err)
	}
	if root, err := svc.ResolveRoot(record, "task-worktree:task-001"); err != nil || filepath.Base(root) != "task-001" {
		t.Fatalf("task root = %q err=%v", root, err)
	}
	if _, err := svc.ResolveRoot(record, "task-worktree:../bad"); err == nil {
		t.Fatalf("expected invalid task id")
	}
	if path, err := svc.AgentLogPath(record, "log-001"); err != nil || filepath.Base(path) != "log-001.json" {
		t.Fatalf("agent log path = %q err=%v", path, err)
	}
	if _, err := svc.AgentLogPath(record, "../bad"); err == nil {
		t.Fatalf("expected invalid log id")
	}
}

func TestJSONAndNDJSONHelpers(t *testing.T) {
	dir := t.TempDir()
	jsonPath := filepath.Join(dir, "data.json")
	value := map[string]any{"ok": true, "n": float64(1)}
	if err := WriteJSON(jsonPath, value); err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	if err := ReadJSON(jsonPath, &got, 1024); err != nil {
		t.Fatal(err)
	}
	if got["ok"] != true || got["n"] != float64(1) {
		t.Fatalf("unexpected json: %#v", got)
	}
	ndjsonPath := filepath.Join(dir, "events.ndjson")
	if err := AppendNDJSON(ndjsonPath, map[string]string{"type": "one"}); err != nil {
		t.Fatal(err)
	}
	if err := AppendNDJSON(ndjsonPath, map[string]string{"type": "two"}); err != nil {
		t.Fatal(err)
	}
	lines, err := ReadNDJSON(ndjsonPath, 1024)
	if err != nil {
		t.Fatal(err)
	}
	if len(lines) != 2 {
		t.Fatalf("lines = %d", len(lines))
	}
	var decoded map[string]string
	if err := json.Unmarshal(lines[1], &decoded); err != nil {
		t.Fatal(err)
	}
	if decoded["type"] != "two" {
		t.Fatalf("unexpected ndjson: %#v", decoded)
	}
}
