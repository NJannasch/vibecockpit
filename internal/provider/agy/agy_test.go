package agy

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"vibecockpit/internal/provider"
)

func TestResumeCommand(t *testing.T) {
	a := &Agy{}
	cmd, args := a.ResumeCommand(provider.Session{ID: "abc-123"})
	if cmd != "agy" {
		t.Errorf("cmd: got %q, want agy", cmd)
	}
	if len(args) != 2 || args[0] != "--conversation" || args[1] != "abc-123" {
		t.Errorf("args: got %v, want [--conversation abc-123]", args)
	}
}

func TestNewCommand(t *testing.T) {
	a := &Agy{}
	cmd, args := a.NewCommand("/some/dir")
	if cmd != "agy" {
		t.Errorf("cmd: got %q, want agy", cmd)
	}
	if args != nil {
		t.Errorf("args: got %v, want nil", args)
	}
}

func TestNameIcon(t *testing.T) {
	a := &Agy{}
	if a.Name() != "agy" {
		t.Errorf("Name: got %q, want agy", a.Name())
	}
	if a.Icon() != "◈" {
		t.Errorf("Icon: got %q, want ◈", a.Icon())
	}
}

func TestLoadModel(t *testing.T) {
	dir := t.TempDir()
	a := &Agy{baseDir: dir}

	if m := a.loadModel(); m != "gemini" {
		t.Errorf("missing settings.json: got %q, want gemini", m)
	}

	os.WriteFile(filepath.Join(dir, "settings.json"), []byte(`{"model":"gemini-2.5-pro"}`), 0644)
	if m := a.loadModel(); m != "gemini-2.5-pro" {
		t.Errorf("with settings: got %q, want gemini-2.5-pro", m)
	}
}

func TestLoadHistory(t *testing.T) {
	dir := t.TempDir()
	a := &Agy{baseDir: dir}

	lines := []string{
		`{"display":"first prompt","timestamp":1700000000000,"workspace":"/home/user/project"}`,
		`{"display":"first prompt","timestamp":1700000001000,"workspace":"/home/user/project","conversationId":"conv-1"}`,
		`{"display":"second prompt","timestamp":1700000002000,"workspace":"/home/user/other","conversationId":"conv-2"}`,
	}
	var content []byte
	for _, l := range lines {
		content = append(content, []byte(l+"\n")...)
	}
	os.WriteFile(filepath.Join(dir, "history.jsonl"), content, 0644)

	history := a.loadHistory()
	if len(history) < 2 {
		t.Fatalf("expected at least 2 entries, got %d", len(history))
	}

	conv1 := history["conv-1"]
	if conv1 == nil {
		t.Fatal("conv-1 not found")
	}
	if conv1.workspace != "/home/user/project" {
		t.Errorf("conv-1 workspace: got %q", conv1.workspace)
	}
	if conv1.firstPrompt != "first prompt" {
		t.Errorf("conv-1 firstPrompt: got %q", conv1.firstPrompt)
	}

	conv2 := history["conv-2"]
	if conv2 == nil {
		t.Fatal("conv-2 not found")
	}
	if conv2.workspace != "/home/user/other" {
		t.Errorf("conv-2 workspace: got %q", conv2.workspace)
	}
}

func TestParseTranscript(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "transcript.jsonl")

	now := time.Now().UTC().Truncate(time.Second)
	lines := []map[string]interface{}{
		{"source": "USER_EXPLICIT", "type": "USER_INPUT", "content": "<USER_REQUEST>hello world</USER_REQUEST>", "step_index": 0, "created_at": now.Format(time.RFC3339)},
		{"source": "MODEL", "type": "PLANNER_RESPONSE", "content": "Hi there!", "step_index": 1},
		{"source": "USER_EXPLICIT", "type": "USER_INPUT", "content": "follow up question", "step_index": 2},
	}

	var content []byte
	for _, l := range lines {
		b, _ := json.Marshal(l)
		content = append(content, b...)
		content = append(content, '\n')
	}
	os.WriteFile(path, content, 0644)

	info := parseTranscript(path)
	if info == nil {
		t.Fatal("expected non-nil info")
	}
	if info.messageCount != 2 {
		t.Errorf("messageCount: got %d, want 2", info.messageCount)
	}
	if info.firstPrompt != "hello world" {
		t.Errorf("firstPrompt: got %q, want 'hello world'", info.firstPrompt)
	}
	if !info.created.Equal(now) {
		t.Errorf("created: got %v, want %v", info.created, now)
	}
}

