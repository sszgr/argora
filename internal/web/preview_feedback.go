package web

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"argora/internal/decisions"
	runpkg "argora/internal/run"
	"argora/internal/trace"
	"argora/internal/workqueue"
)

const previewFeedbackDir = "preview-feedback"

type PreviewFeedback struct {
	ID                string           `json:"id"`
	RunID             string           `json:"run_id"`
	Root              string           `json:"root"`
	PreviewID         string           `json:"preview_id,omitempty"`
	URL               string           `json:"url,omitempty"`
	Message           string           `json:"message"`
	Viewport          map[string]any   `json:"viewport,omitempty"`
	SelectedText      string           `json:"selected_text,omitempty"`
	Metadata          map[string]any   `json:"metadata,omitempty"`
	Status            string           `json:"status"`
	RecommendedAction string           `json:"recommended_action,omitempty"`
	DerivedWorkID     string           `json:"derived_work_id,omitempty"`
	DecisionID        string           `json:"decision_id,omitempty"`
	CreatedAt         string           `json:"created_at"`
	UpdatedAt         string           `json:"updated_at,omitempty"`
	Path              string           `json:"path,omitempty"`
	UISchema          *PreviewUISchema `json:"ui_schema,omitempty"`
}

type PreviewUISchema struct {
	Version    string               `json:"version"`
	Components []PreviewUIComponent `json:"components,omitempty"`
	Actions    []PreviewUIAction    `json:"actions,omitempty"`
}

type PreviewUIComponent struct {
	ID    string         `json:"id"`
	Type  string         `json:"type"`
	Label string         `json:"label,omitempty"`
	Props map[string]any `json:"props,omitempty"`
}

type PreviewUIAction struct {
	ID     string `json:"id"`
	Label  string `json:"label"`
	Target string `json:"target"`
}

func (s *Server) handlePreviewFeedbackInspection(w http.ResponseWriter, r *http.Request, record runpkg.Record, parts []string) {
	if r.Method != http.MethodGet {
		methodNotAllowed(w)
		return
	}
	if len(parts) != 0 {
		http.NotFound(w, r)
		return
	}
	items, err := listPreviewFeedback(record.Path)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	items = filterPreviewFeedback(items, r)
	limit := parsePositiveInt(r.URL.Query().Get("limit"), 50)
	cursor := parsePositiveInt(r.URL.Query().Get("cursor"), 0)
	if cursor > len(items) {
		cursor = len(items)
	}
	end := cursor + limit
	if end > len(items) {
		end = len(items)
	}
	next := ""
	if end < len(items) {
		next = strconv.Itoa(end)
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"run_id":      record.ID,
		"feedback":    items[cursor:end],
		"count":       len(items),
		"has_more":    next != "",
		"next_cursor": next,
	})
}

