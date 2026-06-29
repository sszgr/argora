package artifacts

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	argoragit "argora/internal/git"
	runpkg "argora/internal/run"
	"argora/internal/trace"
)

const (
	RunRoot  = "run"
	RepoRoot = "repo"
)

type Service struct {
	RepoPath     string
	ProjectID    string
	WorktreesDir string
}

func (s Service) ResolveRoot(record runpkg.Record, rootSpec string) (string, error) {
	rootSpec = strings.TrimSpace(rootSpec)
	if rootSpec == "" {
		return "", fmt.Errorf("root is required")
	}
	switch {
	case rootSpec == RunRoot:
		return record.Path, nil
	case rootSpec == RepoRoot:
		return s.RepoPath, nil
	case strings.HasPrefix(rootSpec, "task-worktree:"):
		taskID := strings.TrimSpace(strings.TrimPrefix(rootSpec, "task-worktree:"))
		if !ValidArtifactID(taskID) {
			return "", fmt.Errorf("invalid task id")
		}
		return argoragit.WorktreePath(s.WorktreesDir, s.ProjectID, record.ID, taskID), nil
	default:
		return "", fmt.Errorf("unknown root %q", rootSpec)
	}
}

func (s Service) AgentLogsDir(record runpkg.Record) string {
	return trace.AgentLogsPath(record.Path)
}

func (s Service) AgentLogPath(record runpkg.Record, logID string) (string, error) {
	if !ValidArtifactID(logID) {
		return "", fmt.Errorf("invalid log id")
	}
	return filepath.Join(s.AgentLogsDir(record), logID+".json"), nil
}

func SafeResolve(root, relPath string) (string, string, error) {
	if strings.TrimSpace(root) == "" {
		return "", "", fmt.Errorf("root is empty")
	}
	if filepath.IsAbs(relPath) {
		return "", "", fmt.Errorf("path must be relative")
	}
	relPath = filepath.Clean(filepath.FromSlash(relPath))
	if relPath == "." {
		relPath = ""
	}
	if relPath == ".." || strings.HasPrefix(relPath, ".."+string(filepath.Separator)) {
		return "", "", fmt.Errorf("path escapes root")
	}
	rootAbs, err := filepath.Abs(root)
	if err != nil {
		return "", "", err
	}
	target := filepath.Join(rootAbs, relPath)
	targetAbs, err := filepath.Abs(target)
	if err != nil {
		return "", "", err
	}
	if !IsWithinRoot(rootAbs, targetAbs) {
		return "", "", fmt.Errorf("path escapes root")
	}
	rootEval, rootEvalErr := filepath.EvalSymlinks(rootAbs)
	targetEval, targetEvalErr := filepath.EvalSymlinks(targetAbs)
	if rootEvalErr == nil && targetEvalErr == nil && !IsWithinRoot(rootEval, targetEval) {
		return "", "", fmt.Errorf("path escapes root")
	}
	cleanRel := filepath.ToSlash(relPath)
	if cleanRel == "" {
		cleanRel = "."
	}
	return targetAbs, cleanRel, nil
}

func IsWithinRoot(root, target string) bool {
	root = filepath.Clean(root)
	target = filepath.Clean(target)
	if strings.EqualFold(root, target) {
		return true
	}
	rel, err := filepath.Rel(root, target)
	if err != nil {
		return false
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

func ValidArtifactID(value string) bool {
	value = strings.TrimSpace(value)
	return value != "" && !strings.ContainsAny(value, `/\`) && !strings.Contains(value, "..")
}

func ReadText(path string, maxBytes int64) ([]byte, os.FileInfo, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, nil, err
	}
	if info.IsDir() {
		return nil, info, fmt.Errorf("path is a directory")
	}
	if maxBytes > 0 && info.Size() > maxBytes {
		return nil, info, fmt.Errorf("file is too large")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, info, err
	}
	return data, info, nil
}

func ReadJSON(path string, dst any, maxBytes int64) error {
	data, _, err := ReadText(path, maxBytes)
	if err != nil {
		return err
	}
	return json.Unmarshal(data, dst)
}

func WriteJSON(path string, value any) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	return os.WriteFile(path, data, 0o644)
}

func ReadNDJSON(path string, maxLineBytes int) ([]json.RawMessage, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	scanner := bufio.NewScanner(file)
	if maxLineBytes > 0 {
		scanner.Buffer(make([]byte, 0, 64*1024), maxLineBytes)
	}
	var out []json.RawMessage
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		var raw json.RawMessage
		if err := json.Unmarshal([]byte(line), &raw); err != nil {
			return nil, err
		}
		out = append(out, raw)
	}
	if err := scanner.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

func AppendNDJSON(path string, value any) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	data, err := json.Marshal(value)
	if err != nil {
		return err
	}
	data = append(data, '\n')
	file, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	defer file.Close()
	_, err = file.Write(data)
	return err
}
