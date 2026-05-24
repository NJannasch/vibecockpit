package memory

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestExtractMessages_AgyFormat(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "transcript.jsonl")

	lines := []map[string]interface{}{
		{"source": "USER_EXPLICIT", "type": "USER_INPUT", "content": "<USER_REQUEST>hello world</USER_REQUEST>", "step_index": 0, "created_at": "2026-05-01T12:00:00Z"},
		{"source": "MODEL", "type": "PLANNER_RESPONSE", "content": "Hi there!", "step_index": 1, "created_at": "2026-05-01T12:00:01Z"},
		{"source": "SYSTEM", "type": "TOOL_RESULT", "content": "some tool output", "step_index": 2},
		{"source": "USER_EXPLICIT", "type": "USER_INPUT", "content": "follow up", "step_index": 3, "created_at": "2026-05-01T12:00:02Z"},
		{"source": "MODEL", "type": "PLANNER_RESPONSE", "content": "", "thinking": "let me think about this", "step_index": 4},
	}

	var content []byte
	for _, l := range lines {
		b, _ := json.Marshal(l)
		content = append(content, b...)
		content = append(content, '\n')
	}
	os.WriteFile(path, content, 0644)

	msgs, err := ExtractMessages(path)
	if err != nil {
		t.Fatalf("ExtractMessages: %v", err)
	}

	if len(msgs) != 4 {
		t.Fatalf("expected 4 messages, got %d", len(msgs))
	}

	if msgs[0].Role != "user" || msgs[0].Content != "hello world" {
		t.Errorf("msg[0]: role=%q content=%q", msgs[0].Role, msgs[0].Content)
	}

	if msgs[1].Role != "assistant" || msgs[1].Content != "Hi there!" {
		t.Errorf("msg[1]: role=%q content=%q", msgs[1].Role, msgs[1].Content)
	}

	if msgs[2].Role != "user" || msgs[2].Content != "follow up" {
		t.Errorf("msg[2]: role=%q content=%q", msgs[2].Role, msgs[2].Content)
	}

	if msgs[3].Role != "assistant" || msgs[3].Content != "let me think about this" {
		t.Errorf("msg[3]: role=%q content=%q (should fallback to thinking)", msgs[3].Role, msgs[3].Content)
	}
}

func TestExtractMessages_AgyStripsXMLTags(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "transcript.jsonl")

	line := map[string]interface{}{
		"source": "USER_EXPLICIT", "type": "USER_INPUT",
		"content":    "prefix<USER_REQUEST>actual prompt</USER_REQUEST>suffix",
		"step_index": 0,
	}
	b, _ := json.Marshal(line)
	b = append(b, '\n')
	os.WriteFile(path, b, 0644)

	msgs, err := ExtractMessages(path)
	if err != nil {
		t.Fatalf("ExtractMessages: %v", err)
	}
	if len(msgs) != 1 {
		t.Fatalf("expected 1 message, got %d", len(msgs))
	}
	if msgs[0].Content != "actual prompt" {
		t.Errorf("expected XML tags stripped, got %q", msgs[0].Content)
	}
}

func TestExtractMessages_AgySkipsSystemEntries(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "transcript.jsonl")

	lines := []map[string]interface{}{
		{"source": "SYSTEM", "type": "TOOL_RESULT", "content": "tool output", "step_index": 0},
		{"source": "MODEL", "type": "TOOL_CALL", "content": "calling tool", "step_index": 1},
	}

	var content []byte
	for _, l := range lines {
		b, _ := json.Marshal(l)
		content = append(content, b...)
		content = append(content, '\n')
	}
	os.WriteFile(path, content, 0644)

	msgs, err := ExtractMessages(path)
	if err != nil {
		t.Fatalf("ExtractMessages: %v", err)
	}
	if len(msgs) != 0 {
		t.Errorf("expected 0 messages (only system/tool entries), got %d", len(msgs))
	}
}

func TestExtractMessages_AutoDetectsClaude(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "transcript.jsonl")

	line := `{"type":"user","timestamp":"2026-05-01T12:00:00Z","message":{"role":"user","content":"hello from claude"}}` + "\n"
	os.WriteFile(path, []byte(line), 0644)

	msgs, err := ExtractMessages(path)
	if err != nil {
		t.Fatalf("ExtractMessages: %v", err)
	}
	if len(msgs) != 1 {
		t.Fatalf("expected 1 message, got %d", len(msgs))
	}
	if msgs[0].Role != "user" || msgs[0].Content != "hello from claude" {
		t.Errorf("msg[0]: role=%q content=%q", msgs[0].Role, msgs[0].Content)
	}
}

func TestExtractMessages_EmptyFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "transcript.jsonl")
	os.WriteFile(path, []byte{}, 0644)

	msgs, err := ExtractMessages(path)
	if err != nil {
		t.Fatalf("ExtractMessages: %v", err)
	}
	if msgs != nil {
		t.Errorf("expected nil for empty file, got %v", msgs)
	}
}
