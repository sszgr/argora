package git

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

func BranchName(prefix, runID, taskID string) string {
	prefix = strings.Trim(prefix, "/")
	if prefix == "" {
		prefix = "argora"
	}
	return fmt.Sprintf("%s/%s/%s", prefix, runID, taskID)
}

func FinalBranchName(prefix, runID string) string {
	prefix = strings.Trim(prefix, "/")
	if prefix == "" {
		prefix = "argora"
	}
	return fmt.Sprintf("%s/%s/final", prefix, runID)
}

func IntegrationBranchName(prefix, runID string) string {
	prefix = strings.Trim(prefix, "/")
	if prefix == "" {
		prefix = "argora"
	}
	return fmt.Sprintf("%s/%s/integration", prefix, runID)
}

func WorktreePath(worktreesDir, projectID, runID, taskID string) string {
	return filepath.Join(worktreesDir, projectID, runID, taskID)
}

func FinalWorktreePath(worktreesDir, projectID, runID string) string {
	return filepath.Join(worktreesDir, projectID, runID, "final")
}

func IntegrationWorktreePath(worktreesDir, projectID, runID string) string {
	return filepath.Join(worktreesDir, projectID, runID, "integration")
}

func BranchExists(ctx context.Context, repoRoot, branch string) (bool, error) {
	if strings.TrimSpace(branch) == "" {
		return false, fmt.Errorf("branch is empty")
	}
	cmd := exec.CommandContext(ctx, "git", "rev-parse", "--verify", "--quiet", "refs/heads/"+branch)
	cmd.Dir = repoRoot
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) && exitErr.ExitCode() == 1 {
			return false, nil
		}
		if errors.As(err, &exitErr) && exitErr.ExitCode() == 128 {
			return false, fmt.Errorf("git branch check failed: %s", strings.TrimSpace(stderr.String()))
		}
		return false, fmt.Errorf("git branch check failed: %w: %s", err, stderr.String())
	}
	return true, nil
}

func HasHeadCommit(ctx context.Context, repoRoot string) (bool, error) {
	cmd := exec.CommandContext(ctx, "git", "rev-parse", "--verify", "--quiet", "HEAD")
	cmd.Dir = repoRoot
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) && exitErr.ExitCode() == 1 {
			return false, nil
		}
		// Exit code 128 includes dubious ownership, missing HEAD, etc.
		if errors.As(err, &exitErr) && exitErr.ExitCode() == 128 {
			return false, fmt.Errorf("git HEAD check failed: %s", strings.TrimSpace(stderr.String()))
		}
		return false, fmt.Errorf("git HEAD check failed: %w: %s", err, stderr.String())
	}
	return true, nil
}

func RequireHeadCommit(ctx context.Context, repoRoot string) error {
	ok, err := HasHeadCommit(ctx, repoRoot)
	if err != nil {
		return err
	}
	if !ok {
		return fmt.Errorf("repository has no commits; create an initial commit before running Argora tasks")
	}
	return nil
}

func CreateOrResetBranch(ctx context.Context, repoRoot, branch string) error {
	if strings.TrimSpace(branch) == "" {
		return fmt.Errorf("branch is empty")
	}
	return runGit(ctx, repoRoot, "branch", "-f", branch, "HEAD")
}

func CreateOrResetBranchFromRef(ctx context.Context, repoRoot, branch, baseRef string) error {
	if strings.TrimSpace(branch) == "" {
		return fmt.Errorf("branch is empty")
	}
	if strings.TrimSpace(baseRef) == "" {
		baseRef = "HEAD"
	}
	return runGit(ctx, repoRoot, "branch", "-f", branch, baseRef)
}

func BranchChangedFiles(ctx context.Context, repoRoot, branch string) ([]string, error) {
	exists, err := BranchExists(ctx, repoRoot, branch)
	if err != nil {
		return nil, err
	}
	if !exists {
		return nil, fmt.Errorf("branch %q does not exist", branch)
	}
	out, err := outputGit(ctx, repoRoot, "diff", "--name-only", "HEAD.."+branch, "--")
	if err != nil {
		return nil, err
	}
	var files []string
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		if line != "" {
			files = append(files, filepath.ToSlash(line))
		}
	}
	return files, nil
}

func BranchDiff(ctx context.Context, repoRoot, branch string) (string, error) {
	exists, err := BranchExists(ctx, repoRoot, branch)
	if err != nil {
		return "", err
	}
	if !exists {
		return "", fmt.Errorf("branch %q does not exist", branch)
	}
	return outputGit(ctx, repoRoot, "diff", "HEAD.."+branch, "--")
}