func (s *Server) handlePreviewFeedbackCreate(w http.ResponseWriter, r *http.Request, record runpkg.Record) {
	var body struct {
		Root         string         `json:"root"`
		PreviewID    string         `json:"preview_id"`
		URL          string         `json:"url"`
		Message      string         `json:"message"`
		Viewport     map[string]any `json:"viewport"`
		SelectedText string         `json:"selected_text"`
		Metadata     map[string]any `json:"metadata"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeErrorMessage(w, http.StatusBadRequest, "invalid JSON request body")
		return
	}
	body.Message = strings.TrimSpace(body.Message)
	if body.Message == "" {
		writeErrorMessage(w, http.StatusBadRequest, "feedback message is required")
		return
	}
	root := strings.TrimSpace(body.Root)
	if root == "" {
		root = "integration"
	}
	now := time.Now().UTC()
	feedback := PreviewFeedback{
		ID:                "preview-feedback-" + now.Format("20060102t150405.000000000"),
		RunID:             record.ID,
		Root:              root,
		PreviewID:         strings.TrimSpace(body.PreviewID),
		URL:               strings.TrimSpace(body.URL),
		Message:           body.Message,
		Viewport:          body.Viewport,
		SelectedText:      strings.TrimSpace(body.SelectedText),
		Metadata:          body.Metadata,
		Status:            "submitted",
		RecommendedAction: recommendPreviewFeedbackAction(body.Message),
		CreatedAt:         now.Format(time.RFC3339Nano),
		UISchema:          previewFeedbackUISchema(),
	}
	path, err := savePreviewFeedback(record.Path, feedback)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	feedback.Path = path
	_ = trace.AppendEvent(record.Path, trace.Event{Type: "preview_feedback_submitted", RunID: record.ID, Status: "submitted", Message: feedback.ID, ArtifactPaths: map[string]string{"feedback": path}})
	writeJSON(w, http.StatusCreated, map[string]any{"ok": true, "feedback": feedback, "recommended_action": feedback.RecommendedAction})
}

func (s *Server) handlePreviewFeedbackTriage(w http.ResponseWriter, r *http.Request, record runpkg.Record, feedbackID string) {
	var body struct {
		Action             string   `json:"action"`
		RiskLevel          string   `json:"risk_level"`
		Title              string   `json:"title"`
		AllowedFiles       []string `json:"allowed_files"`
		ValidationCommands []string `json:"validation_commands"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil && err.Error() != "EOF" {
		writeErrorMessage(w, http.StatusBadRequest, "invalid JSON request body")
		return
	}
	feedback, path, err := loadPreviewFeedback(record.Path, feedbackID)
	if err != nil {
		writeError(w, http.StatusNotFound, err)
		return
	}
	action := strings.TrimSpace(body.Action)
	if action == "" {
		action = feedback.RecommendedAction
	}
	if action == "" {
		action = recommendPreviewFeedbackAction(feedback.Message)
	}
	switch action {
	case "comment_only":
		feedback.Status = "triaged"
		feedback.RecommendedAction = "comment_only"
	case "owner_decision_required", "amendment_required":
		decision, decisionPath, err := createPreviewFeedbackDecision(record, feedback, path)
		if err != nil {
			writeError(w, http.StatusBadRequest, err)
			return
		}
		feedback.Status = "decision_requested"
		feedback.DecisionID = decision.ID
		feedback.RecommendedAction = "owner_decision_required"
		_ = trace.AppendEvent(record.Path, trace.Event{Type: "preview_feedback_decision_requested", RunID: record.ID, Status: "pending", Message: decision.ID, ArtifactPaths: map[string]string{"feedback": path, "decision": decisionPath}})
	case "follow_up_work", "task_rework":
		item, queuePath, err := createPreviewFeedbackWork(record, feedback, path, body.Title, body.RiskLevel, body.AllowedFiles, body.ValidationCommands)
		if err != nil {
			writeError(w, http.StatusBadRequest, err)
			return
		}
		feedback.Status = "work_queued"
		feedback.DerivedWorkID = item.ID
		feedback.RecommendedAction = "follow_up_work"
		_ = trace.AppendEvent(record.Path, trace.Event{Type: "preview_feedback_work_queued", RunID: record.ID, Status: "queued", Message: item.ID, ArtifactPaths: map[string]string{"feedback": path, "work_queue": queuePath}})
	default:
		writeErrorMessage(w, http.StatusBadRequest, "unsupported preview feedback action")
		return
	}
	feedback.UpdatedAt = time.Now().UTC().Format(time.RFC3339Nano)
	if err := writePreviewFeedback(path, feedback); err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	feedback.Path = path
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "feedback": feedback})
}

func createPreviewFeedbackWork(record runpkg.Record, feedback PreviewFeedback, feedbackPath, title, risk string, allowedFiles, validation []string) (workqueue.Item, string, error) {
	queuePath := workqueue.Path(record.Path)
	queue, err := workqueue.Load(queuePath)
	if err != nil {
		return workqueue.Item{}, "", err
	}
	if strings.TrimSpace(title) == "" {
		title = "Address preview feedback"
	}
	if strings.TrimSpace(risk) == "" {
		risk = "low"
	}
	if len(allowedFiles) == 0 {
		allowedFiles = []string{"**/*"}
	}
	if len(validation) == 0 {
		validation = []string{"npm run lint"}
	}
	item := workqueue.Item{
		ID:                 workqueue.NextFollowUpID(queue, "preview-feedback", "follow-up"),
		Type:               "preview_feedback",
		Title:              strings.TrimSpace(title),
		Description:        "Address owner preview feedback:\n\n" + feedback.Message,
		AssignedRole:       "worker",
		Status:             workqueue.StatusQueued,
		SourceArtifact:     feedbackPath,
		CreatedBy:          "owner-preview-feedback",
		RiskLevel:          strings.TrimSpace(risk),
		AllowedFiles:       allowedFiles,
		ForbiddenFiles:     []string{".env", ".env.*", "secrets/**"},
		AcceptanceCriteria: []string{"Preview feedback is addressed or explicitly documented as not applicable.", "Validation passes."},
		ValidationCommands: validation,
		Evidence:           []workqueue.Evidence{{Type: "preview_feedback", Path: feedbackPath, Summary: "owner preview feedback"}},
	}
	queue, err = workqueue.AppendItems(queue, []workqueue.Item{item}, workqueue.AppendOptions{Now: time.Now().UTC()})
	if err != nil {
		return workqueue.Item{}, "", err
	}
	if err := workqueue.Save(queuePath, queue); err != nil {
		return workqueue.Item{}, "", err
	}
	return item, queuePath, nil
}

