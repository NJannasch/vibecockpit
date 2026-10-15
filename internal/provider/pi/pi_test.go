package pi

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"vibecockpit/internal/provider"
)

func writeSession(t *testing.T, root, dir, name, content string) string {
	t.Helper()
	path := filepath.Join(root, "sessions", dir, name)
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestScanSessions(t *testing.T) {
	root := t.TempDir()
	created := "2026-05-01T12:00:00.000Z"
	path := writeSession(t, root, "--work-project--", "20260501_session-id.jsonl", strings.Join([]string{
		`{"type":"session","version":3,"id":"session-id","timestamp":"` + created + `","cwd":"/work/project"}`,
		`{"type":"message","id":"1","parentId":null,"timestamp":"` + created + `","message":{"role":"user","content":"first prompt"}}`,
		`{"type":"message","id":"2","parentId":"1","timestamp":"2026-05-01T12:01:00Z","message":{"role":"assistant","content":[{"type":"text","text":"response"}],"provider":"anthropic","model":"claude-sonnet-4-5","usage":{"input":10,"output":5,"cacheRead":2,"cacheWrite":1,"totalTokens":15}}}`,
		`{"type":"session_info","id":"3","parentId":"2","timestamp":"2026-05-01T12:02:00Z","name":"Named session"}`,
	}, "\n")+"\n")

	p := NewAt(root)
	if !p.Available() {
		t.Fatal("provider should be available")
	}
	got, err := p.ScanSessions(context.Background())
	if err != nil || len(got) != 1 {
		t.Fatalf("sessions=%+v err=%v", got, err)
	}
	s := got[0]
	if s.ID != "session-id" || s.Provider != "pi" || s.ProjectPath != "/work/project" || s.ProjectName != "project" {
		t.Errorf("unexpected session metadata: %+v", s)
	}
	if s.Summary != "Named session" || s.FirstPrompt != "first prompt" || s.Model != "anthropic/claude-sonnet-4-5" {
		t.Errorf("unexpected content metadata: %+v", s)
	}
	if s.MessageCount != 2 || s.Tokens.InputTokens != 10 || s.Tokens.OutputTokens != 5 || s.Tokens.CacheReadTokens != 2 || s.Tokens.CacheWriteTokens != 1 || s.Tokens.TotalTokens != 15 {
		t.Errorf("unexpected usage metadata: %+v", s)
	}
	if s.DataPath != path || s.Created.IsZero() {
		t.Errorf("path/created = %q %v", s.DataPath, s.Created)
	}
}

func TestScanSessionsSkipsInvalidAndHonorsContext(t *testing.T) {
	root := t.TempDir()
	writeSession(t, root, "project", "bad.jsonl", `{"type":"not-session"}`)
	writeSession(t, root, "project", "good.jsonl", `{"type":"session","id":"id","cwd":"/project"}`)
	got, err := NewAt(root).ScanSessions(context.Background())
	if err != nil || len(got) != 1 || got[0].ID != "id" {
		t.Fatalf("sessions=%v err=%v", got, err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := NewAt(root).ScanSessions(ctx); err == nil {
		t.Fatal("expected canceled context error")
	}
}

func TestIsPiProcess(t *testing.T) {
	for _, cmdline := range [][]byte{[]byte("pi\x00"), []byte("node\x00/path/pi-coding-agent/dist/cli.js\x00")} {
		if !isPiProcess(cmdline) {
			t.Errorf("isPiProcess(%q) = false", cmdline)
		}
	}
	for _, cmdline := range [][]byte{[]byte("vibecockpit\x00"), []byte("pine\x00")} {
		if isPiProcess(cmdline) {
			t.Errorf("isPiProcess(%q) = true", cmdline)
		}
	}
}

func TestCommandsAndReadOnlyDelete(t *testing.T) {
	p := NewAt(t.TempDir())
	s := provider.Session{DataPath: "/tmp/session.jsonl"}
	bin, args := p.ResumeCommand(s)
	if bin != "pi" || !reflect.DeepEqual(args, []string{"--session", s.DataPath}) {
		t.Errorf("resume = %q %v", bin, args)
	}
	if err := p.DeleteSession("id"); err == nil || !strings.Contains(err.Error(), "read-only") {
		t.Fatalf("DeleteSession error = %v", err)
	}
}