func EnsureWorktree(ctx context.Context, repoRoot, worktreePath, branch string) error {
	return EnsureWorktreeFromRef(ctx, repoRoot, worktreePath, branch, "HEAD")
}

func EnsureWorktreeFromRef(ctx context.Context, repoRoot, worktreePath, branch, baseRef string) error {
	if err := os.MkdirAll(filepath.Dir(worktreePath), 0o755); err != nil {
		return fmt.Errorf("create worktree parent: %w", err)
	}
	if _, err := os.Stat(worktreePath); err == nil {
		currentBranch, branchErr := outputGit(ctx, worktreePath, "branch", "--show-current")
		if branchErr != nil {
			return fmt.Errorf("inspect existing worktree %s: %w", worktreePath, branchErr)
		}
		if strings.TrimSpace(currentBranch) != branch {
			return fmt.Errorf("worktree path already exists on branch %q, expected %q: %s", strings.TrimSpace(currentBranch), branch, worktreePath)
		}
		return nil
	} else if !os.IsNotExist(err) {
		return fmt.Errorf("stat worktree path: %w", err)
	}
	if strings.TrimSpace(baseRef) == "" {
		baseRef = "HEAD"
	}
	exists, err := BranchExists(ctx, repoRoot, branch)
	if err != nil {
		return err
	}
	if !exists {
		if err := runGit(ctx, repoRoot, "branch", branch, baseRef); err != nil {
			return err
		}
	}
	if err := runGit(ctx, repoRoot, "worktree", "add", worktreePath, branch); err != nil {
		return err
	}
	return nil
}

func ResetWorktreeFromRef(ctx context.Context, repoRoot, worktreePath, branch, baseRef string) error {
	if strings.TrimSpace(baseRef) == "" {
		baseRef = "HEAD"
	}
	if err := RemoveWorktree(ctx, repoRoot, worktreePath); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(worktreePath), 0o755); err != nil {
		return fmt.Errorf("create worktree parent: %w", err)
	}
	if err := CreateOrResetBranchFromRef(ctx, repoRoot, branch, baseRef); err != nil {
		return err
	}
	return runGit(ctx, repoRoot, "worktree", "add", worktreePath, branch)
}

func RemoveWorktree(ctx context.Context, repoRoot, worktreePath string) error {
	if _, err := os.Stat(worktreePath); os.IsNotExist(err) {
		return nil
	} else if err != nil {
		return fmt.Errorf("stat worktree path: %w", err)
	}
	if err := runGit(ctx, repoRoot, "worktree", "remove", "--force", worktreePath); err != nil {
		return err
	}
	return nil
}

func CommitAll(ctx context.Context, worktreePath, message string) (bool, error) {
	if strings.TrimSpace(message) == "" {
		return false, fmt.Errorf("commit message is empty")
	}
	if err := runGit(ctx, worktreePath, "add", "-A"); err != nil {
		return false, err
	}
	hasChanges, err := hasStagedChanges(ctx, worktreePath)
	if err != nil {
		return false, err
	}
	if !hasChanges {
		return false, nil
	}
	if err := runGit(ctx, worktreePath, "commit", "-m", message); err != nil {
		return false, err
	}
	return true, nil
}

func HeadCommit(ctx context.Context, worktreePath string) (string, error) {
	out, err := outputGit(ctx, worktreePath, "rev-parse", "HEAD")
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(out), nil
}

func RefCommit(ctx context.Context, repoRoot, ref string) (string, error) {
	if strings.TrimSpace(ref) == "" {
		return "", fmt.Errorf("ref is empty")
	}
	out, err := outputGit(ctx, repoRoot, "rev-parse", ref)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(out), nil
}

func ArchiveZIP(ctx context.Context, repoRoot, commit, prefix string, dst io.Writer) error {
	if strings.TrimSpace(commit) == "" {
		return fmt.Errorf("commit is empty")
	}
	if strings.TrimSpace(prefix) == "" {
		return fmt.Errorf("archive prefix is empty")
	}
	if !strings.HasSuffix(prefix, "/") {
		prefix += "/"
	}
	cmd := exec.CommandContext(ctx, "git", "archive", "--format=zip", "--prefix="+prefix, commit)
	cmd.Dir = repoRoot
	cmd.Stdout = dst
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("git archive failed: %w: %s", err, stderr.String())
	}
	return nil
}

