package web

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"unicode/utf8"

	"argora/internal/artifacts"
	runpkg "argora/internal/run"
	"argora/internal/runintegration"
	"argora/internal/trace"
)

const maxFileContentBytes = 1024 * 1024

var skippedTreeDirs = map[string]bool{
	".git":         true,
	"node_modules": true,
	".cache":       true,
	"dist":         true,
	"build":        true,
	"target":       true,
	"vendor":       true,
}

type TreeEntry struct {
	Path  string `json:"path"`
	Name  string `json:"name"`
	Size  int64  `json:"size"`
	IsDir bool   `json:"is_dir"`
}

type AgentLogItem struct {
	ID            string `json:"id"`
	Role          string `json:"role,omitempty"`
	TaskID        string `json:"task_id,omitempty"`
	Adapter       string `json:"adapter,omitempty"`
	Status        string `json:"status,omitempty"`
	DurationMS    int64  `json:"duration_ms,omitempty"`
	OutputPath    string `json:"output_path,omitempty"`
	StdoutLogPath string `json:"stdout_log_path,omitempty"`
	StderrLogPath string `json:"stderr_log_path,omitempty"`
	ExitCode      int    `json:"exit_code,omitempty"`
	FailureKind   string `json:"failure_kind,omitempty"`
	ErrorSummary  string `json:"error_summary,omitempty"`
	Path          string `json:"path"`
	Invalid       bool   `json:"invalid,omitempty"`
	Error         string `json:"error,omitempty"`
}

type AgentLogSummary struct {
	Latest      AgentLogItem            `json:"latest,omitempty"`
	FailedCount int                     `json:"failed_count"`
	ByTask      map[string]AgentLogItem `json:"by_task"`
}

func (s *Server) handleRunFiles(w http.ResponseWriter, r *http.Request, record runpkg.Record, parts []string) {
	if r.Method != http.MethodGet {
		methodNotAllowed(w)
		return
	}
	if len(parts) != 1 {
		writeErrorMessage(w, http.StatusNotFound, "not found")
		return
	}
	switch parts[0] {
	case "tree":
		s.handleFileTree(w, r, record)
	case "content":
		s.handleFileContent(w, r, record)
	default:
		writeErrorMessage(w, http.StatusNotFound, "not found")
	}
}

func (s *Server) handleFileTree(w http.ResponseWriter, r *http.Request, record runpkg.Record) {
	rootSpec := strings.TrimSpace(r.URL.Query().Get("root"))
	relPath := strings.TrimSpace(r.URL.Query().Get("path"))
	root, err := s.resolveFileRoot(record, rootSpec)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	target, cleanRel, err := artifacts.SafeResolve(root, relPath)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	info, err := os.Stat(target)
	if err != nil {
		writeError(w, http.StatusNotFound, err)
		return
	}
	if !info.IsDir() {
		writeErrorMessage(w, http.StatusBadRequest, "path is not a directory")
		return
	}
	entries, err := os.ReadDir(target)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	out := make([]TreeEntry, 0, len(entries))
	skipped := 0
	for _, entry := range entries {
		name := entry.Name()
		if shouldSkipTreeEntry(name, entry.IsDir()) {
			skipped++
			continue
		}
		info, err := entry.Info()
		if err != nil {
			continue
		}
		path := filepath.ToSlash(filepath.Join(cleanRel, name))
		if cleanRel == "." || cleanRel == "" {
			path = filepath.ToSlash(name)
		}
		out = append(out, TreeEntry{Path: path, Name: name, Size: info.Size(), IsDir: entry.IsDir()})
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].IsDir != out[j].IsDir {
			return out[i].IsDir
		}
		return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name)
	})
	writeJSON(w, http.StatusOK, map[string]any{"root": rootSpec, "root_path": root, "path": cleanRel, "skipped": skipped, "entries": out})
}

func (s *Server) handleFileContent(w http.ResponseWriter, r *http.Request, record runpkg.Record) {
	rootSpec := strings.TrimSpace(r.URL.Query().Get("root"))
	relPath := strings.TrimSpace(r.URL.Query().Get("path"))
	root, err := s.resolveFileRoot(record, rootSpec)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	target, cleanRel, err := artifacts.SafeResolve(root, relPath)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	info, err := os.Stat(target)
	if err != nil {
		writeError(w, http.StatusNotFound, err)
		return
	}
	if info.IsDir() {
		writeErrorMessage(w, http.StatusBadRequest, "path is a directory")
		return
	}
	if info.Size() > maxFileContentBytes {
		writeErrorMessage(w, http.StatusRequestEntityTooLarge, "file is larger than 1MB")
		return
	}
	data, err := os.ReadFile(target)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	if isBinary(data) {
		writeErrorMessage(w, http.StatusUnsupportedMediaType, "file appears to be binary")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"root":    rootSpec,
		"path":    cleanRel,
		"size":    info.Size(),
		"content": string(data),
	})
}

func (s *Server) artifacts() artifacts.Service {
	return artifacts.Service{
		RepoPath:     s.opts.Project.RepoPath,
		ProjectID:    s.opts.Project.ID,
		WorktreesDir: s.opts.Paths.WorktreesDir,
	}
}

