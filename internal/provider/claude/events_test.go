package claude

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"vibecockpit/internal/provider"
)

func TestExtractEventsToolCallAndResult(t *testing.T) {
	path := filepath.Join(t.TempDir(), "session.jsonl")
	data := `{"type":"assistant","sessionId":"s1","timestamp":"2026-07-31T18:00:00Z","message":{"role":"assistant","content":[{"type":"tool_use","id":"call-1","name":"mcp__github__get_issue","input":{"repo":"demo","issue":42}}]}}
{"type":"user","sessionId":"s1","timestamp":"2026-07-31T18:00:01Z","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"call-1","content":"issue body","is_error":false}]}}
`
	if err := os.WriteFile(path, []byte(data), 0644); err != nil {
		t.Fatal(err)
	}
	batch, err := (&Claude{}).ExtractEvents(context.Background(), provider.Session{ID: "s1", DataPath: path}, provider.EventCursor{})
	if err != nil {
		t.Fatal(err)
	}
	if !batch.Complete || len(batch.Events) != 2 {
		t.Fatalf("complete=%v events=%d", batch.Complete, len(batch.Events))
	}
	call := batch.Events[0]
	if call.Kind != provider.EventToolCall || call.ToolName != "get_issue" || call.ToolNamespace != "github" {
		t.Fatalf("unexpected call: %+v", call)
	}
	if call.Arguments["repo"] != "demo" {
		t.Fatalf("unexpected args: %#v", call.Arguments)
	}
	result := batch.Events[1]
	if result.Kind != provider.EventToolResult || result.ParentCallID != "call-1" || result.Status != "success" {
		t.Fatalf("unexpected result: %+v", result)
	}
}

func TestExtractEventsLeavesIncompleteFinalLineForNextPoll(t *testing.T) {
	path := filepath.Join(t.TempDir(), "session.jsonl")
	if err := os.WriteFile(path, []byte(`{"type":"assistant","message":`), 0644); err != nil {
		t.Fatal(err)
	}
	batch, err := (&Claude{}).ExtractEvents(context.Background(), provider.Session{ID: "s1", DataPath: path}, provider.EventCursor{})
	if err != nil {
		t.Fatal(err)
	}
	if batch.Complete || batch.NextCursor.Offset != 0 {
		t.Fatalf("expected incomplete cursor reset: %+v", batch)
	}
}
