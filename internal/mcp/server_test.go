package mcp

import (
	"context"
	"encoding/json"
	"sync/atomic"
	"testing"
	"time"

	"vibecockpit/internal/provider"
)

func TestToolsetRetainsContinuityWithoutTaskOrJobControls(t *testing.T) {
	s := NewServer(nil, "test", t.TempDir(), nil)
	want := map[string]bool{
		"list_sessions": true, "search_sessions": true, "search_memory": true,
		"get_session_context": true, "get_session_detail": true, "scan_secrets": true,
		"get_costs": true, "get_stats": true, "get_inventory": true, "rescan": true,
	}
	for _, tool := range s.toolDefinitions() {
		name, ok := tool["name"].(string)
		if !ok || !want[name] {
			t.Fatalf("unexpected tool: %v", tool["name"])
		}
		delete(want, name)
	}
	if len(want) != 0 {
		t.Fatalf("missing retained tools: %v", want)
	}
	for _, name := range []string{"list_boards", "list_tasks", "get_task", "update_task", "create_task", "list_jobs", "create_job", "update_job", "trigger_job"} {
		t.Run(name, func(t *testing.T) {
			request, err := json.Marshal(map[string]any{
				"jsonrpc": "2.0", "id": 1, "method": "tools/call",
				"params": map[string]any{"name": name, "arguments": map[string]any{}},
			})
			if err != nil {
				t.Fatal(err)
			}
			var response struct {
				Error *struct {
					Code int `json:"code"`
				} `json:"error"`
			}
			if err := json.Unmarshal(s.HandleHTTPRequest(request), &response); err != nil {
				t.Fatal(err)
			}
			if response.Error == nil || response.Error.Code != -32602 {
				t.Fatalf("removed tool must reject calls, got %+v", response)
			}
		})
	}
}

type fakeProvider struct {
	name     string
	sessions []provider.Session
	scans    atomic.Int32
}

func (f *fakeProvider) Name() string { return f.name }
func (f *fakeProvider) Icon() string { return "*" }
func (f *fakeProvider) ScanSessions(_ context.Context) ([]provider.Session, error) {
	f.scans.Add(1)
	return append([]provider.Session(nil), f.sessions...), nil
}
func (f *fakeProvider) ResumeCommand(provider.Session) (string, []string) { return "", nil }
func (f *fakeProvider) NewCommand(string) (string, []string)              { return "", nil }
func (f *fakeProvider) DeleteSession(string) error                        { return nil }

func TestListSessions_ProviderFirstFilteringCachingAndFilters(t *testing.T) {
	now := time.Now().UTC()
	agyProv := &fakeProvider{
		name: "agy",
		sessions: []provider.Session{
			{
				ID:              "agy-recent",
				Provider:        "agy",
				ProjectName:     "Workspace",
				ProjectPath:     "/home/nils/Documents/Workspace",
				Summary:         "Recent mobile session",
				Modified:        now.Add(-1 * time.Hour),
				IsActive:        true,
				ClientUserAgent: "Mozilla/5.0 (Linux; Android 10; K) Chrome/158.0.0.0 Mobile Safari/537.36",
			},
			{
				ID:              "agy-subagent",
				Provider:        "agy",
				ProjectName:     "Workspace",
				ProjectPath:     "/home/nils/Documents/Workspace",
				Summary:         "Subagent run",
				Modified:        now.Add(-30 * time.Minute),
				ParentSessionID: "agy-recent",
			},
			{
				ID:          "agy-old",
				Provider:    "agy",
				ProjectName: "other-app",
				ProjectPath: "/home/nils/Documents/other-app",
				Summary:     "Older session",
				Modified:    now.AddDate(0, 0, -20),
			},
		},
	}
	slowProv := &fakeProvider{
		name: "claude",
		sessions: []provider.Session{
			{
				ID:          "claude-1",
				Provider:    "claude",
				ProjectName: "Workspace",
				ProjectPath: "/home/nils/Documents/Workspace",
				Modified:    now.Add(-2 * time.Hour),
			},
		},
	}

	s := NewServer([]provider.Provider{agyProv, slowProv}, "test", t.TempDir(), nil)

	callList := func(args map[string]any) []sessionSummary {
		t.Helper()
		req, err := json.Marshal(map[string]any{
			"jsonrpc": "2.0", "id": 1, "method": "tools/call",
			"params": map[string]any{"name": "list_sessions", "arguments": args},
		})
		if err != nil {
			t.Fatal(err)
		}
		var resp struct {
			Result struct {
				Content []struct {
					Text string `json:"text"`
				} `json:"content"`
			} `json:"result"`
		}
		if err := json.Unmarshal(s.HandleHTTPRequest(req), &resp); err != nil {
			t.Fatal(err)
		}
		var out []sessionSummary
		if err := json.Unmarshal([]byte(resp.Result.Content[0].Text), &out); err != nil {
			t.Fatal(err)
		}
		return out
	}

	// 1. Provider-first filtering: slowProv must NOT be scanned, subagent hidden by default.
	got := callList(map[string]any{"provider": "agy"})
	if len(got) != 2 {
		t.Fatalf("expected 2 non-subagent agy sessions, got %d", len(got))
	}
	if slowProv.scans.Load() != 0 {
		t.Fatalf("expected claude provider not to be scanned, got %d scans", slowProv.scans.Load())
	}
	if got[0].ID != "agy-recent" || got[0].ClientUserAgent == "" || !got[0].IsActive {
		t.Fatalf("unexpected first session: %+v", got[0])
	}

	// 1b. include_subagents=true surfaces the subagent session with parentSessionId.
	gotWithSub := callList(map[string]any{"provider": "agy", "include_subagents": true})
	if len(gotWithSub) != 3 {
		t.Fatalf("expected 3 agy sessions with include_subagents=true, got %d", len(gotWithSub))
	}

	// 2. Cached second call within TTL: agyProv scan count stays at 1.
	gotFiltered := callList(map[string]any{"provider": "agy", "project": "workspace", "days": 7})
	if len(gotFiltered) != 1 || gotFiltered[0].ID != "agy-recent" {
		t.Fatalf("expected only agy-recent after project+days filter, got %+v", gotFiltered)
	}
	if agyProv.scans.Load() != 1 {
		t.Fatalf("expected cached agy scan count 1, got %d", agyProv.scans.Load())
	}

	// 3. rescan forces a fresh scan.
	rescanReq, _ := json.Marshal(map[string]any{
		"jsonrpc": "2.0", "id": 2, "method": "tools/call",
		"params": map[string]any{"name": "rescan", "arguments": map[string]any{"scope": "sessions", "provider": "agy"}},
	})
	_ = s.HandleHTTPRequest(rescanReq)
	if agyProv.scans.Load() != 2 {
		t.Fatalf("expected rescan to bump agy scan count to 2, got %d", agyProv.scans.Load())
	}
}
