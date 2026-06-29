package web

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	argoragit "argora/internal/git"
	runpkg "argora/internal/run"
	"argora/internal/runintegration"
	"argora/internal/scheduler"
	"argora/internal/taskgraph"
	"argora/internal/trace"
)

type BranchTreeNode struct {
	ID              string                    `json:"id"`
	Kind            string                    `json:"kind"`
	Label           string                    `json:"label"`
	TaskID          string                    `json:"task_id,omitempty"`
	Branch          string                    `json:"branch,omitempty"`
	HeadCommit      string                    `json:"head_commit,omitempty"`
	Status          string                    `json:"status"`
	Dependencies    []string                  `json:"dependencies,omitempty"`
	Integrated      bool                      `json:"integrated,omitempty"`
	IntegratedAt    string                    `json:"integrated_at,omitempty"`
	PendingSync     bool                      `json:"pending_sync,omitempty"`
	Blocker         string                    `json:"blocker,omitempty"`
	Validation      string                    `json:"validation,omitempty"`
	Review          string                    `json:"review,omitempty"`
	RepairCount     int                       `json:"repair_count,omitempty"`
	SubmittedCommit string                    `json:"submitted_commit,omitempty"`
	NotPushed       bool                      `json:"not_pushed,omitempty"`
	Worktree        WorktreeHealth            `json:"worktree"`
	RecentCommits   []argoragit.CommitSummary `json:"recent_commits,omitempty"`
	ReadonlyActions map[string]string         `json:"readonly_actions,omitempty"`
}

type BranchTreeEdge struct {
	From string `json:"from"`
	To   string `json:"to"`
	Type string `json:"type"`
}

type BranchTreeResponse struct {
	RunID  string            `json:"run_id"`
	Nodes  []BranchTreeNode  `json:"nodes"`
	Edges  []BranchTreeEdge  `json:"edges"`
	Graph  BranchCommitGraph `json:"graph"`
	Status string            `json:"status"`
}

type BranchCommitGraph struct {
	Rows  []BranchGraphRow `json:"rows"`
	Refs  []string         `json:"refs,omitempty"`
	Error string           `json:"error,omitempty"`
}

type BranchGraphRow struct {
	Graph   string   `json:"graph"`
	SHA     string   `json:"sha"`
	Parents []string `json:"parents,omitempty"`
	Subject string   `json:"subject"`
	Refs    string   `json:"refs,omitempty"`
	Labels  []string `json:"labels,omitempty"`
	Status  string   `json:"status,omitempty"`
}

func (s *Server) handleBranchTree(w http.ResponseWriter, r *http.Request, record runpkg.Record, parts []string) {
	if len(parts) != 0 {
		http.NotFound(w, r)
		return
	}
	tree, err := s.branchTree(r.Context(), record)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, tree)
}

