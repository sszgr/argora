package web

import (
	"bufio"
	"context"
	"embed"
	"encoding/json"
	"fmt"
	"html/template"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"argora/internal/agents"
	"argora/internal/artifacts"
	"argora/internal/config"
	"argora/internal/decisionflow"
	"argora/internal/decisions"
	"argora/internal/design"
	argoragit "argora/internal/git"
	"argora/internal/guides"
	"argora/internal/ideas"
	"argora/internal/intake"
	"argora/internal/integrator"
	"argora/internal/language"
	"argora/internal/memory"
	"argora/internal/planner"
	prdpkg "argora/internal/prd"
	"argora/internal/proposals"
	"argora/internal/registry"
	"argora/internal/report"
	runpkg "argora/internal/run"
	"argora/internal/runintegration"
	"argora/internal/runner"
	"argora/internal/runsummary"
	"argora/internal/scheduler"
	"argora/internal/taskgraph"
	"argora/internal/tester"
	"argora/internal/trace"
	"argora/internal/workqueue"
)

//go:embed all:static
var staticFS embed.FS

type Options struct {
	Project           registry.Project
	Paths             config.Paths
	Config            config.Config
	ProjectMemoryPath string
	BranchPrefix      string
	Hosted            bool
}

type Server struct {
	opts           Options
	mux            *http.ServeMux
	jobs           *JobStore
	runMux         *RunLocks
	previews       *PreviewStore
	previewStartMu sync.Mutex
	configMu       sync.RWMutex
}

func NewServer(opts Options) *Server {
	hasConfig := strings.TrimSpace(opts.Config.DefaultAgent) != ""
	if strings.TrimSpace(opts.Config.DefaultAgent) == "" {
		opts.Config = config.Default()
	}
	if hasConfig {
		resolved, err := config.ResolveProjectPaths(opts.Config, opts.Project.RepoPath)
		if err == nil {
			resolved.ProjectsDir = opts.Paths.ProjectsDir
			opts.Paths = resolved
		}
	}
	s := &Server{opts: opts, mux: http.NewServeMux(), jobs: NewJobStore(filepath.Join(opts.ProjectMemoryPath, "jobs")), runMux: NewRunLocks(), previews: NewPreviewStore()}
	s.routes()
	return s
}

func (s *Server) Handler() http.Handler {
	if s.opts.Hosted {
		return s.hostedMode(s.mux)
	}
	return s.mux
}

func (s *Server) hostedMode(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && (r.URL.Path == "/api/v1/config/agents" || strings.HasPrefix(r.URL.Path, "/api/v1/config/agents/")) {
			writeErrorMessage(w, http.StatusForbidden, "agent command configuration is managed by Argora Cloud")
			return
		}
		if !strings.HasPrefix(r.URL.Path, "/api/") || strings.HasSuffix(r.URL.Path, "/stream") {
			next.ServeHTTP(w, r)
			return
		}
		if strings.Contains(r.URL.Path, "/exports/") {
			next.ServeHTTP(w, r)
			return
		}
		recorder := httptest.NewRecorder()
		next.ServeHTTP(recorder, r)
		for key, values := range recorder.Header() {
			for _, value := range values {
				w.Header().Add(key, value)
			}
		}
		var value any
		if strings.Contains(recorder.Header().Get("Content-Type"), "application/json") && json.Unmarshal(recorder.Body.Bytes(), &value) == nil {
			writeJSON(w, recorder.Code, sanitizeHostedValue(value))
			return
		}
		if strings.HasPrefix(recorder.Header().Get("Content-Type"), "text/") {
			w.WriteHeader(recorder.Code)
			_, _ = w.Write([]byte(sanitizeHostedString(recorder.Body.String())))
			return
		}
		w.WriteHeader(recorder.Code)
		_, _ = w.Write(recorder.Body.Bytes())
	})
}

func sanitizeHostedValue(value any) any {
	switch value := value.(type) {
	case map[string]any:
		out := make(map[string]any, len(value))
		for key, item := range value {
			switch key {
			case "paths", "argora_home", "project_memory", "worktrees_dir", "root_path", "repo_path", "memory_path", "events_path":
				continue
			}
			out[key] = sanitizeHostedValue(item)
		}
		return out
	case []any:
		out := make([]any, len(value))
		for i, item := range value {
			out[i] = sanitizeHostedValue(item)
		}
		return out
	case string:
		return sanitizeHostedString(value)
	default:
		return value
	}
}

func sanitizeHostedJSONValue(value any) any {
	data, err := json.Marshal(value)
	if err != nil {
		return value
	}
	var decoded any
	if err := json.Unmarshal(data, &decoded); err != nil {
		return value
	}
	return sanitizeHostedValue(decoded)
}

var (
	hostedUnixPathPattern    = regexp.MustCompile("(^|[\\s(\"'`=:\\[])(/(?:workspace|argora-home|tmp|root|var|home|mnt)(?:/[^\\s\"'`)\\],;]*)?)")
	hostedWindowsPathPattern = regexp.MustCompile("(^|[\\s(\"'`=\\[])([A-Za-z]:[\\\\/][^\\s\"'`)\\],;]*)")
)

func sanitizeHostedString(value string) string {
	value = hostedUnixPathPattern.ReplaceAllString(value, `${1}[redacted-path]`)
	return hostedWindowsPathPattern.ReplaceAllString(value, `${1}[redacted-path]`)
}

func (s *Server) routes() {
	s.mux.HandleFunc("/api/v1/capabilities", s.handleCapabilities)
	s.mux.HandleFunc("/api/v1/mission-control", s.handleMissionControl)
	s.mux.HandleFunc("/api/v1/project", s.handleProject)
	s.mux.HandleFunc("/api/v1/config", s.handleConfig)
	s.mux.HandleFunc("/api/v1/config/language", s.handleLanguageConfig)
	s.mux.HandleFunc("/api/v1/config/agents/", s.handleAgentCheck)
	s.mux.HandleFunc("/api/v1/config/agents", s.handleAgentConfig)
	s.mux.HandleFunc("/api/v1/context", s.handleContext)
	s.mux.HandleFunc("/api/v1/context/inspect", s.handleContextInspect)
	s.mux.HandleFunc("/api/v1/design/profiles", s.handleDesignProfiles)
	s.mux.HandleFunc("/api/v1/design/profiles/", s.handleDesignProfile)
	s.mux.HandleFunc("/api/v1/validation/commands/lint", s.handleValidationCommandLint)
	s.mux.HandleFunc("/api/v1/cleanup/preview", s.handleGlobalCleanupPreview)
	s.mux.HandleFunc("/api/v1/jobs", s.handleJobs)
	s.mux.HandleFunc("/api/v1/jobs/", s.handleJob)
	s.mux.HandleFunc("/api/v1/ideas", s.handleIdeas)
	s.mux.HandleFunc("/api/v1/ideas/", s.handleIdeaSubroute)
	s.mux.HandleFunc("/api/v1/memory", s.handleMemory)
	s.mux.HandleFunc("/api/v1/memory/", s.handleMemorySubroute)
	s.mux.HandleFunc("/api/v1/runs", s.handleRuns)
	s.mux.HandleFunc("/api/v1/runs/", s.handleRunSubroute)
	s.mux.HandleFunc("/", s.handleIndex)
}

func (s *Server) handleCapabilities(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		methodNotAllowed(w)
		return
	}
	cfg := s.currentConfig()
	smartAgents := []string{}
	if cfg.Agents.Codex.Enabled {
		smartAgents = append(smartAgents, "codex")
	}
	if cfg.Agents.Claude.Enabled {
		smartAgents = append(smartAgents, "claude")
	}
	workerAgents := append([]string{}, smartAgents...)
	if cfg.Agents.Custom.Enabled {
		workerAgents = append(workerAgents, "custom")
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"version": "v1",
		"features": []string{
			"durable_jobs",
			"run_runtime",
			"run_recover",
			"task_retry",
			"submit_readiness",
			"sse_sequence",
			"files_tree",
			"agent_logs",
			"prd_lifecycle",
			"worktree_health",
			"cleanup_preview",
			"validation_command_lint",
			"mission_control",
			"owner_next_action",
			"run_evidence",
			"work_alias",
			"design_artifacts",
		},
		"agents": map[string]any{
			"smart":       smartAgents,
			"worker":      workerAgents,
			"custom_role": "worker_only",
		},
	})
}

func (s *Server) handleDesignProfiles(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		methodNotAllowed(w)
		return
	}
	items, err := design.List(s.opts.ProjectMemoryPath)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":       true,
		"profiles": items,
	})
}

func (s *Server) handleDesignProfile(w http.ResponseWriter, r *http.Request) {
	id := strings.Trim(strings.TrimPrefix(r.URL.Path, "/api/v1/design/profiles/"), "/")
	if id == "" {
		http.NotFound(w, r)
		return
	}
	parts := strings.Split(id, "/")
	switch {
	case r.Method == http.MethodGet && len(parts) == 1:
		profile, content, err := design.Show(s.opts.ProjectMemoryPath, parts[0])
		if err != nil {
			writeError(w, http.StatusNotFound, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":      true,
			"profile": profile,
			"content": content,
		})
	case r.Method == http.MethodGet && len(parts) == 2 && parts[1] == "preview":
		content, err := design.Preview(s.opts.ProjectMemoryPath, parts[0])
		if err != nil {
			writeError(w, http.StatusNotFound, err)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(content))
	default:
		if r.Method != http.MethodGet {
			methodNotAllowed(w)
			return
		}
		http.NotFound(w, r)
	}
}

func (s *Server) handleValidationCommandLint(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		methodNotAllowed(w)
		return
	}
	var body struct {
		Command  string   `json:"command"`
		Commands []string `json:"commands"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeErrorMessage(w, http.StatusBadRequest, "invalid JSON request body")
		return
	}
	commands := append([]string(nil), body.Commands...)
	if strings.TrimSpace(body.Command) != "" {
		commands = append(commands, body.Command)
	}
	if len(commands) == 0 {
		writeErrorMessage(w, http.StatusBadRequest, "command or commands is required")
		return
	}
	results := taskgraph.LintValidationCommands(commands)
	ok := true
	for _, result := range results {
		if !result.OK {
			ok = false
			break
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":       true,
		"valid":    ok,
		"results":  results,
		"commands": len(results),
	})
}

func (s *Server) handleIndex(w http.ResponseWriter, r *http.Request) {
	if strings.HasPrefix(r.URL.Path, "/api/") {
		http.NotFound(w, r)
		return
	}

	dist, err := fs.Sub(staticFS, "static")
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	requestPath := strings.TrimPrefix(r.URL.Path, "/")
	if requestPath == "" || requestPath == "index.html" {
		requestPath = "index.html"
	}

	// Try serving the exact file from embedded static/
	data, err := fs.ReadFile(dist, requestPath)
	if err == nil {
		w.Header().Set("Content-Type", contentType(requestPath))
		_, _ = w.Write(data)
		return
	}

	// SPA fallback: serve index.html for any unknown path (React handles routing)
	indexData, indexErr := fs.ReadFile(dist, "index.html")
	if indexErr == nil {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write(indexData)
		return
	}

	// Final fallback
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_ = dashboardTemplate.Execute(w, nil)
}

func contentType(path string) string {
	if strings.HasSuffix(path, ".js") {
		return "application/javascript"
	}
	if strings.HasSuffix(path, ".css") {
		return "text/css; charset=utf-8"
	}
	if strings.HasSuffix(path, ".html") {
		return "text/html; charset=utf-8"
	}
	if strings.HasSuffix(path, ".svg") {
		return "image/svg+xml"
	}
	if strings.HasSuffix(path, ".json") {
		return "application/json; charset=utf-8"
	}
	return "text/html; charset=utf-8"
}

func (s *Server) handleProject(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		methodNotAllowed(w)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"hosted": s.opts.Hosted,
		"project": map[string]any{
			"id":          s.opts.Project.ID,
			"name":        s.opts.Project.Name,
			"repo_path":   s.opts.Project.RepoPath,
			"remote_url":  s.opts.Project.RemoteURL,
			"memory_path": s.opts.ProjectMemoryPath,
		},
		"paths": map[string]string{
			"argora_home":    s.opts.Paths.Home,
			"config":         s.opts.Paths.ConfigPath,
			"project_config": config.ProjectConfigPath(s.opts.ProjectMemoryPath),
			"registry":       s.opts.Paths.RegistryPath,
			"worktrees_dir":  s.opts.Paths.WorktreesDir,
		},
	})
}

func (s *Server) handleMissionControl(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		methodNotAllowed(w)
		return
	}
	records, err := runpkg.List(s.opts.ProjectMemoryPath)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	items := make([]RunDetail, 0, minInt(len(records), 8))
	blockers := []map[string]any{}
	for _, record := range records {
		status, _ := loadRunStatus(filepath.Join(record.Path, "run-status.json"))
		runtime := s.runRuntime(record, status)
		items = append(items, RunDetail{
			RunListItem:      s.runListItem(record),
			Status:           status,
			StatusMissing:    status.Status == "",
			Runtime:          runtime,
			PendingDecisions: pendingDecisionDetails(record.Path),
			Integration:      integrationSummary(filepath.Join(record.Path, "integration-report.md")),
			Submit:           submitSummary(record.Path),
		})
		if len(runtime.Blockers) > 0 || runtime.Recoverable || runtime.OwnerNextAction != "done" {
			blockers = append(blockers, map[string]any{
				"run_id":      record.ID,
				"action":      runtime.OwnerNextAction,
				"label":       runtime.OwnerActionLabel,
				"reason":      runtime.OwnerActionReason,
				"blockers":    runtime.Blockers,
				"recoverable": runtime.Recoverable,
			})
		}
		if len(items) >= 8 {
			break
		}
	}
	activeJobs := []Job{}
	for _, job := range s.jobs.List() {
		if job.Status == JobRunning {
			activeJobs = append(activeJobs, job)
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":             true,
		"project":        s.opts.Project,
		"runs":           items,
		"active_jobs":    activeJobs,
		"owner_actions":  blockers,
		"recent_events":  s.recentRunEvents(records, 20),
		"recommendation": firstMissionRecommendation(blockers),
		"generated_at":   time.Now().UTC().Format(time.RFC3339),
		"argora_home":    s.opts.Paths.Home,
		"project_memory": s.opts.ProjectMemoryPath,
		"worktrees_dir":  s.opts.Paths.WorktreesDir,
	})
}

func (s *Server) recentRunEvents(records []runpkg.Record, limit int) []trace.Event {
	events := []trace.Event{}
	for _, record := range records {
		runEvents, _, err := loadEvents(trace.EventsPath(record.Path))
		if err != nil {
			continue
		}
		for i := len(runEvents) - 1; i >= 0 && len(events) < limit; i-- {
			events = append(events, runEvents[i])
		}
		if len(events) >= limit {
			break
		}
	}
	return events
}

func firstMissionRecommendation(actions []map[string]any) map[string]any {
	if len(actions) == 0 {
		return map[string]any{"action": "create_or_open_run", "label": "Start or inspect a run", "reason": "No owner blockers are currently visible."}
	}
	return actions[0]
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

func (s *Server) handleContext(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/api/v1/context" {
		http.NotFound(w, r)
		return
	}
	if r.Method != http.MethodGet {
		methodNotAllowed(w)
		return
	}
	role := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("role")))
	if role == "" {
		role = "worker"
	}
	role = guides.NormalizeRole(role)
	if role == "" {
		writeErrorMessage(w, http.StatusBadRequest, "invalid role: expected "+strings.Join(guides.RoleIDs(), ", "))
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":      true,
		"role":    role,
		"context": guides.BuildContext(s.opts.Project, role),
		"inspect": s.contextInspectDTO(),
	})
}

func (s *Server) handleContextInspect(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		methodNotAllowed(w)
		return
	}
	inspect := s.contextInspectDTO()
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":      true,
		"status":  inspect["status"],
		"global":  inspect["global"],
		"project": inspect["project"],
		"roles":   inspect["roles"],
		"guides":  inspect["guides"],
	})
}

type agentConfigDTO struct {
	Enabled        bool   `json:"enabled"`
	Binary         string `json:"binary,omitempty"`
	Model          string `json:"model,omitempty"`
	PermissionMode string `json:"permission_mode,omitempty"`
	Command        string `json:"command,omitempty"`
}

type configDTO struct {
	DefaultAgent              string `json:"default_agent"`
	MaxParallelTasks          int    `json:"max_parallel_tasks"`
	DefaultTaskTimeoutMinutes int    `json:"default_task_timeout_minutes"`
	RequirePlanApproval       bool   `json:"require_plan_approval"`
	RequireTaskApproval       bool   `json:"require_task_approval"`
	RequireReview             bool   `json:"require_review"`
	RequireTests              bool   `json:"require_tests"`
	Git                       struct {
		BranchPrefix string `json:"branch_prefix"`
	} `json:"git"`
	Paths struct {
		WorktreesDir string `json:"worktrees_dir"`
	} `json:"paths"`
	Language struct {
		OwnerLanguage       string `json:"owner_language"`
		EngineeringLanguage string `json:"engineering_language"`
	} `json:"language"`
	Agents struct {
		Codex  agentConfigDTO `json:"codex"`
		Claude agentConfigDTO `json:"claude"`
		Custom agentConfigDTO `json:"custom"`
	} `json:"agents"`
}

func configToDTO(cfg config.Config) configDTO {
	var dto configDTO
	dto.DefaultAgent = cfg.DefaultAgent
	dto.MaxParallelTasks = cfg.MaxParallelTasks
	dto.DefaultTaskTimeoutMinutes = cfg.DefaultTaskTimeoutMinutes
	dto.RequirePlanApproval = cfg.RequirePlanApproval
	dto.RequireTaskApproval = cfg.RequireTaskApproval
	dto.RequireReview = cfg.RequireReview
	dto.RequireTests = cfg.RequireTests
	dto.Git.BranchPrefix = cfg.Git.BranchPrefix
	dto.Paths.WorktreesDir = cfg.Paths.WorktreesDir
	dto.Language.OwnerLanguage = language.NormalizeOwner(cfg.Language.OwnerLanguage)
	dto.Language.EngineeringLanguage = language.NormalizeEngineering(cfg.Language.EngineeringLanguage)
	dto.Agents.Codex = agentConfigDTO{Enabled: cfg.Agents.Codex.Enabled, Binary: cfg.Agents.Codex.Binary, Model: cfg.Agents.Codex.Model}
	dto.Agents.Claude = agentConfigDTO{Enabled: cfg.Agents.Claude.Enabled, Binary: cfg.Agents.Claude.Binary, Model: cfg.Agents.Claude.Model, PermissionMode: cfg.Agents.Claude.PermissionMode}
	dto.Agents.Custom = agentConfigDTO{Enabled: cfg.Agents.Custom.Enabled, Command: cfg.Agents.Custom.Command}
	return dto
}

func (s *Server) currentConfig() config.Config {
	s.configMu.RLock()
	defer s.configMu.RUnlock()
	return s.opts.Config
}

func (s *Server) updateConfig(cfg config.Config) {
	s.configMu.Lock()
	defer s.configMu.Unlock()
	s.opts.Config = cfg
	s.opts.BranchPrefix = cfg.Git.BranchPrefix
}

func (s *Server) handleConfig(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		methodNotAllowed(w)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"path":   config.ProjectConfigPath(s.opts.ProjectMemoryPath),
		"config": configToDTO(s.currentConfig()),
	})
}

func (s *Server) handleLanguageConfig(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		methodNotAllowed(w)
		return
	}
	var body struct {
		OwnerLanguage       string `json:"owner_language"`
		EngineeringLanguage string `json:"engineering_language"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	ownerLanguage := language.NormalizeOwner(body.OwnerLanguage)
	engineeringLanguage := language.NormalizeEngineering(body.EngineeringLanguage)
	if ownerLanguage == "" {
		ownerLanguage = language.Auto
	}
	cfg := s.currentConfig()
	cfg.Language.OwnerLanguage = ownerLanguage
	cfg.Language.EngineeringLanguage = engineeringLanguage
	if err := config.Write(config.ProjectConfigPath(s.opts.ProjectMemoryPath), cfg); err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	s.updateConfig(cfg)
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":      true,
		"message": "project language settings saved",
		"path":    config.ProjectConfigPath(s.opts.ProjectMemoryPath),
		"config":  configToDTO(cfg),
	})
}

