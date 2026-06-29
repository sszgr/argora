package runsummary

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"argora/internal/decisions"
	"argora/internal/intake"
	runpkg "argora/internal/run"
	"argora/internal/scheduler"
	"argora/internal/trace"
	"argora/internal/workqueue"
)

type Runtime struct {
	ActiveJobID        string            `json:"active_job_id,omitempty"`
	StaleRunning       bool              `json:"stale_running"`
	Recoverable        bool              `json:"recoverable"`
	LastEventAt        string            `json:"last_event_at,omitempty"`
	InterruptedTasks   []string          `json:"interrupted_tasks,omitempty"`
	NextAction         string            `json:"next_action"`
	OwnerNextAction    string            `json:"owner_next_action"`
	OwnerActionLabel   string            `json:"owner_next_action_label"`
	OwnerActionReason  string            `json:"owner_next_action_reason"`
	RecommendedChoice  string            `json:"recommended_choice,omitempty"`
	Confidence         float64           `json:"confidence,omitempty"`
	AllowedActions     []string          `json:"allowed_owner_actions,omitempty"`
	EvidenceLinks      map[string]string `json:"evidence_links,omitempty"`
	Blockers           []string          `json:"blockers,omitempty"`
	LatestEventType    string            `json:"latest_event_type,omitempty"`
	LatestAgentLogPath string            `json:"latest_agent_log_path,omitempty"`
	Queue              *workqueue.Health `json:"queue,omitempty"`
}

type Input struct {
	Record      runpkg.Record
	Status      scheduler.Status
	ActiveJobID string
}

func Summarize(input Input) Runtime {
	record := input.Record
	status := input.Status
	runtime := Runtime{
		ActiveJobID:        strings.TrimSpace(input.ActiveJobID),
		LastEventAt:        status.LastEventAt,
		NextAction:         nextAction(record, status),
		LatestAgentLogPath: latestAgentLogPath(record.Path),
	}
	if latest, ok := latestEvent(record.Path); ok {
		runtime.LatestEventType = latest.Type
		if runtime.LastEventAt == "" {
			runtime.LastEventAt = latest.Time
		}
	}
	if runtime.ActiveJobID != "" {
		runtime.Blockers = append(runtime.Blockers, fmt.Sprintf("active job %s is still running", runtime.ActiveJobID))
	}
	if queue, err := workqueue.Load(workqueue.Path(record.Path)); err == nil {
		health := workqueue.Inspect(queue, runtime.ActiveJobID)
		runtime.Queue = &health
		runtime.Blockers = append(runtime.Blockers, health.Blockers...)
		switch health.RecommendedNextAction {
		case "recover_queue", "retry_failed_work", "resolve_queue_blockers", "approve_high_risk_work", "resume_queue", "queue_stopped":
			runtime.NextAction = health.RecommendedNextAction
			runtime.Recoverable = health.RecommendedNextAction == "recover_queue" || health.RecommendedNextAction == "retry_failed_work" || health.RecommendedNextAction == "resolve_queue_blockers"
		}
	}
	for _, task := range status.Tasks {
		if task.Status == scheduler.TaskInterrupted {
			runtime.InterruptedTasks = append(runtime.InterruptedTasks, task.ID)
		}
		switch task.Status {
		case scheduler.TaskFailed:
			runtime.Blockers = append(runtime.Blockers, fmt.Sprintf("task %s failed", task.ID))
		case scheduler.TaskBlocked:
			if runtime.Queue == nil || contains(runtime.Queue.BlockedItems, task.ID) {
				runtime.Blockers = append(runtime.Blockers, fmt.Sprintf("task %s is blocked", task.ID))
			}
		}
	}
	runtime.StaleRunning = status.Status == scheduler.RunRunning && runtime.ActiveJobID == ""
	runtime.Recoverable = runtime.Recoverable || runtime.StaleRunning || len(runtime.InterruptedTasks) > 0
	if runtime.Recoverable {
		if !isQueueRecoveryAction(runtime.NextAction) {
			runtime.NextAction = "recover"
		}
		if runtime.StaleRunning {
			runtime.Blockers = append(runtime.Blockers, "run-status.json says running but no active web job owns the run")
		}
		if len(runtime.InterruptedTasks) > 0 {
			runtime.Blockers = append(runtime.Blockers, "one or more tasks were interrupted and need retry or a new run")
		}
	}
	if !runtime.Recoverable && hasPendingDecisionType(record.Path, decisions.TypeFinalSubmit) {
		runtime.NextAction = "resolve_final_submit"
		runtime.Blockers = append(runtime.Blockers, "final-submit owner decision is pending")
	}
	applyOwnerRecommendation(&runtime, record)
	return runtime
}

