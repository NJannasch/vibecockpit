package kimi

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"vibecockpit/internal/provider"
)

func TestExtractEventsAcrossAgents(t *testing.T) {
	dir := t.TempDir()
	sessionDir := writeFixture(t, dir, "session_agents", true)
	mainPath := filepath.Join(sessionDir, "agents", "main", "wire.jsonl")
	main := []string{
		`{"type":"context.append_loop_event","event":{"type":"tool.call","name":"Agent","args":{"description":"inspect"},"toolCallId":"agent-call","traceId":"trace-1","turnId":"turn-1","stepUuid":"step-1"},"time":1000}`,
		`{"type":"context.append_loop_event","event":{"type":"tool.result","result":{"output":"started"},"toolCallId":"agent-call","traceId":"trace-1"},"time":1100}`,
	}
	if err := os.WriteFile(mainPath, []byte(strings.Join(main, "\n")+"\n"), 0644); err != nil {
		t.Fatal(err)
	}
	childDir := filepath.Join(sessionDir, "agents", "agent-0")
	if err := os.MkdirAll(childDir, 0755); err != nil {
		t.Fatal(err)
	}
	child := []string{
		`{"type":"context.append_loop_event","event":{"type":"tool.call","name":"Read","args":{"file_path":"/tmp/a"},"toolCallId":"read-call","traceId":"trace-2","turnId":"turn-2"},"time":1200}`,
		`{"type":"context.append_loop_event","event":{"type":"tool.result","result":{"output":"denied","isError":true},"toolCallId":"read-call","traceId":"trace-2"},"time":1300}`,
	}
	if err := os.WriteFile(filepath.Join(childDir, "wire.jsonl"), []byte(strings.Join(child, "\n")+"\n"), 0644); err != nil {
		t.Fatal(err)
	}
	k := &Kimi{baseDir: dir}
	batch, err := k.ExtractEvents(context.Background(), provider.Session{ID: "session_agents", DataPath: mainPath}, provider.EventCursor{})
	if err != nil {
		t.Fatal(err)
	}
	if !batch.Complete || len(batch.Events) != 5 {
		t.Fatalf("unexpected batch: complete=%v events=%+v", batch.Complete, batch.Events)
	}
	var delegation, childCall, childResult *provider.Event
	for i := range batch.Events {
		event := &batch.Events[i]
		switch {
		case event.Kind == provider.EventDelegation:
			delegation = event
		case event.AgentID == "agent-0" && event.Kind == provider.EventToolCall:
			childCall = event
		case event.AgentID == "agent-0" && event.Kind == provider.EventToolResult:
			childResult = event
		}
	}
	if delegation == nil || delegation.ParentAgentID != "main" || delegation.ParentCallID != "agent-call" {
		t.Fatalf("missing delegation: %+v", delegation)
	}
	if childCall == nil || childCall.ToolName != "Read" || childCall.TraceID != "trace-2" {
		t.Fatalf("bad child call: %+v", childCall)
	}
	if childResult == nil || childResult.Status != "error" {
		t.Fatalf("bad child result: %+v", childResult)
	}
}