func (s *Server) handleAgentConfig(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		methodNotAllowed(w)
		return
	}
	var body struct {
		DefaultAgent string `json:"default_agent"`
		Agents       struct {
			Codex  agentConfigDTO `json:"codex"`
			Claude agentConfigDTO `json:"claude"`
			Custom agentConfigDTO `json:"custom"`
		} `json:"agents"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	defaultAgent := strings.TrimSpace(body.DefaultAgent)
	if defaultAgent == "" {
		writeErrorMessage(w, http.StatusBadRequest, "default_agent is required")
		return
	}
	if defaultAgent != "codex" && defaultAgent != "claude" && defaultAgent != "custom" {
		writeErrorMessage(w, http.StatusBadRequest, "default_agent must be codex, claude, or custom")
		return
	}

	cfg := s.currentConfig()
	cfg.DefaultAgent = defaultAgent
	cfg.Agents.Codex.Enabled = body.Agents.Codex.Enabled
	cfg.Agents.Codex.Binary = strings.TrimSpace(body.Agents.Codex.Binary)
	cfg.Agents.Codex.Model = strings.TrimSpace(body.Agents.Codex.Model)
	cfg.Agents.Claude.Enabled = body.Agents.Claude.Enabled
	cfg.Agents.Claude.Binary = strings.TrimSpace(body.Agents.Claude.Binary)
	cfg.Agents.Claude.Model = strings.TrimSpace(body.Agents.Claude.Model)
	cfg.Agents.Claude.PermissionMode = strings.TrimSpace(body.Agents.Claude.PermissionMode)
	cfg.Agents.Custom.Enabled = body.Agents.Custom.Enabled
	cfg.Agents.Custom.Command = strings.TrimSpace(body.Agents.Custom.Command)

	if cfg.DefaultAgent == "codex" && !cfg.Agents.Codex.Enabled {
		writeErrorMessage(w, http.StatusBadRequest, "codex must be enabled when Codex is the default agent")
		return
	}
	if cfg.DefaultAgent == "claude" && !cfg.Agents.Claude.Enabled {
		writeErrorMessage(w, http.StatusBadRequest, "claude must be enabled when Claude is the default agent")
		return
	}
	if cfg.DefaultAgent == "custom" && !cfg.Agents.Custom.Enabled {
		writeErrorMessage(w, http.StatusBadRequest, "custom must be enabled when Custom is the default agent")
		return
	}
	if cfg.DefaultAgent == "codex" && cfg.Agents.Codex.Binary == "" {
		writeErrorMessage(w, http.StatusBadRequest, "codex binary is required when Codex is the default agent")
		return
	}
	if cfg.DefaultAgent == "claude" && cfg.Agents.Claude.Binary == "" {
		writeErrorMessage(w, http.StatusBadRequest, "claude binary is required when Claude is the default agent")
		return
	}
	if cfg.DefaultAgent == "custom" && cfg.Agents.Custom.Command == "" {
		writeErrorMessage(w, http.StatusBadRequest, "custom command is required when Custom is the default agent")
		return
	}
	if cfg.DefaultAgent == "custom" && !cfg.Agents.Codex.Enabled && !cfg.Agents.Claude.Enabled {
		writeErrorMessage(w, http.StatusBadRequest, "custom command is worker-only; enable Codex or Claude for proposals, planning, and reviews")
		return
	}
	if err := config.Write(config.ProjectConfigPath(s.opts.ProjectMemoryPath), cfg); err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	s.updateConfig(cfg)
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":      true,
		"message": "project agent configuration saved",
		"path":    config.ProjectConfigPath(s.opts.ProjectMemoryPath),
		"config":  configToDTO(cfg),
	})
}

func (s *Server) handleAgentCheck(w http.ResponseWriter, r *http.Request) {
	trimmed := strings.Trim(strings.TrimPrefix(r.URL.Path, "/api/v1/config/agents/"), "/")
	parts := strings.Split(trimmed, "/")
	if len(parts) != 2 || parts[1] != "check" {
		http.NotFound(w, r)
		return
	}
	if r.Method != http.MethodPost {
		methodNotAllowed(w)
		return
	}
	agent := parts[0]
	cfg := configToDTO(s.currentConfig())
	var settings agentConfigDTO
	switch agent {
	case "codex":
		settings = cfg.Agents.Codex
	case "claude":
		settings = cfg.Agents.Claude
	case "custom":
		settings = cfg.Agents.Custom
	default:
		writeErrorMessage(w, http.StatusBadRequest, "agent must be codex, claude, or custom")
		return
	}
	result := checkAgentBinary(r.Context(), agent, settings)
	status := http.StatusOK
	if !result.OK {
		status = http.StatusBadRequest
	}
	writeJSON(w, status, result)
}

type agentCheckResult struct {
	OK        bool   `json:"ok"`
	Agent     string `json:"agent"`
	Binary    string `json:"binary,omitempty"`
	Command   string `json:"command,omitempty"`
	Message   string `json:"message"`
	Output    string `json:"output,omitempty"`
	VersionOK bool   `json:"version_ok"`
	HelpOK    bool   `json:"help_ok"`
	Auth      string `json:"auth,omitempty"`
	Truncated bool   `json:"truncated,omitempty"`
	Error     string `json:"error,omitempty"`
}

func checkAgentBinary(ctx context.Context, agent string, settings agentConfigDTO) agentCheckResult {
	if !settings.Enabled {
		return agentCheckResult{OK: false, Agent: agent, Message: "agent is disabled", Error: "disabled"}
	}
	binary := settings.Binary
	if agent == "custom" {
		fields := strings.Fields(settings.Command)
		if len(fields) == 0 {
			return agentCheckResult{OK: false, Agent: agent, Message: "custom command is empty", Error: "missing_command"}
		}
		binary = fields[0]
	}
	if strings.TrimSpace(binary) == "" {
		return agentCheckResult{OK: false, Agent: agent, Message: "agent binary is empty", Error: "missing_binary"}
	}
	if resolved, err := exec.LookPath(binary); err == nil {
		binary = resolved
	} else {
		return agentCheckResult{OK: false, Agent: agent, Binary: binary, Command: settings.Command, Message: "agent binary was not found on PATH", Error: err.Error()}
	}
	if agent == "custom" {
		return agentCheckResult{OK: true, Agent: agent, Binary: binary, Command: settings.Command, Message: "custom command binary is available", VersionOK: true, HelpOK: true, Auth: "not_checked_worker_only"}
	}
	checkCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	args := []string{"--version"}
	cmd := exec.CommandContext(checkCtx, binary, args...)
	out, err := cmd.CombinedOutput()
	output, truncated := summarizeAgentCheckOutput(string(out))
	if checkCtx.Err() == context.DeadlineExceeded {
		return agentCheckResult{OK: false, Agent: agent, Binary: binary, Command: settings.Command, Message: "agent check timed out", Output: output, Truncated: truncated, Error: "timeout"}
	}
	if err != nil {
		return agentCheckResult{OK: false, Agent: agent, Binary: binary, Command: settings.Command, Message: "agent command failed", Output: output, Truncated: truncated, Error: err.Error()}
	}
	helpOK := checkAgentHelp(ctx, binary)
	if output == "" {
		output = "command completed"
	}
	return agentCheckResult{OK: true, Agent: agent, Binary: binary, Command: settings.Command, Message: "agent binary is available; authentication is not checked by this lightweight probe", Output: output, VersionOK: true, HelpOK: helpOK, Auth: "not_checked", Truncated: truncated}
}

func summarizeAgentCheckOutput(output string) (string, bool) {
	trimmed := strings.TrimSpace(output)
	summary := trace.Summarize(trimmed)
	return summary, summary != trimmed
}

func checkAgentHelp(ctx context.Context, binary string) bool {
	checkCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(checkCtx, binary, "--help")
	return cmd.Run() == nil && checkCtx.Err() == nil
}

func (s *Server) handleJobs(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		methodNotAllowed(w)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"jobs": s.jobs.List()})
}

func (s *Server) handleJob(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		methodNotAllowed(w)
		return
	}
	id := strings.Trim(strings.TrimPrefix(r.URL.Path, "/api/v1/jobs/"), "/")
	if id == "" {
		http.NotFound(w, r)
		return
	}
	if strings.HasSuffix(id, "/stream") {
		s.handleJobStream(w, r, strings.TrimSuffix(id, "/stream"))
		return
	}
	job, ok := s.jobs.Get(id)
	if !ok {
		writeErrorMessage(w, http.StatusNotFound, fmt.Sprintf("job %q was not found", id))
		return
	}
	writeJSON(w, http.StatusOK, job)
}

func (s *Server) handleJobStream(w http.ResponseWriter, r *http.Request, jobID string) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeErrorMessage(w, http.StatusInternalServerError, "streaming not supported")
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")

	// Confirm connection immediately so the frontend knows streaming is active.
	fmt.Fprintf(w, "event: connected\ndata: {}\n\n")
	flusher.Flush()

	getStreamPath := func(job Job) string {
		if p, ok := job.Artifacts["_stream"]; ok && p != "" {
			return p
		}
		return filepath.Join(s.opts.ProjectMemoryPath, "jobs", jobID+"-stream.txt")
	}

	ticker := time.NewTicker(200 * time.Millisecond)
	defer ticker.Stop()

	var sent int
	ticks := 0
	for {
		select {
		case <-r.Context().Done():
			return
		case <-ticker.C:
		}
		ticks++
		if ticks%75 == 0 {
			fmt.Fprintf(w, ": heartbeat\n\n")
			flusher.Flush()
		}
		job, _ := s.jobs.Get(jobID)
		streamPath := getStreamPath(job)
		data, err := os.ReadFile(streamPath)
		if err != nil {
			if job.Status != JobRunning && job.Status != JobQueued {
				fmt.Fprintf(w, "event: done\ndata: %s\n\n", job.Status)
				flusher.Flush()
				return
			}
			continue
		}
		if len(data) > sent {
			chunk := string(data[sent:])
			sent = len(data)
			escaped := strings.ReplaceAll(chunk, "\n", "\\n")
			fmt.Fprintf(w, "data: %s\n\n", escaped)
			flusher.Flush()
		}
		if job.Status == JobCompleted || job.Status == JobFailed {
			fmt.Fprintf(w, "event: done\ndata: %s\n\n", job.Status)
			flusher.Flush()
			return
		}
	}
}

func (s *Server) handleIdeas(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		items, err := ideas.List(s.opts.ProjectMemoryPath)
		if err != nil {
			writeError(w, http.StatusInternalServerError, err)
			return
		}
		out := make([]IdeaItem, 0, len(items))
		for _, item := range items {
			out = append(out, ideaItem(item, ""))
		}
		writeJSON(w, http.StatusOK, map[string]any{"ideas": out})
	case http.MethodPost:
		var body struct {
			Title string `json:"title"`
			Text  string `json:"text"`
			Idea  string `json:"idea"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			writeErrorMessage(w, http.StatusBadRequest, "invalid JSON request body")
			return
		}
		text := firstNonEmpty(body.Text, body.Idea)
		record, err := ideas.Create(s.opts.ProjectMemoryPath, body.Title, text, time.Now())
		if err != nil {
			writeError(w, http.StatusBadRequest, err)
			return
		}
		content, _ := ideas.Text(record)
		writeJSON(w, http.StatusCreated, map[string]any{"ok": true, "idea": ideaItem(record, content)})
	default:
		methodNotAllowed(w)
	}
}

func (s *Server) handleIdeaSubroute(w http.ResponseWriter, r *http.Request) {
	trimmed := strings.Trim(strings.TrimPrefix(r.URL.Path, "/api/v1/ideas/"), "/")
	if trimmed == "" {
		http.NotFound(w, r)
		return
	}
	parts := strings.Split(trimmed, "/")
	record, err := ideas.Show(s.opts.ProjectMemoryPath, parts[0])
	if err != nil {
		writeError(w, http.StatusNotFound, err)
		return
	}
	if r.Method == http.MethodGet && len(parts) == 1 {
		content, _ := ideas.Text(record)
		writeJSON(w, http.StatusOK, map[string]any{"idea": ideaItem(record, content)})
		return
	}
	if r.Method != http.MethodPost || len(parts) != 2 {
		methodNotAllowed(w)
		return
	}
	switch parts[1] {
	case "revise":
		var body struct {
			Text string `json:"text"`
			Idea string `json:"idea"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			writeErrorMessage(w, http.StatusBadRequest, "invalid JSON request body")
			return
		}
		updated, err := ideas.Revise(s.opts.ProjectMemoryPath, record.Metadata.ID, firstNonEmpty(body.Text, body.Idea), time.Now())
		if err != nil {
			writeError(w, http.StatusBadRequest, err)
			return
		}
		content, _ := ideas.Text(updated)
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "idea": ideaItem(updated, content)})
	case "propose":
		var body struct {
			SkipIntake    bool   `json:"skip_intake"`
			OwnerLanguage string `json:"owner_language"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		text, err := ideas.Text(record)
		if err != nil {
			writeError(w, http.StatusInternalServerError, err)
			return
		}
		runRecord, err := s.createRunOnlyWithLanguage(text, body.OwnerLanguage, r.Header.Get("Accept-Language"))
		if err != nil {
			writeError(w, http.StatusBadRequest, err)
			return
		}
		if err := runpkg.WriteSourceIdea(runRecord, runpkg.SourceIdea{
			Type:         "saved",
			IdeaID:       record.Metadata.ID,
			Revision:     record.Metadata.CurrentRevision,
			Title:        record.Metadata.Title,
			IdeaPath:     record.IdeaPath,
			MetadataPath: filepath.Join(record.Path, "metadata.json"),
		}); err != nil {
			writeError(w, http.StatusInternalServerError, err)
			return
		}
		jobType := "idea_intake_generate"
		if body.SkipIntake {
			jobType = "idea_propose"
		}
		job := s.jobs.Start(r.Context(), jobType, runRecord.ID, record.Metadata.ID, func(ctx context.Context) (string, map[string]string, error) {
			artifacts := map[string]string{"run_id": runRecord.ID, "run": runRecord.Path, "idea": runRecord.IdeaPath}
			if body.SkipIntake {
				proposalArtifacts, err := s.generateProposalsForRun(ctx, runRecord, text)
				mergeArtifacts(artifacts, proposalArtifacts)
				return "proposals generated", artifacts, err
			}
			intakeArtifacts, err := s.generateIntakeForRun(ctx, runRecord, text)
			mergeArtifacts(artifacts, intakeArtifacts)
			if err != nil {
				return "intake generation failed", artifacts, err
			}
			return "intake generated", artifacts, nil
		})
		job.RunID = runRecord.ID
		job.Artifacts["run_id"] = runRecord.ID
		writeJSON(w, http.StatusAccepted, job)
	default:
		http.NotFound(w, r)
	}
}

func (s *Server) handleMemory(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		methodNotAllowed(w)
		return
	}
	store, err := memory.LoadStore(s.opts.ProjectMemoryPath)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"suggestions": store.Suggestions,
		"paths": map[string]string{
			"json":     memory.PendingJSONPath(s.opts.ProjectMemoryPath),
			"markdown": memory.PendingMarkdownPath(s.opts.ProjectMemoryPath),
		},
	})
}

const maxManagedMemoryBytes = 256 * 1024

type managedMemoryFile struct {
	Scope        string `json:"scope"`
	ID           string `json:"id"`
	Label        string `json:"label"`
	Path         string `json:"path"`
	Exists       bool   `json:"exists"`
	Editable     bool   `json:"editable"`
	NeedsConfirm bool   `json:"needs_confirm,omitempty"`
	Warning      string `json:"warning,omitempty"`
}

type managedMemoryGroup struct {
	Scope string              `json:"scope"`
	Label string              `json:"label"`
	Files []managedMemoryFile `json:"files"`
}

func (s *Server) handleMemoryFiles(w http.ResponseWriter, r *http.Request, trimmed string) {
	if trimmed == "files" {
		if r.Method != http.MethodGet {
			methodNotAllowed(w)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "groups": s.managedMemoryGroups()})
		return
	}
	parts := strings.Split(strings.TrimPrefix(trimmed, "files/"), "/")
	if len(parts) != 2 {
		http.NotFound(w, r)
		return
	}
	file, err := s.resolveManagedMemoryFile(parts[0], parts[1])
	if err != nil {
		writeErrorMessage(w, http.StatusBadRequest, err.Error())
		return
	}
	switch r.Method {
	case http.MethodGet:
		content, exists, err := readManagedMemoryContent(file.Path)
		if err != nil {
			writeError(w, http.StatusBadRequest, err)
			return
		}
		file.Exists = exists
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":            true,
			"scope":         file.Scope,
			"id":            file.ID,
			"label":         file.Label,
			"path":          file.Path,
			"exists":        file.Exists,
			"editable":      file.Editable,
			"needs_confirm": file.NeedsConfirm,
			"warning":       file.Warning,
			"content":       content,
		})
	case http.MethodPut:
		var body struct {
			Content string `json:"content"`
			Confirm bool   `json:"confirm"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			writeErrorMessage(w, http.StatusBadRequest, "invalid JSON request body")
			return
		}
		if file.NeedsConfirm && !body.Confirm {
			writeErrorMessage(w, http.StatusBadRequest, "saving this project guide requires confirm=true")
			return
		}
		if err := writeManagedMemoryContent(file.Path, body.Content); err != nil {
			writeError(w, http.StatusBadRequest, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "message": "memory file saved", "path": file.Path})
	default:
		methodNotAllowed(w)
	}
}

func (s *Server) handleMemorySubroute(w http.ResponseWriter, r *http.Request) {
	trimmed := strings.Trim(strings.TrimPrefix(r.URL.Path, "/api/v1/memory/"), "/")
	if trimmed == "files" || strings.HasPrefix(trimmed, "files/") {
		s.handleMemoryFiles(w, r, trimmed)
		return
	}
	if r.Method != http.MethodPost {
		methodNotAllowed(w)
		return
	}
	parts := strings.Split(trimmed, "/")
	if len(parts) != 2 || (parts[1] != "accept" && parts[1] != "reject") {
		http.NotFound(w, r)
		return
	}
	status := "accepted"
	if parts[1] == "reject" {
		status = "rejected"
	}
	suggestion, err := memory.SetStatus(s.opts.ProjectMemoryPath, parts[0], status, time.Now())
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "message": "memory suggestion " + status, "suggestion": suggestion})
}

func (s *Server) contextInspectDTO() map[string]any {
	status := guides.Inspect(s.opts.Project)
	groups := s.managedMemoryGroups()
	return map[string]any{
		"status":  status,
		"global":  groups[0],
		"project": groups[1],
		"roles":   groups[2],
		"guides":  groups[3],
	}
}

func (s *Server) managedMemoryGroups() []managedMemoryGroup {
	return []managedMemoryGroup{
		{Scope: "global", Label: "Global Memory", Files: s.managedMemoryFiles("global")},
		{Scope: "project", Label: "Project Memory", Files: s.managedMemoryFiles("project")},
		{Scope: "role", Label: "Role Memory", Files: s.managedMemoryFiles("role")},
		{Scope: "guide", Label: "Project Guides", Files: s.managedMemoryFiles("guide")},
	}
}

func (s *Server) managedMemoryFiles(scope string) []managedMemoryFile {
	defs := managedMemoryDefinitions()
	files := make([]managedMemoryFile, 0, len(defs[scope]))
	for _, def := range defs[scope] {
		file, err := s.resolveManagedMemoryFile(scope, def.ID)
		if err == nil {
			files = append(files, file)
		}
	}
	return files
}

type managedMemoryDefinition struct {
	ID      string
	Label   string
	RelPath string
	Warning string
	Confirm bool
}

func managedMemoryDefinitions() map[string][]managedMemoryDefinition {
	roleDefs := make([]managedMemoryDefinition, 0, len(guides.RoleDefinitions()))
	for _, role := range guides.RoleDefinitions() {
		roleDefs = append(roleDefs, managedMemoryDefinition{ID: role.ID, Label: role.Label, RelPath: role.RelPath})
	}
	return map[string][]managedMemoryDefinition{
		"global": {
			{ID: "core", Label: "Core Memory", RelPath: filepath.Join("memory", "core.md")},
			{ID: "policies", Label: "Policies", RelPath: filepath.Join("memory", "policies.md")},
			{ID: "preferences", Label: "Preferences", RelPath: filepath.Join("memory", "preferences.md")},
			{ID: "learnings", Label: "Learnings", RelPath: filepath.Join("memory", "learnings.md")},
		},
		"project": {
			{ID: "overview", Label: "Overview", RelPath: "overview.md"},
			{ID: "architecture", Label: "Architecture", RelPath: "architecture.md"},
			{ID: "coding-standards", Label: "Coding Standards", RelPath: "coding-standards.md"},
			{ID: "testing", Label: "Testing", RelPath: "testing.md"},
			{ID: "security", Label: "Security", RelPath: "security.md"},
		},
		"role": roleDefs,
		"guide": {
			{ID: "agents", Label: "AGENTS.md", RelPath: "AGENTS.md", Confirm: true, Warning: "This file lives at the repository root and may be tracked by git."},
			{ID: "claude", Label: "CLAUDE.md", RelPath: "CLAUDE.md", Confirm: true, Warning: "This file lives at the repository root and may be tracked by git."},
		},
	}
}

func (s *Server) resolveManagedMemoryFile(scope, id string) (managedMemoryFile, error) {
	scope = strings.ToLower(strings.TrimSpace(scope))
	id = strings.ToLower(strings.TrimSpace(id))
	if scope == "" || id == "" || strings.Contains(id, "/") || strings.Contains(id, `\`) || strings.Contains(id, "..") {
		return managedMemoryFile{}, fmt.Errorf("invalid memory file identifier")
	}
	defs, ok := managedMemoryDefinitions()[scope]
	if !ok {
		return managedMemoryFile{}, fmt.Errorf("unknown memory file scope")
	}
	var def managedMemoryDefinition
	found := false
	for _, candidate := range defs {
		if candidate.ID == id {
			def = candidate
			found = true
			break
		}
	}
	if !found {
		return managedMemoryFile{}, fmt.Errorf("unknown memory file id")
	}

	root := ""
	switch scope {
	case "global":
		root = s.opts.Paths.Home
	case "project", "role":
		root = s.opts.ProjectMemoryPath
	case "guide":
		root = s.opts.Project.RepoPath
	}
	if strings.TrimSpace(root) == "" {
		return managedMemoryFile{}, fmt.Errorf("memory root is not configured")
	}
	path, err := safeJoin(root, def.RelPath)
	if err != nil {
		return managedMemoryFile{}, err
	}
	_, exists, _ := readManagedMemoryContent(path)
	return managedMemoryFile{
		Scope:        scope,
		ID:           id,
		Label:        def.Label,
		Path:         path,
		Exists:       exists,
		Editable:     true,
		NeedsConfirm: def.Confirm,
		Warning:      def.Warning,
	}, nil
}

func safeJoin(root, relPath string) (string, error) {
	if filepath.IsAbs(relPath) {
		return "", fmt.Errorf("path must be relative")
	}
	relPath = filepath.Clean(filepath.FromSlash(relPath))
	if relPath == "." || relPath == ".." || strings.HasPrefix(relPath, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("path escapes root")
	}
	rootAbs, err := filepath.Abs(root)
	if err != nil {
		return "", err
	}
	targetAbs, err := filepath.Abs(filepath.Join(rootAbs, relPath))
	if err != nil {
		return "", err
	}
	if !artifacts.IsWithinRoot(rootAbs, targetAbs) {
		return "", fmt.Errorf("path escapes root")
	}
	return targetAbs, nil
}

func readManagedMemoryContent(path string) (string, bool, error) {
	info, err := os.Stat(path)
	if err != nil {
		if os.IsNotExist(err) {
			return "", false, nil
		}
		return "", false, err
	}
	if info.IsDir() {
		return "", true, fmt.Errorf("memory file path is a directory")
	}
	if info.Size() > maxManagedMemoryBytes {
		return "", true, fmt.Errorf("memory file exceeds 256KB")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return "", true, err
	}
	if !utf8.Valid(data) {
		return "", true, fmt.Errorf("memory file is not valid UTF-8 text")
	}
	return string(data), true, nil
}

func writeManagedMemoryContent(path, content string) error {
	if !utf8.ValidString(content) {
		return fmt.Errorf("memory content must be valid UTF-8 text")
	}
	if len([]byte(content)) > maxManagedMemoryBytes {
		return fmt.Errorf("memory content exceeds 256KB")
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, []byte(content), 0o644)
}

func (s *Server) handleRuns(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodPost {
		var body struct {
			Idea          string `json:"idea"`
			SkipIntake    bool   `json:"skip_intake"`
			OwnerLanguage string `json:"owner_language"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			writeErrorMessage(w, http.StatusBadRequest, "invalid JSON request body")
			return
		}
		idea := strings.TrimSpace(body.Idea)
		if idea == "" {
			writeErrorMessage(w, http.StatusBadRequest, "idea is required")
			return
		}
		record, err := s.createRunOnlyWithLanguage(idea, body.OwnerLanguage, r.Header.Get("Accept-Language"))
		if err != nil {
			writeError(w, http.StatusBadRequest, err)
			return
		}
		jobType := "intake_generate"
		if body.SkipIntake {
			jobType = "propose"
		}
		job := s.jobs.Start(r.Context(), jobType, record.ID, "", func(ctx context.Context) (string, map[string]string, error) {
			artifacts := map[string]string{"run_id": record.ID, "run": record.Path, "idea": record.IdeaPath}
			if body.SkipIntake {
				proposalArtifacts, err := s.generateProposalsForRun(ctx, record, idea)
				mergeArtifacts(artifacts, proposalArtifacts)
				return "proposals generated", artifacts, err
			}
			intakeArtifacts, err := s.generateIntakeForRun(ctx, record, idea)
			mergeArtifacts(artifacts, intakeArtifacts)
			if err != nil {
				return "intake generation failed", artifacts, err
			}
			return "intake generated", artifacts, nil
		})
		job.Artifacts["run_id"] = record.ID
		writeJSON(w, http.StatusAccepted, job)
		return
	}
	if r.Method != http.MethodGet {
		methodNotAllowed(w)
		return
	}
	records, err := runpkg.List(s.opts.ProjectMemoryPath)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	items := make([]RunListItem, 0, len(records))
	for _, record := range records {
		items = append(items, s.runListItem(record))
	}
	writeJSON(w, http.StatusOK, map[string]any{"runs": items})
}