type CommitSummary struct {
	SHA     string `json:"sha"`
	Subject string `json:"subject"`
}

type CommitGraphRow struct {
	Graph   string   `json:"graph"`
	SHA     string   `json:"sha"`
	Parents []string `json:"parents,omitempty"`
	Subject string   `json:"subject"`
	Refs    string   `json:"refs,omitempty"`
}

func CommitGraph(ctx context.Context, repoRoot string, refs []string, limit int) ([]CommitGraphRow, error) {
	cleanRefs := []string{}
	seen := map[string]bool{}
	for _, ref := range refs {
		ref = strings.TrimSpace(ref)
		if ref == "" || seen[ref] {
			continue
		}
		seen[ref] = true
		cleanRefs = append(cleanRefs, ref)
	}
	if len(cleanRefs) == 0 {
		return []CommitGraphRow{}, nil
	}
	if limit <= 0 {
		limit = 80
	}
	args := []string{
		"log",
		"--graph",
		"--date-order",
		"--decorate=short",
		"--max-count=" + fmt.Sprintf("%d", limit),
		"--pretty=format:ARGORA:%H%x1f%P%x1f%s%x1f%D",
	}
	args = append(args, cleanRefs...)
	out, err := outputGit(ctx, repoRoot, args...)
	if err != nil {
		return nil, err
	}
	rows := []CommitGraphRow{}
	for _, line := range strings.Split(out, "\n") {
		idx := strings.Index(line, "ARGORA:")
		if idx < 0 {
			continue
		}
		graph := strings.TrimRight(line[:idx], " ")
		fields := strings.Split(line[idx+len("ARGORA:"):], "\x1f")
		if len(fields) < 3 || strings.TrimSpace(fields[0]) == "" {
			continue
		}
		row := CommitGraphRow{
			Graph:   graph,
			SHA:     strings.TrimSpace(fields[0]),
			Subject: strings.TrimSpace(fields[2]),
		}
		for _, parent := range strings.Fields(fields[1]) {
			if parent = strings.TrimSpace(parent); parent != "" {
				row.Parents = append(row.Parents, parent)
			}
		}
		if len(fields) >= 4 {
			row.Refs = strings.TrimSpace(fields[3])
		}
		rows = append(rows, row)
	}
	return rows, nil
}

func RecentCommits(ctx context.Context, repoRoot, ref string, limit int) ([]CommitSummary, error) {
	if strings.TrimSpace(ref) == "" {
		return nil, fmt.Errorf("ref is empty")
	}
	if limit <= 0 {
		limit = 5
	}
	out, err := outputGit(ctx, repoRoot, "log", "-n", fmt.Sprintf("%d", limit), "--format=%H%x09%s", ref)
	if err != nil {
		return nil, err
	}
	commits := []CommitSummary{}
	for _, line := range strings.Split(out, "\n") {
		parts := strings.SplitN(strings.TrimSpace(line), "\t", 2)
		if len(parts) == 0 || parts[0] == "" {
			continue
		}
		item := CommitSummary{SHA: parts[0]}
		if len(parts) == 2 {
			item.Subject = parts[1]
		}
		commits = append(commits, item)
	}
	return commits, nil
}

func CurrentBranch(ctx context.Context, repoRoot string) (string, error) {
	out, err := outputGit(ctx, repoRoot, "branch", "--show-current")
	if err != nil {
		return "", err
	}
	branch := strings.TrimSpace(out)
	if branch == "" {
		return "", fmt.Errorf("current branch is detached")
	}
	return branch, nil
}

func MergeBranch(ctx context.Context, repoRoot, branch, message string) (string, error) {
	if strings.TrimSpace(branch) == "" {
		return "", fmt.Errorf("branch is empty")
	}
	if strings.TrimSpace(message) == "" {
		return "", fmt.Errorf("merge message is empty")
	}
	exists, err := BranchExists(ctx, repoRoot, branch)
	if err != nil {
		return "", err
	}
	if !exists {
		return "", fmt.Errorf("branch %q does not exist", branch)
	}
	clean, err := WorktreeClean(ctx, repoRoot)
	if err != nil {
		return "", err
	}
	if !clean {
		return "", fmt.Errorf("worktree is not clean")
	}
	if err := runGit(ctx, repoRoot, "merge", "--no-ff", branch, "-m", message); err != nil {
		_ = runGit(ctx, repoRoot, "merge", "--abort")
		return "", err
	}
	return HeadCommit(ctx, repoRoot)
}