func isQueueRecoveryAction(action string) bool {
	switch action {
	case "recover_queue", "retry_failed_work", "resolve_queue_blockers":
		return true
	default:
		return false
	}
}

func nextAction(record runpkg.Record, status scheduler.Status) string {
	if !record.HasProposals {
		if artifact, err := intake.Load(record.Path); err == nil && !intake.Ready(artifact) {
			return "answer_intake"
		}
	}
	if !record.HasProposals {
		return "propose"
	}
	if !record.HasApprovedPlan {
		return "approve_proposal"
	}
	if !fileExists(record.PRDPath) {
		return "generate_prd"
	}
	if !fileExists(record.ApprovedPRDPath) {
		return "approve_prd"
	}
	if !record.HasTaskGraph {
		return "plan"
	}
	if !fileExists(record.TasksApprovedPath) {
		return "approve_tasks"
	}
	if status.Status == "" || status.Status == scheduler.RunRunning || hasRunnableTask(status.Tasks) {
		return "run"
	}
	if !fileExists(filepath.Join(record.Path, "integration-report.md")) {
		return "integrate"
	}
	if hasPendingDecisionType(record.Path, decisions.TypeFinalSubmit) {
		return "resolve_final_submit"
	}
	if !fileExists(filepath.Join(record.Path, "final-report.md")) {
		return "report"
	}
	if submitStatus(record.Path) != "submitted" {
		return "submit"
	}
	return "done"
}

func hasPendingDecisionType(runPath, decisionType string) bool {
	items, err := decisions.List(runPath)
	if err != nil {
		return false
	}
	for _, item := range items {
		if item.Type == decisionType && item.Status == decisions.StatusPending {
			return true
		}
	}
	return false
}

func hasRunnableTask(tasks []scheduler.TaskStatus) bool {
	if len(tasks) == 0 {
		return false
	}
	for _, task := range tasks {
		switch task.Status {
		case scheduler.TaskPending, scheduler.TaskFailed, scheduler.TaskBlocked, scheduler.TaskInterrupted:
			return true
		}
	}
	return false
}

func submitStatus(runPath string) string {
	eventsPath := trace.EventsPath(runPath)
	file, err := os.Open(eventsPath)
	if err != nil {
		return "not_submitted"
	}
	defer file.Close()
	status := "not_submitted"
	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		var event trace.Event
		if err := json.Unmarshal(scanner.Bytes(), &event); err != nil {
			continue
		}
		if event.Type != "submit_finished" {
			continue
		}
		if event.Status == "completed" {
			status = "submitted"
		} else {
			status = event.Status
		}
	}
	return status
}

func applyOwnerRecommendation(runtime *Runtime, record runpkg.Record) {
	if runtime == nil {
		return
	}
	action := strings.TrimSpace(runtime.NextAction)
	if action == "" {
		action = "inspect"
	}
	runtime.OwnerNextAction = action
	runtime.OwnerActionLabel = ownerActionLabel(action)
	runtime.OwnerActionReason = ownerActionReason(action, *runtime)
	runtime.RecommendedChoice = recommendedChoice(action, record.Path)
	runtime.Confidence = ownerActionConfidence(action, *runtime)
	runtime.AllowedActions = allowedOwnerActions(action, record.Path)
	runtime.EvidenceLinks = evidenceLinks(record)
}