func (s *Server) handleAutoRun(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Idea  string `json:"idea"`
		NoRun bool   `json:"no_run"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeErrorMessage(w, http.StatusBadRequest, "invalid JSON request body")
		return
	}
	idea := strings.TrimSpace(body.Idea)
	if idea == "" {
		writeErrorMessage(w, http.StatusBadRequest, "idea is required")
		return
	}
	job := s.jobs.Start(r.Context(), "auto", "", "", func(ctx context.Context) (string, map[string]string, error) {
		record, artifacts, err := s.runAutoWorkflow(ctx, idea, body.NoRun)
		if artifacts == nil {
			artifacts = map[string]string{}
		}
		artifacts["run_id"] = record.ID
		if err != nil {
			return "auto workflow failed", artifacts, err
		}
		if body.NoRun {
			return "auto workflow prepared approved tasks", artifacts, nil
		}
		return "auto workflow completed run", artifacts, nil
	})
	writeJSON(w, http.StatusAccepted, job)
}

func (s *Server) handleRunSubroute(w http.ResponseWriter, r *http.Request) {
	trimmed := strings.Trim(strings.TrimPrefix(r.URL.Path, "/api/v1/runs/"), "/")
	if trimmed == "" {
		http.NotFound(w, r)
		return
	}
	parts := strings.Split(trimmed, "/")
	runID := parts[0]
	if r.Method == http.MethodPost && runID == "auto" && len(parts) == 1 {
		s.handleAutoRun(w, r)
		return
	}
	record, err := runpkg.Show(s.opts.ProjectMemoryPath, runID)
	if err != nil {
		writeError(w, http.StatusNotFound, err)
		return
	}
	if r.Method == http.MethodPost {
		s.handleRunAction(w, r, record, parts[1:])
		return
	}
	if r.Method != http.MethodGet {
		methodNotAllowed(w)
		return
	}
	if len(parts) == 1 {
		s.handleRunDetail(w, record)
		return
	}
	switch parts[1] {
	case "owner-next-action":
		s.handleRunOwnerNextAction(w, record)
	case "evidence":
		s.handleRunEvidence(w, r, record)
	case "stream":
		s.handleRunStream(w, r, record)
	case "events":
		s.handleRunEvents(w, r, record)
	case "history":
		s.handleRunHistory(w, record)
	case "decisions":
		if len(parts) == 3 && parts[2] == "summary" {
			s.handleRunDecisionsSummary(w, record)
			return
		}
		if len(parts) != 2 {
			http.NotFound(w, r)
			return
		}
		s.handleRunDecisions(w, record)
	case "proposals":
		s.handleRunProposals(w, r, record, parts[2:])
	case "intake":
		s.handleRunIntake(w, r, record, parts[2:])
	case "approved-plan":
		s.handleApprovedPlan(w, record)
	case "prd":
		s.handleRunPRD(w, r, record, parts[2:])
	case "design":
		s.handleRunDesign(w, r, record, parts[2:])
	case "approved-prd":
		writeMarkdownArtifact(w, record.ApprovedPRDPath)
	case "task-graph":
		s.handleTaskGraph(w, record)
	case "work-queue":
		s.handleWorkQueue(w, record)
	case "work":
		s.handleWorkAlias(w, r, record, parts[2:])
	case "report":
		s.handleRunReport(w, record)
	case "files":
		s.handleRunFiles(w, r, record, parts[2:])
	case "exports":
		s.handleRunExports(w, r, record, parts[2:])
	case "agent-logs":
		s.handleAgentLogs(w, r, record, parts[2:])
	case "tasks":
		s.handleTaskInspection(w, r, record, parts[2:])
	case "health":
		s.handleRunHealth(w, r, record, parts[2:])
	case "worktrees":
		s.handleWorktreeHealth(w, r, record, parts[2:])
	case "branches":
		s.handleBranchTree(w, r, record, parts[2:])
	case "cleanup":
		s.handleCleanupPreview(w, r, record, parts[2:])
	case "submit":
		s.handleSubmitInspection(w, r, record, parts[2:])
	case "preview":
		s.handlePreviewInspection(w, r, record, parts[2:])
	case "release":
		s.handleReleaseInspection(w, r, record, parts[2:])
	case "integration":
		s.handleIntegrationInspection(w, record, parts[2:])
	case "final":
		s.handleFinalInspection(w, r, record, parts[2:])
	default:
		http.NotFound(w, r)
	}
}

func (s *Server) handleRunAction(w http.ResponseWriter, r *http.Request, record runpkg.Record, parts []string) {
	if len(parts) == 0 {
		http.NotFound(w, r)
		return
	}
	switch parts[0] {
	case "pause", "resume", "stop":
		s.handleControlAction(w, record, parts[0])
	case "recover":
		s.handleRecoverAction(w, record)
	case "propose", "plan", "approve-tasks", "run", "review":
		s.handleRunJobAction(w, r, record, parts)
	case "intake":
		s.handleRunIntakeAction(w, r, record, parts[1:])
	case "prd":
		s.handlePRDAction(w, r, record, parts[1:])
	case "work-queue":
		s.handleWorkQueueAction(w, r, record, parts[1:])
	case "work":
		s.handleWorkAliasAction(w, r, record, parts[1:])
	case "design":
		s.handleDesignAction(w, r, record, parts[1:])
	case "proposals":
		s.handleRunProposals(w, r, record, parts[1:])
	case "tasks":
		if len(parts) == 3 && parts[2] == "run" {
			s.handleTaskJobAction(w, r, record, parts[1], "run_task")
			return
		}
		if len(parts) == 3 && parts[2] == "review" {
			s.handleTaskJobAction(w, r, record, parts[1], "review_task")
			return
		}
		if len(parts) == 3 && parts[2] == "retry" {
			s.handleTaskJobAction(w, r, record, parts[1], "retry_task")
			return
		}
		if len(parts) == 3 && parts[2] == "retry-validation" {
			s.handleTaskJobAction(w, r, record, parts[1], "retry_validation")
			return
		}
		if len(parts) == 3 && parts[2] == "retry-review" {
			s.handleTaskJobAction(w, r, record, parts[1], "retry_review")
			return
		}
		http.NotFound(w, r)
	case "integrate":
		s.handleIntegrateAction(w, r, record)
	case "submit":
		s.handleSubmitAction(w, r, record)
	case "preview":
		s.handlePreviewAction(w, r, record, parts[1:])
	case "report":
		s.handleReportAction(w, record)
	case "decisions":
		if len(parts) == 3 && parts[2] == "resolve" {
			s.handleDecisionResolveAction(w, r, record, parts[1])
			return
		}
		http.NotFound(w, r)
	default:
		http.NotFound(w, r)
	}
}

func (s *Server) handleRunDetail(w http.ResponseWriter, record runpkg.Record) {
	status, statusErr := loadRunStatus(filepath.Join(record.Path, "run-status.json"))
	pending := pendingDecisionDetails(record.Path)
	integration := integrationSummary(filepath.Join(record.Path, "integration-report.md"))
	submit := submitSummary(record.Path)
	detail := RunDetail{
		RunListItem:      s.runListItem(record),
		Status:           status,
		StatusMissing:    statusErr != nil,
		Runtime:          s.runRuntime(record, status),
		PendingDecisions: pending,
		Integration:      integration,
		IntegrationState: integrationStateSummary(record.Path),
		Submit:           submit,
		Artifacts: map[string]string{
			"run_dir":            record.Path,
			"idea":               record.IdeaPath,
			"proposals":          record.ProposalPath,
			"approved_plan":      record.ApprovedPath,
			"prd":                record.PRDPath,
			"approved_prd":       record.ApprovedPRDPath,
			"task_graph":         record.TaskGraphPath,
			"run_status":         filepath.Join(record.Path, "run-status.json"),
			"events":             trace.EventsPath(record.Path),
			"integration_report": filepath.Join(record.Path, "integration-report.md"),
			"final_report":       filepath.Join(record.Path, "final-report.md"),
		},
	}
	writeJSON(w, http.StatusOK, detail)
}

func (s *Server) handleRunEvents(w http.ResponseWriter, r *http.Request, record runpkg.Record) {
	events, skipped, err := loadEvents(trace.EventsPath(record.Path))
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{
			"events":  []trace.Event{},
			"missing": true,
			"path":    trace.EventsPath(record.Path),
		})
		return
	}
	page := paginate(len(events), boundedQueryLimit(r, defaultPageLimit, 500), r.URL.Query().Get("cursor"), r.URL.Query().Get("direction"))
	events = events[page.Start:page.End]
	writeJSON(w, http.StatusOK, map[string]any{
		"events":      events,
		"skipped":     skipped,
		"path":        trace.EventsPath(record.Path),
		"count":       page.Count,
		"total":       page.Total,
		"has_more":    page.HasMore,
		"next_cursor": page.NextCursor,
	})
}

func (s *Server) handleRunOwnerNextAction(w http.ResponseWriter, record runpkg.Record) {
	status, _ := loadRunStatus(filepath.Join(record.Path, "run-status.json"))
	runtime := s.runRuntime(record, status)
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":                 true,
		"run_id":             record.ID,
		"next_action":        runtime.NextAction,
		"owner_next_action":  runtime.OwnerNextAction,
		"label":              runtime.OwnerActionLabel,
		"reason":             runtime.OwnerActionReason,
		"recommended_choice": runtime.RecommendedChoice,
		"confidence":         runtime.Confidence,
		"allowed_actions":    runtime.AllowedActions,
		"blockers":           runtime.Blockers,
		"evidence_links":     runtime.EvidenceLinks,
		"recoverable":        runtime.Recoverable,
	})
}

func (s *Server) handleRunEvidence(w http.ResponseWriter, r *http.Request, record runpkg.Record) {
	status, _ := loadRunStatus(filepath.Join(record.Path, "run-status.json"))
	events, skipped, _ := loadEvents(trace.EventsPath(record.Path))
	logs := []AgentLogItem{}
	if matches, err := filepath.Glob(filepath.Join(trace.AgentLogsPath(record.Path), "*.json")); err == nil {
		sort.Strings(matches)
		for _, path := range matches {
			if item, err := readAgentLogItem(path); err == nil {
				logs = append(logs, item)
			}
		}
	}
	var latestEvent any
	if len(events) > 0 {
		latestEvent = events[len(events)-1]
	}
	queue := map[string]any{"missing": true, "path": workqueue.Path(record.Path)}
	if q, err := workqueue.Load(workqueue.Path(record.Path)); err == nil {
		activeJobID := ""
		if job, ok := s.jobs.ActiveRunJob(record.ID); ok {
			activeJobID = job.ID
		}
		queue = map[string]any{"missing": false, "path": workqueue.Path(record.Path), "status": q.Status, "items": q.Items, "health": workqueue.Inspect(q, activeJobID)}
	}
	previewFeedback, _ := listPreviewFeedback(record.Path)
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":                true,
		"run_id":            record.ID,
		"runtime":           s.runRuntime(record, status),
		"status":            status,
		"latest_event":      latestEvent,
		"events_path":       trace.EventsPath(record.Path),
		"events_skipped":    skipped,
		"agent_logs":        summarizeAgentLogs(logs),
		"work_queue":        queue,
		"preview_feedback":  previewFeedback,
		"submit_readiness":  submitReadiness(r.Context(), record, s.opts.Project, s.branchPrefix()),
		"integration":       integrationSummary(filepath.Join(record.Path, "integration-report.md")),
		"integration_state": integrationStateSummary(record.Path),
		"artifacts":         runEvidenceArtifacts(record),
		"pending_decisions": pendingDecisionDetails(record.Path),
	})
}

func runEvidenceArtifacts(record runpkg.Record) map[string]string {
	artifacts := map[string]string{
		"run_dir":          record.Path,
		"events":           trace.EventsPath(record.Path),
		"agent_logs":       trace.AgentLogsPath(record.Path),
		"work_queue":       workqueue.Path(record.Path),
		"final_report":     filepath.Join(record.Path, "final-report.md"),
		"preview_feedback": filepath.Join(record.Path, previewFeedbackDir),
	}
	add := func(key, path string) {
		if fileExists(path) {
			artifacts[key] = path
		}
	}
	add("idea", record.IdeaPath)
	add("proposals", record.ProposalPath)
	add("approved_plan", record.ApprovedPath)
	add("prd", record.PRDPath)
	add("approved_prd", record.ApprovedPRDPath)
	add("task_graph", record.TaskGraphPath)
	add("integration_report", filepath.Join(record.Path, "integration-report.md"))
	return artifacts
}

func (s *Server) handleRunHistory(w http.ResponseWriter, record runpkg.Record) {
	status, _ := loadRunStatus(filepath.Join(record.Path, "run-status.json"))
	events, skipped, _ := loadEvents(trace.EventsPath(record.Path))
	source, sourceErr := runpkg.LoadSourceIdea(record)
	history := RunHistory{
		RunID:         record.ID,
		Summary:       record.Summary,
		Status:        status.Status,
		Phase:         status.Phase,
		Tasks:         len(status.Tasks),
		Attempts:      countDirs(filepath.Join(record.Path, "attempts", "*", "*")),
		Decisions:     countFiles(filepath.Join(record.Path, "decisions", "*.json")),
		Repairs:       countFiles(filepath.Join(record.Path, "integration-repairs", "*.md")),
		Events:        events,
		EventsPath:    trace.EventsPath(record.Path),
		EventsSkipped: skipped,
		Integration:   integrationSummary(filepath.Join(record.Path, "integration-report.md")),
		Submit:        submitSummary(record.Path),
		Artifacts: map[string]string{
			"source_idea":        record.SourceIdeaPath,
			"proposals":          record.ProposalWorkspace,
			"approved_plan":      record.ApprovedPath,
			"prd":                record.PRDPath,
			"approved_prd":       record.ApprovedPRDPath,
			"task_graph":         record.TaskGraphPath,
			"run_status":         filepath.Join(record.Path, "run-status.json"),
			"events":             trace.EventsPath(record.Path),
			"integration_report": filepath.Join(record.Path, "integration-report.md"),
			"final_report":       filepath.Join(record.Path, "final-report.md"),
		},
	}
	if sourceErr == nil {
		history.SourceIdea = source
	}
	if len(events) > 0 {
		history.LatestEvent = events[len(events)-1]
	}
	writeJSON(w, http.StatusOK, history)
}

func (s *Server) handleRunDecisions(w http.ResponseWriter, record runpkg.Record) {
	items, err := decisions.List(record.Path)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"decisions": items})
}

func (s *Server) handleRunDecisionsSummary(w http.ResponseWriter, record runpkg.Record) {
	items, err := decisions.List(record.Path)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	pending := []decisions.Decision{}
	resolved := []decisions.Decision{}
	for _, item := range items {
		switch item.Status {
		case decisions.StatusPending:
			pending = append(pending, item)
		case decisions.StatusResolved:
			resolved = append(resolved, item)
		}
	}
	var recommended *decisions.Decision
	if len(pending) > 0 {
		recommended = &pending[0]
		for i := range pending {
			if pending[i].RecommendedChoice != "" || pending[i].BlocksRun {
				recommended = &pending[i]
				break
			}
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":          true,
		"run_id":      record.ID,
		"pending":     len(pending),
		"resolved":    len(resolved),
		"total":       len(items),
		"recommended": recommended,
		"decisions":   items,
		"artifacts": map[string]string{
			"decisions_dir": filepath.Join(record.Path, "decisions"),
			"events":        trace.EventsPath(record.Path),
			"run_dir":       record.Path,
		},
	})
}

func (s *Server) handleRunProposals(w http.ResponseWriter, r *http.Request, record runpkg.Record, parts []string) {
	if len(parts) == 0 {
		if r.Method != http.MethodGet {
			methodNotAllowed(w)
			return
		}
		items, err := proposals.List(record.Path)
		if err != nil {
			writeError(w, http.StatusInternalServerError, err)
			return
		}
		out := make([]ProposalItem, 0, len(items))
		for _, item := range items {
			out = append(out, proposalItem(item, ""))
		}
		writeJSON(w, http.StatusOK, map[string]any{"proposals": out})
		return
	}
	proposalID := parts[0]
	if r.Method == http.MethodGet && len(parts) == 1 {
		body, path, meta, err := proposals.Show(record.Path, proposalID, r.URL.Query().Get("revision"))
		if err != nil {
			writeError(w, http.StatusNotFound, err)
			return
		}
		reviews := proposalReviews(filepath.Join(record.ProposalWorkspace, proposals.ResolveID(proposalID), "reviews"))
		writeJSON(w, http.StatusOK, map[string]any{"proposal": ProposalItem{ID: meta.ID, Title: meta.Title, CurrentRevision: meta.CurrentRevision, Status: meta.Status, Path: path, Content: body, Reviews: reviews}})
		return
	}
	if r.Method != http.MethodPost || len(parts) != 2 {
		methodNotAllowed(w)
		return
	}
	switch parts[1] {
	case "revise":
		var body struct {
			Content string `json:"content"`
			Message string `json:"message"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			writeErrorMessage(w, http.StatusBadRequest, "invalid JSON request body")
			return
		}
		if strings.TrimSpace(body.Content) != "" {
			revision, path, err := proposals.AddRevision(record.Path, proposalID, []byte(body.Content), time.Now())
			if err != nil {
				writeError(w, http.StatusBadRequest, err)
				return
			}
			writeActionOK(w, record.ID, "proposal revised", map[string]string{"revision": revision, "proposal": path})
			return
		}
		if strings.TrimSpace(body.Message) == "" {
			writeErrorMessage(w, http.StatusBadRequest, "message or content is required")
			return
		}
		streamPath := filepath.Join(record.Path, "proposal-revise-stream.txt")
		job := s.jobs.Start(r.Context(), "proposal_revise", record.ID, "", func(ctx context.Context) (string, map[string]string, error) {
			unlock, ok, busy := s.runMux.TryLock(record.ID, "proposal_revise")
			if !ok {
				return "run is busy", nil, fmt.Errorf("run %q is already running %s", record.ID, busy)
			}
			defer unlock()
			revision, _, err := s.reviseProposalAgent(ctx, record, proposalID, body.Message, streamPath)
			if err != nil {
				return "proposal revision failed", nil, err
			}
			return "proposal revised", map[string]string{"revision": revision, "proposal": filepath.Join(proposals.WorkspacePath(record.Path), proposalID), "_stream": streamPath}, nil
		})
		s.jobs.SetArtifact(job.ID, "_stream", streamPath)
		writeJSON(w, http.StatusAccepted, job)
	case "approve":
		var body struct {
			Revision string `json:"revision"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		if strings.TrimSpace(body.Revision) == "" {
			body.Revision = "current"
		}
		source, err := proposals.Approve(record.Path, proposalID, body.Revision, record.ApprovedPath, time.Now())
		if err != nil {
			writeError(w, http.StatusBadRequest, err)
			return
		}
		writeActionOK(w, record.ID, "proposal approved", map[string]string{"source": source, "approved_plan": record.ApprovedPath})
	case "review":
		job := s.jobs.Start(r.Context(), "proposal_review", record.ID, "", func(ctx context.Context) (string, map[string]string, error) {
			unlock, ok, busy := s.runMux.TryLock(record.ID, "proposal_review")
			if !ok {
				return "run is busy", nil, fmt.Errorf("run %q is already running %s", record.ID, busy)
			}
			defer unlock()
			body, _, meta, err := proposals.Show(record.Path, proposalID, "current")
			if err != nil {
				return "proposal load failed", nil, err
			}
			reviewDir := filepath.Join(record.ProposalWorkspace, meta.ID, "reviews")
			if err := os.MkdirAll(reviewDir, 0o755); err != nil {
				return "review dir failed", nil, err
			}
			reviewPath := filepath.Join(reviewDir, time.Now().Format("20060102T150405")+".json")
			prompt := planner.ProposalReviewPrompt(s.opts.Project, record.ID, meta.ID, body)
			agent, adapterName, err := agents.SelectSmartAgent(workerConfig(s.currentConfig()))
			if err != nil {
				return "agent unavailable", nil, err
			}
			if err := s.runAgentWithTrace(ctx, record, webTraceInvocation{
				Phase:      "proposal_review",
				Role:       "proposal_reviewer",
				Adapter:    adapterName,
				RepoRoot:   s.opts.Project.RepoPath,
				OutputPath: reviewPath,
				EventStart: "proposal_review_started",
				EventEnd:   "proposal_review_finished",
				Run: func(ctx context.Context, processTrace *agents.ProcessTrace) error {
					return agent.Generate(ctx, agents.CodexRequest{RepoRoot: s.opts.Project.RepoPath, Prompt: prompt, OutputPath: reviewPath, ProcessTrace: processTrace})
				},
			}); err != nil {
				return "proposal review failed", map[string]string{"review": reviewPath}, err
			}
			review, err := proposals.LoadReview(reviewPath)
			if err != nil {
				_ = os.Remove(reviewPath)
				return "invalid review", nil, err
			}
			review.ProposalID = meta.ID
			review.Revision = meta.CurrentRevision
			if err := proposals.ValidateReview(review); err != nil {
				_ = os.Remove(reviewPath)
				return "invalid review", nil, err
			}
			if err := proposals.SaveReview(reviewPath, review); err != nil {
				return "save review failed", nil, err
			}
			return "proposal reviewed", map[string]string{"review": reviewPath}, nil
		})
		writeJSON(w, http.StatusAccepted, job)
	default:
		http.NotFound(w, r)
	}
}

func (s *Server) handleRunIntake(w http.ResponseWriter, r *http.Request, record runpkg.Record, parts []string) {
	if len(parts) != 0 {
		http.NotFound(w, r)
		return
	}
	if r.Method != http.MethodGet {
		methodNotAllowed(w)
		return
	}
	artifact, err := intake.Load(record.Path)
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{
			"missing": true,
			"path":    record.IntakePath,
			"status":  intake.StatusMissing,
		})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"missing": false,
		"path":    record.IntakePath,
		"summary": intake.SummaryPath(record.Path),
		"intake":  artifact,
		"ready":   intake.Ready(artifact),
	})
}

func (s *Server) handleRunIntakeAction(w http.ResponseWriter, r *http.Request, record runpkg.Record, parts []string) {
	if len(parts) != 1 {
		http.NotFound(w, r)
		return
	}
	switch parts[0] {
	case "generate":
		job := s.jobs.Start(r.Context(), "intake_generate", record.ID, "", func(ctx context.Context) (string, map[string]string, error) {
			unlock, ok, busy := s.runMux.TryLock(record.ID, "intake_generate")
			if !ok {
				return "run is busy", nil, fmt.Errorf("run %q is already running %s", record.ID, busy)
			}
			defer unlock()
			idea := readOptional(record.IdeaPath)
			if strings.TrimSpace(idea) == "" {
				return "idea missing", nil, fmt.Errorf("idea.md is empty for run %q", record.ID)
			}
			artifacts, err := s.generateIntakeForRun(ctx, record, idea)
			return "intake generated", artifacts, err
		})
		writeJSON(w, http.StatusAccepted, job)
	case "answer":
		var body struct {
			Answers []intake.Answer `json:"answers"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			writeErrorMessage(w, http.StatusBadRequest, "invalid JSON request body")
			return
		}
		artifact, err := intake.Load(record.Path)
		if err != nil {
			writeErrorMessage(w, http.StatusBadRequest, "intake questions are missing; generate intake first")
			return
		}
		updated, err := intake.AnswerQuestions(artifact, body.Answers, time.Now())
		if err != nil {
			writeError(w, http.StatusBadRequest, err)
			return
		}
		if err := intake.Save(record.Path, updated); err != nil {
			writeError(w, http.StatusInternalServerError, err)
			return
		}
		_ = trace.AppendEvent(record.Path, trace.Event{Type: "intake_answered", RunID: record.ID, Status: "completed", Message: record.IntakePath, ArtifactPaths: map[string]string{"intake": record.IntakePath}})
		writeActionOK(w, record.ID, "intake answered", map[string]string{"intake": record.IntakePath, "intake_summary": intake.SummaryPath(record.Path)})
	case "default":
		artifact, err := intake.Load(record.Path)
		if err != nil {
			writeErrorMessage(w, http.StatusBadRequest, "intake questions are missing; generate intake first")
			return
		}
		updated, err := intake.Default(artifact, time.Now())
		if err != nil {
			writeError(w, http.StatusBadRequest, err)
			return
		}
		if err := intake.Save(record.Path, updated); err != nil {
			writeError(w, http.StatusInternalServerError, err)
			return
		}
		_ = trace.AppendEvent(record.Path, trace.Event{Type: "intake_defaulted", RunID: record.ID, Status: "completed", Message: record.IntakePath, ArtifactPaths: map[string]string{"intake": record.IntakePath}})
		writeActionOK(w, record.ID, "smart defaults recorded", map[string]string{"intake": record.IntakePath, "intake_summary": intake.SummaryPath(record.Path)})
	default:
		http.NotFound(w, r)
	}
}

func (s *Server) handleApprovedPlan(w http.ResponseWriter, record runpkg.Record) {
	writeMarkdownArtifact(w, record.ApprovedPath)
}

func (s *Server) handleRunPRD(w http.ResponseWriter, r *http.Request, record runpkg.Record, parts []string) {
	if r.Method != http.MethodGet {
		methodNotAllowed(w)
		return
	}
	if len(parts) == 1 && parts[0] == "readiness" {
		s.handlePRDReadiness(w, record)
		return
	}
	revision := r.URL.Query().Get("revision")
	if len(parts) == 1 && parts[0] == "messages" {
		messages, err := prdpkg.ListMessages(record.Path)
		if err != nil {
			writeError(w, http.StatusInternalServerError, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"messages": messages, "path": prdpkg.MessagesPath(record.Path)})
		return
	}
	if len(parts) > 0 {
		http.NotFound(w, r)
		return
	}
	body, path, meta, err := prdpkg.ShowRevision(record.Path, revision)
	if err != nil {
		revisions, meta, listErr := prdpkg.ListRevisions(record.Path)
		if listErr != nil {
			writeError(w, http.StatusInternalServerError, listErr)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"missing": true, "path": record.PRDPath, "metadata": meta, "revisions": revisions, "content": ""})
		return
	}
	revisions, _, _ := prdpkg.ListRevisions(record.Path)
	messages, _ := prdpkg.ListMessages(record.Path)
	writeJSON(w, http.StatusOK, map[string]any{"metadata": meta, "revisions": revisions, "messages": messages, "path": path, "content": body})
}

