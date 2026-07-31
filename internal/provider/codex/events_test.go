package codex

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"vibecockpit/internal/provider"
)

func TestExtractEvents(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "rollout.jsonl")
	data := "" +
		`{"timestamp":"2026-07-31T17:44:43.499Z","type":"response_item","payload":{"type":"custom_tool_call","name":"exec_command","call_id":"call-1","input":"{\"cmd\":\"go test ./...\"}"}}` + "\n" +
		`{"timestamp":"2026-07-31T17:44:44.499Z","type":"response_item","payload":{"type":"custom_tool_call_output","call_id":"call-1","output":"ok"}}` + "\n" +
		`{"timestamp":"2026-07-31T17:44:45.499Z","type":"response_item","payload":{"type":"function_call","name":"mcp__docs__search","call_id":"call-2","arguments":"{\"q\":\"events\"}"}}` + "\n" +
		`{"timestamp":"2026-07-31T17:44:46.499Z","type":"response_item","payload":{"type":"function_call_output","call_id":"call-2","output":[{"type":"text","text":"Error: unavailable"}]}}` + "\n"
	if err := os.WriteFile(path, []byte(data), 0644); err != nil {
		t.Fatal(err)
	}
	c := &Codex{}
	batch, err := c.ExtractEvents(context.Background(), provider.Session{ID: "session-1", DataPath: path}, provider.EventCursor{})
	if err != nil {
		t.Fatal(err)
	}
	if !batch.Complete || len(batch.Events) != 4 {
		t.Fatalf("unexpected batch: %+v", batch)
	}
	if batch.Events[0].ToolName != "exec_command" || batch.Events[0].ToolCategory != "command" {
		t.Fatalf("unexpected first call: %+v", batch.Events[0])
	}
	if batch.Events[1].ParentCallID != "call-1" || batch.Events[1].Status != "success" {
		t.Fatalf("unexpected first result: %+v", batch.Events[1])
	}
	if batch.Events[2].ToolName != "search" || batch.Events[2].ToolNamespace != "docs" {
		t.Fatalf("unexpected MCP normalization: %+v", batch.Events[2])
	}
	if batch.Events[3].Status != "error" {
		t.Fatalf("expected error result: %+v", batch.Events[3])
	}
}

func TestRolloutPaths(t *testing.T) {
	dir := t.TempDir()
	id := "019fb946-ff87-75c1-bd47-1b81a092eeec"
	path := filepath.Join(dir, "sessions", "2026", "07", "31", "rollout-2026-07-31T19-44-25-"+id+".jsonl")
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, nil, 0644); err != nil {
		t.Fatal(err)
	}
	c := &Codex{dbPath: filepath.Join(dir, "state_5.sqlite")}
	if got := c.rolloutPaths()[id]; got != path {
		t.Fatalf("rollout path = %q, want %q", got, path)
	}
}