func WorktreeClean(ctx context.Context, repoRoot string) (bool, error) {
	out, err := outputGit(ctx, repoRoot, "status", "--porcelain", "--untracked-files=all")
	if err != nil {
		return false, err
	}
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimRight(line, "\r")
		if strings.TrimSpace(line) == "" {
			continue
		}
		if strings.TrimSpace(line) == "?? .argora.json" {
			continue
		}
		return false, nil
	}
	return true, nil
}

func ResetHard(ctx context.Context, worktreePath, ref string) error {
	if strings.TrimSpace(ref) == "" {
		return fmt.Errorf("reset ref is empty")
	}
	return runGit(ctx, worktreePath, "reset", "--hard", ref)
}

func CherryPickBranchCommits(ctx context.Context, worktreePath, branch string) ([]string, error) {
	applied, conflict, err := cherryPickBranchCommits(ctx, worktreePath, branch, "")
	if conflict != nil {
		_ = runGit(ctx, worktreePath, "cherry-pick", "--abort")
		return applied, fmt.Errorf("cherry-pick %s from %s failed: %w", conflict.Commit, conflict.Branch, conflict.Err)
	}
	return applied, err
}

func CherryPickTaskBranchCommits(ctx context.Context, worktreePath, branch, taskID string) ([]string, error) {
	if strings.TrimSpace(taskID) == "" {
		return nil, fmt.Errorf("task id is empty")
	}
	applied, conflict, err := CherryPickTaskBranchCommitsAllowConflict(ctx, worktreePath, branch, taskID)
	if conflict != nil {
		_ = runGit(ctx, worktreePath, "cherry-pick", "--abort")
		return applied, fmt.Errorf("cherry-pick %s from %s failed: %w", conflict.Commit, conflict.Branch, conflict.Err)
	}
	return applied, err
}

type CherryPickConflict struct {
	Branch string
	Commit string
	Err    error
}

func CherryPickTaskBranchCommitsAllowConflict(ctx context.Context, worktreePath, branch, taskID string) ([]string, *CherryPickConflict, error) {
	if strings.TrimSpace(taskID) == "" {
		return nil, nil, fmt.Errorf("task id is empty")
	}
	return cherryPickBranchCommits(ctx, worktreePath, branch, taskID)
}

func cherryPickBranchCommits(ctx context.Context, worktreePath, branch, taskID string) ([]string, *CherryPickConflict, error) {
	if strings.TrimSpace(branch) == "" {
		return nil, nil, fmt.Errorf("branch is empty")
	}
	base, err := outputGit(ctx, worktreePath, "merge-base", "HEAD", branch)
	if err != nil {
		return nil, nil, err
	}
	base = strings.TrimSpace(base)
	out, err := outputGit(ctx, worktreePath, "rev-list", "--reverse", base+".."+branch)
	if err != nil {
		return nil, nil, err
	}
	var candidates []string
	for _, line := range strings.Split(out, "\n") {
		sha := strings.TrimSpace(line)
		if sha != "" {
			candidates = append(candidates, sha)
		}
	}
	var applied []string
	for _, sha := range candidates {
		if strings.TrimSpace(taskID) != "" {
			message, err := outputGit(ctx, worktreePath, "show", "-s", "--format=%B", sha)
			if err != nil {
				return applied, nil, err
			}
			if !matchesTaskCommitMessage(message, taskID) {
				continue
			}
		}
		if err := runGit(ctx, worktreePath, "cherry-pick", sha); err != nil {
			if isEmptyCherryPick(err) {
				if skipErr := runGit(ctx, worktreePath, "cherry-pick", "--skip"); skipErr != nil {
					_ = runGit(ctx, worktreePath, "cherry-pick", "--abort")
					return applied, nil, fmt.Errorf("skip empty cherry-pick %s from %s failed: %w", sha, branch, skipErr)
				}
				continue
			}
			return applied, &CherryPickConflict{Branch: branch, Commit: sha, Err: err}, nil
		}
		applied = append(applied, sha)
	}
	return applied, nil, nil
}

func matchesTaskCommitMessage(message, taskID string) bool {
	return strings.Contains(message, "Argora-Task-ID: "+taskID) ||
		strings.Contains(message, "argora: complete "+taskID)
}

func isEmptyCherryPick(err error) bool {
	message := strings.ToLower(err.Error())
	return strings.Contains(message, "cherry-pick is now empty") ||
		strings.Contains(message, "previous cherry-pick is now empty") ||
		strings.Contains(message, "nothing to commit")
}