func ownerActionLabel(action string) string {
	switch action {
	case "propose":
		return "Generate proposals"
	case "answer_intake":
		return "Confirm direction"
	case "approve_proposal":
		return "Approve a proposal"
	case "plan":
		return "Generate task graph"
	case "generate_prd":
		return "Generate PRD"
	case "approve_prd":
		return "Approve PRD"
	case "approve_tasks":
		return "Approve task graph"
	case "run":
		return "Run queued work"
	case "integrate":
		return "Prepare integration"
	case "resolve_final_submit":
		return "Resolve final submit"
	case "report":
		return "Generate final report"
	case "submit":
		return "Submit final branch"
	case "recover", "recover_queue":
		return "Recover interrupted work"
	case "resolve_queue_blockers":
		return "Resolve queue blockers"
	case "retry_failed_work":
		return "Retry failed work"
	case "approve_high_risk_work":
		return "Approve high-risk work"
	case "resume_queue":
		return "Resume queue"
	case "queue_stopped":
		return "Queue stopped"
	case "done":
		return "No owner action required"
	default:
		return "Inspect run"
	}
}

func ownerActionReason(action string, runtime Runtime) string {
	if len(runtime.Blockers) > 0 {
		return runtime.Blockers[0]
	}
	switch action {
	case "propose":
		return "No proposal artifact exists for this run yet."
	case "answer_intake":
		return "Argora needs the owner to answer idea intake questions or use Smart defaults before proposal generation."
	case "approve_proposal":
		return "Proposal options exist and need owner direction before planning."
	case "plan":
		return "An approved PRD exists; Argora can break it into executable work."
	case "generate_prd":
		return "An approved proposal exists and needs a product contract before planning."
	case "approve_prd":
		return "A PRD draft exists and needs owner approval before planning."
	case "approve_tasks":
		return "A task graph exists and needs owner approval before execution."
	case "run":
		return "Approved work is ready for agents to execute."
	case "integrate":
		return "Execution is complete and integration output has not been prepared."
	case "resolve_final_submit":
		return "Integration is ready and the owner must decide whether to submit."
	case "report":
		return "Final report is missing."
	case "submit":
		return "Final output is approved and ready for submit checks."
	case "resume_queue":
		return "The work queue is paused; resume it when the owner is ready for agents to continue."
	case "queue_stopped":
		return "The work queue has been stopped by the owner and will not claim more work."
	case "resolve_queue_blockers":
		return "One or more work queue items are blocked and need inspection, retry, skip, or cancellation."
	case "retry_failed_work":
		return "One or more root work items failed. Inspect the validation evidence, then retry or skip the failed item."
	case "approve_high_risk_work":
		return "Queued high-risk work needs owner approval before agents may claim it."
	case "recover", "recover_queue":
		return "Work appears interrupted and needs recovery before execution can continue."
	case "done":
		return "Run appears complete and submitted."
	default:
		return "Inspect the run artifacts and current status."
	}
}

func recommendedChoice(action, runPath string) string {
	switch action {
	case "resolve_final_submit":
		if hasPendingDecisionType(runPath, decisions.TypeFinalSubmit) {
			return "submit"
		}
	case "approve_high_risk_work":
		if hasPendingDecisionType(runPath, decisions.TypeHighRiskWork) {
			return "approve"
		}
	case "approve_tasks":
		return "approve"
	case "approve_proposal":
		return "review_then_approve"
	case "answer_intake":
		return "answer_or_default"
	case "recover", "recover_queue":
		return "recover"
	case "resume_queue":
		return "resume_queue"
	}
	return ""
}

func ownerActionConfidence(action string, runtime Runtime) float64 {
	if runtime.Recoverable || len(runtime.Blockers) > 0 {
		return 0.9
	}
	switch action {
	case "done":
		return 0.95
	case "inspect":
		return 0.55
	default:
		return 0.8
	}
}