func (s *Server) handlePRDReadiness(w http.ResponseWriter, record runpkg.Record) {
	meta, metaErr := prdpkg.LoadMetadata(record.Path)
	content, _, _, showErr := prdpkg.ShowRevision(record.Path, "current")
	hasPRD := showErr == nil && strings.TrimSpace(content) != ""
	hasApproved := fileExists(record.ApprovedPRDPath) && strings.TrimSpace(meta.ApprovedRevision) != ""
	staleApproval := hasApproved && strings.TrimSpace(meta.CurrentRevision) != "" && meta.CurrentRevision != meta.ApprovedRevision
	missingSections := []string{}
	if hasPRD {
		for _, section := range []string{"Problem", "Users", "Scope", "Non-Goals", "User Flow", "Acceptance", "Risks", "Open Questions"} {
			if !strings.Contains(strings.ToLower(content), strings.ToLower(section)) {
				missingSections = append(missingSections, section)
			}
		}
	}
	blockers := []string{}
	nextAction := "generate_prd"
	readiness := "missing"
	if hasPRD {
		readiness = "draft"
		nextAction = "approve_prd"
	}
	if metaErr != nil && !os.IsNotExist(metaErr) {
		blockers = append(blockers, "PRD metadata is unreadable: "+metaErr.Error())
	}
	if !hasPRD {
		blockers = append(blockers, "PRD draft is missing")
	} else if staleApproval {
		blockers = append(blockers, "approved PRD revision is stale")
	} else if !hasApproved {
		blockers = append(blockers, "PRD is not approved")
	} else {
		readiness = "ready"
		nextAction = "plan"
	}
	if len(missingSections) > 0 && readiness != "ready" {
		blockers = append(blockers, "PRD is missing recommended sections: "+strings.Join(missingSections, ", "))
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":                  true,
		"run_id":              record.ID,
		"readiness":           readiness,
		"next_action":         nextAction,
		"has_prd":             hasPRD,
		"has_approved_prd":    hasApproved,
		"stale_approval":      staleApproval,
		"missing_sections":    missingSections,
		"blockers":            blockers,
		"metadata":            meta,
		"path":                record.PRDPath,
		"approved_prd":        record.ApprovedPRDPath,
		"source_proposal_id":  meta.SourceProposalID,
		"approved_revision":   meta.ApprovedRevision,
		"current_revision":    meta.CurrentRevision,
		"implementation_gate": readiness == "ready",
	})
}

func (s *Server) handleTaskGraph(w http.ResponseWriter, record runpkg.Record) {
	writeJSONArtifact(w, record.TaskGraphPath)
}

func (s *Server) handleRunDesign(w http.ResponseWriter, r *http.Request, record runpkg.Record, parts []string) {
	if r.Method != http.MethodGet {
		methodNotAllowed(w)
		return
	}
	if len(parts) == 1 && parts[0] == "preview" {
		s.handleRunDesignPreview(w, record)
		return
	}
	if len(parts) > 0 {
		http.NotFound(w, r)
		return
	}
	briefPath := designBriefPath(record.Path)
	approvedPath := designApprovedPath(record.Path)
	content := ""
	missing := true
	if data, err := os.ReadFile(briefPath); err == nil {
		content = string(data)
		missing = strings.TrimSpace(content) == ""
	}
	approved := false
	approvedContent := ""
	if data, err := os.ReadFile(approvedPath); err == nil {
		approved = strings.TrimSpace(string(data)) != ""
		approvedContent = string(data)
	}
	selection, _ := design.LoadSelection(record.Path)
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":               true,
		"run_id":           record.ID,
		"missing":          missing,
		"path":             briefPath,
		"approved":         approved,
		"approved_path":    approvedPath,
		"content":          content,
		"approved_content": approvedContent,
		"relevant":         designLikelyRelevant(record),
		"profile":          selection,
		"profile_path":     filepath.Join(record.Path, "design", "DESIGN.md"),
		"preview_path":     filepath.Join(record.Path, "design", "preview.html"),
	})
}

func (s *Server) handleDesignAction(w http.ResponseWriter, r *http.Request, record runpkg.Record, parts []string) {
	if len(parts) != 1 {
		http.NotFound(w, r)
		return
	}
	switch parts[0] {
	case "generate":
		s.handleDesignGenerate(w, r, record)
	case "approve":
		s.handleDesignApprove(w, record)
	case "profile":
		s.handleDesignProfileSelect(w, r, record)
	default:
		http.NotFound(w, r)
	}
}

func (s *Server) handleRunDesignPreview(w http.ResponseWriter, record runpkg.Record) {
	path := filepath.Join(record.Path, "design", "preview.html")
	data, err := os.ReadFile(path)
	if err != nil {
		writeError(w, http.StatusNotFound, err)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data)
}

func (s *Server) handleDesignProfileSelect(w http.ResponseWriter, r *http.Request, record runpkg.Record) {
	var body struct {
		ProfileID string `json:"profile_id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeErrorMessage(w, http.StatusBadRequest, "invalid JSON request body")
		return
	}
	selection, err := design.Select(s.opts.ProjectMemoryPath, record.Path, body.ProfileID, time.Now())
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	_ = trace.AppendEvent(record.Path, trace.Event{Type: "design_profile_selected", RunID: record.ID, Status: "completed", Message: selection.ProfileID, ArtifactPaths: map[string]string{"design_profile": selection.Path}})
	writeActionOK(w, record.ID, "design profile selected", map[string]string{"design_profile": selection.Path})
}

func (s *Server) handleDesignGenerate(w http.ResponseWriter, r *http.Request, record runpkg.Record) {
	var body struct {
		Content string `json:"content"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil && err != io.EOF {
		writeErrorMessage(w, http.StatusBadRequest, "invalid JSON request body")
		return
	}
	content := strings.TrimSpace(body.Content)
	if content == "" {
		prdContent, err := os.ReadFile(record.ApprovedPRDPath)
		if err != nil {
			writeErrorMessage(w, http.StatusBadRequest, "approved PRD is required before generating design brief")
			return
		}
		content = defaultDesignBrief(record.ID, string(prdContent))
		if profileContent := readOptional(filepath.Join(record.Path, "design", "DESIGN.md")); strings.TrimSpace(profileContent) != "" {
			if selection, err := design.LoadSelection(record.Path); err == nil && strings.TrimSpace(selection.ProfileID) != "" {
				content += fmt.Sprintf("\n## Selected Design Profile\n\nProfile: %s (%s)\n\n", selection.Name, selection.ProfileID)
			} else {
				content += "\n## Selected Design Profile\n\n"
			}
			content += "Frontend implementation should use this DESIGN.md as visual guidance while preserving approved PRD behavior:\n\n"
			content += "```md\n" + strings.TrimSpace(profileContent) + "\n```\n"
		}
	}
	briefPath := designBriefPath(record.Path)
	if err := os.MkdirAll(filepath.Dir(briefPath), 0o755); err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	if err := os.WriteFile(briefPath, []byte(strings.TrimSpace(content)+"\n"), 0o644); err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	_ = trace.AppendEvent(record.Path, trace.Event{Type: "design_generated", RunID: record.ID, Status: "completed", ArtifactPaths: map[string]string{"design": briefPath}})
	writeActionOK(w, record.ID, "design brief generated", map[string]string{"design": briefPath})
}

func (s *Server) handleDesignApprove(w http.ResponseWriter, record runpkg.Record) {
	briefPath := designBriefPath(record.Path)
	data, err := os.ReadFile(briefPath)
	if err != nil {
		writeErrorMessage(w, http.StatusBadRequest, "design brief is missing")
		return
	}
	approvedPath := designApprovedPath(record.Path)
	if err := os.MkdirAll(filepath.Dir(approvedPath), 0o755); err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	if err := os.WriteFile(approvedPath, data, 0o644); err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	_ = trace.AppendEvent(record.Path, trace.Event{Type: "design_approved", RunID: record.ID, Status: "completed", ArtifactPaths: map[string]string{"approved_design": approvedPath}})
	writeActionOK(w, record.ID, "design brief approved", map[string]string{"approved_design": approvedPath})
}

func designBriefPath(runPath string) string {
	return filepath.Join(runPath, "design", "brief.md")
}

func designApprovedPath(runPath string) string {
	return filepath.Join(runPath, "approved-design.md")
}

func designLikelyRelevant(record runpkg.Record) bool {
	for _, path := range []string{record.ApprovedPRDPath, record.PRDPath, record.ApprovedPath, record.IdeaPath} {
		data, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		text := strings.ToLower(string(data))
		for _, marker := range []string{"ui", "ux", "frontend", "web", "page", "screen", "dashboard", "form", "game"} {
			if strings.Contains(text, marker) {
				return true
			}
		}
	}
	return false
}

func defaultDesignBrief(runID, prd string) string {
	return fmt.Sprintf(`# Design Brief

Run: %s

## Experience Direction

Derive the user-facing experience from the approved PRD. Keep the interface focused on the owner's workflow and avoid adding product behavior that is not in the PRD.

## Screen And State Inventory

- Primary screen or flow
- Empty state
- Loading state
- Error or blocked state
- Success or acceptance state

## Responsive And Accessibility Expectations

- Preserve readable content at 320px and above.
- Keep primary actions visible and unambiguous.
- Avoid text overflow in buttons, tables, and code/path displays.
- Use semantic labels for critical actions.

## Frontend Acceptance Criteria

- The implemented UI satisfies the PRD acceptance criteria.
- The owner can understand the next action without reading raw logs.
- Validation and review evidence remains inspectable.

## Approved PRD Source

%s
`, runID, strings.TrimSpace(prd))
}

func (s *Server) handleWorkQueue(w http.ResponseWriter, record runpkg.Record) {
	path := workqueue.Path(record.Path)
	queue, err := workqueue.Load(path)
	if err != nil {
		if os.IsNotExist(err) {
			writeJSON(w, http.StatusOK, map[string]any{"missing": true, "path": path, "queue": nil, "health": nil})
			return
		}
		writeError(w, http.StatusBadRequest, err)
		return
	}
	activeJobID := ""
	if job, ok := s.jobs.ActiveRunJob(record.ID); ok {
		activeJobID = job.ID
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"missing": false,
		"path":    path,
		"queue":   queue,
		"health":  workqueue.Inspect(queue, activeJobID),
		"run_id":  queue.RunID,
		"status":  queue.Status,
		"paused":  queue.Paused,
		"stopped": queue.Stopped,
		"version": queue.Version,
		"items":   queue.Items,
	})
}

func (s *Server) handleWorkAlias(w http.ResponseWriter, r *http.Request, record runpkg.Record, parts []string) {
	if len(parts) == 0 {
		s.handleWorkQueue(w, record)
		return
	}
	if len(parts) == 1 {
		s.handleWorkItemShow(w, record, parts[0])
		return
	}
	http.NotFound(w, r)
}

func (s *Server) handleWorkAliasAction(w http.ResponseWriter, r *http.Request, record runpkg.Record, parts []string) {
	if len(parts) == 1 {
		switch parts[0] {
		case "recover", "pause", "resume", "stop", "clear", "items":
			s.handleWorkQueueAction(w, r, record, parts)
		default:
			http.NotFound(w, r)
		}
		return
	}
	if len(parts) == 2 && parts[1] == "priority" {
		s.handleWorkItemPriority(w, r, record, parts[0])
		return
	}
	if len(parts) == 2 {
		switch parts[1] {
		case "claim", "start", "complete", "block", "skip", "not-needed", "retry":
			s.handleWorkItemTransition(w, r, record, parts[0], parts[1])
			return
		case "follow-up":
			s.handleWorkItemFollowUp(w, r, record, parts[0])
			return
		}
	}
	if len(parts) == 2 && parts[1] == "cancel" {
		s.handleWorkQueueCancelItem(w, r, record, parts[0])
		return
	}
	http.NotFound(w, r)
}

func (s *Server) handleWorkItemShow(w http.ResponseWriter, record runpkg.Record, workID string) {
	queue, err := workqueue.Load(workqueue.Path(record.Path))
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	for _, item := range queue.Items {
		if item.ID == workID {
			writeJSON(w, http.StatusOK, map[string]any{"ok": true, "run_id": record.ID, "item": item, "path": workqueue.Path(record.Path)})
			return
		}
	}
	writeErrorMessage(w, http.StatusNotFound, "work item not found")
}

func (s *Server) handleWorkItemPriority(w http.ResponseWriter, r *http.Request, record runpkg.Record, workID string) {
	var body struct {
		Priority int `json:"priority"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeErrorMessage(w, http.StatusBadRequest, "invalid JSON request body")
		return
	}
	queuePath := workqueue.Path(record.Path)
	queue, err := workqueue.Load(queuePath)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	found := false
	for i := range queue.Items {
		if queue.Items[i].ID != workID {
			continue
		}
		if queue.Items[i].Status == workqueue.StatusAccepted || queue.Items[i].Status == workqueue.StatusCancelled || queue.Items[i].Status == workqueue.StatusNotNeeded || queue.Items[i].Status == workqueue.StatusSkipped {
			writeErrorMessage(w, http.StatusBadRequest, "terminal work item priority cannot be changed")
			return
		}
		queue.Items[i].Priority = body.Priority
		queue.Items[i].UpdatedAt = time.Now().Format(time.RFC3339)
		found = true
		break
	}
	if !found {
		writeErrorMessage(w, http.StatusNotFound, "work item not found")
		return
	}
	if err := workqueue.Save(queuePath, queue); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	_ = trace.AppendEvent(record.Path, trace.Event{Type: "work_item_priority_changed", RunID: record.ID, TaskID: workID, Status: queue.Status, ArtifactPaths: map[string]string{"work_queue": queuePath}})
	writeActionOK(w, record.ID, "work item priority changed", map[string]string{"work_queue": queuePath, "work_id": workID, "priority": fmt.Sprintf("%d", body.Priority)})
}

func (s *Server) handleWorkItemTransition(w http.ResponseWriter, r *http.Request, record runpkg.Record, workID, action string) {
	var body struct {
		Actor     string               `json:"actor"`
		ClaimedBy string               `json:"claimed_by"`
		Reason    string               `json:"reason"`
		Blocker   string               `json:"blocker"`
		Evidence  []workqueue.Evidence `json:"evidence"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil && err != io.EOF {
		writeErrorMessage(w, http.StatusBadRequest, "invalid JSON request body")
		return
	}
	target := map[string]string{
		"claim":      workqueue.StatusClaimed,
		"start":      workqueue.StatusInProgress,
		"complete":   workqueue.StatusCompleted,
		"block":      workqueue.StatusBlocked,
		"skip":       workqueue.StatusSkipped,
		"not-needed": workqueue.StatusNotNeeded,
		"cancel":     workqueue.StatusCancelled,
		"retry":      workqueue.StatusQueued,
	}[action]
	if target == "" {
		http.NotFound(w, r)
		return
	}
	if strings.TrimSpace(body.Actor) == "" {
		body.Actor = "owner"
	}
	if action == "claim" && strings.TrimSpace(body.ClaimedBy) == "" {
		body.ClaimedBy = body.Actor
	}
	queuePath := workqueue.Path(record.Path)
	queue, err := workqueue.Load(queuePath)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	queue, item, err := workqueue.ApplyTransition(queue, workID, workqueue.Transition{
		Status:    target,
		Actor:     body.Actor,
		ClaimedBy: body.ClaimedBy,
		Evidence:  body.Evidence,
		Blocker:   body.Blocker,
		Reason:    body.Reason,
		Now:       time.Now(),
	})
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	if err := workqueue.Save(queuePath, queue); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	_ = trace.AppendEvent(record.Path, trace.Event{Type: "work_item_" + strings.ReplaceAll(action, "-", "_"), RunID: record.ID, TaskID: item.ID, Status: item.Status, ArtifactPaths: map[string]string{"work_queue": queuePath}})
	writeActionOK(w, record.ID, "work item "+action+" applied", map[string]string{"work_queue": queuePath, "work_id": item.ID, "status": item.Status})
}

func (s *Server) handleWorkItemFollowUp(w http.ResponseWriter, r *http.Request, record runpkg.Record, sourceWorkID string) {
	var body struct {
		Type               string   `json:"type"`
		Title              string   `json:"title"`
		Description        string   `json:"description"`
		AssignedRole       string   `json:"assigned_role"`
		DependsOn          []string `json:"depends_on"`
		RiskLevel          string   `json:"risk_level"`
		AllowedFiles       []string `json:"allowed_files"`
		ForbiddenFiles     []string `json:"forbidden_files"`
		AcceptanceCriteria []string `json:"acceptance_criteria"`
		ValidationCommands []string `json:"validation_commands"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeErrorMessage(w, http.StatusBadRequest, "invalid JSON request body")
		return
	}
	queuePath := workqueue.Path(record.Path)
	queue, err := workqueue.Load(queuePath)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	itemType := strings.TrimSpace(body.Type)
	if itemType == "" {
		itemType = "follow_up"
	}
	item := workqueue.Item{
		ID:                 workqueue.NextFollowUpID(queue, sourceWorkID, itemType),
		Type:               itemType,
		Title:              strings.TrimSpace(body.Title),
		Description:        strings.TrimSpace(body.Description),
		AssignedRole:       strings.TrimSpace(body.AssignedRole),
		Status:             workqueue.StatusQueued,
		DependsOn:          body.DependsOn,
		SourceArtifact:     "web-follow-up",
		SourceWorkID:       strings.TrimSpace(sourceWorkID),
		CreatedBy:          "owner",
		RiskLevel:          strings.TrimSpace(body.RiskLevel),
		AllowedFiles:       body.AllowedFiles,
		ForbiddenFiles:     body.ForbiddenFiles,
		AcceptanceCriteria: body.AcceptanceCriteria,
		ValidationCommands: body.ValidationCommands,
	}
	queue, err = workqueue.AppendItems(queue, []workqueue.Item{item}, workqueue.AppendOptions{Now: time.Now()})
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	if err := workqueue.Save(queuePath, queue); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	_ = trace.AppendEvent(record.Path, trace.Event{Type: "follow_up_work_queued", RunID: record.ID, TaskID: item.ID, Status: queue.Status, ArtifactPaths: map[string]string{"work_queue": queuePath}})
	writeActionOK(w, record.ID, "follow-up work queued", map[string]string{"work_queue": queuePath, "work_id": item.ID})
}

func (s *Server) handleWorkQueueAction(w http.ResponseWriter, r *http.Request, record runpkg.Record, parts []string) {
	if len(parts) == 1 && parts[0] == "items" {
		s.handleWorkQueueAddItem(w, r, record)
		return
	}
	if len(parts) == 3 && parts[0] == "items" && parts[2] == "cancel" {
		s.handleWorkQueueCancelItem(w, r, record, parts[1])
		return
	}
	if len(parts) == 1 {
		switch parts[0] {
		case "recover":
			s.handleWorkQueueRecover(w, record)
		case "pause":
			s.handleWorkQueueControl(w, record, "pause")
		case "resume":
			s.handleWorkQueueControl(w, record, "resume")
		case "stop":
			s.handleWorkQueueControl(w, record, "stop")
		case "clear":
			s.handleWorkQueueClear(w, r, record)
		default:
			http.NotFound(w, r)
		}
		return
	}
	http.NotFound(w, r)
}

func (s *Server) handleWorkQueueRecover(w http.ResponseWriter, record runpkg.Record) {
	activeJobID := ""
	if job, ok := s.jobs.ActiveRunJob(record.ID); ok {
		activeJobID = job.ID
	}
	queuePath := workqueue.Path(record.Path)
	queue, err := workqueue.Load(queuePath)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	queue, result, err := workqueue.RecoverStaleClaims(queue, activeJobID, time.Now())
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	if err := workqueue.Save(queuePath, queue); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	writeActionOK(w, record.ID, "work queue recovered", map[string]string{"work_queue": queuePath, "changed_items": strings.Join(result.ChangedItems, ",")})
}

func (s *Server) handleWorkQueueControl(w http.ResponseWriter, record runpkg.Record, action string) {
	queuePath := workqueue.Path(record.Path)
	queue, err := workqueue.Load(queuePath)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	switch action {
	case "pause":
		queue, err = workqueue.Pause(queue)
	case "resume":
		queue, err = workqueue.Resume(queue)
	case "stop":
		queue, err = workqueue.Stop(queue)
	default:
		err = fmt.Errorf("unknown work queue action %q", action)
	}
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	if err := workqueue.Save(queuePath, queue); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	past := workQueueActionPastTense(action)
	_ = trace.AppendEvent(record.Path, trace.Event{Type: "work_queue_" + past, RunID: record.ID, Status: queue.Status, ArtifactPaths: map[string]string{"work_queue": queuePath}})
	writeActionOK(w, record.ID, "work queue "+past, map[string]string{"work_queue": queuePath, "status": queue.Status})
}

func workQueueActionPastTense(action string) string {
	switch action {
	case "pause":
		return "paused"
	case "resume":
		return "resumed"
	case "stop":
		return "stopped"
	default:
		return action
	}
}

func (s *Server) handleWorkQueueCancelItem(w http.ResponseWriter, r *http.Request, record runpkg.Record, workID string) {
	var body struct {
		Reason string `json:"reason"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil && err != io.EOF {
		writeErrorMessage(w, http.StatusBadRequest, "invalid JSON request body")
		return
	}
	queuePath := workqueue.Path(record.Path)
	queue, err := workqueue.Load(queuePath)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	queue, item, err := workqueue.CancelItem(queue, workID, body.Reason, time.Now())
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	if err := workqueue.Save(queuePath, queue); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	_ = trace.AppendEvent(record.Path, trace.Event{Type: "work_item_cancelled", RunID: record.ID, TaskID: item.ID, Status: item.Status, ArtifactPaths: map[string]string{"work_queue": queuePath}})
	writeActionOK(w, record.ID, "work item cancelled", map[string]string{"work_queue": queuePath, "work_id": item.ID})
}

func (s *Server) handleWorkQueueClear(w http.ResponseWriter, r *http.Request, record runpkg.Record) {
	var body struct {
		Statuses []string `json:"statuses"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil && err != io.EOF {
		writeErrorMessage(w, http.StatusBadRequest, "invalid JSON request body")
		return
	}
	queuePath := workqueue.Path(record.Path)
	queue, err := workqueue.Load(queuePath)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	queue, result, err := workqueue.ClearTerminalItems(queue, body.Statuses)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	if err := workqueue.Save(queuePath, queue); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	_ = trace.AppendEvent(record.Path, trace.Event{Type: "work_queue_cleared", RunID: record.ID, Status: queue.Status, ArtifactPaths: map[string]string{"work_queue": queuePath, "removed_items": strings.Join(result.RemovedItems, ",")}})
	writeActionOK(w, record.ID, "work queue cleared", map[string]string{"work_queue": queuePath, "removed_items": strings.Join(result.RemovedItems, ",")})
}

func (s *Server) handleWorkQueueAddItem(w http.ResponseWriter, r *http.Request, record runpkg.Record) {
	var body struct {
		Type               string   `json:"type"`
		Title              string   `json:"title"`
		Description        string   `json:"description"`
		AssignedRole       string   `json:"assigned_role"`
		DependsOn          []string `json:"depends_on"`
		SourceWorkID       string   `json:"source_work_id"`
		RiskLevel          string   `json:"risk_level"`
		AllowedFiles       []string `json:"allowed_files"`
		ForbiddenFiles     []string `json:"forbidden_files"`
		AcceptanceCriteria []string `json:"acceptance_criteria"`
		ValidationCommands []string `json:"validation_commands"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeErrorMessage(w, http.StatusBadRequest, "invalid JSON request body")
		return
	}
	queuePath := workqueue.Path(record.Path)
	queue, err := workqueue.Load(queuePath)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	itemType := strings.TrimSpace(body.Type)
	if itemType == "" {
		itemType = "implementation_task"
	}
	sourceWorkID := strings.TrimSpace(body.SourceWorkID)
	item := workqueue.Item{
		ID:                 workqueue.NextFollowUpID(queue, sourceWorkID, itemType),
		Type:               itemType,
		Title:              strings.TrimSpace(body.Title),
		Description:        strings.TrimSpace(body.Description),
		AssignedRole:       strings.TrimSpace(body.AssignedRole),
		Status:             workqueue.StatusQueued,
		DependsOn:          body.DependsOn,
		SourceArtifact:     "web-follow-up",
		SourceWorkID:       sourceWorkID,
		CreatedBy:          "owner",
		RiskLevel:          strings.TrimSpace(body.RiskLevel),
		AllowedFiles:       body.AllowedFiles,
		ForbiddenFiles:     body.ForbiddenFiles,
		AcceptanceCriteria: body.AcceptanceCriteria,
		ValidationCommands: body.ValidationCommands,
	}
	if item.AssignedRole == "" {
		item.AssignedRole = "worker"
	}
	if item.SourceWorkID != "" && len(item.DependsOn) == 0 {
		item.DependsOn = []string{item.SourceWorkID}
	}
	queue, err = workqueue.AppendItems(queue, []workqueue.Item{item}, workqueue.AppendOptions{Now: time.Now()})
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	if err := workqueue.Save(queuePath, queue); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	writeActionOK(w, record.ID, "work item added", map[string]string{"work_queue": queuePath, "work_id": item.ID})
}

func (s *Server) handleRunReport(w http.ResponseWriter, record runpkg.Record) {
	path := filepath.Join(record.Path, "final-report.md")
	data, err := os.ReadFile(path)
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"missing": true, "path": path, "content": ""})
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	_, _ = w.Write(data)
}