func TestParseTranscript_Missing(t *testing.T) {
	info := parseTranscript("/nonexistent/path/transcript.jsonl")
	if info != nil {
		t.Error("expected nil for missing file")
	}
}

func TestExtractTitle(t *testing.T) {
	tests := []struct {
		input string
		want  string
	}{
		{"# My Project - Walkthrough\nsome text", "My Project"},
		{"# Build System - Task Breakdown\nmore text", "Build System"},
		{"# Simple Title\ncontent", "Simple Title"},
		{"no title here", ""},
	}
	for _, tt := range tests {
		got := extractTitle(tt.input)
		if got != tt.want {
			t.Errorf("extractTitle(%q) = %q, want %q", tt.input[:20], got, tt.want)
		}
	}
}

func TestTruncate(t *testing.T) {
	if got := truncate("short", 100); got != "short" {
		t.Errorf("got %q, want 'short'", got)
	}
	if got := truncate("line1\nline2", 100); got != "line1" {
		t.Errorf("got %q, want 'line1'", got)
	}
	long := "abcdefghijklmnopqrstuvwxyz"
	if got := truncate(long, 10); got != "abcdefg..." {
		t.Errorf("got %q, want 'abcdefg...'", got)
	}
}

func TestTokenize(t *testing.T) {
	tokens := tokenize("My-Cool_Project.Name")
	expected := []string{"cool", "project", "name"}
	if len(tokens) != len(expected) {
		t.Fatalf("got %v, want %v", tokens, expected)
	}
	for i, tok := range tokens {
		if tok != expected[i] {
			t.Errorf("token[%d]: got %q, want %q", i, tok, expected[i])
		}
	}
}

func TestMatchScore(t *testing.T) {
	score := matchScore([]string{"vibecockpit"}, []string{"vibecockpit", "dev"})
	if score < 2 {
		t.Errorf("exact match should score >= 2, got %d", score)
	}

	zero := matchScore([]string{"unrelated"}, []string{"something", "else"})
	if zero != 0 {
		t.Errorf("no match should score 0, got %d", zero)
	}
}

func TestDeleteSession(t *testing.T) {
	dir := t.TempDir()
	a := &Agy{baseDir: dir}

	convDir := filepath.Join(dir, "conversations")
	os.MkdirAll(convDir, 0755)
	os.WriteFile(filepath.Join(convDir, "sess-1.pb"), []byte("data"), 0644)

	brainDir := filepath.Join(dir, "brain", "sess-1")
	os.MkdirAll(brainDir, 0755)
	os.WriteFile(filepath.Join(brainDir, "task.md"), []byte("# Task"), 0644)

	if err := a.DeleteSession("sess-1"); err != nil {
		t.Fatalf("DeleteSession: %v", err)
	}

	if _, err := os.Stat(filepath.Join(convDir, "sess-1.pb")); !os.IsNotExist(err) {
		t.Error("pb file should be deleted")
	}
	if _, err := os.Stat(brainDir); !os.IsNotExist(err) {
		t.Error("brain dir should be deleted")
	}
}

func TestFuzzyMatchWorkspace(t *testing.T) {
	wsDir := t.TempDir()
	os.MkdirAll(filepath.Join(wsDir, "vibecockpit-dev"), 0755)
	os.MkdirAll(filepath.Join(wsDir, "other-project"), 0755)

	a := &Agy{workspaceDir: wsDir}

	got := a.fuzzyMatchWorkspace("vibecockpit")
	want := filepath.Join(wsDir, "vibecockpit-dev")
	if got != want {
		t.Errorf("got %q, want %q", got, want)
	}

	got = a.fuzzyMatchWorkspace("")
	if got != "" {
		t.Errorf("empty name should return empty, got %q", got)
	}
}

func TestLoadBrainSummary(t *testing.T) {
	dir := t.TempDir()

	meta := map[string]string{"summary": "This is a test summary", "updatedAt": "2026-05-01"}
	data, _ := json.Marshal(meta)
	os.WriteFile(filepath.Join(dir, "task.md.metadata.json"), data, 0644)

	got := loadBrainSummary(dir)
	if got != "This is a test summary" {
		t.Errorf("got %q, want 'This is a test summary'", got)
	}
}
