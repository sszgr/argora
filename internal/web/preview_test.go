package web

import (
	"encoding/json"
	"fmt"
	"net"
	"net/http/httptest"
	"runtime"
	"testing"
	"time"
)

func TestPreviewRestartStopsPreviousRootSession(t *testing.T) {
	server, record := newTestServer(t)
	command := "sleep 20"
	if runtime.GOOS == "windows" {
		command = "ping -n 20 127.0.0.1 >NUL"
	}
	firstBody := post(t, server, "/api/v1/runs/"+record.ID+"/preview/start", fmt.Sprintf(`{"root":"repo","command":%q}`, command), 202)
	var first struct {
		Preview PreviewSession `json:"preview"`
	}
	if err := json.Unmarshal([]byte(firstBody), &first); err != nil {
		t.Fatal(err)
	}
	secondBody := post(t, server, "/api/v1/runs/"+record.ID+"/preview/start", fmt.Sprintf(`{"root":"repo","command":%q}`, command), 202)
	var second struct {
		Preview PreviewSession `json:"preview"`
	}
	if err := json.Unmarshal([]byte(secondBody), &second); err != nil {
		t.Fatal(err)
	}
	if first.Preview.ID == second.Preview.ID {
		t.Fatalf("expected restart to create a new session, got %q", first.Preview.ID)
	}
	t.Cleanup(func() {
		_ = post(t, server, "/api/v1/runs/"+record.ID+"/preview/"+second.Preview.ID+"/stop", `{}`, 200)
		waitForPreviewStatus(t, server, record.ID, second.Preview.ID, "stopped")
	})
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		body := get(t, server, "/api/v1/runs/"+record.ID+"/preview", 200)
		var listed struct {
			Previews []PreviewSession `json:"previews"`
		}
		if err := json.Unmarshal([]byte(body), &listed); err != nil {
			t.Fatal(err)
		}
		var firstStatus, secondStatus string
		for _, session := range listed.Previews {
			if session.ID == first.Preview.ID {
				firstStatus = session.Status
			}
			if session.ID == second.Preview.ID {
				secondStatus = session.Status
			}
		}
		if firstStatus == "stopped" && secondStatus == "running" {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("first preview was not stopped after restart")
}

func waitForPreviewStatus(t *testing.T, server *httptest.Server, runID, previewID, status string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		body := get(t, server, "/api/v1/runs/"+runID+"/preview", 200)
		var listed struct {
			Previews []PreviewSession `json:"previews"`
		}
		if err := json.Unmarshal([]byte(body), &listed); err != nil {
			t.Fatal(err)
		}
		for _, session := range listed.Previews {
			if session.ID == previewID && session.Status == status {
				return
			}
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func TestPreviewStoreListRefreshesReachability(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	port := listener.Addr().(*net.TCPAddr).Port
	store := NewPreviewStore()
	store.put(&PreviewSession{ID: "reachable", RunID: "run-1", Root: "repo", Status: "running", StartedAt: "2026-01-01T00:00:02Z", Port: port})
	store.put(&PreviewSession{ID: "unreachable", RunID: "run-1", Root: "repo", Status: "running", StartedAt: "2026-01-01T00:00:01Z", Port: 1})

	listed := store.List("run-1")
	if len(listed) != 2 {
		t.Fatalf("expected two sessions, got %d", len(listed))
	}
	byID := map[string]PreviewSession{}
	for _, session := range listed {
		byID[session.ID] = session
	}
	if !byID["reachable"].Reachable || byID["reachable"].HealthError != "" || byID["reachable"].LastCheckedAt == "" {
		t.Fatalf("reachable session health not refreshed: %+v", byID["reachable"])
	}
	if byID["unreachable"].Reachable || byID["unreachable"].HealthError == "" {
		t.Fatalf("unreachable session health not refreshed: %+v", byID["unreachable"])
	}
}

func TestReservePreviewPortSkipsActiveStorePorts(t *testing.T) {
	t.Setenv("ARGORA_PREVIEW_PORT_START", "19091")
	t.Setenv("ARGORA_PREVIEW_PORT_END", "19092")
	port, err := reservePreviewPort(map[int]bool{19091: true})
	if err != nil {
		t.Fatal(err)
	}
	if port != 19092 {
		t.Fatalf("expected reserve to skip occupied port 19091, got %d", port)
	}
}
