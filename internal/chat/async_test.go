package chat

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"vibecockpit/internal/config"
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

func TestAsyncTurnsSerializePerAgent(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	fake := filepath.Join(t.TempDir(), "claude")
	if err := os.WriteFile(fake, []byte("#!/bin/sh\nsleep 0.08\nprintf 'reply'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	cfg := config.Default()
	cfg.ProviderPaths = map[string]string{"claude": fake}
	m := NewManager(cfg)
	chat, err := m.CreateChat("Queue", "claude", "", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	events := make(chan string, 16)
	m.SetTurnObserver(func(_ string, _ Message, turn Turn) {
		if turn.Status == "running" || turn.Status == "responded" {
			events <- fmt.Sprintf("%s:%s", turn.Status, turn.ID)
		}
	})
	first, err := m.SendMessageAsync(context.Background(), chat.ID, SendOpts{Content: "first"})
	if err != nil {
		t.Fatal(err)
	}
	second, err := m.SendMessageAsync(context.Background(), chat.ID, SendOpts{Content: "second"})
	if err != nil {
		t.Fatal(err)
	}
	got := make([]string, 0, 4)
	deadline := time.After(3 * time.Second)
	for len(got) < 4 {
		select {
		case event := <-events:
			got = append(got, event)
		case <-deadline:
			t.Fatalf("turns did not complete: %v", got)
		}
	}
	want := []string{"running:" + first.Turn.ID, "responded:" + first.Turn.ID, "running:" + second.Turn.ID, "responded:" + second.Turn.ID}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("turn order=%v want=%v", got, want)
	}
}

func TestAsyncTurnStreamsProgress(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	fake := filepath.Join(t.TempDir(), "claude")
	if err := os.WriteFile(fake, []byte("#!/bin/sh\nprintf 'reading files\\n'\nsleep 0.6\nprintf 'finished review\\n'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	cfg := config.Default()
	cfg.ProviderPaths = map[string]string{"claude": fake}
	m := NewManager(cfg)
	chat, err := m.CreateChat("Progress", "claude", "", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	progress := make(chan string, 8)
	m.SetTurnProgressObserver(func(_ string, _ Message, turn Turn) {
		if turn.Progress != "" {
			progress <- turn.Progress
		}
	})
	if _, err := m.SendMessageAsync(context.Background(), chat.ID, SendOpts{Content: "review"}); err != nil {
		t.Fatal(err)
	}
	deadline := time.After(3 * time.Second)
	var got []string
	for {
		select {
		case value := <-progress:
			got = append(got, value)
			if strings.Contains(value, "finished review") {
				return
			}
		case <-deadline:
			t.Fatalf("progress updates did not arrive: %v", got)
		}
	}
}
