package memory

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestExtractMessages_KimiFormat(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "wire.jsonl")

	lines := []string{
		`{"type":"metadata","protocol_version":"1.4","created_at":1784365629396}`,
		`{"type":"config.update","profileName":"agent","systemPrompt":"big system prompt"}`,
		`{"type":"turn.prompt","input":[{"type":"text","text":"duplicate of append_message"}],"time":1784365695442}`,
		`{"type":"context.append_message","message":{"role":"user","content":[{"type":"text","text":"hello kimi"}]},"time":1784365695444}`,
		`{"type":"llm.request","provider":"kimi","model":"k3","modelAlias":"kimi-code/k3","time":1784365695454}`,
		`{"type":"context.append_loop_event","event":{"type":"content.part","part":{"type":"think","think":"secret reasoning"}},"time":1784365696000}`,
		`{"type":"context.append_loop_event","event":{"type":"content.part","part":{"type":"text","text":"Hi! How can I help?"}},"time":1784365697000}`,
		`{"type":"context.append_loop_event","event":{"type":"tool.call","toolName":"Bash"},"time":1784365698000}`,
		`{"type":"usage.record","usage":{"inputOther":100,"output":20},"time":1784365742174}`,
	}
	if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0644); err != nil {
		t.Fatal(err)
	}

	msgs, err := ExtractMessages(path)
	if err != nil {
		t.Fatalf("ExtractMessages: %v", err)
	}

	// only the append_message and the text content.part survive
	if len(msgs) != 2 {
		t.Fatalf("expected 2 messages, got %d", len(msgs))
	}

	if msgs[0].Role != "user" || msgs[0].Content != "hello kimi" {
		t.Errorf("msg[0]: role=%q content=%q", msgs[0].Role, msgs[0].Content)
	}
	if msgs[1].Role != "assistant" || msgs[1].Content != "Hi! How can I help?" {
		t.Errorf("msg[1]: role=%q content=%q", msgs[1].Role, msgs[1].Content)
	}

	// epoch-ms timestamps should land on the right instant
	want := time.UnixMilli(1784365695444).UTC()
	if !msgs[0].Timestamp.Equal(want) {
		t.Errorf("msg[0] timestamp = %v, want %v", msgs[0].Timestamp, want)
	}
}

func TestExtractMessages_KimiStringContent(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "wire.jsonl")

	lines := []string{
		`{"type":"metadata","protocol_version":"1.4"}`,
		`{"type":"context.append_message","message":{"role":"user","content":"bare string content"},"time":1784365695444}`,
	}
	if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0644); err != nil {
		t.Fatal(err)
	}

	msgs, err := ExtractMessages(path)
	if err != nil {
		t.Fatalf("ExtractMessages: %v", err)
	}
	if len(msgs) != 1 || msgs[0].Content != "bare string content" {
		t.Errorf("msgs = %+v", msgs)
	}
}
