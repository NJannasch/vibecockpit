package kimi

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"vibecockpit/internal/provider"
)

// writeFixture creates a minimal ~/.kimi-code layout under dir and
// returns the session directory.
func writeFixture(t *testing.T, dir, sessionID string, withIndex bool) string {
	t.Helper()

	sessionDir := filepath.Join(dir, "sessions", "wd_proj_abc123def4", sessionID)
	wireDir := filepath.Join(sessionDir, "agents", "main")
	if err := os.MkdirAll(wireDir, 0755); err != nil {
		t.Fatal(err)
	}

	state := `{
  "createdAt": "2026-07-18T09:07:09.366Z",
  "updatedAt": "2026-07-18T09:10:30.931Z",
  "title": "Fix the login bug",
  "lastPrompt": "now write tests",
  "workDir": "/home/user/proj"
}`
	if err := os.WriteFile(filepath.Join(sessionDir, "state.json"), []byte(state), 0644); err != nil {
		t.Fatal(err)
	}

	wire := []string{
		`{"type":"metadata","protocol_version":"1.4","created_at":1784365629396}`,
		`{"type":"config.update","profileName":"agent"}`,
		`{"type":"turn.prompt","input":[{"type":"text","text":"fix the login bug"}],"time":1784365695442}`,
		`{"type":"context.append_message","message":{"role":"user","content":[{"type":"text","text":"fix the login bug"}]},"time":1784365695444}`,
		`{"type":"llm.request","provider":"kimi","model":"k3","modelAlias":"kimi-code/k3","time":1784365695454}`,
		`{"type":"context.append_loop_event","event":{"type":"content.part","part":{"type":"think","think":"let me look"}},"time":1784365696000}`,
		`{"type":"context.append_loop_event","event":{"type":"content.part","part":{"type":"text","text":"I found the bug."}},"time":1784365697000}`,
		`{"type":"usage.record","model":"kimi-code/k3","usage":{"inputOther":100,"output":20,"inputCacheRead":50,"inputCacheCreation":10},"usageScope":"turn","time":1784365742174}`,
		`{"type":"usage.record","model":"kimi-code/k3","usage":{"inputOther":200,"output":30,"inputCacheRead":0,"inputCacheCreation":5},"usageScope":"turn","time":1784365743000}`,
	}
	if err := os.WriteFile(filepath.Join(wireDir, "wire.jsonl"), []byte(strings.Join(wire, "\n")+"\n"), 0644); err != nil {
		t.Fatal(err)
	}

	if withIndex {
		idx := `{"sessionId":"` + sessionID + `","sessionDir":"` + sessionDir + `","workDir":"/home/user/proj"}` + "\n"
		if err := os.WriteFile(filepath.Join(dir, "session_index.jsonl"), []byte(idx), 0644); err != nil {
			t.Fatal(err)
		}
	}
	return sessionDir
}

func TestAvailable(t *testing.T) {
	dir := t.TempDir()
	k := &Kimi{baseDir: dir}
	if k.Available() {
		t.Error("expected Available=false without sessions dir")
	}
	if err := os.MkdirAll(filepath.Join(dir, "sessions"), 0755); err != nil {
		t.Fatal(err)
	}
	if !k.Available() {
		t.Error("expected Available=true with sessions dir")
	}
}

func TestNewHonorsKimiCodeHome(t *testing.T) {
	t.Setenv("KIMI_CODE_HOME", "/tmp/custom-kimi")
	k := New()
	if k.baseDir != "/tmp/custom-kimi" {
		t.Errorf("expected baseDir from KIMI_CODE_HOME, got %q", k.baseDir)
	}
}