func (s *Server) handleTaskInspection(w http.ResponseWriter, r *http.Request, record runpkg.Record, parts []string) {
	if len(parts) < 2 {
		http.NotFound(w, r)
		return
	}
	taskID := parts[0]
	switch parts[1] {
	case "summary":
		if len(parts) != 2 {
			http.NotFound(w, r)
			return
		}
		s.handleTaskSummary(w, record, taskID)
	case "attempts":
		if len(parts) == 2 {
			s.handleTaskAttempts(w, r, record, taskID)
			return
		}
		if len(parts) == 3 {
			s.handleTaskAttemptDetail(w, record, taskID, parts[2])
			return
		}
		http.NotFound(w, r)
	case "diff":
		if len(parts) != 2 {
			http.NotFound(w, r)
			return
		}
		s.handleTaskDiff(w, r, record, taskID)
	case "validation":
		if len(parts) != 2 {
			http.NotFound(w, r)
			return
		}
		s.handleTaskValidation(w, record, taskID)
	case "review":
		if len(parts) != 2 {
			http.NotFound(w, r)
			return
		}
		s.handleTaskReview(w, record, taskID)
	default:
		http.NotFound(w, r)
	}
}

func (s *Server) handleTaskSummary(w http.ResponseWriter, record runpkg.Record, taskID string) {
	graph, _ := taskgraph.Load(record.TaskGraphPath)
	task, taskOK := taskgraph.FindTask(graph, taskID)
	status, _ := loadRunStatus(filepath.Join(record.Path, "run-status.json"))
	statusByID := map[string]scheduler.TaskStatus{}
	for _, item := range status.Tasks {
		statusByID[item.ID] = item
	}
	attempts, _ := taskAttempts(record.Path, taskID)
	missing := map[string]bool{}
	validationPath := filepath.Join(record.Path, "tests", taskID+"-test.json")
	reviewPath := filepath.Join(record.Path, "reviews", taskID+"-review.json")
	validation, validationMissing := loadSummaryJSON(validationPath, []string{"task_id", "status", "failure_reason", "commands"})
	review, reviewMissing := loadSummaryJSON(reviewPath, []string{"verdict", "summary", "confidence", "blocking_issues", "non_blocking_issues"})
	missing["task_graph"] = !taskOK
	missing["validation"] = validationMissing
	missing["review"] = reviewMissing
	summary := TaskInspectionSummary{
		TaskID:            taskID,
		Title:             task.Title,
		AssignedAgent:     task.AssignedAgent,
		Status:            statusByID[taskID],
		Branch:            argoragit.BranchName(s.branchPrefix(), record.ID, taskID),
		Worktree:          argoragit.WorktreePath(s.opts.Paths.WorktreesDir, s.opts.Project.ID, record.ID, taskID),
		ValidationSummary: validation,
		ReviewSummary:     review,
		Missing:           missing,
		Artifacts: map[string]string{
			"validation": validationPath,
			"review":     reviewPath,
		},
	}
	summary.Amendments = taskAmendments(record.Path, taskID)
	if len(summary.Amendments) > 0 {
		summary.Artifacts["amendments"] = filepath.Join(record.Path, "task-graph-amendments")
	}
	if len(attempts) > 0 {
		summary.LatestAttempt = attempts[len(attempts)-1]
	}
	writeJSON(w, http.StatusOK, summary)
}

func (s *Server) handleIntegrationInspection(w http.ResponseWriter, record runpkg.Record, parts []string) {
	if len(parts) != 1 {
		writeErrorMessage(w, http.StatusNotFound, "not found")
		return
	}
	switch parts[0] {
	case "repairs":
		repairs := integrationRepairs(record.Path)
		writeJSON(w, http.StatusOK, map[string]any{
			"repairs": repairs,
			"path":    filepath.Join(record.Path, "integration-repairs"),
		})
	case "diff":
		s.handleIntegrationDiff(w, record)
	default:
		writeErrorMessage(w, http.StatusNotFound, "not found")
	}
}

func (s *Server) handleIntegrationDiff(w http.ResponseWriter, record runpkg.Record) {
	state, err := runintegration.Load(record.Path)
	if err != nil || strings.TrimSpace(state.Branch) == "" {
		writeJSON(w, http.StatusOK, map[string]any{"missing": true, "diff": ""})
		return
	}
	diff, err := argoragit.BranchDiff(context.Background(), s.opts.Project.RepoPath, state.Branch)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"branch": state.Branch, "diff": diff})
}

func (s *Server) handleFinalInspection(w http.ResponseWriter, r *http.Request, record runpkg.Record, parts []string) {
	if len(parts) != 1 {
		http.NotFound(w, r)
		return
	}
	switch parts[0] {
	case "diff":
		s.handleFinalDiff(w, r, record)
	case "files":
		s.handleFinalFiles(w, record)
	default:
		http.NotFound(w, r)
	}
}

func (s *Server) handleTaskAttempts(w http.ResponseWriter, r *http.Request, record runpkg.Record, taskID string) {
	attempts, err := taskAttempts(record.Path, taskID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	page := paginate(len(attempts), boundedQueryLimit(r, defaultPageLimit, 500), r.URL.Query().Get("cursor"), r.URL.Query().Get("direction"))
	writeJSON(w, http.StatusOK, map[string]any{
		"task_id":     taskID,
		"attempts":    attempts[page.Start:page.End],
		"count":       page.Count,
		"total":       page.Total,
		"has_more":    page.HasMore,
		"next_cursor": page.NextCursor,
	})
}

func (s *Server) handleTaskAttemptDetail(w http.ResponseWriter, record runpkg.Record, taskID, attemptID string) {
	attempts, err := taskAttempts(record.Path, taskID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	for _, attempt := range attempts {
		if attempt.ID != attemptID {
			continue
		}
		content := map[string]string{}
		for name, path := range attempt.Artifacts {
			if data, _, err := artifacts.ReadText(path, maxFileContentBytes); err == nil {
				content[name] = string(data)
			}
		}
		writeJSON(w, http.StatusOK, map[string]any{"task_id": taskID, "attempt": attempt, "content": content})
		return
	}
	writeErrorMessage(w, http.StatusNotFound, "attempt not found")
}

func (s *Server) handleTaskDiff(w http.ResponseWriter, r *http.Request, record runpkg.Record, taskID string) {
	branch := argoragit.BranchName(s.branchPrefix(), record.ID, taskID)
	exists, err := argoragit.BranchExists(r.Context(), s.opts.Project.RepoPath, branch)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	if !exists {
		writeErrorMessage(w, http.StatusNotFound, fmt.Sprintf("task branch %q does not exist", branch))
		return
	}
	diff, err := argoragit.BranchDiff(r.Context(), s.opts.Project.RepoPath, branch)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"task_id": taskID, "branch": branch, "diff": diff})
}

func (s *Server) handleTaskValidation(w http.ResponseWriter, record runpkg.Record, taskID string) {
	path := filepath.Join(record.Path, "tests", taskID+"-test.json")
	writeJSONArtifact(w, path)
}

func (s *Server) handleTaskReview(w http.ResponseWriter, record runpkg.Record, taskID string) {
	path := filepath.Join(record.Path, "reviews", taskID+"-review.json")
	writeJSONArtifact(w, path)
}

func (s *Server) handleFinalDiff(w http.ResponseWriter, r *http.Request, record runpkg.Record) {
	branch := argoragit.FinalBranchName(s.branchPrefix(), record.ID)
	exists, err := argoragit.BranchExists(r.Context(), s.opts.Project.RepoPath, branch)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	if !exists {
		writeJSON(w, http.StatusOK, map[string]any{"missing": true, "branch": branch, "diff": ""})
		return
	}
	diff, err := argoragit.BranchDiff(r.Context(), s.opts.Project.RepoPath, branch)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"branch": branch, "diff": diff})
}

func (s *Server) handleFinalFiles(w http.ResponseWriter, record runpkg.Record) {
	summary := integrationSummary(filepath.Join(record.Path, "integration-report.md"))
	if strings.TrimSpace(summary.FinalWorktree) == "" {
		writeJSON(w, http.StatusOK, map[string]any{"missing": true, "path": "", "files": []FileEntry{}})
		return
	}
	files, err := listFiles(summary.FinalWorktree)
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"missing": true, "path": summary.FinalWorktree, "error": err.Error(), "files": []FileEntry{}})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"path": summary.FinalWorktree, "files": files})
}

func (s *Server) handleControlAction(w http.ResponseWriter, record runpkg.Record, action string) {
	controlStatus := action
	if action == "resume" {
		controlStatus = ""
	} else if action == "pause" {
		controlStatus = scheduler.RunPaused
	} else if action == "stop" {
		controlStatus = scheduler.RunStopped
	}
	controlPath := filepath.Join(record.Path, "run-control.json")
	if err := scheduler.WriteControl(controlPath, scheduler.Control{Status: controlStatus}); err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	_ = trace.AppendEvent(record.Path, trace.Event{Type: "run_control_updated", RunID: record.ID, Status: action, ArtifactPaths: map[string]string{"run_control": controlPath}})
	writeActionOK(w, record.ID, fmt.Sprintf("run %s requested", action), map[string]string{"run_control": controlPath})
}

func (s *Server) handleRecoverAction(w http.ResponseWriter, record runpkg.Record) {
	statusPath := filepath.Join(record.Path, "run-status.json")
	status, err := loadRunStatus(statusPath)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	if job, ok := s.jobs.ActiveRunJob(record.ID); ok {
		writeErrorMessage(w, http.StatusConflict, fmt.Sprintf("run %q still has active job %s", record.ID, job.ID))
		return
	}
	changed := false
	now := time.Now().Format(time.RFC3339Nano)
	for i := range status.Tasks {
		if status.Tasks[i].Status != scheduler.TaskRunning {
			continue
		}
		status.Tasks[i].Status = scheduler.TaskInterrupted
		status.Tasks[i].Phase = "interrupted"
		status.Tasks[i].Error = "task was interrupted because no active web job is running"
		status.Tasks[i].FinishedAt = now
		status.Tasks[i].LastEventAt = now
		changed = true
	}
	if status.Status == scheduler.RunRunning {
		status.Status = scheduler.RunBlocked
		status.Phase = "interrupted"
		status.FinishedAt = now
		status.LastEventAt = now
		changed = true
	}
	if !changed {
		writeActionOK(w, record.ID, "run does not need recovery", map[string]string{"run_status": statusPath})
		return
	}
	if err := scheduler.WriteStatus(statusPath, status); err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	_ = scheduler.WriteControl(filepath.Join(record.Path, "run-control.json"), scheduler.Control{Status: ""})
	_ = trace.AppendEvent(record.Path, trace.Event{Type: "run_recovered", RunID: record.ID, Status: scheduler.RunBlocked, Message: "interrupted tasks were marked recoverable", ArtifactPaths: map[string]string{"run_status": statusPath}})
	writeActionOK(w, record.ID, "run recovered; retry interrupted tasks or run approved tasks", map[string]string{"run_status": statusPath})
}