func ContinueCherryPick(ctx context.Context, worktreePath string) (string, error) {
	if err := runGit(ctx, worktreePath, "add", "-A"); err != nil {
		return "", err
	}
	if files, err := UnmergedFiles(ctx, worktreePath); err != nil {
		return "", err
	} else if len(files) > 0 {
		return "", fmt.Errorf("unmerged files remain: %s", strings.Join(files, ", "))
	}
	hasChanges, err := hasStagedChanges(ctx, worktreePath)
	if err != nil {
		return "", err
	}
	if !hasChanges {
		if err := runGit(ctx, worktreePath, "cherry-pick", "--skip"); err != nil {
			return "", err
		}
		return "", nil
	}
	if err := runGit(ctx, worktreePath, "cherry-pick", "--continue"); err != nil {
		return "", err
	}
	return HeadCommit(ctx, worktreePath)
}

func AbortCherryPick(ctx context.Context, worktreePath string) error {
	return runGit(ctx, worktreePath, "cherry-pick", "--abort")
}

func UnmergedFiles(ctx context.Context, worktreePath string) ([]string, error) {
	out, err := outputGit(ctx, worktreePath, "diff", "--name-only", "--diff-filter=U")
	if err != nil {
		return nil, err
	}
	var files []string
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		if line != "" {
			files = append(files, filepath.ToSlash(line))
		}
	}
	return files, nil
}

func ChangedFiles(ctx context.Context, worktreePath string) ([]string, error) {
	out, err := outputGit(ctx, worktreePath, "status", "--porcelain", "--untracked-files=all")
	if err != nil {
		return nil, err
	}
	var files []string
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimRight(line, "\r")
		if strings.TrimSpace(line) == "" {
			continue
		}
		if len(line) < 4 {
			continue
		}
		pathPart := strings.TrimSpace(line[3:])
		if strings.Contains(pathPart, " -> ") {
			parts := strings.Split(pathPart, " -> ")
			pathPart = parts[len(parts)-1]
		}
		files = append(files, filepath.ToSlash(pathPart))
	}
	return files, nil
}

func hasStagedChanges(ctx context.Context, worktreePath string) (bool, error) {
	cmd := exec.CommandContext(ctx, "git", "diff", "--cached", "--quiet", "--")
	cmd.Dir = worktreePath
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	err := cmd.Run()
	if err == nil {
		return false, nil
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) && exitErr.ExitCode() == 1 {
		return true, nil
	}
	return false, fmt.Errorf("git diff --cached --quiet failed: %w: %s", err, stderr.String())
}

func Diff(ctx context.Context, worktreePath string) (string, error) {
	tracked, err := outputGit(ctx, worktreePath, "diff", "--", ".")
	if err != nil {
		return "", err
	}
	untrackedFiles, err := untrackedFiles(ctx, worktreePath)
	if err != nil {
		return "", err
	}
	var b strings.Builder
	b.WriteString(tracked)
	for _, file := range untrackedFiles {
		content, err := os.ReadFile(filepath.Join(worktreePath, filepath.FromSlash(file)))
		if err != nil {
			return "", fmt.Errorf("read untracked file %q: %w", file, err)
		}
		fmt.Fprintf(&b, "diff --git a/%s b/%s\n", file, file)
		fmt.Fprintf(&b, "new file mode 100644\n")
		fmt.Fprintf(&b, "--- /dev/null\n")
		fmt.Fprintf(&b, "+++ b/%s\n", file)
		for _, line := range strings.Split(string(content), "\n") {
			if line == "" {
				continue
			}
			fmt.Fprintf(&b, "+%s\n", line)
		}
	}
	return b.String(), nil
}

func untrackedFiles(ctx context.Context, worktreePath string) ([]string, error) {
	out, err := outputGit(ctx, worktreePath, "ls-files", "--others", "--exclude-standard")
	if err != nil {
		return nil, err
	}
	var files []string
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		if line != "" {
			files = append(files, filepath.ToSlash(line))
		}
	}
	return files, nil
}

func runGit(ctx context.Context, dir string, args ...string) error {
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Dir = dir
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("git %s failed: %w: %s", strings.Join(args, " "), err, stderr.String())
	}
	return nil
}

func outputGit(ctx context.Context, dir string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Dir = dir
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("git %s failed: %w: %s", strings.Join(args, " "), err, stderr.String())
	}
	return string(out), nil
}
