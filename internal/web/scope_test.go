package web

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"vibecockpit/internal/config"
	"vibecockpit/internal/inventory"
	"vibecockpit/internal/provider"
	"vibecockpit/internal/scancache"
)

// A route-level fixture avoids Start's disk indexing, browser launch and listener.
func focusedServer() *server {
	now := time.Now()
	sessions := []provider.Session{{
		ID: "session-one", Provider: "dsh", ProjectName: "example", ProjectPath: "/example",
		Created: now.AddDate(0, 0, -1), Modified: now, MessageCount: 4,
	}}
	return &server{
		cfg:               &config.Config{Terminal: "default", Theme: "dark", EnableMCP: true},
		sessionCache:      scancache.NewWithSessions(sessions, now),
		inventoryCache:    &inventory.Inventory{Tools: []inventory.ToolInfo{{ID: "dsh", Name: "DeepSeek Harness", Installed: true}}},
		inventoryCachedAt: now,
		inventoryTTL:      time.Hour,
	}
}

func TestRemovedEndpointsReturnJSON404(t *testing.T) {
	handler := focusedServer().routes()
	cases := []struct{ method, path string }{
		{"GET", "/api/boards"}, {"POST", "/api/boards"},
		{"GET", "/api/boards/example"}, {"DELETE", "/api/boards/example"},
		{"POST", "/api/boards/example/tasks"}, {"PUT", "/api/boards/example/tasks/task-one"},
		{"DELETE", "/api/boards/example/tasks/task-one"},
		{"POST", "/api/boards/example/tasks/task-one/run"},
		{"POST", "/api/boards/example/tasks/task-one/move"},
		{"GET", "/api/agents"}, {"POST", "/api/agents/run"},
		{"POST", "/api/agents/task-one/stop"}, {"GET", "/api/agents/task-one/log"},
		{"GET", "/api/agents/task-one/diff"}, {"POST", "/api/agents/task-one/merge"},
		{"DELETE", "/api/agents/task-one"}, {"GET", "/api/notifications"},
		{"GET", "/api/chats"}, {"POST", "/api/chats"},
		{"GET", "/api/chats/chat-one"}, {"DELETE", "/api/chats/chat-one"},
		{"POST", "/api/chats/chat-one/message"}, {"GET", "/api/chats/chat-one/files"},
		{"GET", "/api/chats/chat-one/files/artifact.html"},
		{"GET", "/api/jobs"}, {"POST", "/api/jobs"},
		{"GET", "/api/jobs/job-one"}, {"PUT", "/api/jobs/job-one"}, {"DELETE", "/api/jobs/job-one"},
		{"POST", "/api/jobs/job-one/trigger"}, {"POST", "/api/jobs/job-one/pause"},
		{"POST", "/api/jobs/job-one/resume"}, {"POST", "/api/jobs/job-one/cancel"},
		{"GET", "/api/jobs/job-one/runs"}, {"GET", "/api/not-a-route"},
	}
	for _, tc := range cases {
		t.Run(tc.method+" "+tc.path, func(t *testing.T) {
			w := httptest.NewRecorder()
			handler.ServeHTTP(w, httptest.NewRequest(tc.method, tc.path, strings.NewReader(`{}`)))
			if w.Code != http.StatusNotFound || w.Header().Get("Content-Type") != "application/json" {
				t.Fatalf("removed API returned status=%d content-type=%q body=%s", w.Code, w.Header().Get("Content-Type"), w.Body.String())
			}
			var body map[string]string
			if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil || body["error"] == "" {
				t.Fatalf("expected JSON error, got %s", w.Body.String())
			}
		})
	}
}

func TestSessionUsageAdoptionAndInventoryRemainAvailable(t *testing.T) {
	handler := focusedServer().routes()
	for _, path := range []string{"/api/sessions", "/api/costs", "/api/stats", "/api/inventory", "/api/tools", "/api/config", "/api/memory/search", "/api/memory/stats"} {
		t.Run(path, func(t *testing.T) {
			w := httptest.NewRecorder()
			handler.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
			if w.Code != http.StatusOK || !json.Valid(w.Body.Bytes()) {
				t.Fatalf("retained API returned status=%d body=%s", w.Code, w.Body.String())
			}
			switch path {
			case "/api/stats":
				var body struct {
					Timeline []struct{ Type string } `json:"timeline"`
				}
				if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
					t.Fatal(err)
				}
				if len(body.Timeline) != 1 || body.Timeline[0].Type != "first-session" {
					t.Fatalf("adoption timeline lost first tool use: %s", w.Body.String())
				}
			case "/api/costs", "/api/config":
				var body map[string]any
				if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
					t.Fatal(err)
				}
				for _, key := range []string{"plans", "agentPrompt", "toolConfigFiles", "models"} {
					if _, present := body[key]; present {
						t.Errorf("removed capability %q is still exposed", key)
					}
				}
			case "/api/tools":
				if !strings.Contains(w.Body.String(), "dsh") {
					t.Fatal("inventory still filters tools by removed headless execution support")
				}
			}
		})
	}
}