func allowedOwnerActions(action, runPath string) []string {
	switch action {
	case "propose":
		return []string{"generate_proposals"}
	case "answer_intake":
		return []string{"answer_intake", "use_smart_defaults"}
	case "approve_proposal":
		return []string{"revise_proposal", "review_proposal", "approve_proposal"}
	case "plan":
		return []string{"generate_task_graph"}
	case "generate_prd":
		return []string{"generate_prd", "revise_prd"}
	case "approve_prd":
		return []string{"revise_prd", "approve_prd"}
	case "approve_tasks":
		return []string{"approve_tasks"}
	case "run":
		return []string{"run", "pause", "stop"}
	case "integrate":
		return []string{"integrate"}
	case "resolve_final_submit":
		return decisionActions(runPath, decisions.TypeFinalSubmit)
	case "approve_high_risk_work":
		return decisionActions(runPath, decisions.TypeHighRiskWork)
	case "recover", "recover_queue":
		return []string{"recover", "inspect_artifacts"}
	case "resolve_queue_blockers":
		return []string{"inspect_blockers", "retry_or_skip_work"}
	case "retry_failed_work":
		return []string{"inspect_blockers", "retry_or_skip_work"}
	case "resume_queue":
		return []string{"resume_queue"}
	case "queue_stopped":
		return []string{"inspect_queue", "create_new_run"}
	case "report":
		return []string{"generate_report"}
	case "submit":
		return []string{"submit"}
	case "done":
		return []string{"inspect_report"}
	default:
		return []string{"inspect_run"}
	}
}

func contains(values []string, want string) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}

func decisionActions(runPath, decisionType string) []string {
	items, err := decisions.List(runPath)
	if err != nil {
		return []string{"inspect_decisions"}
	}
	for _, item := range items {
		if item.Type != decisionType || item.Status != decisions.StatusPending {
			continue
		}
		actions := make([]string, 0, len(item.Choices))
		for _, choice := range item.Choices {
			actions = append(actions, "resolve_decision:"+item.ID+":"+choice.ID)
		}
		if len(actions) > 0 {
			return actions
		}
	}
	return []string{"inspect_decisions"}
}

func evidenceLinks(record runpkg.Record) map[string]string {
	links := map[string]string{
		"run_dir": record.Path,
	}
	addExisting := func(key, path string) {
		if fileExists(path) {
			links[key] = path
		}
	}
	addExisting("proposals", record.ProposalPath)
	addExisting("intake", record.IntakePath)
	addExisting("approved_plan", record.ApprovedPath)
	addExisting("task_graph", record.TaskGraphPath)
	addExisting("tasks_approval", record.TasksApprovedPath)
	addExisting("work_queue", workqueue.Path(record.Path))
	addExisting("integration_report", filepath.Join(record.Path, "integration-report.md"))
	addExisting("final_report", filepath.Join(record.Path, "final-report.md"))
	if latest := latestAgentLogPath(record.Path); latest != "" {
		links["latest_agent_log"] = latest
	}
	if pending, err := decisions.PendingList(record.Path); err == nil && len(pending) > 0 {
		links["pending_decision"] = pending[0].Path
	}
	return links
}

func latestEvent(runPath string) (trace.Event, bool) {
	file, err := os.Open(trace.EventsPath(runPath))
	if err != nil {
		return trace.Event{}, false
	}
	defer file.Close()
	var latest trace.Event
	found := false
	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		var event trace.Event
		if err := json.Unmarshal(scanner.Bytes(), &event); err != nil {
			continue
		}
		latest = event
		found = true
	}
	return latest, found
}

func latestAgentLogPath(runPath string) string {
	matches, err := filepath.Glob(filepath.Join(trace.AgentLogsPath(runPath), "*.json"))
	if err != nil || len(matches) == 0 {
		return ""
	}
	return matches[len(matches)-1]
}

func fileExists(path string) bool {
	info, err := os.Stat(path)
	return err == nil && !info.IsDir()
}
