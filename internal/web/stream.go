package web

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	runpkg "argora/internal/run"
	"argora/internal/trace"
)

func (s *Server) handleRunStream(w http.ResponseWriter, r *http.Request, record runpkg.Record) {
	if r.Method != http.MethodGet {
		methodNotAllowed(w)
		return
	}
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeErrorMessage(w, http.StatusInternalServerError, "streaming is not supported")
		return
	}
	w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")

	since := strings.TrimSpace(r.URL.Query().Get("since"))
	cursor := parseStreamCursor(r.URL.Query().Get("cursor"), r.Header.Get("Last-Event-ID"))
	sent := map[string]bool{}
	sendAvailable := func() bool {
		events, _, err := loadEvents(trace.EventsPath(record.Path))
		if err != nil {
			return true
		}
		for i, event := range events {
			seq := i + 1
			if cursor > 0 && seq <= cursor {
				continue
			}
			if since != "" && event.Time <= since {
				continue
			}
			key := streamEventKey(event)
			if sent[key] {
				continue
			}
			value := any(event)
			if s.opts.Hosted {
				value = sanitizeHostedJSONValue(event)
			}
			if err := writeSSEEvent(w, "run_event", seq, value); err != nil {
				return false
			}
			sent[key] = true
			flusher.Flush()
		}
		return true
	}
	if !sendAvailable() {
		return
	}
	_, _ = fmt.Fprint(w, ": connected\n\n")
	flusher.Flush()

	ticker := time.NewTicker(500 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-ticker.C:
			if !sendAvailable() {
				return
			}
			_, _ = fmt.Fprint(w, ": keepalive\n\n")
			flusher.Flush()
		}
	}
}

func writeSSEEvent(w http.ResponseWriter, eventType string, id int, value any) error {
	data, err := json.Marshal(value)
	if err != nil {
		return err
	}
	if id > 0 {
		if _, err := fmt.Fprintf(w, "id: %d\n", id); err != nil {
			return err
		}
	}
	if _, err := fmt.Fprintf(w, "event: %s\n", eventType); err != nil {
		return err
	}
	if _, err := fmt.Fprintf(w, "data: %s\n\n", data); err != nil {
		return err
	}
	return nil
}

func streamEventKey(event trace.Event) string {
	data, _ := json.Marshal(event)
	return string(data)
}

func parseStreamCursor(values ...string) int {
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value == "" {
			continue
		}
		parsed, err := strconv.Atoi(value)
		if err == nil && parsed > 0 {
			return parsed
		}
	}
	return 0
}