func TestScanSessions(t *testing.T) {
	dir := t.TempDir()
	writeFixture(t, dir, "session_111", true)

	k := &Kimi{baseDir: dir}
	sessions, err := k.ScanSessions(context.Background())
	if err != nil {
		t.Fatalf("ScanSessions: %v", err)
	}
	if len(sessions) != 1 {
		t.Fatalf("expected 1 session, got %d", len(sessions))
	}

	s := sessions[0]
	if s.ID != "session_111" {
		t.Errorf("ID = %q", s.ID)
	}
	if s.Provider != "kimi" {
		t.Errorf("Provider = %q", s.Provider)
	}
	if s.ProjectName != "proj" || s.ProjectPath != "/home/user/proj" {
		t.Errorf("Project = %q (%q)", s.ProjectName, s.ProjectPath)
	}
	if s.Summary != "Fix the login bug" {
		t.Errorf("Summary = %q", s.Summary)
	}
	if s.FirstPrompt != "fix the login bug" {
		t.Errorf("FirstPrompt = %q", s.FirstPrompt)
	}
	if s.Model != "kimi-code/k3" {
		t.Errorf("Model = %q", s.Model)
	}
	// 1 user append_message + 1 assistant text part; think parts don't count
	if s.MessageCount != 2 {
		t.Errorf("MessageCount = %d, want 2", s.MessageCount)
	}
	tok := s.Tokens
	if tok.InputTokens != 300 || tok.OutputTokens != 50 || tok.CacheReadTokens != 50 || tok.CacheWriteTokens != 15 {
		t.Errorf("Tokens = %+v", tok)
	}
	if tok.TotalTokens != 415 {
		t.Errorf("TotalTokens = %d, want 415", tok.TotalTokens)
	}
	if s.Created.IsZero() || s.Modified.IsZero() {
		t.Errorf("timestamps not parsed: created=%v modified=%v", s.Created, s.Modified)
	}
	if !strings.HasSuffix(s.DataPath, filepath.Join("agents", "main", "wire.jsonl")) {
		t.Errorf("DataPath = %q", s.DataPath)
	}
}

func TestScanSessionsFallbackWalk(t *testing.T) {
	dir := t.TempDir()
	writeFixture(t, dir, "session_222", false)

	k := &Kimi{baseDir: dir}
	sessions, err := k.ScanSessions(context.Background())
	if err != nil {
		t.Fatalf("ScanSessions: %v", err)
	}
	if len(sessions) != 1 {
		t.Fatalf("expected 1 session via dir walk, got %d", len(sessions))
	}
	if sessions[0].ID != "session_222" {
		t.Errorf("ID = %q", sessions[0].ID)
	}
}

func TestScanSessionsEmpty(t *testing.T) {
	k := &Kimi{baseDir: t.TempDir()}
	sessions, err := k.ScanSessions(context.Background())
	if err != nil {
		t.Fatalf("ScanSessions: %v", err)
	}
	if len(sessions) != 0 {
		t.Errorf("expected 0 sessions, got %d", len(sessions))
	}
}

func TestDeleteSession(t *testing.T) {
	dir := t.TempDir()
	sessionDir := writeFixture(t, dir, "session_111", true)
	writeFixture(t, dir, "session_222", false)

	// add second entry to the index
	idxPath := filepath.Join(dir, "session_index.jsonl")
	data, _ := os.ReadFile(idxPath)
	second := `{"sessionId":"session_222","sessionDir":"` + filepath.Join(dir, "sessions", "wd_proj_abc123def4", "session_222") + `","workDir":"/home/user/proj"}` + "\n"
	if err := os.WriteFile(idxPath, append(data, []byte(second)...), 0644); err != nil {
		t.Fatal(err)
	}

	k := &Kimi{baseDir: dir}
	if err := k.DeleteSession("session_111"); err != nil {
		t.Fatalf("DeleteSession: %v", err)
	}

	if _, err := os.Stat(sessionDir); !os.IsNotExist(err) {
		t.Error("session dir should be gone")
	}

	kept, err := os.ReadFile(idxPath)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(kept), "session_111") {
		t.Error("index still contains session_111")
	}
	if !strings.Contains(string(kept), "session_222") {
		t.Error("index lost session_222")
	}

	if err := k.DeleteSession("session_nope"); err == nil {
		t.Error("expected error for unknown session")
	}
}

func TestResumeCommand(t *testing.T) {
	k := New()
	bin, args := k.ResumeCommand(provider.Session{ID: "session_111"})
	if bin != "kimi" {
		t.Errorf("bin = %q, want kimi", bin)
	}
	if len(args) != 2 || args[0] != "--session" || args[1] != "session_111" {
		t.Errorf("args = %v", args)
	}
}
