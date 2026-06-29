package web

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	runpkg "argora/internal/run"
	"argora/internal/trace"
)

type PreviewSession struct {
	ID                string `json:"id"`
	RunID             string `json:"run_id"`
	Root              string `json:"root"`
	Worktree          string `json:"worktree,omitempty"`
	Command           string `json:"command"`
	ConfigPath        string `json:"config_path,omitempty"`
	ConfigSource      string `json:"config_source,omitempty"`
	PublicURLTemplate string `json:"public_url_template,omitempty"`
	Port              int    `json:"port"`
	URL               string `json:"url"`
	Status            string `json:"status"`
	StartedAt         string `json:"started_at"`
	FinishedAt        string `json:"finished_at,omitempty"`
	Error             string `json:"error,omitempty"`
	StdoutLog         string `json:"stdout_log,omitempty"`
	StderrLog         string `json:"stderr_log,omitempty"`
	StdoutTail        string `json:"stdout_tail,omitempty"`
	StderrTail        string `json:"stderr_tail,omitempty"`
	Reachable         bool   `json:"reachable"`
	LastCheckedAt     string `json:"last_checked_at,omitempty"`
	HealthError       string `json:"health_error,omitempty"`

	cancel context.CancelFunc `json:"-"`
	done   chan struct{}      `json:"-"`
}

type PreviewConfig struct {
	Command string            `json:"command"`
	Env     map[string]string `json:"env,omitempty"`
}

type PreviewStore struct {
	mu       sync.Mutex
	sessions map[string]*PreviewSession
}

func NewPreviewStore() *PreviewStore {
	return &PreviewStore{sessions: map[string]*PreviewSession{}}
}

func (p *PreviewStore) List(runID string) []PreviewSession {
	p.mu.Lock()
	defer p.mu.Unlock()
	out := []PreviewSession{}
	for _, session := range p.sessions {
		if runID == "" || session.RunID == runID {
			updatePreviewHealthLocked(session)
			out = append(out, *session)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].StartedAt > out[j].StartedAt })
	return out
}

func (p *PreviewStore) Get(id string) (PreviewSession, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	session, ok := p.sessions[id]
	if !ok {
		return PreviewSession{}, false
	}
	updatePreviewHealthLocked(session)
	return *session, true
}

func (p *PreviewStore) put(session *PreviewSession) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.sessions[session.ID] = session
}

func (p *PreviewStore) update(id string, fn func(*PreviewSession)) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if session := p.sessions[id]; session != nil {
		fn(session)
	}
}

func (p *PreviewStore) Stop(id string) (PreviewSession, bool) {
	p.mu.Lock()
	session, ok := p.sessions[id]
	if !ok {
		p.mu.Unlock()
		return PreviewSession{}, false
	}
	cancel := session.cancel
	done := session.done
	session.Status = "stopping"
	out := *session
	p.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	waitForPreviewDone(done, 2*time.Second)
	if current, ok := p.Get(id); ok {
		return current, true
	}
	return out, true
}

func (p *PreviewStore) StopActiveForRoot(runID, root string) []PreviewSession {
	p.mu.Lock()
	type stopTarget struct {
		cancel  context.CancelFunc
		done    <-chan struct{}
		session *PreviewSession
	}
	targets := []stopTarget{}
	out := []PreviewSession{}
	for _, session := range p.sessions {
		if session.RunID != runID || session.Root != root || !previewSessionActive(session.Status) {
			continue
		}
		session.Status = "stopping"
		session.HealthError = "preview is restarting"
		session.Reachable = false
		targets = append(targets, stopTarget{cancel: session.cancel, done: session.done, session: session})
		out = append(out, *session)
	}
	p.mu.Unlock()
	for _, target := range targets {
		if target.cancel != nil {
			target.cancel()
		}
		waitForPreviewDone(target.done, 2*time.Second)
	}
	return out
}

func (p *PreviewStore) ActivePorts() map[int]bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	ports := map[int]bool{}
	for _, session := range p.sessions {
		if previewSessionActive(session.Status) && session.Port > 0 {
			ports[session.Port] = true
		}
	}
	return ports
}

func previewSessionActive(status string) bool {
	return status == "starting" || status == "running"
}

func (s *Server) handlePreviewInspection(w http.ResponseWriter, r *http.Request, record runpkg.Record, parts []string) {
	if r.Method != http.MethodGet {
		methodNotAllowed(w)
		return
	}
	if len(parts) >= 1 && parts[0] == "feedback" {
		s.handlePreviewFeedbackInspection(w, r, record, parts[1:])
		return
	}
	if len(parts) == 0 {
		writeJSON(w, http.StatusOK, map[string]any{"run_id": record.ID, "previews": s.previews.List(record.ID)})
		return
	}
	if len(parts) == 1 {
		session, ok := s.previews.Get(parts[0])
		if !ok || session.RunID != record.ID {
			writeErrorMessage(w, http.StatusNotFound, "preview session not found")
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"run_id": record.ID, "preview": session})
		return
	}
	http.NotFound(w, r)
}

