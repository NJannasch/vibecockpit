package mcp

import (
	"encoding/json"
	"testing"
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