func TestModelOverridesRejectedBeforeSideEffects(t *testing.T) {
	handler := focusedServer().routes()
	projectDir := filepath.Join(t.TempDir(), "must-not-be-created")
	cases := []struct{ path, body string }{
		{"/api/launch", `{"sessionId":"session-one","provider":"dsh","model":"override"}`},
		{"/api/new", `{"dir":` + quotedJSON(t, projectDir) + `,"tool":"dsh","model":"override"}`},
	}
	for _, tc := range cases {
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, httptest.NewRequest("POST", tc.path, strings.NewReader(tc.body)))
		if w.Code != http.StatusBadRequest {
			t.Fatalf("%s accepted removed model override: status=%d body=%s", tc.path, w.Code, w.Body.String())
		}
	}
	if _, err := os.Stat(projectDir); !os.IsNotExist(err) {
		t.Fatalf("invalid new-session request created a directory: %v", err)
	}
}

func quotedJSON(t *testing.T, value string) string {
	t.Helper()
	encoded, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return string(encoded)
}

func TestSessionTimestampsRetainOffset(t *testing.T) {
	s := focusedServer()
	modified := time.Date(2026, time.October, 10, 0, 30, 0, 0, time.FixedZone("UTC+2", 2*60*60))
	s.sessionCache = scancache.NewWithSessions([]provider.Session{{
		ID: "session-one", Provider: "dsh", ProjectName: "example", ProjectPath: "/example",
		Created: modified, Modified: modified, MessageCount: 4,
	}}, time.Now())
	w := httptest.NewRecorder()
	s.routes().ServeHTTP(w, httptest.NewRequest("GET", "/api/sessions", nil))
	var sessions []apiSession
	if err := json.Unmarshal(w.Body.Bytes(), &sessions); err != nil || len(sessions) != 1 {
		t.Fatalf("invalid session response: %s", w.Body.String())
	}
	for _, value := range []string{sessions[0].Modified, sessions[0].Created} {
		parsed, err := time.Parse(time.RFC3339, value)
		if err != nil || !parsed.Equal(modified) {
			t.Fatalf("timestamp changed actual event time: %q", value)
		}
	}
}

type deleteScopeProvider struct {
	deleted string
	active  bool
}

func (p *deleteScopeProvider) Name() string { return "fixture" }
func (p *deleteScopeProvider) Icon() string { return "" }
func (p *deleteScopeProvider) ScanSessions(context.Context) ([]provider.Session, error) {
	return []provider.Session{{ID: "session-one", Provider: "fixture", IsActive: p.active}}, nil
}
func (p *deleteScopeProvider) ResumeCommand(provider.Session) (string, []string) { return "", nil }
func (p *deleteScopeProvider) NewCommand(string) (string, []string)              { return "", nil }
func (p *deleteScopeProvider) DeleteSession(id string) error {
	p.deleted = id
	return nil
}

func TestNativeSessionDeletionRemainsAndProtectsActiveSessions(t *testing.T) {
	for _, active := range []bool{false, true} {
		p := &deleteScopeProvider{active: active}
		s := focusedServer()
		s.providers = []provider.Provider{p}
		w := httptest.NewRecorder()
		s.routes().ServeHTTP(w, httptest.NewRequest("DELETE", "/api/sessions", strings.NewReader(`{"sessionId":"session-one","provider":"fixture"}`)))
		if active {
			if w.Code != http.StatusBadRequest || p.deleted != "" {
				t.Fatalf("active session deleted: status=%d deleted=%q", w.Code, p.deleted)
			}
		} else if w.Code != http.StatusOK || p.deleted != "session-one" {
			t.Fatalf("native session deletion lost: status=%d deleted=%q", w.Code, p.deleted)
		}
	}
}