func (s *Server) handlePreviewAction(w http.ResponseWriter, r *http.Request, record runpkg.Record, parts []string) {
	if len(parts) >= 1 && parts[0] == "feedback" {
		if len(parts) == 1 {
			s.handlePreviewFeedbackCreate(w, r, record)
			return
		}
		if len(parts) == 3 && parts[2] == "triage" {
			s.handlePreviewFeedbackTriage(w, r, record, parts[1])
			return
		}
		http.NotFound(w, r)
		return
	}
	if len(parts) == 1 && parts[0] == "start" {
		s.handlePreviewStart(w, r, record)
		return
	}
	if len(parts) == 2 && parts[1] == "stop" {
		session, ok := s.previews.Stop(parts[0])
		if !ok || session.RunID != record.ID {
			writeErrorMessage(w, http.StatusNotFound, "preview session not found")
			return
		}
		_ = trace.AppendEvent(record.Path, trace.Event{Type: "preview_stopping", RunID: record.ID, Status: "stopping", Message: session.ID})
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "preview": session})
		return
	}
	http.NotFound(w, r)
}

func (s *Server) handlePreviewStart(w http.ResponseWriter, r *http.Request, record runpkg.Record) {
	var body struct {
		Root    string `json:"root"`
		Command string `json:"command"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil && err != io.EOF {
		writeErrorMessage(w, http.StatusBadRequest, "invalid JSON request body")
		return
	}
	rootSpec := strings.TrimSpace(body.Root)
	if rootSpec == "" {
		rootSpec = "integration"
	}
	worktree, err := s.resolveFileRoot(record, rootSpec)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	resolved := PreviewConfig{Command: strings.TrimSpace(body.Command)}
	source := "request"
	if resolved.Command == "" {
		resolved, source, err = resolvePreviewConfig(worktree)
		if err != nil {
			writeError(w, http.StatusBadRequest, err)
			return
		}
	}
	s.previewStartMu.Lock()
	defer s.previewStartMu.Unlock()
	for _, stopped := range s.previews.StopActiveForRoot(record.ID, rootSpec) {
		_ = trace.AppendEvent(record.Path, trace.Event{Type: "preview_restarting", RunID: record.ID, Status: "stopping", Message: stopped.ID})
	}
	port, err := reservePreviewPort(s.previews.ActivePorts())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	session, err := s.startPreview(record, rootSpec, worktree, resolved, source, port, previewPublicURL(r, port))
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]any{"ok": true, "preview": session})
}

func (s *Server) startPreview(record runpkg.Record, rootSpec, worktree string, config PreviewConfig, source string, port int, publicURL string) (PreviewSession, error) {
	id := "preview-" + time.Now().UTC().Format("20060102t150405.000000000")
	dir := filepath.Join(record.Path, "previews", id)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return PreviewSession{}, err
	}
	stdoutPath := filepath.Join(dir, "stdout.log")
	stderrPath := filepath.Join(dir, "stderr.log")
	stdoutFile, err := os.Create(stdoutPath)
	if err != nil {
		return PreviewSession{}, err
	}
	stderrFile, err := os.Create(stderrPath)
	if err != nil {
		_ = stdoutFile.Close()
		return PreviewSession{}, err
	}
	configPath := filepath.Join(dir, "preview-config.json")
	configData, _ := json.MarshalIndent(map[string]any{
		"root":         rootSpec,
		"worktree":     worktree,
		"command":      config.Command,
		"env":          config.Env,
		"port":         port,
		"public_url":   publicURL,
		"source":       source,
		"generated_at": time.Now().Format(time.RFC3339Nano),
	}, "", "  ")
	if len(configData) > 0 {
		_ = os.WriteFile(configPath, append(configData, '\n'), 0o644)
	}
	if err := cleanupPreviewArtifacts(worktree, config.Command); err != nil {
		_ = stdoutFile.Close()
		_ = stderrFile.Close()
		return PreviewSession{}, err
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	cmd := previewCommand(config.Command)
	cmd.Dir = worktree
	cmd.Stdout = stdoutFile
	cmd.Stderr = stderrFile
	configurePreviewProcess(cmd)
	bindHost := strings.TrimSpace(os.Getenv("ARGORA_PREVIEW_BIND_HOST"))
	if bindHost == "" {
		bindHost = "0.0.0.0"
	}
	cmd.Env = append(os.Environ(),
		fmt.Sprintf("PORT=%d", port),
		fmt.Sprintf("ARGORA_PREVIEW_PORT=%d", port),
		"HOST="+bindHost,
		"ARGORA_PREVIEW_HOST="+bindHost,
	)
	for key, value := range config.Env {
		key = strings.TrimSpace(key)
		if key != "" {
			cmd.Env = append(cmd.Env, key+"="+value)
		}
	}
	session := &PreviewSession{
		ID:                id,
		RunID:             record.ID,
		Root:              rootSpec,
		Worktree:          worktree,
		Command:           config.Command,
		ConfigPath:        configPath,
		ConfigSource:      source,
		PublicURLTemplate: strings.TrimSpace(os.Getenv("ARGORA_PREVIEW_PUBLIC_URL_TEMPLATE")),
		Port:              port,
		URL:               publicURL,
		Status:            "starting",
		StartedAt:         time.Now().Format(time.RFC3339Nano),
		StdoutLog:         stdoutPath,
		StderrLog:         stderrPath,
		cancel:            cancel,
		done:              done,
	}
	if err := cmd.Start(); err != nil {
		cancel()
		_ = stdoutFile.Close()
		_ = stderrFile.Close()
		return PreviewSession{}, err
	}
	go func() {
		<-ctx.Done()
		stopPreviewProcess(cmd)
	}()
	session.Status = "running"
	session.Reachable = true
	session.LastCheckedAt = time.Now().Format(time.RFC3339Nano)
	s.previews.put(session)
	_ = trace.AppendEvent(record.Path, trace.Event{Type: "preview_started", RunID: record.ID, Status: "running", Message: id, ArtifactPaths: map[string]string{"stdout": stdoutPath, "stderr": stderrPath, "config": configPath}})
	go func() {
		defer close(done)
		err := cmd.Wait()
		_ = stdoutFile.Close()
		_ = stderrFile.Close()
		s.previews.update(id, func(session *PreviewSession) {
			session.FinishedAt = time.Now().Format(time.RFC3339Nano)
			session.StdoutTail = tailFile(stdoutPath, 4096)
			session.StderrTail = tailFile(stderrPath, 4096)
			if err != nil && session.Status != "stopping" {
				session.Status = "failed"
				session.Error = err.Error()
				session.HealthError = err.Error()
			} else {
				session.Status = "stopped"
			}
			session.Reachable = false
		})
	}()
	return *session, nil
}

func waitForPreviewDone(done <-chan struct{}, timeout time.Duration) {
	if done == nil {
		return
	}
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case <-done:
	case <-timer.C:
	}
}

func updatePreviewHealthLocked(session *PreviewSession) {
	if !previewSessionActive(session.Status) {
		session.Reachable = false
		return
	}
	session.LastCheckedAt = time.Now().Format(time.RFC3339Nano)
	conn, err := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", session.Port), 300*time.Millisecond)
	if err != nil {
		session.Reachable = false
		session.HealthError = err.Error()
		return
	}
	_ = conn.Close()
	session.Reachable = true
	session.HealthError = ""
}

func reservePreviewPort(occupied map[int]bool) (int, error) {
	start, end := previewPortRange()
	if start > 0 && end >= start {
		for port := start; port <= end; port++ {
			if occupied[port] {
				continue
			}
			listener, err := net.Listen("tcp", fmt.Sprintf("0.0.0.0:%d", port))
			if err != nil {
				continue
			}
			_ = listener.Close()
			return port, nil
		}
		return 0, fmt.Errorf("no free preview port in %d-%d", start, end)
	}
	listener, err := net.Listen("tcp", "0.0.0.0:0")
	if err != nil {
		return 0, err
	}
	defer listener.Close()
	addr, ok := listener.Addr().(*net.TCPAddr)
	if !ok {
		return 0, fmt.Errorf("preview listener did not return TCP address")
	}
	return addr.Port, nil
}

func previewPortRange() (int, int) {
	start, _ := strconv.Atoi(strings.TrimSpace(os.Getenv("ARGORA_PREVIEW_PORT_START")))
	end, _ := strconv.Atoi(strings.TrimSpace(os.Getenv("ARGORA_PREVIEW_PORT_END")))
	if start <= 0 {
		return 0, 0
	}
	if end <= 0 {
		end = start
	}
	return start, end
}

func resolvePreviewConfig(worktree string) (PreviewConfig, string, error) {
	for _, name := range []string{"argora.preview.json", ".argora-preview.json", filepath.Join(".argora", "preview.json")} {
		path := filepath.Join(worktree, name)
		data, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		var config PreviewConfig
		if err := json.Unmarshal(data, &config); err != nil {
			return PreviewConfig{}, name, fmt.Errorf("invalid preview config %s: %w", name, err)
		}
		config.Command = strings.TrimSpace(config.Command)
		if config.Command == "" {
			return PreviewConfig{}, name, fmt.Errorf("preview config %s is missing command", name)
		}
		return config, name, nil
	}
	command, err := defaultPreviewCommand(worktree)
	if err != nil {
		return PreviewConfig{}, "", err
	}
	return PreviewConfig{Command: command}, "package.json", nil
}

func defaultPreviewCommand(worktree string) (string, error) {
	packageJSON := filepath.Join(worktree, "package.json")
	data, err := os.ReadFile(packageJSON)
	if err != nil {
		return "", fmt.Errorf("preview config is required; no argora.preview.json or package.json dev script was found")
	}
	var pkg struct {
		Scripts         map[string]string `json:"scripts"`
		Dependencies    map[string]string `json:"dependencies"`
		DevDependencies map[string]string `json:"devDependencies"`
	}
	if json.Unmarshal(data, &pkg) != nil || strings.TrimSpace(pkg.Scripts["dev"]) == "" {
		return "", fmt.Errorf("preview config is required; package.json has no dev script")
	}
	if isNextPreviewProject(pkg.Scripts["dev"], pkg.Dependencies, pkg.DevDependencies) {
		return "npm run dev -- --hostname $ARGORA_PREVIEW_HOST --port $ARGORA_PREVIEW_PORT", nil
	}
	return "npm run dev -- --host $ARGORA_PREVIEW_HOST --port $ARGORA_PREVIEW_PORT", nil
}

func isNextPreviewProject(devScript string, dependencies, devDependencies map[string]string) bool {
	if _, ok := dependencies["next"]; ok {
		return true
	}
	if _, ok := devDependencies["next"]; ok {
		return true
	}
	return strings.Contains(strings.ToLower(devScript), "next dev")
}

func cleanupPreviewArtifacts(worktree, command string) error {
	if !strings.Contains(strings.ToLower(command), "next dev") {
		return nil
	}
	target := filepath.Join(worktree, ".next")
	if _, err := os.Stat(target); err != nil {
		return nil
	}
	if hasTrackedFiles(worktree, ".next") {
		return nil
	}
	if err := os.RemoveAll(target); err != nil {
		return fmt.Errorf("clean preview artifact .next: %w", err)
	}
	return nil
}

func hasTrackedFiles(worktree, pathspec string) bool {
	cmd := exec.Command("git", "-C", worktree, "ls-files", "--error-unmatch", pathspec)
	if err := cmd.Run(); err == nil {
		return true
	}
	prefix := strings.TrimRight(pathspec, "/") + "/"
	cmd = exec.Command("git", "-C", worktree, "ls-files", "--error-unmatch", prefix)
	return cmd.Run() == nil
}

func previewCommand(command string) *exec.Cmd {
	if runtime.GOOS == "windows" {
		return exec.Command("cmd", "/C", command)
	}
	return exec.Command("sh", "-lc", command)
}

func previewPublicURL(r *http.Request, port int) string {
	if template := strings.TrimSpace(os.Getenv("ARGORA_PREVIEW_PUBLIC_URL_TEMPLATE")); template != "" {
		projectID := strings.TrimSpace(os.Getenv("ARGORA_CLOUD_PROJECT_ID"))
		url := strings.ReplaceAll(template, "{port}", strconv.Itoa(port))
		url = strings.ReplaceAll(url, "{project_id}", projectID)
		return url
	}
	scheme := "http"
	if r.TLS != nil {
		scheme = "https"
	}
	if forwardedProto := strings.TrimSpace(r.Header.Get("X-Forwarded-Proto")); forwardedProto != "" {
		scheme = strings.Split(forwardedProto, ",")[0]
	}
	if configuredScheme := strings.TrimSpace(os.Getenv("ARGORA_PREVIEW_PUBLIC_SCHEME")); configuredScheme != "" {
		scheme = configuredScheme
	}
	host := strings.TrimSpace(os.Getenv("ARGORA_PREVIEW_PUBLIC_HOST"))
	if forwarded := strings.TrimSpace(r.Header.Get("X-Forwarded-Host")); host == "" && forwarded != "" {
		host = forwarded
	}
	if host == "" {
		host = r.Host
	}
	if parsedHost, _, err := net.SplitHostPort(host); err == nil {
		host = parsedHost
	}
	if host == "" {
		host = "localhost"
	}
	return fmt.Sprintf("%s://%s:%d/", strings.TrimSpace(scheme), host, port)
}

func tailFile(path string, limit int64) string {
	if limit <= 0 {
		return ""
	}
	file, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || info.Size() <= 0 {
		return ""
	}
	offset := info.Size() - limit
	if offset < 0 {
		offset = 0
	}
	if _, err := file.Seek(offset, io.SeekStart); err != nil {
		return ""
	}
	data, err := io.ReadAll(file)
	if err != nil {
		return ""
	}
	text := string(data)
	if offset > 0 {
		if idx := strings.IndexByte(text, '\n'); idx >= 0 && idx+1 < len(text) {
			text = text[idx+1:]
		}
	}
	return strings.TrimSpace(text)
}
