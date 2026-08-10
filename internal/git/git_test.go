package git

import (
	"archive/zip"
	"bytes"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestArchiveZIPIncludesCommittedFilesOnly(t *testing.T) {
	repo := makeRealRepo(t)
	if err := os.WriteFile(filepath.Join(repo, "untracked.txt"), []byte("ignore me\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	commit, err := HeadCommit(t.Context(), repo)
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := ArchiveZIP(t.Context(), repo, commit, "snapshot", &out); err != nil {
		t.Fatal(err)
	}
	reader, err := zip.NewReader(bytes.NewReader(out.Bytes()), int64(out.Len()))
	if err != nil {
		t.Fatal(err)
	}
	var readme *zip.File
	for _, file := range reader.File {
		if file.Name == "snapshot/file.txt" {
			readme = file
		}
		if file.Name == "snapshot/untracked.txt" {
			t.Fatalf("archive unexpectedly includes untracked file")
		}
	}
	if readme == nil {
		t.Fatalf("archive files = %#v, want snapshot/file.txt", reader.File)
	}
	file, err := readme.Open()
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	data, err := io.ReadAll(file)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "initial") {
		t.Fatalf("archive file = %q", data)
	}
}

func TestBranchAndWorktreePath(t *testing.T) {
	if got := BranchName("argora", "run-1", "task-001"); got != "argora/run-1/task-001" {
		t.Fatalf("branch = %q", got)
	}
	if got := FinalBranchName("argora", "run-1"); got != "argora/run-1/final" {
		t.Fatalf("final branch = %q", got)
	}
	if got := WorktreePath("/tmp/worktrees", "project", "run", "task"); got != filepath.Join("/tmp/worktrees", "project", "run", "task") {
		t.Fatalf("worktree path = %q", got)
	}
}

func TestChangedFiles(t *testing.T) {
	repo := makeRealRepo(t)
	if err := os.WriteFile(filepath.Join(repo, "file.txt"), []byte("changed\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	files, err := ChangedFiles(t.Context(), repo)
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != 1 || files[0] != "file.txt" {
		t.Fatalf("files = %#v", files)
	}
}

func TestDiffIncludesTrackedAndUntrackedChanges(t *testing.T) {
	repo := makeRealRepo(t)
	if err := os.WriteFile(filepath.Join(repo, "file.txt"), []byte("changed\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "new.txt"), []byte("new\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	diff, err := Diff(t.Context(), repo)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(diff, "file.txt") || !strings.Contains(diff, "new.txt") {
		t.Fatalf("diff missing files:\n%s", diff)
	}
}

func TestRemoveWorktree(t *testing.T) {
	repo := makeRealRepo(t)
	worktreePath := filepath.Join(t.TempDir(), "task-worktree")
	branch := BranchName("argora", "run-1", "task-001")
	if err := EnsureWorktree(t.Context(), repo, worktreePath, branch); err != nil {
		t.Fatal(err)
	}
	if err := RemoveWorktree(t.Context(), repo, worktreePath); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(worktreePath); !os.IsNotExist(err) {
		t.Fatalf("expected worktree removed, stat err=%v", err)
	}
	if err := RemoveWorktree(t.Context(), repo, worktreePath); err != nil {
		t.Fatalf("second removal should be no-op: %v", err)
	}
}

func TestEnsureWorktreeReusesExistingBranchWorktree(t *testing.T) {
	repo := makeRealRepo(t)
	worktreePath := filepath.Join(t.TempDir(), "task-worktree")
	branch := BranchName("argora", "run-1", "task-001")
	if err := EnsureWorktree(t.Context(), repo, worktreePath, branch); err != nil {
		t.Fatal(err)
	}
	if err := EnsureWorktree(t.Context(), repo, worktreePath, branch); err != nil {
		t.Fatalf("expected existing task worktree to be reused: %v", err)
	}
}

func TestBranchHelpers(t *testing.T) {
	repo := makeRealRepo(t)
	exists, err := BranchExists(t.Context(), repo, "missing")
	if err != nil {
		t.Fatal(err)
	}
	if exists {
		t.Fatalf("missing branch exists")
	}

	branch := "argora/run-1/task-001"
	if err := CreateOrResetBranch(t.Context(), repo, branch); err != nil {
		t.Fatal(err)
	}
	exists, err = BranchExists(t.Context(), repo, branch)
	if err != nil {
		t.Fatal(err)
	}
	if !exists {
		t.Fatalf("branch should exist")
	}

	run(t, repo, "git", "checkout", branch)
	if err := os.WriteFile(filepath.Join(repo, "branch.txt"), []byte("branch\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	run(t, repo, "git", "add", ".")
	run(t, repo, "git", "commit", "-m", "branch change")
	run(t, repo, "git", "checkout", "main")

	files, err := BranchChangedFiles(t.Context(), repo, branch)
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != 1 || files[0] != "branch.txt" {
		t.Fatalf("changed files = %#v", files)
	}
	diff, err := BranchDiff(t.Context(), repo, branch)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(diff, "branch.txt") {
		t.Fatalf("branch diff missing branch.txt:\n%s", diff)
	}

	final := FinalBranchName("argora", "run-1")
	if err := CreateOrResetBranch(t.Context(), repo, final); err != nil {
		t.Fatal(err)
	}
	exists, err = BranchExists(t.Context(), repo, final)
	if err != nil {
		t.Fatal(err)
	}
	if !exists {
		t.Fatalf("final branch should exist")
	}
}

func TestRequireHeadCommitRejectsEmptyRepository(t *testing.T) {
	repo := t.TempDir()
	run(t, repo, "git", "init")
	ok, err := HasHeadCommit(t.Context(), repo)
	if err != nil {
		t.Fatal(err)
	}
	if ok {
		t.Fatalf("empty repository should not have HEAD commit")
	}
	err = RequireHeadCommit(t.Context(), repo)
	if err == nil || !strings.Contains(err.Error(), "repository has no commits") {
		t.Fatalf("expected no commits error, got %v", err)
	}
}

func TestCherryPickBranchCommitsMaterializesTaskBranch(t *testing.T) {
	repo := makeRealRepo(t)
	taskWorktree := filepath.Join(t.TempDir(), "task-worktree")
	taskBranch := BranchName("argora", "run-1", "task-001")
	if err := EnsureWorktree(t.Context(), repo, taskWorktree, taskBranch); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(taskWorktree, "index.html"), []byte("<h1>Notes</h1>\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if committed, err := CommitAll(t.Context(), taskWorktree, "argora: complete task-001 attempt 1"); err != nil {
		t.Fatal(err)
	} else if !committed {
		t.Fatalf("expected first commit")
	}
	if err := os.WriteFile(filepath.Join(taskWorktree, "index.html"), []byte("<h1>Notes v2</h1>\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if committed, err := CommitAll(t.Context(), taskWorktree, "argora: complete task-001 attempt 2"); err != nil {
		t.Fatal(err)
	} else if !committed {
		t.Fatalf("expected second commit")
	}

	finalWorktree := filepath.Join(t.TempDir(), "final")
	finalBranch := FinalBranchName("argora", "run-1")
	if err := ResetWorktreeFromRef(t.Context(), repo, finalWorktree, finalBranch, "HEAD"); err != nil {
		t.Fatal(err)
	}
	commits, err := CherryPickBranchCommits(t.Context(), finalWorktree, taskBranch)
	if err != nil {
		t.Fatal(err)
	}
	if len(commits) != 2 {
		t.Fatalf("commits = %d, want 2: %v", len(commits), commits)
	}
	data, err := os.ReadFile(filepath.Join(finalWorktree, "index.html"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(string(data)) != "<h1>Notes v2</h1>" {
		t.Fatalf("final content = %q", string(data))
	}
}

func TestCherryPickBranchCommitsSkipsEmptyBranch(t *testing.T) {
	repo := makeRealRepo(t)
	taskBranch := BranchName("argora", "run-1", "task-001")
	if err := CreateOrResetBranch(t.Context(), repo, taskBranch); err != nil {
		t.Fatal(err)
	}
	finalWorktree := filepath.Join(t.TempDir(), "final")
	if err := ResetWorktreeFromRef(t.Context(), repo, finalWorktree, FinalBranchName("argora", "run-1"), "HEAD"); err != nil {
		t.Fatal(err)
	}
	commits, err := CherryPickBranchCommits(t.Context(), finalWorktree, taskBranch)
	if err != nil {
		t.Fatal(err)
	}
	if len(commits) != 0 {
		t.Fatalf("commits = %v, want none", commits)
	}
}

func TestCherryPickBranchCommitsSkipsDuplicateUpstreamCommit(t *testing.T) {
	repo := makeRealRepo(t)

	upstreamWorktree := filepath.Join(t.TempDir(), "upstream")
	upstreamBranch := BranchName("argora", "run-1", "task-001")
	if err := EnsureWorktree(t.Context(), repo, upstreamWorktree, upstreamBranch); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(upstreamWorktree, "index.html"), []byte("<h1>Base</h1>\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if committed, err := CommitAll(t.Context(), upstreamWorktree, "argora: complete task-001 attempt 1"); err != nil {
		t.Fatal(err)
	} else if !committed {
		t.Fatalf("expected upstream commit")
	}

	downstreamWorktree := filepath.Join(t.TempDir(), "downstream")
	downstreamBranch := BranchName("argora", "run-1", "task-002")
	if err := ResetWorktreeFromRef(t.Context(), repo, downstreamWorktree, downstreamBranch, "HEAD"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(downstreamWorktree, "index.html"), []byte("<h1>Base</h1>\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if committed, err := CommitAll(t.Context(), downstreamWorktree, "argora: complete task-001 attempt 1"); err != nil {
		t.Fatal(err)
	} else if !committed {
		t.Fatalf("expected duplicate upstream commit")
	}
	if err := os.WriteFile(filepath.Join(downstreamWorktree, "style.css"), []byte("body { color: red; }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if committed, err := CommitAll(t.Context(), downstreamWorktree, "argora: complete task-002 attempt 1"); err != nil {
		t.Fatal(err)
	} else if !committed {
		t.Fatalf("expected downstream commit")
	}

	finalWorktree := filepath.Join(t.TempDir(), "final")
	finalBranch := FinalBranchName("argora", "run-1")
	if err := ResetWorktreeFromRef(t.Context(), repo, finalWorktree, finalBranch, "HEAD"); err != nil {
		t.Fatal(err)
	}
	if commits, err := CherryPickBranchCommits(t.Context(), finalWorktree, upstreamBranch); err != nil {
		t.Fatal(err)
	} else if len(commits) != 1 {
		t.Fatalf("upstream commits = %v, want 1", commits)
	}
	commits, err := CherryPickBranchCommits(t.Context(), finalWorktree, downstreamBranch)
	if err != nil {
		t.Fatal(err)
	}
	if len(commits) != 1 {
		t.Fatalf("downstream applied commits = %v, want only non-empty commit", commits)
	}
	if _, err := os.Stat(filepath.Join(finalWorktree, "style.css")); err != nil {
		t.Fatalf("expected downstream file: %v", err)
	}
}

func TestCherryPickTaskBranchCommitsIgnoresOtherTaskCommits(t *testing.T) {
	repo := makeRealRepo(t)
	taskWorktree := filepath.Join(t.TempDir(), "task")
	taskBranch := BranchName("argora", "run-1", "task-003")
	if err := EnsureWorktree(t.Context(), repo, taskWorktree, taskBranch); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(taskWorktree, "index.html"), []byte("<h1>Base</h1>\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if committed, err := CommitAll(t.Context(), taskWorktree, "argora: complete task-001 attempt 1"); err != nil {
		t.Fatal(err)
	} else if !committed {
		t.Fatalf("expected task-001 commit")
	}
	if err := os.WriteFile(filepath.Join(taskWorktree, "app.js"), []byte("console.log('ok')\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if committed, err := CommitAll(t.Context(), taskWorktree, "argora: complete task-003 attempt 1"); err != nil {
		t.Fatal(err)
	} else if !committed {
		t.Fatalf("expected task-003 commit")
	}

	finalWorktree := filepath.Join(t.TempDir(), "final")
	if err := ResetWorktreeFromRef(t.Context(), repo, finalWorktree, FinalBranchName("argora", "run-1"), "HEAD"); err != nil {
		t.Fatal(err)
	}
	commits, err := CherryPickTaskBranchCommits(t.Context(), finalWorktree, taskBranch, "task-003")
	if err != nil {
		t.Fatal(err)
	}
	if len(commits) != 1 {
		t.Fatalf("applied commits = %v, want only task-003 commit", commits)
	}
	if _, err := os.Stat(filepath.Join(finalWorktree, "app.js")); err != nil {
		t.Fatalf("expected task-003 file: %v", err)
	}
	if _, err := os.Stat(filepath.Join(finalWorktree, "index.html")); !os.IsNotExist(err) {
		t.Fatalf("task-001 file should not have been applied, stat err=%v", err)
	}
}

func TestCherryPickTaskBranchCommitsMatchesTaskTrailer(t *testing.T) {
	repo := makeRealRepo(t)
	taskWorktree := filepath.Join(t.TempDir(), "task")
	taskBranch := BranchName("argora", "run-1", "task-003")
	if err := EnsureWorktree(t.Context(), repo, taskWorktree, taskBranch); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(taskWorktree, "app.js"), []byte("console.log('ok')\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if committed, err := CommitAll(t.Context(), taskWorktree, "feat(web): add app\n\nArgora-Task-ID: task-003"); err != nil {
		t.Fatal(err)
	} else if !committed {
		t.Fatalf("expected task-003 commit")
	}

	finalWorktree := filepath.Join(t.TempDir(), "final")
	if err := ResetWorktreeFromRef(t.Context(), repo, finalWorktree, FinalBranchName("argora", "run-1"), "HEAD"); err != nil {
		t.Fatal(err)
	}
	commits, err := CherryPickTaskBranchCommits(t.Context(), finalWorktree, taskBranch, "task-003")
	if err != nil {
		t.Fatal(err)
	}
	if len(commits) != 1 {
		t.Fatalf("applied commits = %v, want trailer-matched task commit", commits)
	}
	if _, err := os.Stat(filepath.Join(finalWorktree, "app.js")); err != nil {
		t.Fatalf("expected task-003 file: %v", err)
	}
}

func TestMergeBranchMergesFinalBranch(t *testing.T) {
	repo := makeRealRepo(t)
	run(t, repo, "git", "checkout", "-b", "argora/run-1/final")
	if err := os.WriteFile(filepath.Join(repo, "index.html"), []byte("<h1>Ready</h1>\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	run(t, repo, "git", "add", ".")
	run(t, repo, "git", "commit", "-m", "final")
	run(t, repo, "git", "checkout", "main")

	commit, err := MergeBranch(t.Context(), repo, "argora/run-1/final", "argora: submit run-1")
	if err != nil {
		t.Fatal(err)
	}
	if commit == "" {
		t.Fatalf("missing merge commit")
	}
	if _, err := os.Stat(filepath.Join(repo, "index.html")); err != nil {
		t.Fatalf("expected merged file: %v", err)
	}
	out := gitOutput(t, repo, "log", "--oneline", "-1")
	if !strings.Contains(out, "argora: submit run-1") {
		t.Fatalf("missing merge commit message:\n%s", out)
	}
}

func TestMergeBranchRejectsDirtyWorktree(t *testing.T) {
	repo := makeRealRepo(t)
	if err := CreateOrResetBranch(t.Context(), repo, "argora/run-1/final"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "dirty.txt"), []byte("dirty\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := MergeBranch(t.Context(), repo, "argora/run-1/final", "argora: submit run-1"); err == nil || !strings.Contains(err.Error(), "not clean") {
		t.Fatalf("expected dirty worktree error, got %v", err)
	}
}

func TestMergeBranchReturnsConflictAndAborts(t *testing.T) {
	repo := makeRealRepo(t)
	if err := os.WriteFile(filepath.Join(repo, "shared.txt"), []byte("base\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	run(t, repo, "git", "add", ".")
	run(t, repo, "git", "commit", "-m", "base shared")
	run(t, repo, "git", "checkout", "-b", "argora/run-1/final")
	if err := os.WriteFile(filepath.Join(repo, "shared.txt"), []byte("final\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	run(t, repo, "git", "add", ".")
	run(t, repo, "git", "commit", "-m", "final shared")
	run(t, repo, "git", "checkout", "main")
	if err := os.WriteFile(filepath.Join(repo, "shared.txt"), []byte("main\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	run(t, repo, "git", "add", ".")
	run(t, repo, "git", "commit", "-m", "main shared")

	if _, err := MergeBranch(t.Context(), repo, "argora/run-1/final", "argora: submit run-1"); err == nil || !strings.Contains(err.Error(), "merge") {
		t.Fatalf("expected merge conflict error, got %v", err)
	}
	status := gitOutput(t, repo, "status", "--porcelain")
	if strings.TrimSpace(status) != "" {
		t.Fatalf("merge should be aborted cleanly, status:\n%s", status)
	}
	head := gitOutput(t, repo, "log", "--oneline", "-1")
	if !strings.Contains(head, "main shared") {
		t.Fatalf("HEAD moved unexpectedly:\n%s", head)
	}
}

func TestWorktreeCleanAllowsUntrackedArgoraProjectFile(t *testing.T) {
	repo := makeRealRepo(t)
	if err := os.WriteFile(filepath.Join(repo, ".argora.json"), []byte("{}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	clean, err := WorktreeClean(t.Context(), repo)
	if err != nil {
		t.Fatal(err)
	}
	if !clean {
		t.Fatalf("untracked .argora.json should not block submit")
	}
}

func TestCommitAllCommitsWorktreeChanges(t *testing.T) {
	repo := makeRealRepo(t)
	worktreePath := filepath.Join(t.TempDir(), "task-worktree")
	branch := BranchName("argora", "run-1", "task-001")
	if err := EnsureWorktree(t.Context(), repo, worktreePath, branch); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(worktreePath, "new.txt"), []byte("new\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	committed, err := CommitAll(t.Context(), worktreePath, "argora: complete task-001")
	if err != nil {
		t.Fatal(err)
	}
	if !committed {
		t.Fatalf("expected commit")
	}
	files, err := BranchChangedFiles(t.Context(), repo, branch)
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != 1 || files[0] != "new.txt" {
		t.Fatalf("changed files = %#v", files)
	}
}

func TestCommitAllSkipsEmptyCommit(t *testing.T) {
	repo := makeRealRepo(t)
	worktreePath := filepath.Join(t.TempDir(), "task-worktree")
	branch := BranchName("argora", "run-1", "task-001")
	if err := EnsureWorktree(t.Context(), repo, worktreePath, branch); err != nil {
		t.Fatal(err)
	}
	committed, err := CommitAll(t.Context(), worktreePath, "argora: complete task-001")
	if err != nil {
		t.Fatal(err)
	}
	if committed {
		t.Fatalf("empty worktree should not create commit")
	}
	files, err := BranchChangedFiles(t.Context(), repo, branch)
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != 0 {
		t.Fatalf("changed files = %#v", files)
	}
}

func makeRealRepo(t *testing.T) string {
	t.Helper()
	repo := t.TempDir()
	run(t, repo, "git", "init", "--initial-branch=main")
	run(t, repo, "git", "config", "user.email", "test@example.com")
	run(t, repo, "git", "config", "user.name", "Test User")
	if err := os.WriteFile(filepath.Join(repo, "file.txt"), []byte("initial\n"), 0o644); err != nil {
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