func (s *Server) resolveFileRoot(record runpkg.Record, rootSpec string) (string, error) {
	if strings.TrimSpace(rootSpec) == "integration" {
		state, err := runintegration.Load(record.Path)
		if err != nil || strings.TrimSpace(state.Worktree) == "" {
			return "", fmt.Errorf("integration worktree is not available")
		}
		return state.Worktree, nil
	}
	if strings.TrimSpace(rootSpec) == "final" {
		summary := integrationSummary(filepath.Join(record.Path, "integration-report.md"))
		if strings.TrimSpace(summary.FinalWorktree) == "" {
			return "", fmt.Errorf("final worktree is not available")
		}
		return summary.FinalWorktree, nil
	}
	return s.artifacts().ResolveRoot(record, rootSpec)
}

func shouldSkipTreeEntry(name string, isDir bool) bool {
	if name == ".git" {
		return true
	}
	return skippedTreeDirs[name]
}

func isBinary(data []byte) bool {
	if len(data) == 0 {
		return false
	}
	if !utf8.Valid(data) {
		return true
	}
	for _, b := range data {
		if b == 0 {
			return true
		}
	}
	return false
}

func (s *Server) handleAgentLogs(w http.ResponseWriter, r *http.Request, record runpkg.Record, parts []string) {
	if r.Method != http.MethodGet {
		methodNotAllowed(w)
		return
	}
	if len(parts) == 0 {
		s.handleAgentLogList(w, r, record)
		return
	}
	if len(parts) == 1 {
		s.handleAgentLogDetail(w, record, parts[0])
		return
	}
	writeErrorMessage(w, http.StatusNotFound, "not found")
}

func (s *Server) handleAgentLogList(w http.ResponseWriter, r *http.Request, record runpkg.Record) {
	dir := s.artifacts().AgentLogsDir(record)
	matches, err := filepath.Glob(filepath.Join(dir, "*.json"))
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	sort.Strings(matches)
	items := make([]AgentLogItem, 0, len(matches))
	invalid := 0
	taskID := strings.TrimSpace(r.URL.Query().Get("task_id"))
	role := strings.TrimSpace(r.URL.Query().Get("role"))
	status := strings.TrimSpace(r.URL.Query().Get("status"))
	for _, path := range matches {
		item, err := readAgentLogItem(path)
		if err != nil {
			invalid++
			items = append(items, AgentLogItem{ID: strings.TrimSuffix(filepath.Base(path), ".json"), Path: path, Invalid: true, Error: err.Error()})
			continue
		}
		if taskID != "" && item.TaskID != taskID {
			continue
		}
		if role != "" && item.Role != role {
			continue
		}
		if status != "" && item.Status != status {
			continue
		}
		items = append(items, item)
	}
	page := paginate(len(items), boundedQueryLimit(r, defaultPageLimit, 500), r.URL.Query().Get("cursor"), r.URL.Query().Get("direction"))
	paged := items[page.Start:page.End]
	writeJSON(w, http.StatusOK, map[string]any{
		"logs":        paged,
		"invalid":     invalid,
		"path":        dir,
		"summary":     summarizeAgentLogs(items),
		"count":       page.Count,
		"total":       page.Total,
		"has_more":    page.HasMore,
		"next_cursor": page.NextCursor,
	})
}

func summarizeAgentLogs(items []AgentLogItem) AgentLogSummary {
	summary := AgentLogSummary{ByTask: map[string]AgentLogItem{}}
	for _, item := range items {
		if item.Invalid || item.Status == "fail" || item.Status == "failed" {
			summary.FailedCount++
		}
		if item.TaskID != "" {
			summary.ByTask[item.TaskID] = item
		}
		if !item.Invalid {
			summary.Latest = item
		}
	}
	return summary
}

func (s *Server) handleAgentLogDetail(w http.ResponseWriter, record runpkg.Record, logID string) {
	path, err := s.artifacts().AgentLogPath(record, logID)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	data, err := os.ReadFile(path)
	if err != nil {
		writeError(w, http.StatusNotFound, err)
		return
	}
	var invocation trace.Invocation
	if err := json.Unmarshal(data, &invocation); err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	response := map[string]any{"log": invocation, "path": path}
	if strings.TrimSpace(invocation.OutputPath) != "" {
		if info, err := os.Stat(invocation.OutputPath); err == nil && !info.IsDir() {
			response["output_artifact"] = map[string]any{"path": invocation.OutputPath, "size": info.Size()}
		}
	}
	writeJSON(w, http.StatusOK, response)
}

func readAgentLogItem(path string) (AgentLogItem, error) {
	data, _, err := artifacts.ReadText(path, maxFileContentBytes)
	if err != nil {
		return AgentLogItem{}, err
	}
	var invocation trace.Invocation
	if err := json.Unmarshal(data, &invocation); err != nil {
		return AgentLogItem{}, err
	}
	id := invocation.ID
	if id == "" {
		id = strings.TrimSuffix(filepath.Base(path), ".json")
	}
	return AgentLogItem{
		ID:            id,
		Role:          invocation.Role,
		TaskID:        invocation.TaskID,
		Adapter:       invocation.Adapter,
		Status:        invocation.Status,
		DurationMS:    invocation.DurationMS,
		OutputPath:    invocation.OutputPath,
		StdoutLogPath: invocation.StdoutLogPath,
		StderrLogPath: invocation.StderrLogPath,
		ExitCode:      invocation.ExitCode,
		FailureKind:   invocation.FailureKind,
		ErrorSummary:  invocation.ErrorSummary,
		Path:          path,
	}, nil
}