func createPreviewFeedbackDecision(record runpkg.Record, feedback PreviewFeedback, feedbackPath string) (decisions.Decision, string, error) {
	now := time.Now().UTC()
	return decisions.Request(record.Path, decisions.Decision{
		ID:                "preview-feedback-" + feedback.ID,
		Type:              decisions.TypeHighRiskWork,
		Title:             "Review preview feedback scope",
		Reason:            "Preview feedback appears to affect scope, security, payments, authentication, data, or another high-risk area.",
		RecommendedChoice: "approve",
		Confidence:        0.75,
		Choices: []decisions.Choice{
			{ID: "approve", Label: "Approve follow-up", Description: "Allow Argora to turn this preview feedback into bounded follow-up work."},
			{ID: "revise", Label: "Revise direction", Description: "Keep the run blocked while the owner clarifies the requested change."},
			{ID: "reject", Label: "Reject", Description: "Record that this feedback should not change the product."},
		},
		Impact:              "Approval may change product scope or sensitive behavior.",
		EvidenceArtifacts:   []string{feedbackPath},
		AfterChoiceBehavior: "approve allows follow-up work to be queued; revise or reject keeps the feedback as decision evidence",
		CreatedBy:           "owner-preview-feedback",
		Phase:               "preview_review",
		BlocksRun:           true,
	}, now)
}

func listPreviewFeedback(runPath string) ([]PreviewFeedback, error) {
	matches, err := filepath.Glob(filepath.Join(runPath, previewFeedbackDir, "*.json"))
	if err != nil {
		return nil, err
	}
	sort.Strings(matches)
	items := make([]PreviewFeedback, 0, len(matches))
	for _, path := range matches {
		item, err := readPreviewFeedback(path)
		if err != nil {
			continue
		}
		item.Path = path
		items = append(items, item)
	}
	sort.Slice(items, func(i, j int) bool { return items[i].CreatedAt > items[j].CreatedAt })
	return items, nil
}

func filterPreviewFeedback(items []PreviewFeedback, r *http.Request) []PreviewFeedback {
	root := strings.TrimSpace(r.URL.Query().Get("root"))
	status := strings.TrimSpace(r.URL.Query().Get("status"))
	previewID := strings.TrimSpace(r.URL.Query().Get("preview_id"))
	out := items[:0]
	for _, item := range items {
		if root != "" && item.Root != root {
			continue
		}
		if status != "" && item.Status != status {
			continue
		}
		if previewID != "" && item.PreviewID != previewID {
			continue
		}
		out = append(out, item)
	}
	return out
}

func savePreviewFeedback(runPath string, feedback PreviewFeedback) (string, error) {
	path := filepath.Join(runPath, previewFeedbackDir, feedback.ID+".json")
	return path, writePreviewFeedback(path, feedback)
}

func loadPreviewFeedback(runPath, id string) (PreviewFeedback, string, error) {
	id = strings.TrimSpace(filepath.Base(id))
	path := filepath.Join(runPath, previewFeedbackDir, id+".json")
	item, err := readPreviewFeedback(path)
	return item, path, err
}

func readPreviewFeedback(path string) (PreviewFeedback, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return PreviewFeedback{}, err
	}
	var item PreviewFeedback
	if err := json.Unmarshal(data, &item); err != nil {
		return PreviewFeedback{}, err
	}
	return item, nil
}

func writePreviewFeedback(path string, feedback PreviewFeedback) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(feedback, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, append(data, '\n'), 0o644)
}

func recommendPreviewFeedbackAction(message string) string {
	lower := strings.ToLower(message)
	for _, token := range []string{"scope", "security", "auth", "oauth", "payment", "stripe", "database", "schema", "secret", "env", "permission"} {
		if strings.Contains(lower, token) {
			return "owner_decision_required"
		}
	}
	return "follow_up_work"
}

func previewFeedbackUISchema() *PreviewUISchema {
	return &PreviewUISchema{
		Version: "a2ui-compatible-v1",
		Components: []PreviewUIComponent{
			{ID: "message", Type: "textarea", Label: "Feedback"},
			{ID: "risk", Type: "segmented", Label: "Risk", Props: map[string]any{"options": []string{"low", "medium", "high"}}},
		},
		Actions: []PreviewUIAction{
			{ID: "triage-follow-up", Label: "Queue follow-up", Target: "follow_up_work"},
			{ID: "triage-decision", Label: "Ask owner decision", Target: "owner_decision_required"},
			{ID: "comment-only", Label: "Keep as comment", Target: "comment_only"},
		},
	}
}

func parsePositiveInt(raw string, fallback int) int {
	value, err := strconv.Atoi(strings.TrimSpace(raw))
	if err != nil || value < 0 {
		return fallback
	}
	if value == 0 && fallback > 0 {
		return fallback
	}
	if value > 200 {
		return 200
	}
	return value
}