func (s *Server) handlePRDAction(w http.ResponseWriter, r *http.Request, record runpkg.Record, parts []string) {
	if len(parts) != 1 {
		http.NotFound(w, r)
		return
	}
	switch parts[0] {
	case "generate":
		job := s.jobs.Start(r.Context(), "prd_generate", record.ID, "", func(ctx context.Context) (string, map[string]string, error) {
			unlock, ok, busy := s.runMux.TryLock(record.ID, "prd_generate")
			if !ok {
				return "run is busy", nil, fmt.Errorf("run %q is already running %s", record.ID, busy)
			}
			defer unlock()
			result, err := s.generatePRD(ctx, record)
			if err != nil {
				return "PRD generation failed", map[string]string{"prd": record.PRDPath}, err
			}
			return "PRD generated", map[string]string{"prd": record.PRDPath, "revision": result.Revision.ID, "metadata": prdpkg.MetadataPath(record.Path)}, nil
		})
		writeJSON(w, http.StatusAccepted, job)
	case "revise":
		var body struct {
			Message string `json:"message"`
			Content string `json:"content"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			writeErrorMessage(w, http.StatusBadRequest, "invalid JSON request body")
			return
		}
		if strings.TrimSpace(body.Content) != "" {
			revision, _, err := prdpkg.AddRevision(record.Path, record.ID, []byte(body.Content), approvedProposalSource(record), time.Now())
			if err != nil {
				writeError(w, http.StatusBadRequest, err)
				return
			}
			writeActionOK(w, record.ID, "PRD revised", map[string]string{"revision": revision.ID, "prd": record.PRDPath})
			return
		}
		if strings.TrimSpace(body.Message) == "" {
			writeErrorMessage(w, http.StatusBadRequest, "message or content is required")
			return
		}
		job := s.jobs.Start(r.Context(), "prd_revise", record.ID, "", func(ctx context.Context) (string, map[string]string, error) {
			unlock, ok, busy := s.runMux.TryLock(record.ID, "prd_revise")
			if !ok {
				return "run is busy", nil, fmt.Errorf("run %q is already running %s", record.ID, busy)
			}
			defer unlock()
			result, err := s.revisePRD(ctx, record, body.Message)
			if err != nil {
				return "PRD revision failed", map[string]string{"prd": record.PRDPath}, err
			}
			return "PRD revised", map[string]string{"prd": record.PRDPath, "revision": result.Revision.ID}, nil
		})
		writeJSON(w, http.StatusAccepted, job)
	case "approve":
		var body struct {
			Revision string `json:"revision"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		if strings.TrimSpace(body.Revision) == "" {
			body.Revision = "current"
		}
		source, meta, err := prdpkg.Approve(record.Path, body.Revision, time.Now())
		if err != nil {
			writeError(w, http.StatusBadRequest, err)
			return
		}
		writeActionOK(w, record.ID, "PRD approved", map[string]string{"source": source, "revision": meta.ApprovedRevision, "approved_prd": record.ApprovedPRDPath})
	default:
		http.NotFound(w, r)
	}
}

func (s *Server) handleRunJobAction(w http.ResponseWriter, r *http.Request, record runpkg.Record, parts []string) {
	action := parts[0]
	job := s.jobs.Start(r.Context(), action, record.ID, "", func(ctx context.Context) (string, map[string]string, error) {
		unlock, ok, busy := s.runMux.TryLock(record.ID, action)
		if !ok {
			return "run is busy", nil, fmt.Errorf("run %q is already running %s", record.ID, busy)
		}
		defer unlock()
		switch action {
		case "propose":
			idea := readOptional(record.IdeaPath)
			if strings.TrimSpace(idea) == "" {
				return "idea missing", nil, fmt.Errorf("idea.md is empty for run %q", record.ID)
			}
			artifacts, err := s.generateProposalsForRun(ctx, record, idea)
			return "proposals generated", artifacts, err
		case "plan":
			artifacts, err := s.generateTaskGraph(ctx, record, truthy(r.URL.Query().Get("from_approved_plan")))
			return "task graph generated", artifacts, err
		case "approve-tasks":
			artifacts, err := s.approveTasks(record)
			return "tasks approved", artifacts, err
		case "run":
			artifacts, err := s.runAllTasks(ctx, record)
			return "run completed", artifacts, err
		case "review":
			graph, err := taskgraph.Load(record.TaskGraphPath)
			if err != nil {
				return "task graph missing", nil, err
			}
			reviews := map[string]string{}
			for _, task := range graph.Tasks {
				result, err := s.reviewTask(ctx, record, task)
				if err != nil {
					return "review failed", reviews, err
				}
				reviews[task.ID] = result.JSONPath
			}
			return "tasks reviewed", reviews, nil
		default:
			return "", nil, fmt.Errorf("unknown action %q", action)
		}
	})
	writeJSON(w, http.StatusAccepted, job)
}

func (s *Server) handleTaskJobAction(w http.ResponseWriter, r *http.Request, record runpkg.Record, taskID, action string) {
	if action == "retry_task" || action == "retry_validation" || action == "retry_review" {
		if err := validateTaskRetryable(record, taskID); err != nil {
			writeError(w, http.StatusBadRequest, err)
			return
		}
	}
	job := s.jobs.Start(r.Context(), action, record.ID, "", func(ctx context.Context) (string, map[string]string, error) {
		lockName := action + ":" + taskID
		unlock, ok, busy := s.runMux.TryLock(record.ID, lockName)
		if !ok {
			return "run is busy", nil, fmt.Errorf("run %q is already running %s", record.ID, busy)
		}
		defer unlock()
		switch action {
		case "run_task":
			artifacts, err := s.runOneTask(ctx, record, taskID)
			if err != nil {
				return "task failed", artifacts, err
			}
			return "task completed", artifacts, err
		case "review_task":
			graph, err := taskgraph.Load(record.TaskGraphPath)
			if err != nil {
				return "task graph missing", nil, err
			}
			task, ok := taskgraph.FindTask(graph, taskID)
			if !ok {
				return "task missing", nil, fmt.Errorf("task %q was not found", taskID)
			}
			result, err := s.reviewTask(ctx, record, task)
			if err != nil {
				return "review failed", nil, err
			}
			return "task reviewed", map[string]string{"review": result.JSONPath}, nil
		case "retry_task":
			reviewOnly, err := s.prepareTaskRetry(record, taskID)
			if err != nil {
				return "task retry rejected", nil, err
			}
			artifacts := map[string]string{}
			if !reviewOnly {
				artifacts, err = s.runOneTask(ctx, record, taskID)
			}
			taskStatus := scheduler.TaskCompleted
			if err == nil {
				reviewArtifacts, reviewErr := s.retryTaskReview(ctx, record, taskID)
				for key, value := range reviewArtifacts {
					artifacts[key] = value
				}
				err = reviewErr
				if err == nil {
					switch reviewArtifacts["verdict"] {
					case "pass", "pass_with_notes":
						err = s.syncAcceptedTask(ctx, record, taskID)
						if err == nil {
							taskStatus = scheduler.TaskAccepted
						}
					default:
						err = fmt.Errorf("review verdict is %s", reviewArtifacts["verdict"])
					}
				}
			}
			s.finishTaskRetry(record, taskID, taskStatus, artifacts, err)
			if err != nil {
				return "task retry failed", artifacts, err
			}
			return "task retry completed", artifacts, err
		case "retry_validation":
			artifacts, err := s.retryTaskValidation(ctx, record, taskID)
			if err != nil {
				return "validation retry failed", artifacts, err
			}
			return "validation retry completed", artifacts, nil
		case "retry_review":
			artifacts, err := s.retryTaskReview(ctx, record, taskID)
			if err != nil {
				return "review retry failed", artifacts, err
			}
			return "review retry completed", artifacts, nil
		default:
			return "", nil, fmt.Errorf("unknown action %q", action)
		}
	})
	writeJSON(w, http.StatusAccepted, job)
}

func (s *Server) syncAcceptedTask(ctx context.Context, record runpkg.Record, taskID string) error {
	graph, err := taskgraph.Load(record.TaskGraphPath)
	if err != nil {
		return err
	}
	task, ok := taskgraph.FindTask(graph, taskID)
	if !ok {
		return fmt.Errorf("task %q was not found", taskID)
	}
	_, err = runintegration.SyncAccepted(ctx, s.continuousIntegrationOptions(record), task)
	return err
}

func (s *Server) continuousIntegrationOptions(record runpkg.Record) runintegration.Options {
	repair := s.integrationRepairer(record)
	return runintegration.Options{
		Project:      s.opts.Project,
		Run:          record,
		BranchPrefix: s.branchPrefix(),
		WorktreesDir: s.opts.Paths.WorktreesDir,
		Repairer: func(ctx context.Context, req runintegration.RepairRequest) error {
			return repair(ctx, integrator.RepairRequest{
				Run:           req.Run,
				TaskID:        req.Task.ID,
				TaskTitle:     req.Task.Title,
				FinalBranch:   req.IntegrationBranch,
				FinalWorktree: req.IntegrationWorktree,
				TaskBranch:    req.TaskBranch,
				Commit:        req.Commit,
				Error:         req.Error,
			})
		},
		Validator: func(ctx context.Context, worktree string, task taskgraph.Task) error {
			if err := runner.BootstrapNPMDependencies(ctx, record, task.ID, worktree); err != nil {
				return err
			}
			result := tester.Run(ctx, task.ID, worktree, task.ValidationCommands)
			if result.Status != "pass" {
				return fmt.Errorf("validation status is %s: %s", result.Status, result.FailureReason)
			}
			return nil
		},
		Reviewer: func(ctx context.Context, worktree string, task taskgraph.Task) error {
			clean, err := argoragit.WorktreeClean(ctx, worktree)
			if err != nil {
				return err
			}
			if !clean {
				if _, commitErr := argoragit.CommitAll(ctx, worktree, fmt.Sprintf("chore(integration): auto-commit repair leftovers for %s\n\nArgora-Task-ID: %s", task.ID, task.ID)); commitErr != nil {
					return fmt.Errorf("integration repair for %s left uncommitted files and auto-commit failed: %w", task.ID, commitErr)
				}
			}
			_ = trace.AppendEvent(record.Path, trace.Event{Type: "integration_repair_review_finished", RunID: record.ID, TaskID: task.ID, Status: "pass", Message: "repair commit is clean after task validation"})
			return nil
		},
	}
}

func validateTaskRetryable(record runpkg.Record, taskID string) error {
	if submitSummary(record.Path).Status == "submitted" {
		return fmt.Errorf("run %q has already been submitted; create a new run instead of retrying tasks", record.ID)
	}
	status, err := loadRunStatus(filepath.Join(record.Path, "run-status.json"))
	if err != nil {
		return err
	}
	for _, task := range status.Tasks {
		if task.ID != taskID {
			continue
		}
		switch task.Status {
		case scheduler.TaskFailed, scheduler.TaskBlocked, scheduler.TaskInterrupted:
			return nil
		case scheduler.TaskCompleted:
			if completedTaskRetryNeedsReview(record, taskID) {
				return nil
			}
			return fmt.Errorf("task %q cannot be retried from status %q", taskID, task.Status)
		default:
			return fmt.Errorf("task %q cannot be retried from status %q", taskID, task.Status)
		}
	}
	return fmt.Errorf("task %q was not found", taskID)
}

func (s *Server) prepareTaskRetry(record runpkg.Record, taskID string) (bool, error) {
	if submitSummary(record.Path).Status == "submitted" {
		return false, fmt.Errorf("run %q has already been submitted; create a new run instead of retrying tasks", record.ID)
	}
	statusPath := filepath.Join(record.Path, "run-status.json")
	status, err := loadRunStatus(statusPath)
	if err != nil {
		return false, err
	}
	found := false
	reviewOnly := false
	for i := range status.Tasks {
		if status.Tasks[i].ID != taskID {
			continue
		}
		found = true
		switch status.Tasks[i].Status {
		case scheduler.TaskFailed, scheduler.TaskBlocked, scheduler.TaskInterrupted:
			status.Tasks[i].Status = scheduler.TaskPending
			status.Tasks[i].Phase = "queued"
			status.Tasks[i].Error = ""
			status.Tasks[i].FinishedAt = ""
			status.Tasks[i].DurationMS = 0
			status.Tasks[i].LastEventAt = time.Now().Format(time.RFC3339Nano)
		case scheduler.TaskCompleted:
			if !completedTaskRetryNeedsReview(record, taskID) {
				return false, fmt.Errorf("task %q cannot be retried from status %q", taskID, status.Tasks[i].Status)
			}
			reviewOnly = true
			status.Tasks[i].Phase = "review"
			status.Tasks[i].Error = ""
			status.Tasks[i].FinishedAt = ""
			status.Tasks[i].LastEventAt = time.Now().Format(time.RFC3339Nano)
		default:
			return false, fmt.Errorf("task %q cannot be retried from status %q", taskID, status.Tasks[i].Status)
		}
	}
	if !found {
		return false, fmt.Errorf("task %q was not found", taskID)
	}
	status.Status = scheduler.RunRunning
	status.Phase = "queued"
	status.FinishedAt = ""
	if err := scheduler.WriteStatus(statusPath, status); err != nil {
		return false, err
	}
	scheduler.SyncQueueTaskStarted(record, taskID)
	_ = trace.AppendEvent(record.Path, trace.Event{Type: "task_retry_requested", RunID: record.ID, TaskID: taskID, Status: scheduler.TaskPending, ArtifactPaths: map[string]string{"run_status": statusPath}})
	return reviewOnly, nil
}

func completedTaskRetryNeedsReview(record runpkg.Record, taskID string) bool {
	result, err := loadTestResult(filepath.Join(record.Path, "tests", taskID+"-test.json"))
	if err != nil || result.Status != "pass" {
		return false
	}
	queue, err := workqueue.Load(workqueue.Path(record.Path))
	if err != nil {
		return false
	}
	for _, item := range queue.Items {
		if item.ID == taskID {
			return item.Status == workqueue.StatusBlocked
		}
	}
	return false
}

func (s *Server) finishTaskRetry(record runpkg.Record, taskID, taskStatus string, artifacts map[string]string, runErr error) {
	statusPath := filepath.Join(record.Path, "run-status.json")
	status, err := loadRunStatus(statusPath)
	if err != nil {
		return
	}
	now := time.Now().Format(time.RFC3339Nano)
	for i := range status.Tasks {
		if status.Tasks[i].ID != taskID {
			continue
		}
		status.Tasks[i].LastEventAt = now
		status.Tasks[i].FinishedAt = now
		if status.Tasks[i].StartedAt == "" {
			status.Tasks[i].StartedAt = now
		}
		if artifacts != nil {
			if status.Tasks[i].ArtifactPaths == nil {
				status.Tasks[i].ArtifactPaths = map[string]string{}
			}
			for key, value := range artifacts {
				status.Tasks[i].ArtifactPaths[key] = value
			}
		}
		if runErr != nil {
			status.Tasks[i].Status = scheduler.TaskFailed
			status.Tasks[i].Phase = "failed"
			status.Tasks[i].Error = runErr.Error()
		} else {
			status.Tasks[i].Status = taskStatus
			status.Tasks[i].Phase = taskStatus
			status.Tasks[i].Error = ""
		}
		scheduler.SyncQueueTaskFinished(record, &status.Tasks[i])
		break
	}
	status.Status = scheduler.Aggregate(status.Tasks)
	status.Phase = status.Status
	status.FinishedAt = now
	status.LastEventAt = now
	_ = scheduler.WriteStatus(statusPath, status)
}

func (s *Server) handleDecisionResolveAction(w http.ResponseWriter, r *http.Request, record runpkg.Record, decisionID string) {
	var body struct {
		Choice string `json:"choice"`
		Note   string `json:"note"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeErrorMessage(w, http.StatusBadRequest, "invalid JSON request body")
		return
	}
	body.Choice = strings.TrimSpace(body.Choice)
	if body.Choice == "" {
		writeErrorMessage(w, http.StatusBadRequest, "choice is required")
		return
	}
	result, err := decisionflow.Resolve(decisionflow.ResolveInput{
		Record:            record,
		ProjectMemoryPath: s.opts.ProjectMemoryPath,
		DecisionID:        decisionID,
		Choice:            body.Choice,
		Note:              body.Note,
	})
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	writeActionOK(w, record.ID, "decision resolved", result.Artifacts)
}

func (s *Server) handleIntegrateAction(w http.ResponseWriter, r *http.Request, record runpkg.Record) {
	if !fileExists(record.TasksApprovedPath) {
		writeErrorMessage(w, http.StatusBadRequest, fmt.Sprintf("tasks are not approved for run %q", record.ID))
		return
	}
	result, err := integrator.Prepare(r.Context(), integrator.Options{
		Project:      s.opts.Project,
		Run:          record,
		BranchPrefix: s.branchPrefix(),
		WorktreesDir: s.opts.Paths.WorktreesDir,
		Repairer:     s.integrationRepairer(record),
	})
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	_ = trace.AppendEvent(record.Path, trace.Event{
		Type:    "integration_prepared",
		RunID:   record.ID,
		Status:  result.Readiness,
		Message: result.Path,
		ArtifactPaths: map[string]string{
			"integration_report": result.Path,
			"final_worktree":     result.FinalWorktree,
		},
	})
	artifacts := map[string]string{
		"integration_report": result.Path,
		"final_branch":       result.FinalBranch,
		"final_worktree":     result.FinalWorktree,
	}
	if result.Readiness == integrator.ReadinessReady {
		decision := finalSubmitDecision(record, result)
		path, requested, err := ensureDecision(record.Path, decision)
		if err != nil {
			writeError(w, http.StatusInternalServerError, err)
			return
		}
		artifacts["decision"] = path
		if requested {
			_ = trace.AppendEvent(record.Path, trace.Event{Type: "decision_requested", RunID: record.ID, Status: scheduler.RunNeedsHumanDecision, Message: path, ArtifactPaths: map[string]string{"decision": path}})
		}
		refreshRunStatusDecisions(record.Path)
	}
	writeActionOK(w, record.ID, "integration prepared", artifacts)
}

func (s *Server) handleSubmitAction(w http.ResponseWriter, r *http.Request, record runpkg.Record) {
	if err := validateSubmitReady(r.Context(), record, s.opts.Project, s.branchPrefix()); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	finalBranch := argoragit.FinalBranchName(s.branchPrefix(), record.ID)
	targetBranch, err := argoragit.CurrentBranch(r.Context(), s.opts.Project.RepoPath)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	_ = trace.AppendEvent(record.Path, trace.Event{Type: "submit_started", RunID: record.ID, Status: "running", Message: finalBranch})
	commit, err := argoragit.MergeBranch(r.Context(), s.opts.Project.RepoPath, finalBranch, fmt.Sprintf("argora: submit %s", record.ID))
	if err != nil {
		_ = trace.AppendEvent(record.Path, trace.Event{Type: "submit_finished", RunID: record.ID, Status: "fail", Message: trace.Summarize(err.Error())})
		writeError(w, http.StatusBadRequest, err)
		return
	}
	_ = trace.AppendEvent(record.Path, trace.Event{Type: "submit_finished", RunID: record.ID, Status: "completed", Message: commit, Data: map[string]string{
		"final_branch":  finalBranch,
		"target_branch": targetBranch,
		"commit":        commit,
	}})
	writeActionOK(w, record.ID, "submitted final branch", map[string]string{
		"final_branch":  finalBranch,
		"target_branch": targetBranch,
		"commit":        commit,
	})
}

func (s *Server) handleSubmitInspection(w http.ResponseWriter, r *http.Request, record runpkg.Record, parts []string) {
	if len(parts) != 1 || parts[0] != "readiness" {
		http.NotFound(w, r)
		return
	}
	readiness := submitReadiness(r.Context(), record, s.opts.Project, s.branchPrefix())
	writeJSON(w, http.StatusOK, readiness)
}

func (s *Server) handleReleaseInspection(w http.ResponseWriter, r *http.Request, record runpkg.Record, parts []string) {
	if len(parts) != 1 || parts[0] != "readiness" {
		http.NotFound(w, r)
		return
	}
	writeJSON(w, http.StatusOK, releaseReadiness(r.Context(), record, s.opts.Project, s.branchPrefix()))
}

func (s *Server) handleRunHealth(w http.ResponseWriter, r *http.Request, record runpkg.Record, parts []string) {
	if len(parts) != 0 {
		http.NotFound(w, r)
		return
	}
	status, _ := loadRunStatus(filepath.Join(record.Path, "run-status.json"))
	events, _, _ := loadEvents(trace.EventsPath(record.Path))
	logs := []AgentLogItem{}
	if matches, err := filepath.Glob(filepath.Join(trace.AgentLogsPath(record.Path), "*.json")); err == nil {
		sort.Strings(matches)
		for _, path := range matches {
			if item, err := readAgentLogItem(path); err == nil {
				logs = append(logs, item)
			}
		}
	}
	response := map[string]any{
		"run_id":            record.ID,
		"runtime":           s.runRuntime(record, status),
		"status":            status.Status,
		"phase":             status.Phase,
		"pending_decisions": pendingDecisionDetails(record.Path),
		"agent_logs":        summarizeAgentLogs(logs),
		"submit_readiness":  submitReadiness(r.Context(), record, s.opts.Project, s.branchPrefix()),
		"integration_state": integrationStateSummary(record.Path),
	}
	if len(events) > 0 {
		response["latest_event"] = events[len(events)-1]
	}
	writeJSON(w, http.StatusOK, response)
}

func (s *Server) handleWorktreeHealth(w http.ResponseWriter, r *http.Request, record runpkg.Record, parts []string) {
	if len(parts) != 1 || parts[0] != "health" {
		http.NotFound(w, r)
		return
	}
	items := []WorktreeHealth{}
	graph, err := taskgraph.Load(record.TaskGraphPath)
	if err == nil {
		for _, task := range graph.Tasks {
			path := argoragit.WorktreePath(s.opts.Paths.WorktreesDir, s.opts.Project.ID, record.ID, task.ID)
			branch := argoragit.BranchName(s.branchPrefix(), record.ID, task.ID)
			items = append(items, s.inspectWorktree(r.Context(), "task", task.ID, path, branch))
		}
	}
	integration := integrationSummary(filepath.Join(record.Path, "integration-report.md"))
	if state, err := runintegration.Load(record.Path); err == nil && strings.TrimSpace(state.Worktree) != "" {
		items = append(items, s.inspectWorktree(r.Context(), "integration", "", state.Worktree, state.Branch))
	}
	if strings.TrimSpace(integration.FinalWorktree) != "" {
		items = append(items, s.inspectWorktree(r.Context(), "final", "", integration.FinalWorktree, integration.FinalBranch))
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"run_id":        record.ID,
		"worktrees_dir": s.opts.Paths.WorktreesDir,
		"items":         items,
	})
}

func (s *Server) inspectWorktree(ctx context.Context, role, taskID, path, branch string) WorktreeHealth {
	item := WorktreeHealth{Role: role, TaskID: taskID, Path: path, Branch: branch}
	info, err := os.Stat(path)
	if err != nil {
		item.Error = err.Error()
	} else {
		item.Exists = true
		item.IsDir = info.IsDir()
		if info.IsDir() {
			clean, cleanErr := argoragit.WorktreeClean(ctx, path)
			if cleanErr != nil {
				item.Error = cleanErr.Error()
			} else {
				item.Clean = clean
			}
		}
	}
	if strings.TrimSpace(branch) != "" {
		exists, branchErr := argoragit.BranchExists(ctx, s.opts.Project.RepoPath, branch)
		if branchErr == nil {
			item.BranchExists = exists
		} else if item.Error == "" {
			item.Error = branchErr.Error()
		}
	}
	return item
}

func (s *Server) handleCleanupPreview(w http.ResponseWriter, r *http.Request, record runpkg.Record, parts []string) {
	if len(parts) != 1 || parts[0] != "preview" {
		http.NotFound(w, r)
		return
	}
	jobDir := filepath.Join(s.opts.ProjectMemoryPath, "jobs")
	orphanWorktrees := []string{}
	runWorktrees := filepath.Join(s.opts.Paths.WorktreesDir, s.opts.Project.ID, record.ID)
	if entries, err := os.ReadDir(runWorktrees); err == nil {
		graph, _ := taskgraph.Load(record.TaskGraphPath)
		known := knownRunWorktrees(graph)
		for _, entry := range entries {
			if entry.IsDir() && !known[entry.Name()] {
				orphanWorktrees = append(orphanWorktrees, filepath.Join(runWorktrees, entry.Name()))
			}
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"run_id":   record.ID,
		"readonly": true,
		"jobs": map[string]any{
			"path":  jobDir,
			"count": countFiles(filepath.Join(jobDir, "*.json")),
		},
		"run_artifacts": map[string]any{
			"path":  record.Path,
			"files": countFiles(filepath.Join(record.Path, "*")),
		},
		"orphan_worktrees": orphanWorktrees,
	})
}

func (s *Server) handleGlobalCleanupPreview(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		methodNotAllowed(w)
		return
	}
	records, err := runpkg.List(s.opts.ProjectMemoryPath)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	runSummaries := []map[string]any{}
	orphanWorktrees := []string{}
	for _, record := range records {
		runWorktrees := filepath.Join(s.opts.Paths.WorktreesDir, s.opts.Project.ID, record.ID)
		orphanCount := 0
		if entries, err := os.ReadDir(runWorktrees); err == nil {
			graph, _ := taskgraph.Load(record.TaskGraphPath)
			known := knownRunWorktrees(graph)
			for _, entry := range entries {
				if entry.IsDir() && !known[entry.Name()] {
					orphanCount++
					orphanWorktrees = append(orphanWorktrees, filepath.Join(runWorktrees, entry.Name()))
				}
			}
		}
		runSummaries = append(runSummaries, map[string]any{
			"run_id":            record.ID,
			"path":              record.Path,
			"artifact_files":    countFiles(filepath.Join(record.Path, "*")),
			"orphan_worktrees":  orphanCount,
			"has_work_queue":    fileExists(workqueue.Path(record.Path)),
			"has_final_report":  fileExists(filepath.Join(record.Path, "final-report.md")),
			"has_approved_prd":  fileExists(record.ApprovedPRDPath),
			"has_approved_plan": fileExists(record.ApprovedPath),
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":               true,
		"readonly":         true,
		"project_id":       s.opts.Project.ID,
		"project_memory":   s.opts.ProjectMemoryPath,
		"jobs":             map[string]any{"path": filepath.Join(s.opts.ProjectMemoryPath, "jobs"), "count": countFiles(filepath.Join(s.opts.ProjectMemoryPath, "jobs", "*.json"))},
		"runs":             runSummaries,
		"orphan_worktrees": orphanWorktrees,
	})
}

func knownRunWorktrees(graph taskgraph.Graph) map[string]bool {
	known := map[string]bool{"integration": true, "final": true}
	for _, task := range graph.Tasks {
		known[task.ID] = true
		known[task.ID+"-base"] = true
	}
	return known
}

func (s *Server) handleReportAction(w http.ResponseWriter, record runpkg.Record) {
	result, err := report.Generate(report.Options{
		Project:           s.opts.Project,
		ProjectMemoryPath: s.opts.ProjectMemoryPath,
		Run:               record,
		WorktreesDir:      s.opts.Paths.WorktreesDir,
		BranchPrefix:      s.branchPrefix(),
	})
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	_ = trace.AppendEvent(record.Path, trace.Event{
		Type:    "report_generated",
		RunID:   record.ID,
		Status:  "completed",
		Message: result.Path,
		ArtifactPaths: map[string]string{
			"final_report": result.Path,
		},
	})
	writeActionOK(w, record.ID, "report generated", map[string]string{"final_report": result.Path})
}

type RunListItem struct {
	ID                string                  `json:"id"`
	Summary           string                  `json:"summary,omitempty"`
	Status            string                  `json:"status,omitempty"`
	Phase             string                  `json:"phase,omitempty"`
	StartedAt         string                  `json:"started_at,omitempty"`
	FinishedAt        string                  `json:"finished_at,omitempty"`
	LastEventAt       string                  `json:"last_event_at,omitempty"`
	HasProposals      bool                    `json:"has_proposals"`
	HasApprovedPlan   bool                    `json:"has_approved_plan"`
	HasPRD            bool                    `json:"has_prd"`
	HasApprovedPRD    bool                    `json:"has_approved_prd"`
	HasTaskGraph      bool                    `json:"has_task_graph"`
	HasIntegration    bool                    `json:"has_integration"`
	HasReport         bool                    `json:"has_report"`
	IntegrationPath   string                  `json:"integration_path"`
	ReportPath        string                  `json:"report_path"`
	RunStatusPath     string                  `json:"run_status_path"`
	PendingDecisions  int                     `json:"pending_decisions"`
	IntegrationStatus string                  `json:"integration_status,omitempty"`
	SubmitStatus      string                  `json:"submit_status,omitempty"`
	TokenUsage        trace.TokenUsageSummary `json:"token_usage"`
	Language          LanguageSummary         `json:"language"`
}

type RunDetail struct {
	RunListItem
	Status           scheduler.Status     `json:"status_snapshot"`
	StatusMissing    bool                 `json:"status_missing"`
	Runtime          RunRuntime           `json:"runtime"`
	PendingDecisions []decisions.Decision `json:"pending_decisions_detail"`
	Integration      IntegrationSummary   `json:"integration"`
	IntegrationState IntegrationStateView `json:"integration_state"`
	Submit           SubmitSummary        `json:"submit"`
	Artifacts        map[string]string    `json:"artifacts"`
}

type LanguageSummary struct {
	Missing             bool   `json:"missing"`
	OwnerLanguage       string `json:"owner_language,omitempty"`
	EngineeringLanguage string `json:"engineering_language,omitempty"`
	Source              string `json:"source,omitempty"`
	Path                string `json:"path,omitempty"`
}

type RunRuntime = runsummary.Runtime

type IntegrationSummary struct {
	Path          string `json:"path"`
	Readiness     string `json:"readiness,omitempty"`
	FinalBranch   string `json:"final_branch,omitempty"`
	FinalWorktree string `json:"final_worktree,omitempty"`
	Missing       bool   `json:"missing"`
}

type IntegrationStateView struct {
	Missing         bool     `json:"missing"`
	Path            string   `json:"path,omitempty"`
	Branch          string   `json:"branch,omitempty"`
	Worktree        string   `json:"worktree,omitempty"`
	BaseCommit      string   `json:"base_commit,omitempty"`
	HeadCommit      string   `json:"head_commit,omitempty"`
	IntegratedCount int      `json:"integrated_count"`
	IntegratedTasks []string `json:"integrated_tasks,omitempty"`
	PendingSync     []string `json:"pending_sync,omitempty"`
	RepairAttempts  int      `json:"repair_attempts,omitempty"`
	Blocker         string   `json:"blocker,omitempty"`
	UpdatedAt       string   `json:"updated_at,omitempty"`
}

func integrationStateSummary(runPath string) IntegrationStateView {
	state, err := runintegration.Load(runPath)
	if err != nil {
		return IntegrationStateView{Missing: true, Path: runintegration.Path(runPath)}
	}
	tasks := make([]string, 0, len(state.IntegratedTasks))
	for id := range state.IntegratedTasks {
		tasks = append(tasks, id)
	}
	sort.Strings(tasks)
	return IntegrationStateView{
		Path:            runintegration.Path(runPath),
		Branch:          state.Branch,
		Worktree:        state.Worktree,
		BaseCommit:      state.BaseCommit,
		HeadCommit:      state.HeadCommit,
		IntegratedCount: len(tasks),
		IntegratedTasks: tasks,
		PendingSync:     state.PendingSync,
		RepairAttempts:  state.RepairAttempts,
		Blocker:         state.Blocker,
		UpdatedAt:       state.UpdatedAt,
	}
}

func languageSummary(runPath string) LanguageSummary {
	artifact, err := language.Load(runPath)
	if err != nil {
		return LanguageSummary{Missing: true, Path: language.Path(runPath)}
	}
	return LanguageSummary{
		OwnerLanguage:       artifact.OwnerLanguage,
		EngineeringLanguage: artifact.EngineeringLanguage,
		Source:              artifact.Source,
		Path:                language.Path(runPath),
	}
}

type SubmitSummary struct {
	Status string `json:"status"`
	Commit string `json:"commit,omitempty"`
	Time   string `json:"time,omitempty"`
}

type SubmitReadiness struct {
	Ready          bool     `json:"ready"`
	Readiness      string   `json:"readiness"`
	Blockers       []string `json:"blockers,omitempty"`
	RunStatus      string   `json:"run_status,omitempty"`
	Integration    string   `json:"integration,omitempty"`
	FinalBranch    string   `json:"final_branch,omitempty"`
	BranchExists   bool     `json:"branch_exists"`
	Decision       string   `json:"decision,omitempty"`
	DecisionChoice string   `json:"decision_choice,omitempty"`
	WorktreeClean  bool     `json:"worktree_clean"`
}

type ReleaseReadiness struct {
	RunID             string                `json:"run_id"`
	TestReady         bool                  `json:"test_ready"`
	StagingReady      bool                  `json:"staging_ready"`
	ProductionReady   bool                  `json:"production_ready"`
	Readiness         string                `json:"readiness"`
	SubmitReadiness   SubmitReadiness       `json:"submit_readiness"`
	ExternalGates     []ExternalServiceGate `json:"external_gates,omitempty"`
	Blockers          []string              `json:"blockers,omitempty"`
	ManualGates       []string              `json:"manual_gates,omitempty"`
	MockAccepted      []string              `json:"mock_accepted,omitempty"`
	Recommendation    string                `json:"recommendation"`
	SubmittedCommit   string                `json:"submitted_commit,omitempty"`
	SubmittedAt       string                `json:"submitted_at,omitempty"`
	SubmittedToBranch string                `json:"submitted_to_branch,omitempty"`
	NotPushed         bool                  `json:"not_pushed"`
}

type ExternalServiceGate struct {
	ID          string   `json:"id"`
	Label       string   `json:"label"`
	Status      string   `json:"status"`
	Requirement string   `json:"requirement"`
	Evidence    []string `json:"evidence,omitempty"`
}

type WorktreeHealth struct {
	TaskID       string `json:"task_id,omitempty"`
	Role         string `json:"role"`
	Path         string `json:"path"`
	Branch       string `json:"branch,omitempty"`
	Exists       bool   `json:"exists"`
	IsDir        bool   `json:"is_dir"`
	Clean        bool   `json:"clean"`
	BranchExists bool   `json:"branch_exists"`
	Error        string `json:"error,omitempty"`
}

type RunHistory struct {
	RunID         string             `json:"run_id"`
	Summary       string             `json:"summary,omitempty"`
	Status        string             `json:"status,omitempty"`
	Phase         string             `json:"phase,omitempty"`
	SourceIdea    runpkg.SourceIdea  `json:"source_idea,omitempty"`
	Tasks         int                `json:"tasks"`
	Attempts      int                `json:"attempts"`
	Decisions     int                `json:"decisions"`
	Repairs       int                `json:"repairs"`
	Events        []trace.Event      `json:"events"`
	LatestEvent   trace.Event        `json:"latest_event,omitempty"`
	EventsPath    string             `json:"events_path"`
	EventsSkipped int                `json:"events_skipped"`
	Integration   IntegrationSummary `json:"integration"`
	Submit        SubmitSummary      `json:"submit"`
	Artifacts     map[string]string  `json:"artifacts"`
}

type IdeaItem struct {
	ID              string `json:"id"`
	Title           string `json:"title"`
	Status          string `json:"status"`
	CurrentRevision string `json:"current_revision"`
	CreatedAt       string `json:"created_at"`
	UpdatedAt       string `json:"updated_at"`
	Path            string `json:"path"`
	IdeaPath        string `json:"idea_path"`
	Content         string `json:"content,omitempty"`
}

type ProposalItem struct {
	ID              string           `json:"id"`
	Title           string           `json:"title"`
	CurrentRevision string           `json:"current_revision"`
	Status          string           `json:"status"`
	Path            string           `json:"path"`
	Content         string           `json:"content,omitempty"`
	Reviews         []ProposalReview `json:"reviews,omitempty"`
}

type ProposalReview struct {
	Name    string `json:"name"`
	Path    string `json:"path"`
	Content any    `json:"content,omitempty"`
}

type AttemptSummary struct {
	ID        string            `json:"id"`
	Path      string            `json:"path"`
	Artifacts map[string]string `json:"artifacts"`
}

type RepairSummary struct {
	Path    string        `json:"path,omitempty"`
	Name    string        `json:"name,omitempty"`
	Events  []trace.Event `json:"events,omitempty"`
	Missing bool          `json:"missing,omitempty"`
}

type TaskInspectionSummary struct {
	TaskID            string               `json:"task_id"`
	Title             string               `json:"title,omitempty"`
	AssignedAgent     string               `json:"assigned_agent,omitempty"`
	Status            scheduler.TaskStatus `json:"status,omitempty"`
	Branch            string               `json:"branch"`
	Worktree          string               `json:"worktree"`
	LatestAttempt     AttemptSummary       `json:"latest_attempt,omitempty"`
	ValidationSummary map[string]any       `json:"validation_summary,omitempty"`
	ReviewSummary     map[string]any       `json:"review_summary,omitempty"`
	Amendments        []AmendmentSummary   `json:"amendments,omitempty"`
	Artifacts         map[string]string    `json:"artifacts,omitempty"`
	Missing           map[string]bool      `json:"missing,omitempty"`
}

type AmendmentSummary struct {
	ID                  string   `json:"id"`
	TaskID              string   `json:"task_id"`
	Attempt             int      `json:"attempt"`
	Status              string   `json:"status"`
	RiskLevel           string   `json:"risk_level"`
	DecisionRequired    bool     `json:"decision_required"`
	RequestedFiles      []string `json:"requested_files"`
	Reason              string   `json:"reason"`
	SourceFailure       string   `json:"source_failure,omitempty"`
	ExpectedRetryTarget string   `json:"expected_retry_target,omitempty"`
	CreatedAt           string   `json:"created_at,omitempty"`
	Path                string   `json:"path,omitempty"`
}

type FileEntry struct {
	Path  string `json:"path"`
	Size  int64  `json:"size"`
	IsDir bool   `json:"is_dir"`
}

func (s *Server) runListItem(record runpkg.Record) RunListItem {
	status, _ := loadRunStatus(filepath.Join(record.Path, "run-status.json"))
	pending, _ := decisions.PendingList(record.Path)
	integration := integrationSummary(filepath.Join(record.Path, "integration-report.md"))
	submit := submitSummary(record.Path)
	tokenUsage := trace.AggregateTokenUsage(record.Path)
	return RunListItem{
		ID:                record.ID,
		Summary:           record.Summary,
		Status:            status.Status,
		Phase:             status.Phase,
		StartedAt:         status.StartedAt,
		FinishedAt:        status.FinishedAt,
		LastEventAt:       status.LastEventAt,
		HasProposals:      record.HasProposals,
		HasApprovedPlan:   record.HasApprovedPlan,
		HasPRD:            fileExists(record.PRDPath),
		HasApprovedPRD:    fileExists(record.ApprovedPRDPath),
		HasTaskGraph:      record.HasTaskGraph,
		HasIntegration:    fileExists(integration.Path),
		HasReport:         fileExists(filepath.Join(record.Path, "final-report.md")),
		IntegrationPath:   integration.Path,
		ReportPath:        filepath.Join(record.Path, "final-report.md"),
		RunStatusPath:     filepath.Join(record.Path, "run-status.json"),
		PendingDecisions:  len(pending),
		IntegrationStatus: integration.Readiness,
		SubmitStatus:      submit.Status,
		TokenUsage:        tokenUsage,
		Language:          languageSummary(record.Path),
	}
}

func (s *Server) runRuntime(record runpkg.Record, status scheduler.Status) RunRuntime {
	activeJobID := ""
	if job, ok := s.jobs.ActiveRunJob(record.ID); ok {
		activeJobID = job.ID
	}
	return runsummary.Summarize(runsummary.Input{Record: record, Status: status, ActiveJobID: activeJobID})
}

func submitReadiness(ctx context.Context, record runpkg.Record, project registry.Project, branchPrefix string) SubmitReadiness {
	finalBranch := argoragit.FinalBranchName(branchPrefix, record.ID)
	out := SubmitReadiness{FinalBranch: finalBranch, WorktreeClean: false}
	status, err := loadRunStatus(filepath.Join(record.Path, "run-status.json"))
	if err != nil {
		out.Blockers = append(out.Blockers, "run-status.json is missing or invalid: "+err.Error())
	} else {
		out.RunStatus = status.Status
		if status.Status != scheduler.RunCompleted {
			out.Blockers = append(out.Blockers, fmt.Sprintf("run is %s, not completed", emptyDash(status.Status)))
		}
	}
	integration := integrationSummary(filepath.Join(record.Path, "integration-report.md"))
	out.Integration = integration.Readiness
	if integration.Missing {
		out.Blockers = append(out.Blockers, "integration report is missing")
	} else if integration.Readiness != integrator.ReadinessReady {
		out.Blockers = append(out.Blockers, "integration is not ready")
	}
	exists, err := argoragit.BranchExists(ctx, project.RepoPath, finalBranch)
	if err != nil {
		out.Blockers = append(out.Blockers, "final branch check failed: "+err.Error())
	} else {
		out.BranchExists = exists
		if !exists {
			out.Blockers = append(out.Blockers, fmt.Sprintf("final branch %q does not exist", finalBranch))
		}
	}
	decision, _, err := decisions.LoadByID(record.Path, "final-submit")
	if err != nil {
		out.Blockers = append(out.Blockers, "final-submit decision is required before submit: "+err.Error())
	} else {
		out.Decision = decision.Status
		out.DecisionChoice = decision.ResolvedChoice
		if decision.Status != decisions.StatusResolved || decision.ResolvedChoice != "submit" {
			out.Blockers = append(out.Blockers, fmt.Sprintf("final-submit decision must be resolved with choice submit; status=%s choice=%s", decision.Status, emptyDash(decision.ResolvedChoice)))
		}
	}
	clean, err := argoragit.WorktreeClean(ctx, project.RepoPath)
	if err != nil {
		out.Blockers = append(out.Blockers, "worktree clean check failed: "+err.Error())
	} else {
		out.WorktreeClean = clean
		if !clean {
			out.Blockers = append(out.Blockers, "project worktree is not clean")
		}
	}
	out.Ready = len(out.Blockers) == 0
	if out.Ready {
		out.Readiness = "ready"
	} else {
		out.Readiness = "blocked"
	}
	return out
}

func releaseReadiness(ctx context.Context, record runpkg.Record, project registry.Project, branchPrefix string) ReleaseReadiness {
	submit := submitReadiness(ctx, record, project, branchPrefix)
	submitted := submitSummary(record.Path)
	gates := externalServiceGates(record.Path)
	out := ReleaseReadiness{
		RunID:             record.ID,
		TestReady:         submit.Integration == integrator.ReadinessReady,
		StagingReady:      submit.Ready,
		ProductionReady:   submit.Ready && len(gates) == 0,
		SubmitReadiness:   submit,
		ExternalGates:     gates,
		SubmittedCommit:   submitted.Commit,
		SubmittedAt:       submitted.Time,
		SubmittedToBranch: "local current branch",
		NotPushed:         true,
	}
	for _, blocker := range submit.Blockers {
		out.Blockers = append(out.Blockers, "submit: "+blocker)
	}
	for _, gate := range gates {
		out.ManualGates = append(out.ManualGates, gate.Label+": "+gate.Requirement)
		if gate.Status == "mock_or_test_placeholder" {
			out.MockAccepted = append(out.MockAccepted, gate.Label)
		}
	}
	switch {
	case out.ProductionReady:
		out.Readiness = "production_ready"
		out.Recommendation = "Engineering and release gates are ready; submit is local only and no push has been performed."
	case out.StagingReady:
		out.Readiness = "staging_ready"
		out.Recommendation = "Local submit gates are ready. Resolve manual external service gates before production launch."
	case out.TestReady:
		out.Readiness = "test_ready"
		out.Recommendation = "Engineering validation is ready under test or mock configuration; final submit and/or external gates remain."
	default:
		out.Readiness = "blocked"
		out.Recommendation = "Resolve submit readiness blockers before treating this run as releasable."
	}
	return out
}

func externalServiceGates(runPath string) []ExternalServiceGate {
	text := strings.ToLower(strings.Join([]string{
		readOptional(filepath.Join(runPath, "final-report.md")),
		readOptional(filepath.Join(runPath, "integration-report.md")),
		readDirectoryText(filepath.Join(runPath, "tests")),
		readDirectoryText(filepath.Join(runPath, "reviews")),
	}, "\n"))
	specs := []struct {
		id          string
		label       string
		needles     []string
		requirement string
	}{
		{"stripe", "Stripe", []string{"stripe", "sk_test_", "pk_test_", "webhook secret", "payment"}, "Verify live/test Stripe keys, webhook secret, idempotency, and real payment flow."},
		{"oauth", "OAuth", []string{"oauth", "google client", "github client", "nextauth_url", "nextauth_secret"}, "Provide real OAuth provider credentials and verify callback URLs."},
		{"email", "Email/SMTP", []string{"smtp", "mail", "email notification"}, "Configure production email provider and verify delivery path."},
		{"database", "Production database", []string{"database_url", "postgres", "production database"}, "Verify production/staging DATABASE_URL, migrations, seed policy, and backup plan."},
		{"webhook", "Webhooks", []string{"webhook", "whsec_"}, "Verify webhook endpoint, signing secret, retry/idempotency behavior, and public routing."},
	}
	var gates []ExternalServiceGate
	seen := map[string]bool{}
	for _, spec := range specs {
		var evidence []string
		for _, needle := range spec.needles {
			if strings.Contains(text, strings.ToLower(needle)) {
				evidence = append(evidence, needle)
			}
		}
		if len(evidence) == 0 || seen[spec.id] {
			continue
		}
		seen[spec.id] = true
		status := "manual_verification_required"
		if containsAny(text, "placeholder", "mock", "test-only", "sk_test_", "pk_test_", "whsec_") {
			status = "mock_or_test_placeholder"
		}
		gates = append(gates, ExternalServiceGate{ID: spec.id, Label: spec.label, Status: status, Requirement: spec.requirement, Evidence: evidence})
	}
	return gates
}

func readDirectoryText(dir string) string {
	matches, _ := filepath.Glob(filepath.Join(dir, "*"))
	sort.Strings(matches)
	var b strings.Builder
	for _, path := range matches {
		info, err := os.Stat(path)
		if err != nil || info.IsDir() || info.Size() > maxFileContentBytes {
			continue
		}
		data, err := os.ReadFile(path)
		if err == nil {
			b.Write(data)
			b.WriteByte('\n')
		}
	}
	return b.String()
}

func taskAmendments(runPath, taskID string) []AmendmentSummary {
	matches, _ := filepath.Glob(filepath.Join(runPath, "task-graph-amendments", "*.json"))
	sort.Strings(matches)
	out := []AmendmentSummary{}
	for _, path := range matches {
		data, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		var amendment AmendmentSummary
		if json.Unmarshal(data, &amendment) != nil {
			continue
		}
		if strings.TrimSpace(taskID) != "" && amendment.TaskID != taskID {
			continue
		}
		amendment.Path = path
		out = append(out, amendment)
	}
	return out
}

func ideaItem(record ideas.Record, content string) IdeaItem {
	return IdeaItem{
		ID:              record.Metadata.ID,
		Title:           record.Metadata.Title,
		Status:          record.Metadata.Status,
		CurrentRevision: record.Metadata.CurrentRevision,
		CreatedAt:       record.Metadata.CreatedAt,
		UpdatedAt:       record.Metadata.UpdatedAt,
		Path:            record.Path,
		IdeaPath:        record.IdeaPath,
		Content:         content,
	}
}

func proposalItem(item proposals.Proposal, content string) ProposalItem {
	return ProposalItem{
		ID:              item.Metadata.ID,
		Title:           item.Metadata.Title,
		CurrentRevision: item.Metadata.CurrentRevision,
		Status:          item.Metadata.Status,
		Path:            item.Path,
		Content:         content,
		Reviews:         proposalReviews(filepath.Join(filepath.Dir(item.Path), "reviews")),
	}
}

func proposalReviews(dir string) []ProposalReview {
	matches, _ := filepath.Glob(filepath.Join(dir, "*.json"))
	sort.Strings(matches)
	reviews := make([]ProposalReview, 0, len(matches))
	for _, path := range matches {
		var content any
		if data, err := os.ReadFile(path); err == nil {
			_ = json.Unmarshal(data, &content)
		}
		reviews = append(reviews, ProposalReview{Name: filepath.Base(path), Path: path, Content: content})
	}
	return reviews
}

func loadRunStatus(path string) (scheduler.Status, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return scheduler.Status{}, err
	}
	var status scheduler.Status
	if err := json.Unmarshal(data, &status); err != nil {
		return scheduler.Status{}, err
	}
	return status, nil
}

func loadEvents(path string) ([]trace.Event, int, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, 0, err
	}
	defer file.Close()
	var events []trace.Event
	skipped := 0
	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		var event trace.Event
		if err := json.Unmarshal([]byte(line), &event); err != nil {
			skipped++
			continue
		}
		events = append(events, event)
	}
	if err := scanner.Err(); err != nil {
		return nil, skipped, err
	}
	sort.SliceStable(events, func(i, j int) bool {
		return events[i].Time < events[j].Time
	})
	return events, skipped, nil
}

func integrationSummary(path string) IntegrationSummary {
	text := readOptional(path)
	if strings.TrimSpace(text) == "" {
		return IntegrationSummary{Path: path, Missing: true}
	}
	return IntegrationSummary{
		Path:          path,
		Readiness:     strings.TrimSpace(strings.TrimPrefix(firstLineWithPrefix(text, "Readiness:"), "Readiness:")),
		FinalBranch:   trimBackticks(strings.TrimSpace(strings.TrimPrefix(firstLineWithPrefix(text, "Final branch:"), "Final branch:"))),
		FinalWorktree: trimBackticks(strings.TrimSpace(strings.TrimPrefix(firstLineWithPrefix(text, "Final worktree:"), "Final worktree:"))),
	}
}

func submitSummary(runPath string) SubmitSummary {
	events, _, err := loadEvents(trace.EventsPath(runPath))
	if err != nil {
		return SubmitSummary{Status: "not_submitted"}
	}
	for i := len(events) - 1; i >= 0; i-- {
		if events[i].Type != "submit_finished" {
			continue
		}
		if events[i].Status == "completed" {
			return SubmitSummary{Status: "submitted", Commit: events[i].Message, Time: events[i].Time}
		}
		return SubmitSummary{Status: events[i].Status, Time: events[i].Time}
	}
	return SubmitSummary{Status: "not_submitted"}
}

func taskAttempts(runPath, taskID string) ([]AttemptSummary, error) {
	matches, err := filepath.Glob(filepath.Join(runPath, "attempts", taskID, "*"))
	if err != nil {
		return nil, err
	}
	sort.Strings(matches)
	attempts := make([]AttemptSummary, 0, len(matches))
	for _, dir := range matches {
		info, err := os.Stat(dir)
		if err != nil || !info.IsDir() {
			continue
		}
		entries, err := os.ReadDir(dir)
		if err != nil {
			return nil, err
		}
		artifacts := map[string]string{}
		for _, entry := range entries {
			if entry.IsDir() {
				continue
			}
			artifacts[entry.Name()] = filepath.Join(dir, entry.Name())
		}
		attempts = append(attempts, AttemptSummary{ID: filepath.Base(dir), Path: dir, Artifacts: artifacts})
	}
	return attempts, nil
}

func integrationRepairs(runPath string) []RepairSummary {
	events, _, _ := loadEvents(trace.EventsPath(runPath))
	var repairEvents []trace.Event
	for _, event := range events {
		if event.Type == "integration_repair_started" || event.Type == "integration_repair_finished" {
			repairEvents = append(repairEvents, event)
		}
	}
	dir := filepath.Join(runPath, "integration-repairs")
	matches, _ := filepath.Glob(filepath.Join(dir, "*.md"))
	sort.Strings(matches)
	if len(matches) == 0 && len(repairEvents) == 0 {
		return []RepairSummary{{Path: dir, Missing: true}}
	}
	repairs := make([]RepairSummary, 0, len(matches)+1)
	for _, path := range matches {
		repairs = append(repairs, RepairSummary{Path: path, Name: filepath.Base(path)})
	}
	if len(repairEvents) > 0 {
		repairs = append(repairs, RepairSummary{Name: "events", Events: repairEvents})
	}
	return repairs
}

func countDirs(pattern string) int {
	matches, _ := filepath.Glob(pattern)
	count := 0
	for _, path := range matches {
		if info, err := os.Stat(path); err == nil && info.IsDir() {
			count++
		}
	}
	return count
}

func countFiles(pattern string) int {
	matches, _ := filepath.Glob(pattern)
	count := 0
	for _, path := range matches {
		if info, err := os.Stat(path); err == nil && !info.IsDir() {
			count++
		}
	}
	return count
}

func listFiles(root string) ([]FileEntry, error) {
	var files []FileEntry
	err := filepath.WalkDir(root, func(path string, entry os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if path == root {
			return nil
		}
		name := entry.Name()
		if entry.IsDir() && name == ".git" {
			return filepath.SkipDir
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		files = append(files, FileEntry{
			Path:  filepath.ToSlash(rel),
			Size:  info.Size(),
			IsDir: entry.IsDir(),
		})
		return nil
	})
	if err != nil {
		return nil, err
	}
	sort.SliceStable(files, func(i, j int) bool {
		return files[i].Path < files[j].Path
	})
	return files, nil
}

func writeJSONArtifact(w http.ResponseWriter, path string) {
	data, err := os.ReadFile(path)
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"missing": true, "path": path})
		return
	}
	var value any
	if err := json.Unmarshal(data, &value); err != nil {
		writeJSON(w, http.StatusOK, map[string]any{
			"missing": false,
			"path":    path,
			"invalid": true,
			"error":   err.Error(),
		})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"missing": false, "path": path, "data": value})
}

func writeMarkdownArtifact(w http.ResponseWriter, path string) {
	data, err := os.ReadFile(path)
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"missing": true, "path": path, "content": ""})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"missing": false, "path": path, "content": string(data)})
}

func loadSummaryJSON(path string, keys []string) (map[string]any, bool) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, true
	}
	var value map[string]any
	if err := json.Unmarshal(data, &value); err != nil {
		return map[string]any{"error": err.Error()}, false
	}
	out := map[string]any{}
	for _, key := range keys {
		if item, ok := value[key]; ok {
			out[key] = item
		}
	}
	return out, false
}

func fileExistsInFS(files fs.FS, name string) bool {
	if strings.TrimSpace(name) == "" {
		name = "index.html"
	}
	info, err := fs.Stat(files, name)
	return err == nil && !info.IsDir()
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return value
		}
	}
	return ""
}

func truthy(value string) bool {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "1", "true", "yes", "y", "on":
		return true
	default:
		return false
	}
}

func pendingDecisionDetails(runPath string) []decisions.Decision {
	items, err := decisions.List(runPath)
	if err != nil {
		return nil
	}
	var pending []decisions.Decision
	for _, item := range items {
		if item.Status == decisions.StatusPending {
			pending = append(pending, item)
		}
	}
	return pending
}

func (s *Server) branchPrefix() string {
	if strings.TrimSpace(s.opts.BranchPrefix) != "" {
		return s.opts.BranchPrefix
	}
	cfg := s.currentConfig()
	if strings.TrimSpace(cfg.Git.BranchPrefix) != "" {
		return cfg.Git.BranchPrefix
	}
	return "argora"
}

func (s *Server) integrationRepairer(record runpkg.Record) integrator.Repairer {
	return func(ctx context.Context, req integrator.RepairRequest) error {
		agent, adapter, err := agents.SelectSmartAgent(workerConfig(s.currentConfig()))
		if err != nil {
			return err
		}
		outputPath := filepath.Join(record.Path, "integration-repairs", req.TaskID+"-"+time.Now().Format("20060102T150405")+".md")
		if err := os.MkdirAll(filepath.Dir(outputPath), 0o755); err != nil {
			return fmt.Errorf("create integration repair dir: %w", err)
		}
		_ = trace.AppendEvent(record.Path, trace.Event{
			Type:    "integration_repair_started",
			RunID:   record.ID,
			TaskID:  req.TaskID,
			Status:  "running",
			Message: trace.Summarize(req.Error),
			ArtifactPaths: map[string]string{
				"final_worktree": req.FinalWorktree,
				"repair_output":  outputPath,
			},
		})
		started := time.Now()
		invocationID := trace.NewInvocationID("integration_repair", req.TaskID)
		processTrace := &agents.ProcessTrace{
			RunPath:      record.Path,
			RunID:        record.ID,
			InvocationID: invocationID,
			Role:         "integration_repair",
			TaskID:       req.TaskID,
			Adapter:      adapter,
		}
		err = agent.RunWorker(ctx, agents.CodexRequest{
			RepoRoot:     req.FinalWorktree,
			Prompt:       integrationRepairPrompt(req),
			OutputPath:   outputPath,
			Sandbox:      "workspace-write",
			ProcessTrace: processTrace,
		})
		finished := time.Now()
		status, summary := trace.StatusAndSummary(err)
		invocationPath, _ := trace.WriteInvocation(record.Path, trace.Invocation{
			ID:             invocationID,
			Role:           "integration_repair",
			TaskID:         req.TaskID,
			Adapter:        adapter,
			RepoRoot:       req.FinalWorktree,
			Command:        processTrace.Command,
			Args:           processTrace.Args,
			Sandbox:        processTrace.Sandbox,
			PermissionMode: processTrace.PermissionMode,
			PromptPath:     processTrace.PromptPath,
			OutputPath:     outputPath,
			StdoutLogPath:  processTrace.StdoutLogPath,
			StderrLogPath:  processTrace.StderrLogPath,
			StartedAt:      started.Format(time.RFC3339Nano),
			FinishedAt:     finished.Format(time.RFC3339Nano),
			DurationMS:     finished.Sub(started).Milliseconds(),
			Status:         status,
			ExitCode:       processTrace.ExitCode,
			FailureKind:    processTrace.FailureKind,
			ErrorSummary:   summary,
			TokenUsage:     processTrace.TokenUsage,
		})
		if err != nil {
			_ = trace.AppendEvent(record.Path, trace.Event{Type: "integration_repair_finished", RunID: record.ID, TaskID: req.TaskID, Status: "fail", Message: trace.Summarize(err.Error()), ArtifactPaths: map[string]string{"repair_output": outputPath, "agent_invocation": invocationPath}})
			return fmt.Errorf("%s integration repair failed: %w", adapter, err)
		}
		_ = trace.AppendEvent(record.Path, trace.Event{
			Type:    "integration_repair_finished",
			RunID:   record.ID,
			TaskID:  req.TaskID,
			Status:  "completed",
			Message: outputPath,
			ArtifactPaths: map[string]string{
				"repair_output":    outputPath,
				"agent_invocation": invocationPath,
			},
		})
		return nil
	}
}

func workerConfig(cfg config.Config) agents.WorkerConfig {
	return agents.WorkerConfig{
		DefaultAgent: cfg.DefaultAgent,
		Codex: agents.CodexConfig{
			Enabled: cfg.Agents.Codex.Enabled,
			Binary:  cfg.Agents.Codex.Binary,
			Model:   cfg.Agents.Codex.Model,
		},
		Claude: agents.ClaudeConfig{
			Enabled:        cfg.Agents.Claude.Enabled,
			Binary:         cfg.Agents.Claude.Binary,
			Model:          cfg.Agents.Claude.Model,
			PermissionMode: cfg.Agents.Claude.PermissionMode,
		},
		Custom: agents.CustomConfig{
			Enabled: cfg.Agents.Custom.Enabled,
			Command: cfg.Agents.Custom.Command,
		},
	}
}

func integrationRepairPrompt(req integrator.RepairRequest) string {
	return fmt.Sprintf(`You are the Argora Integration Repair Agent.

Argora is integrating accepted task branches into the final worktree. Resolve the reported conflict or post-merge validation/review failure directly in the final worktree, preserving the approved intent of all accepted tasks.

Run ID: %s
Task: %s %s
Final branch: %s
Final worktree: %s
Task branch: %s
Commit: %s

Conflict/error:
%s

Rules:
- Edit only the files needed to resolve the integration conflict.
- Remove all git conflict markers.
- Preserve already integrated upstream task behavior unless the conflict requires a compatible combination.
- Do not ask the human owner to run git commands.
- Do not run git cherry-pick, git commit, git merge, or git push. Argora will continue the cherry-pick after your edits.
- Write a short repair summary to the requested output file.
`, req.Run.ID, req.TaskID, req.TaskTitle, req.FinalBranch, req.FinalWorktree, req.TaskBranch, req.Commit, req.Error)
}

func finalSubmitDecision(record runpkg.Record, result integrator.Result) decisions.Decision {
	return decisions.Decision{
		ID:                "final-submit",
		Type:              decisions.TypeFinalSubmit,
		Title:             "Submit final integration result",
		Reason:            "Integration is ready. The owner should decide whether to merge the final branch into the project main line.",
		RecommendedChoice: "review",
		Confidence:        0.85,
		Choices: []decisions.Choice{
			{ID: "submit", Label: "Submit", Description: "Approve the final branch for a later explicit merge/submit step."},
			{ID: "review", Label: "Review", Description: "Keep the final worktree available for owner inspection."},
			{ID: "reject", Label: "Reject", Description: "Do not submit this final result."},
		},
		Impact: fmt.Sprintf("Final branch %s is ready at %s. Argora will not merge main automatically.", result.FinalBranch, emptyDash(result.FinalWorktree)),
		ImpactByChoice: map[string]string{
			"submit": "Allows a later explicit argora submit to merge the final branch after safety checks pass.",
			"review": "Keeps final artifacts available for owner inspection without merging.",
			"reject": "Prevents submit for this final result.",
		},
		EvidenceArtifacts:   []string{result.Path, result.FinalWorktree},
		AfterChoiceBehavior: "submit enables argora submit; review keeps the run waiting; reject blocks submit",
		CreatedBy:           "integrator-agent",
		Phase:               "integrate",
		BlocksRun:           false,
	}
}

func ensureDecision(runPath string, decision decisions.Decision) (string, bool, error) {
	_, path, err := decisions.LoadByID(runPath, decision.ID)
	if err == nil {
		return path, false, nil
	}
	if !os.IsNotExist(err) {
		return "", false, err
	}
	_, path, err = decisions.Request(runPath, decision, time.Now())
	return path, true, err
}

func validateSubmitReady(ctx context.Context, record runpkg.Record, project registry.Project, branchPrefix string) error {
	readiness := submitReadiness(ctx, record, project, branchPrefix)
	if readiness.Ready {
		return nil
	}
	return fmt.Errorf("%s", strings.Join(readiness.Blockers, "; "))
}

func refreshRunStatusDecisions(runPath string) {
	statusPath := filepath.Join(runPath, "run-status.json")
	data, err := os.ReadFile(statusPath)
	if err != nil {
		return
	}
	var status scheduler.Status
	if err := json.Unmarshal(data, &status); err != nil {
		return
	}
	pending, err := decisions.PendingList(runPath)
	if err != nil {
		return
	}
	status.PendingDecisions = pending
	_ = scheduler.WriteStatus(statusPath, status)
}

func emptyDash(value string) string {
	if strings.TrimSpace(value) == "" {
		return "-"
	}
	return value
}

func firstLineWithPrefix(text, prefix string) string {
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, prefix) {
			return line
		}
	}
	return ""
}

func trimBackticks(value string) string {
	return strings.Trim(value, "`")
}

func readOptional(path string) string {
	data, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	return string(data)
}

func fileExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	_ = enc.Encode(value)
}

type actionResponse struct {
	OK        bool              `json:"ok"`
	Message   string            `json:"message"`
	RunID     string            `json:"run_id,omitempty"`
	Artifacts map[string]string `json:"artifacts,omitempty"`
	Error     string            `json:"error,omitempty"`
}

func writeActionOK(w http.ResponseWriter, runID, message string, artifacts map[string]string) {
	writeJSON(w, http.StatusOK, actionResponse{OK: true, Message: message, RunID: runID, Artifacts: artifacts})
}

func writeError(w http.ResponseWriter, status int, err error) {
	writeErrorMessage(w, status, err.Error())
}

func writeErrorMessage(w http.ResponseWriter, status int, message string) {
	writeJSON(w, status, actionResponse{OK: false, Error: message, Message: message})
}

func methodNotAllowed(w http.ResponseWriter) {
	writeErrorMessage(w, http.StatusMethodNotAllowed, "method not allowed")
}

func ListenAndServe(addr string, opts Options) error {
	if strings.TrimSpace(addr) == "" {
		addr = ":8080"
	}
	server := &http.Server{
		Addr:              addr,
		Handler:           NewServer(opts).Handler(),
		ReadHeaderTimeout: 5 * time.Second,
	}
	return server.ListenAndServe()
}

var dashboardTemplate = template.Must(template.New("dashboard").Parse(`<!doctype html>
<html lang="en">
<head>
  <meta charset="utf-8">
  <meta name="viewport" content="width=device-width, initial-scale=1">
  <title>Argora Local Console</title>
  <style>
    :root { color-scheme: light; font-family: Inter, ui-sans-serif, system-ui, -apple-system, BlinkMacSystemFont, "Segoe UI", sans-serif; }
    body { margin: 0; background: #f5f7f8; color: #1f2933; }
    header { padding: 18px 24px; background: #102a43; color: #f0f4f8; }
    header h1 { margin: 0; font-size: 20px; font-weight: 700; }
    header p { margin: 4px 0 0; color: #bcccdc; font-size: 13px; }
    main { display: grid; grid-template-columns: 320px 1fr; min-height: calc(100vh - 74px); }
    aside { border-right: 1px solid #d9e2ec; background: #fff; overflow: auto; }
    section { padding: 20px 24px; overflow: auto; }
    button.run { display: block; width: 100%; border: 0; border-bottom: 1px solid #eef2f7; background: #fff; text-align: left; padding: 14px 16px; cursor: pointer; }
    button.run:hover, button.run.active { background: #f0f7ff; }
    .run-id { font-weight: 700; font-size: 13px; }
    .muted { color: #627d98; font-size: 12px; }
    .grid { display: grid; grid-template-columns: repeat(auto-fit, minmax(220px, 1fr)); gap: 12px; margin-bottom: 18px; }
    .panel { background: #fff; border: 1px solid #d9e2ec; border-radius: 8px; padding: 14px; }
    .panel h2, .panel h3 { margin: 0 0 10px; font-size: 15px; }
    .badge { display: inline-block; padding: 2px 8px; border-radius: 999px; background: #e0e8f9; color: #243b53; font-size: 12px; }
    .badge.ok { background: #d9f7e8; color: #0c6b3d; }
    .badge.blocked { background: #ffe8d9; color: #9f3412; }
    .actions { display: flex; flex-wrap: wrap; gap: 8px; margin: 10px 0 0; }
    .action { border: 1px solid #9fb3c8; background: #fff; color: #243b53; border-radius: 6px; padding: 8px 10px; cursor: pointer; font-size: 13px; }
    .action:hover { background: #f0f7ff; }
    .action.primary { border-color: #0b69a3; background: #0b69a3; color: #fff; }
    .action.danger { border-color: #c2410c; color: #9f3412; }
    .decision { border-top: 1px solid #eef2f7; padding: 10px 0; }
    .notice { margin: 0 0 14px; padding: 10px 12px; border-radius: 6px; background: #e0f2fe; color: #075985; display: none; }
    .notice.error { background: #fee2e2; color: #991b1b; }
    table { width: 100%; border-collapse: collapse; font-size: 13px; }
    th, td { padding: 8px 6px; border-bottom: 1px solid #eef2f7; text-align: left; vertical-align: top; }
    code { font-family: ui-monospace, SFMono-Regular, Consolas, monospace; font-size: 12px; word-break: break-all; }
    pre { white-space: pre-wrap; background: #102a43; color: #f0f4f8; padding: 12px; border-radius: 6px; max-height: 320px; overflow: auto; }
    @media (max-width: 800px) { main { grid-template-columns: 1fr; } aside { border-right: 0; border-bottom: 1px solid #d9e2ec; max-height: 320px; } }
  </style>
</head>
<body>
  <header>
    <h1>Argora Local Console</h1>
    <p>Owner dashboard for proposals, agent execution, decisions, integration repair, and final reports.</p>
  </header>
  <main>
    <aside id="runs"></aside>
    <section id="detail"><div class="panel">Loading Argora runs...</div></section>
  </main>
  <script>
    let selectedRun = "";
    const actionEndpoints = ["/pause", "/resume", "/stop", "/integrate", "/report", "/submit", "/decisions/{decisionID}/resolve", "/history", "/tasks/{taskID}/attempts", "/tasks/{taskID}/diff", "/tasks/{taskID}/validation", "/tasks/{taskID}/review", "/integration/repairs", "/final/diff", "/final/files"];
    async function api(path) {
      const res = await fetch(path);
      if (!res.ok) throw new Error(await res.text());
      return res.json();
    }
    async function apiAction(path, body) {
      const res = await fetch(path, {method: "POST", headers: {"Content-Type": "application/json"}, body: body ? JSON.stringify(body) : "{}"});
      const text = await res.text();
      let data = {};
      try { data = text ? JSON.parse(text) : {}; } catch (_) { data = {error: text}; }
      if (!res.ok) throw new Error(data.error || data.message || text || "action failed");
      return data;
    }
    function esc(value) {
      return String(value ?? "").replace(/[&<>"']/g, ch => ({'&':'&amp;','<':'&lt;','>':'&gt;','"':'&quot;',"'":'&#39;'}[ch]));
    }
    function badge(value) {
      const v = value || "unknown";
      const cls = ["completed","accepted","ready","submitted"].includes(v) ? "ok" : (["failed","blocked","needs_human_decision"].includes(v) ? "blocked" : "");
      return '<span class="badge ' + cls + '">' + esc(v) + '</span>';
    }
    function compactJSON(value) {
      return esc(JSON.stringify(value || {}, null, 2));
    }
    async function loadRuns() {
      const data = await api("/api/v1/runs");
      const runs = data.runs || [];
      const host = document.getElementById("runs");
      if (!runs.length) {
        host.innerHTML = '<div class="panel" style="margin:12px">No runs found.</div>';
        return;
      }
      if (!selectedRun) selectedRun = runs[0].id;
      host.innerHTML = runs.map(run => '<button class="run ' + (run.id === selectedRun ? "active" : "") + '" onclick="selectRun(&quot;' + esc(run.id) + '&quot;)">'
        + '<div class="run-id">' + esc(run.id) + '</div>'
        + '<div class="muted">' + esc(run.summary || "No summary") + '</div>'
        + '<div style="margin-top:8px">' + badge(run.status) + ' ' + badge(run.integration_status) + ' ' + (run.pending_decisions ? '<span class="badge blocked">' + esc(run.pending_decisions) + ' decision</span>' : '') + '</div>'
      + '</button>').join("");
      await loadRun(selectedRun);
    }
    async function selectRun(id) {
      selectedRun = id;
      await loadRuns();
    }
    async function loadRun(id) {
      const [detail, events] = await Promise.all([
        api("/api/v1/runs/" + encodeURIComponent(id)),
        api("/api/v1/runs/" + encodeURIComponent(id) + "/events").catch(() => ({events: []}))
      ]);
      const tasks = detail.status_snapshot?.tasks || [];
      const decisions = detail.pending_decisions_detail || [];
      const latestEvents = (events.events || []).slice(-12).reverse();
      document.getElementById("detail").innerHTML =
        '<div id="notice" class="notice"></div>'
        + '<div class="grid">'
        + '<div class="panel"><h2>Run</h2><div><code>' + esc(detail.id) + '</code></div><p>' + badge(detail.status) + ' ' + badge(detail.phase) + '</p><p class="muted">' + esc(detail.summary || '') + '</p>' + runActions(detail) + '</div>'
        + '<div class="panel"><h2>Integration</h2><p>' + badge(detail.integration?.readiness || (detail.integration?.missing ? "missing" : "")) + '</p><p><code>' + esc(detail.integration?.final_worktree || detail.artifacts?.integration_report || '') + '</code></p></div>'
        + '<div class="panel"><h2>Submit</h2><p>' + badge(detail.submit?.status) + '</p><p><code>' + esc(detail.submit?.commit || '') + '</code></p></div>'
        + '<div class="panel"><h2>Owner Decisions</h2><p>' + (decisions.length ? badge(decisions.length + " pending") : badge("none pending")) + '</p></div>'
        + '</div>'
        + '<div class="panel"><h2>Tasks</h2><table><thead><tr><th>Task</th><th>Status</th><th>Phase</th><th>Attempts</th><th>Review</th><th>Error</th><th>Inspect</th></tr></thead><tbody>'
        + tasks.map(t => '<tr><td><code>' + esc(t.id) + '</code></td><td>' + badge(t.status) + '</td><td>' + esc(t.phase || '') + '</td><td>' + esc(t.attempts) + '</td><td>' + esc(t.review_verdict || '') + '</td><td>' + esc(t.error || '') + '</td><td><button class="action" onclick="inspectTask(&quot;' + esc(id) + '&quot;,&quot;' + esc(t.id) + '&quot;)">Open</button></td></tr>').join("")
        + '</tbody></table></div>'
        + '<div class="panel" id="inspection" style="margin-top:18px"><h2>Code And Review</h2><p class="muted">Select a task, final diff, report, or repair history to inspect Argora work without editing code.</p>'
        + '<div class="actions"><button class="action" onclick="inspectHistory(&quot;' + esc(id) + '&quot;)">History</button><button class="action" onclick="inspectReport(&quot;' + esc(id) + '&quot;)">Final Report</button><button class="action" onclick="inspectFinal(&quot;' + esc(id) + '&quot;)">Final Diff</button><button class="action" onclick="inspectFiles(&quot;' + esc(id) + '&quot;)">Final Files</button><button class="action" onclick="inspectRepairs(&quot;' + esc(id) + '&quot;)">Integration Repairs</button></div></div>'
        + '<div class="grid" style="margin-top:18px">'
        + '<div class="panel"><h2>Pending Decisions</h2>' + (decisions.length ? decisions.map(decisionCard).join("") : '<p class="muted">Argora is not waiting on the owner.</p>') + '</div>'
        + '<div class="panel"><h2>Artifacts</h2>' + Object.entries(detail.artifacts || {}).map(([k,v]) => '<div><span class="muted">' + esc(k) + '</span><br><code>' + esc(v) + '</code></div>').join("<br>") + '</div>'
        + '</div>'
        + '<div class="panel" style="margin-top:18px"><h2>Latest Events</h2><table><tbody>'
        + latestEvents.map(e => '<tr><td class="muted">' + esc(e.time || '') + '</td><td>' + esc(e.type || '') + '</td><td>' + badge(e.status || '') + '</td><td>' + esc(e.task_id || '') + '</td><td>' + esc(e.message || '') + '</td></tr>').join("")
        + '</tbody></table></div>';
    }
    function runActions(detail) {
      const id = detail.id;
      return '<div class="actions">'
        + '<button class="action" onclick="runAction(&quot;' + esc(id) + '&quot;,&quot;pause&quot;)">Pause</button>'
        + '<button class="action" onclick="runAction(&quot;' + esc(id) + '&quot;,&quot;resume&quot;)">Resume</button>'
        + '<button class="action danger" onclick="runAction(&quot;' + esc(id) + '&quot;,&quot;stop&quot;)">Stop</button>'
        + '<button class="action primary" onclick="runAction(&quot;' + esc(id) + '&quot;,&quot;integrate&quot;)">Integrate</button>'
        + '<button class="action" onclick="runAction(&quot;' + esc(id) + '&quot;,&quot;report&quot;)">Report</button>'
        + '<button class="action primary" onclick="confirmRunAction(&quot;' + esc(id) + '&quot;,&quot;submit&quot;,&quot;Submit merges the owner-approved final branch into the current project branch. Continue?&quot;)">Submit</button>'
        + '</div>';
    }
    function decisionCard(d) {
      const choices = d.choices || [];
      return '<div class="decision"><b>' + esc(d.title || d.id) + '</b><br><span class="muted">' + esc(d.reason || '') + '</span>'
        + '<div class="actions">' + choices.map(c => '<button class="action ' + (c.id === "submit" ? "primary" : "") + '" onclick="resolveDecision(&quot;' + esc(selectedRun) + '&quot;,&quot;' + esc(d.id) + '&quot;,&quot;' + esc(c.id) + '&quot;)">' + esc(c.label || c.id) + '</button>').join("") + '</div></div>';
    }
    async function confirmRunAction(id, action, message) {
      if (!confirm(message)) return;
      await runAction(id, action);
    }
    async function runAction(id, action) {
      try {
        const data = await apiAction("/api/v1/runs/" + encodeURIComponent(id) + "/" + action);
        showNotice(data.message || "Action completed", false);
        await loadRuns();
      } catch (err) {
        showNotice(err.message, true);
      }
    }
    async function resolveDecision(runID, decisionID, choice) {
      if (decisionID === "final-submit" && choice === "submit" && !confirm("Approve final-submit=submit for this run? Argora will still require the separate Submit action.")) return;
      try {
        const data = await apiAction("/api/v1/runs/" + encodeURIComponent(runID) + "/decisions/" + encodeURIComponent(decisionID) + "/resolve", {choice: choice, note: "Resolved from local web console"});
        showNotice(data.message || "Decision resolved", false);
        await loadRuns();
      } catch (err) {
        showNotice(err.message, true);
      }
    }
    async function inspectTask(runID, taskID) {
      const host = document.getElementById("inspection");
      host.innerHTML = '<h2>Task ' + esc(taskID) + '</h2><p class="muted">Loading attempts, validation, review, and branch diff...</p>';
      try {
        const base = "/api/v1/runs/" + encodeURIComponent(runID) + "/tasks/" + encodeURIComponent(taskID);
        const [attempts, validation, review, diff] = await Promise.all([
          api(base + "/attempts"),
          api(base + "/validation"),
          api(base + "/review"),
          api(base + "/diff").catch(err => ({error: err.message, diff: ""}))
        ]);
        host.innerHTML = '<h2>Task ' + esc(taskID) + '</h2>'
          + '<div class="grid">'
          + '<div><h3>Attempts</h3><table><tbody>' + (attempts.attempts || []).map(a => '<tr><td><code>' + esc(a.id) + '</code></td><td><code>' + esc(a.path) + '</code></td></tr>').join("") + '</tbody></table></div>'
          + '<div><h3>Validation</h3><pre>' + compactJSON(validation) + '</pre></div>'
          + '<div><h3>Review</h3><pre>' + compactJSON(review) + '</pre></div>'
          + '</div><h3>Task Branch Diff</h3><p class="muted">' + esc(diff.branch || diff.error || "") + '</p><pre>' + esc(diff.diff || "") + '</pre>';
      } catch (err) {
        host.innerHTML = '<h2>Task ' + esc(taskID) + '</h2><pre>' + esc(err.message) + '</pre>';
      }
    }
    async function inspectHistory(runID) {
      const host = document.getElementById("inspection");
      try {
        const data = await api("/api/v1/runs/" + encodeURIComponent(runID) + "/history");
        const events = (data.events || []).slice(-20).reverse();
        host.innerHTML = '<h2>Run History</h2>'
          + '<div class="grid"><div><h3>Summary</h3><p>' + badge(data.status) + ' ' + badge(data.phase) + '</p><p class="muted">' + esc(data.summary || "") + '</p><table><tbody>'
          + '<tr><td>tasks</td><td>' + esc(data.tasks) + '</td></tr><tr><td>attempts</td><td>' + esc(data.attempts) + '</td></tr><tr><td>decisions</td><td>' + esc(data.decisions) + '</td></tr><tr><td>repairs</td><td>' + esc(data.repairs) + '</td></tr>'
          + '</tbody></table></div><div><h3>Artifacts</h3>' + Object.entries(data.artifacts || {}).map(([k,v]) => '<div><span class="muted">' + esc(k) + '</span><br><code>' + esc(v) + '</code></div>').join("<br>") + '</div></div>'
          + '<h3>Recent Timeline</h3><table><tbody>' + events.map(e => '<tr><td class="muted">' + esc(e.time || '') + '</td><td>' + esc(e.type || '') + '</td><td>' + badge(e.status || '') + '</td><td>' + esc(e.task_id || '') + '</td><td>' + esc(e.message || '') + '</td></tr>').join("") + '</tbody></table>';
      } catch (err) {
        host.innerHTML = '<h2>Run History</h2><pre>' + esc(err.message) + '</pre>';
      }
    }
    async function inspectReport(runID) {
      const host = document.getElementById("inspection");
      try {
        const res = await fetch("/api/v1/runs/" + encodeURIComponent(runID) + "/report");
        const text = await res.text();
        host.innerHTML = '<h2>Final Report</h2><pre>' + esc(text) + '</pre>';
      } catch (err) {
        host.innerHTML = '<h2>Final Report</h2><pre>' + esc(err.message) + '</pre>';
      }
    }
    async function inspectFinal(runID) {
      const host = document.getElementById("inspection");
      try {
        const data = await api("/api/v1/runs/" + encodeURIComponent(runID) + "/final/diff");
        host.innerHTML = '<h2>Final Branch Diff</h2><p class="muted">' + esc(data.branch || "") + '</p><pre>' + esc(data.diff || (data.missing ? "Final branch is missing." : "")) + '</pre>';
      } catch (err) {
        host.innerHTML = '<h2>Final Branch Diff</h2><pre>' + esc(err.message) + '</pre>';
      }
    }
    async function inspectFiles(runID) {
      const host = document.getElementById("inspection");
      try {
        const data = await api("/api/v1/runs/" + encodeURIComponent(runID) + "/final/files");
        const files = data.files || [];
        host.innerHTML = '<h2>Final Worktree Files</h2><p><code>' + esc(data.path || "") + '</code></p><table><tbody>' + files.map(f => '<tr><td><code>' + esc(f.path) + '</code></td><td>' + (f.is_dir ? "dir" : "file") + '</td><td>' + esc(f.size || 0) + '</td></tr>').join("") + '</tbody></table>';
      } catch (err) {
        host.innerHTML = '<h2>Final Worktree Files</h2><pre>' + esc(err.message) + '</pre>';
      }
    }
    async function inspectRepairs(runID) {
      const host = document.getElementById("inspection");
      try {
        const data = await api("/api/v1/runs/" + encodeURIComponent(runID) + "/integration/repairs");
        host.innerHTML = '<h2>Integration Repairs</h2><p><code>' + esc(data.path || "") + '</code></p><pre>' + compactJSON(data.repairs || []) + '</pre>';
      } catch (err) {
        host.innerHTML = '<h2>Integration Repairs</h2><pre>' + esc(err.message) + '</pre>';
      }
    }
    function showNotice(message, isError) {
      const el = document.getElementById("notice");
      if (!el) { alert(message); return; }
      el.textContent = message;
      el.className = "notice" + (isError ? " error" : "");
      el.style.display = "block";
    }
    loadRuns().catch(err => {
      document.getElementById("detail").innerHTML = '<div class="panel"><h2>Unable to load dashboard</h2><pre>' + esc(err.message) + '</pre></div>';
    });
  </script>
</body>
</html>`))
