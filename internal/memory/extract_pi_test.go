package memory

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestExtractMessages_PiFormat(t *testing.T) {
	path := filepath.Join(t.TempDir(), "session.jsonl")
	lines := []string{
		`{"type":"session","version":3,"id":"id","timestamp":"2026-05-01T12:00:00Z","cwd":"/project"}`,
		`{"type":"message","id":"1","parentId":null,"timestamp":"2026-05-01T12:00:01Z","message":{"role":"user","content":"find previous cache bug"}}`,
		`{"type":"message","id":"2","parentId":"1","timestamp":"2026-05-01T12:00:02Z","message":{"role":"assistant","content":[{"type":"text","text":"I will inspect it."},{"type":"thinking","thinking":"not indexed"}]}}`,
		`{"type":"message","id":"3","parentId":"2","timestamp":"2026-05-01T12:00:03Z","message":{"role":"toolResult","content":[{"type":"text","text":"irrelevant tool output"}]}}`,
	}
	if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	msgs, err := ExtractMessages(path)
	if err != nil {
		t.Fatalf("ExtractMessages: %v", err)
	}
	if len(msgs) != 2 || msgs[0].Role != "user" || msgs[0].Content != "find previous cache bug" || msgs[1].Role != "assistant" || msgs[1].Content != "I will inspect it." {
		t.Fatalf("messages = %+v", msgs)
	}
	if !msgs[0].Timestamp.Equal(time.Date(2026, 5, 1, 12, 0, 1, 0, time.UTC)) {
		t.Errorf("timestamp = %v", msgs[0].Timestamp)
	}
}
