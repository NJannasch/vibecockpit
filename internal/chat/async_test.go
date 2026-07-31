package chat

import (
	"strings"
	"testing"
)

func TestBuildPromptIncludesAttachedContext(t *testing.T) {
	m := &Manager{}
	prompt := m.buildPrompt(&Chat{Messages: []Message{{
		Role: "user", Content: "Review this", Context: []ContextRef{{
			Kind: "session", ID: "sess-1", Label: "Incident session", Snapshot: "Root cause was a stale token.",
		}},
	}}})
	if !strings.Contains(prompt, "Attached context:") || !strings.Contains(prompt, "Incident session (session): Root cause was a stale token.") {
		t.Fatalf("prompt did not include attached context: %q", prompt)
	}
}

func TestFormatContextBoundsSnapshots(t *testing.T) {
	snapshot := strings.Repeat("x", 2500)
	formatted := formatContext([]ContextRef{{Kind: "memory", Label: "Long hit", Snapshot: snapshot}})
	if len(formatted) > 2050 {
		t.Fatalf("context snapshot was not bounded: %d bytes", len(formatted))
	}
	if !strings.HasSuffix(formatted, "...") {
		t.Fatalf("bounded context should be marked as truncated")
	}
}