func (s *Server) branchTree(ctx context.Context, record runpkg.Record) (BranchTreeResponse, error) {
	graph, err := taskgraph.Load(record.TaskGraphPath)
	if err != nil {
		return BranchTreeResponse{}, err
	}
	runStatus, _ := loadRunStatus(filepath.Join(record.Path, "run-status.json"))
	statusByID := map[string]scheduler.TaskStatus{}
	for _, item := range runStatus.Tasks {
		statusByID[item.ID] = item
	}
	state, stateErr := runintegration.Load(record.Path)
	if stateErr != nil {
		state = runintegration.State{IntegratedTasks: map[string]runintegration.IntegratedTask{}}
	}
	pending := stringSet(state.PendingSync)
	repairsByTask := repairCountByTask(record.Path)
	submit := submitSummary(record.Path)

	projectBranch, _ := argoragit.CurrentBranch(ctx, s.opts.Project.RepoPath)
	projectHead, _ := argoragit.HeadCommit(ctx, s.opts.Project.RepoPath)
	nodes := []BranchTreeNode{{
		ID:            "project-head",
		Kind:          "project-head",
		Label:         "Project HEAD",
		Branch:        projectBranch,
		HeadCommit:    projectHead,
		Status:        "current",
		RecentCommits: recentCommits(ctx, s.opts.Project.RepoPath, "HEAD"),
		Worktree:      s.inspectWorktree(ctx, "project", "", s.opts.Project.RepoPath, projectBranch),
		ReadonlyActions: map[string]string{
			"files": runAPI(record.ID, "/files/tree?root=repo"),
		},
	}}
	edges := []BranchTreeEdge{}

	integrationBranch := state.Branch
	if integrationBranch == "" {
		integrationBranch = argoragit.IntegrationBranchName(s.branchPrefix(), record.ID)
	}
	integrationWorktree := state.Worktree
	if integrationWorktree == "" {
		integrationWorktree = argoragit.IntegrationWorktreePath(s.opts.Paths.WorktreesDir, s.opts.Project.ID, record.ID)
	}
	integrationNode := BranchTreeNode{
		ID:         "integration",
		Kind:       "integration",
		Label:      "Integration",
		Branch:     integrationBranch,
		HeadCommit: state.HeadCommit,
		Status:     integrationStatus(state, stateErr),
		Blocker:    state.Blocker,
		Worktree:   s.inspectWorktree(ctx, "integration", "", integrationWorktree, integrationBranch),
		ReadonlyActions: map[string]string{
			"files":   runAPI(record.ID, "/files/tree?root=integration"),
			"diff":    runAPI(record.ID, "/integration/diff"),
			"repairs": runAPI(record.ID, "/integration/repairs"),
		},
	}
	if integrationNode.HeadCommit == "" && integrationNode.Worktree.BranchExists {
		integrationNode.HeadCommit, _ = argoragit.RefCommit(ctx, s.opts.Project.RepoPath, integrationBranch)
	}
	if integrationNode.Worktree.BranchExists {
		integrationNode.RecentCommits = recentCommits(ctx, s.opts.Project.RepoPath, integrationBranch)
		integrationNode.ReadonlyActions["download"] = runAPI(record.ID, "/exports/integration.zip")
		integrationNode.ReadonlyActions["preview_start"] = runAPI(record.ID, "/preview/start")
	}
	nodes = append(nodes, integrationNode)
	edges = append(edges, BranchTreeEdge{From: "project-head", To: "integration", Type: "based_on"})

	for _, task := range graph.Tasks {
		branch := argoragit.BranchName(s.branchPrefix(), record.ID, task.ID)
		worktree := argoragit.WorktreePath(s.opts.Paths.WorktreesDir, s.opts.Project.ID, record.ID, task.ID)
		taskStatus := statusByID[task.ID]
		node := BranchTreeNode{
			ID:           task.ID,
			Kind:         "task",
			Label:        task.ID,
			TaskID:       task.ID,
			Branch:       branch,
			HeadCommit:   taskStatus.LatestCommit,
			Status:       firstNonEmpty(taskStatus.Status, "pending"),
			Dependencies: task.Dependencies,
			PendingSync:  pending[task.ID],
			Blocker:      taskStatus.Error,
			Validation:   summaryValue(filepath.Join(record.Path, "tests", task.ID+"-test.json"), "status"),
			Review:       firstNonEmpty(taskStatus.ReviewVerdict, summaryValue(filepath.Join(record.Path, "reviews", task.ID+"-review.json"), "verdict")),
			RepairCount:  repairsByTask[task.ID],
			Worktree:     s.inspectWorktree(ctx, "task", task.ID, worktree, branch),
			ReadonlyActions: map[string]string{
				"summary":    runAPI(record.ID, "/tasks/"+task.ID+"/summary"),
				"diff":       runAPI(record.ID, "/tasks/"+task.ID+"/diff"),
				"files":      runAPI(record.ID, "/files/tree?root=task-worktree:"+task.ID),
				"validation": runAPI(record.ID, "/tasks/"+task.ID+"/validation"),
				"review":     runAPI(record.ID, "/tasks/"+task.ID+"/review"),
				"attempts":   runAPI(record.ID, "/tasks/"+task.ID+"/attempts"),
			},
		}
		if integrated, ok := state.IntegratedTasks[task.ID]; ok {
			node.Integrated = true
			node.IntegratedAt = integrated.IntegratedAt
		}
		if node.HeadCommit == "" && node.Worktree.BranchExists {
			node.HeadCommit, _ = argoragit.RefCommit(ctx, s.opts.Project.RepoPath, branch)
		}
		if node.Worktree.BranchExists {
			node.RecentCommits = recentCommits(ctx, s.opts.Project.RepoPath, branch)
			node.ReadonlyActions["download"] = runAPI(record.ID, "/exports/task/"+task.ID+".zip")
			node.ReadonlyActions["preview_start"] = runAPI(record.ID, "/preview/start")
		}
		nodes = append(nodes, node)
		edges = append(edges, BranchTreeEdge{From: "integration", To: task.ID, Type: "based_on"})
		for _, dep := range task.Dependencies {
			edges = append(edges, BranchTreeEdge{From: dep, To: task.ID, Type: "depends_on"})
		}
		if node.Integrated {
			edges = append(edges, BranchTreeEdge{From: task.ID, To: "integration", Type: "integrated_into"})
		}
	}

	finalBranch := argoragit.FinalBranchName(s.branchPrefix(), record.ID)
	finalWorktree := argoragit.FinalWorktreePath(s.opts.Paths.WorktreesDir, s.opts.Project.ID, record.ID)
	finalNode := BranchTreeNode{
		ID:       "final",
		Kind:     "final",
		Label:    "Final Snapshot",
		Branch:   finalBranch,
		Status:   "missing",
		Worktree: s.inspectWorktree(ctx, "final", "", finalWorktree, finalBranch),
		ReadonlyActions: map[string]string{
			"diff":  runAPI(record.ID, "/final/diff"),
			"files": runAPI(record.ID, "/files/tree?root=final"),
		},
	}
	if finalNode.Worktree.BranchExists {
		finalNode.Status = "frozen"
		if submit.Status == "submitted" {
			finalNode.Status = "submitted"
			finalNode.SubmittedCommit = submit.Commit
			finalNode.NotPushed = true
		}
		finalNode.HeadCommit, _ = argoragit.RefCommit(ctx, s.opts.Project.RepoPath, finalBranch)
		finalNode.RecentCommits = recentCommits(ctx, s.opts.Project.RepoPath, finalBranch)
		finalNode.ReadonlyActions["download"] = runAPI(record.ID, "/exports/final.zip")
		finalNode.ReadonlyActions["preview_start"] = runAPI(record.ID, "/preview/start")
	}
	nodes = append(nodes, finalNode)
	edges = append(edges, BranchTreeEdge{From: "integration", To: "final", Type: "frozen_as"})
	commitGraph := s.branchCommitGraph(ctx, record, nodes)
	return BranchTreeResponse{RunID: record.ID, Nodes: nodes, Edges: edges, Graph: commitGraph, Status: runStatus.Status}, nil
}

