package web

import (
	"fmt"
	"net/http"
	"strings"
	"unicode"

	argoragit "argora/internal/git"
	runpkg "argora/internal/run"
	"argora/internal/taskgraph"
)

func (s *Server) handleRunExports(w http.ResponseWriter, r *http.Request, record runpkg.Record, parts []string) {
	if r.Method != http.MethodGet {
		methodNotAllowed(w)
		return
	}
	kind, taskID, ref, ok := s.exportRef(record, parts)
	if !ok {
		writeErrorMessage(w, http.StatusNotFound, "archive source is not available")
		return
	}
	commit, err := argoragit.RefCommit(r.Context(), s.opts.Project.RepoPath, ref)
	if err != nil {
		writeErrorMessage(w, http.StatusNotFound, "archive source is not available")
		return
	}
	label := kind
	if taskID != "" {
		label = taskID
	}
	shortCommit := commit
	if len(shortCommit) > 7 {
		shortCommit = shortCommit[:7]
	}
	base := safeArchiveSegment("argora-" + record.ID + "-" + label + "-" + shortCommit)
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s.zip"`, base))
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Argora-Archive-Ref", commit)
	w.WriteHeader(http.StatusOK)
	if err := argoragit.ArchiveZIP(r.Context(), s.opts.Project.RepoPath, commit, base, w); err != nil {
		return
	}
}

func (s *Server) exportRef(record runpkg.Record, parts []string) (kind, taskID, ref string, ok bool) {
	if len(parts) == 1 {
		switch parts[0] {
		case "integration.zip":
			return "integration", "", argoragit.IntegrationBranchName(s.branchPrefix(), record.ID), true
		case "final.zip":
			return "final", "", argoragit.FinalBranchName(s.branchPrefix(), record.ID), true
		}
		return "", "", "", false
	}
	if len(parts) != 2 || parts[0] != "task" || !strings.HasSuffix(parts[1], ".zip") {
		return "", "", "", false
	}
	taskID = strings.TrimSuffix(parts[1], ".zip")
	graph, err := taskgraph.Load(record.TaskGraphPath)
	if err != nil {
		return "", "", "", false
	}
	for _, task := range graph.Tasks {
		if task.ID == taskID {
			return "task", taskID, argoragit.BranchName(s.branchPrefix(), record.ID, taskID), true
		}
	}
	return "", "", "", false
}

func safeArchiveSegment(value string) string {
	var out strings.Builder
	for _, r := range value {
		if unicode.IsLetter(r) || unicode.IsDigit(r) || r == '-' || r == '_' || r == '.' {
			out.WriteRune(r)
		} else {
			out.WriteByte('-')
		}
	}
	return strings.Trim(out.String(), "-.")
}