func (s *Server) branchCommitGraph(ctx context.Context, record runpkg.Record, nodes []BranchTreeNode) BranchCommitGraph {
	refs := []string{"HEAD"}
	labelsBySHA := map[string][]string{}
	statusBySHA := map[string]string{}
	for _, node := range nodes {
		if strings.TrimSpace(node.Branch) != "" && node.Worktree.BranchExists {
			refs = append(refs, node.Branch)
		}
		if strings.TrimSpace(node.HeadCommit) != "" {
			labelsBySHA[node.HeadCommit] = append(labelsBySHA[node.HeadCommit], node.Label)
			if node.Status != "" {
				statusBySHA[node.HeadCommit] = node.Status
			}
		}
		if strings.TrimSpace(node.SubmittedCommit) != "" {
			labelsBySHA[node.SubmittedCommit] = append(labelsBySHA[node.SubmittedCommit], "submitted")
			statusBySHA[node.SubmittedCommit] = node.Status
		}
	}
	refs = uniqueNonEmpty(refs)
	rows, err := argoragit.CommitGraph(ctx, s.opts.Project.RepoPath, refs, 80)
	if err != nil {
		return BranchCommitGraph{Refs: refs, Error: err.Error()}
	}
	out := make([]BranchGraphRow, 0, len(rows))
	for _, row := range rows {
		out = append(out, BranchGraphRow{
			Graph:   row.Graph,
			SHA:     row.SHA,
			Parents: row.Parents,
			Subject: row.Subject,
			Refs:    row.Refs,
			Labels:  labelsBySHA[row.SHA],
			Status:  statusBySHA[row.SHA],
		})
	}
	return BranchCommitGraph{Rows: out, Refs: refs}
}

func repairCountByTask(runPath string) map[string]int {
	counts := map[string]int{}
	events, _, _ := loadEvents(trace.EventsPath(runPath))
	for _, event := range events {
		if event.Type == "integration_repair_finished" && strings.TrimSpace(event.TaskID) != "" {
			counts[event.TaskID]++
		}
	}
	return counts
}

func recentCommits(ctx context.Context, repoRoot, ref string) []argoragit.CommitSummary {
	commits, _ := argoragit.RecentCommits(ctx, repoRoot, ref, 5)
	return commits
}

func runAPI(runID, suffix string) string {
	return "/api/v1/runs/" + runID + suffix
}

func stringSet(values []string) map[string]bool {
	out := map[string]bool{}
	for _, value := range values {
		out[value] = true
	}
	return out
}

func uniqueNonEmpty(values []string) []string {
	out := []string{}
	seen := map[string]bool{}
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value == "" || seen[value] {
			continue
		}
		seen[value] = true
		out = append(out, value)
	}
	return out
}

func integrationStatus(state runintegration.State, loadErr error) string {
	if loadErr != nil {
		return "missing"
	}
	if strings.TrimSpace(state.Blocker) != "" {
		return "blocked"
	}
	if len(state.PendingSync) > 0 {
		return "syncing"
	}
	return "ready"
}

func summaryValue(path, key string) string {
	data, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	var value map[string]any
	if json.Unmarshal(data, &value) != nil {
		return ""
	}
	if item, ok := value[key].(string); ok {
		return item
	}
	return ""
}
