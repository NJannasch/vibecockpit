package agy

import (
	"context"
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	_ "modernc.org/sqlite"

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

func TestLoadHistory_SkipsSlashCommands(t *testing.T) {
	dir := t.TempDir()
	a := &Agy{baseDir: dir}

	lines := []string{
		`{"display":"/model","timestamp":1700000000000,"workspace":"/home/user/project","type":"slash_command"}`,
		`{"display":"/quota","timestamp":1700000001000,"workspace":"/home/user/project","conversationId":"conv-1","type":"slash_command"}`,
		`{"display":"hi there","timestamp":1700000002000,"workspace":"/home/user/project","conversationId":"conv-1"}`,
	}
	var content []byte
	for _, l := range lines {
		content = append(content, []byte(l+"\n")...)
	}
	os.WriteFile(filepath.Join(dir, "history.jsonl"), content, 0644)

	history := a.loadHistory()
	conv1 := history["conv-1"]
	if conv1 == nil {
		t.Fatal("conv-1 not found")
	}
	if conv1.firstPrompt != "hi there" {
		t.Errorf("firstPrompt: got %q, want %q", conv1.firstPrompt, "hi there")
	}
}

func TestScanSessions_DBAndSummaries(t *testing.T) {
	dir := t.TempDir()
	convDir := filepath.Join(dir, "conversations")
	os.MkdirAll(convDir, 0755)

	// .db session with -wal and -shm sidecars (sidecars must not produce extra sessions)
	os.WriteFile(filepath.Join(convDir, "sess-db.db"), []byte("sqlite"), 0644)
	os.WriteFile(filepath.Join(convDir, "sess-db.db-wal"), []byte("wal"), 0644)
	os.WriteFile(filepath.Join(convDir, "sess-db.db-shm"), []byte("shm"), 0644)

	// Legacy .pb session
	os.WriteFile(filepath.Join(convDir, "sess-pb.pb"), []byte("pb"), 0644)

	// Duplicate ID with both .pb and .db should deduplicate to 1 session
	os.WriteFile(filepath.Join(convDir, "sess-both.pb"), []byte("pb"), 0644)
	os.WriteFile(filepath.Join(convDir, "sess-both.db"), []byte("sqlite"), 0644)

	// Create conversation_summaries.db
	dbPath := filepath.Join(dir, "conversation_summaries.db")
	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	_, err = db.Exec(`CREATE TABLE conversation_summaries (
		conversation_id text PRIMARY KEY,
		title text NOT NULL DEFAULT "",
		preview text NOT NULL DEFAULT "",
		step_count integer NOT NULL DEFAULT 0,
		last_modified_time datetime NOT NULL,
		workspace_uris text NOT NULL
	)`)
	if err != nil {
		t.Fatalf("create table: %v", err)
	}
	_, err = db.Exec(`INSERT INTO conversation_summaries VALUES
		('sess-db', 'DB Session Title', 'DB preview', 12, '2026-11-13 15:55:42+00:00', '["file:///tmp/my-workspace"]')`)
	if err != nil {
		t.Fatalf("insert: %v", err)
	}
	db.Close()

	a := &Agy{baseDir: dir}
	sessions, err := a.ScanSessions(context.Background())
	if err != nil {
		t.Fatalf("ScanSessions: %v", err)
	}
	if len(sessions) != 3 {
		t.Fatalf("expected 3 deduplicated sessions, got %d", len(sessions))
	}

	var foundDB *provider.Session
	for i := range sessions {
		if sessions[i].ID == "sess-db" {
			foundDB = &sessions[i]
			break
		}
	}
	if foundDB == nil {
		t.Fatal("sess-db not found")
	}
	if foundDB.Summary != "DB Session Title" {
		t.Errorf("Summary: got %q, want %q", foundDB.Summary, "DB Session Title")
	}
	if foundDB.ProjectPath != "/tmp/my-workspace" {
		t.Errorf("ProjectPath: got %q, want %q", foundDB.ProjectPath, "/tmp/my-workspace")
	}
	if foundDB.MessageCount != 12 {
		t.Errorf("MessageCount: got %d, want 12", foundDB.MessageCount)
	}
	if filepath.Base(foundDB.DataPath) != "sess-db.db" {
		t.Errorf("DataPath: got %q, want sess-db.db", foundDB.DataPath)
	}
}

func TestDeleteSession_RemovesDBFiles(t *testing.T) {
	dir := t.TempDir()
	a := &Agy{baseDir: dir}

	convDir := filepath.Join(dir, "conversations")
	os.MkdirAll(convDir, 0755)
	for _, ext := range []string{".db", ".db-wal", ".db-shm"} {
		os.WriteFile(filepath.Join(convDir, "sess-db"+ext), []byte("data"), 0644)
	}

	if err := a.DeleteSession("sess-db"); err != nil {
		t.Fatalf("DeleteSession: %v", err)
	}
	for _, ext := range []string{".db", ".db-wal", ".db-shm"} {
		if _, err := os.Stat(filepath.Join(convDir, "sess-db"+ext)); !os.IsNotExist(err) {
			t.Errorf("%s file should be deleted", ext)
		}
	}
}

func TestExtractClientUserAgent(t *testing.T) {
	mobileUA := "Mozilla/5.0 (Linux; Android 10; K) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/158.0.0.0 Mobile Safari/537.36"
	raw := append([]byte("\x0a\x10prefix\x00o"), []byte(mobileUA)...)
	raw = append(raw, 0x00, 0x12, 0x04, 't', 'a', 'i', 'l')

	if got := extractClientUserAgent(raw); got != mobileUA {
		t.Errorf("got %q, want %q", got, mobileUA)
	}
	if got := extractClientUserAgent([]byte("no browser ua here")); got != "" {
		t.Errorf("expected empty UA, got %q", got)
	}
	if got := extractClientUserAgent(nil); got != "" {
		t.Errorf("expected empty UA for nil, got %q", got)
	}
}

func TestScanSessions_ClientUserAgentAndActiveStatus(t *testing.T) {
	dir := t.TempDir()
	convDir := filepath.Join(dir, "conversations")
	os.MkdirAll(convDir, 0755)

	os.WriteFile(filepath.Join(convDir, "sess-mobile.db"), []byte("sqlite"), 0644)
	os.WriteFile(filepath.Join(convDir, "sess-stale.db"), []byte("sqlite"), 0644)
	os.WriteFile(filepath.Join(convDir, "sess-cli.db"), []byte("sqlite"), 0644)

	staleTime := time.Now().UTC().Add(-2 * time.Hour)
	os.Chtimes(filepath.Join(convDir, "sess-stale.db"), staleTime, staleTime)

	dbPath := filepath.Join(dir, "conversation_summaries.db")
	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	_, err = db.Exec(`CREATE TABLE conversation_summaries (
		conversation_id text PRIMARY KEY,
		title text NOT NULL DEFAULT "",
		preview text NOT NULL DEFAULT "",
		step_count integer NOT NULL DEFAULT 0,
		last_modified_time datetime NOT NULL,
		workspace_uris text NOT NULL,
		status text NOT NULL DEFAULT "",
		parent_conversation_id text NOT NULL DEFAULT "",
		raw_summary blob
	)`)
	if err != nil {
		t.Fatalf("create table: %v", err)
	}
	mobileUA := "Mozilla/5.0 (Linux; Android 10; K) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/158.0.0.0 Mobile Safari/537.36"
	blob := append([]byte("\x01\x02o"), []byte(mobileUA)...)
	blob = append(blob, 0x00, 0x99)
	recentStr := time.Now().UTC().Format("2006-01-02 15:04:05+00:00")
	staleStr := staleTime.Format("2006-01-02 15:04:05+00:00")
	_, err = db.Exec(`INSERT INTO conversation_summaries VALUES
		('sess-mobile', 'Mobile Session', '', 5, ?, '["file:///tmp/ws"]', 'CASCADE_RUN_STATUS_RUNNING', '', ?),
		('sess-stale', 'Stale Running', '', 4, ?, '["file:///tmp/ws"]', 'CASCADE_RUN_STATUS_RUNNING', '', ?),
		('sess-cli', 'CLI Session', '', 3, ?, '["file:///tmp/ws"]', 'CASCADE_RUN_STATUS_IDLE', 'sess-mobile', ?)`,
		recentStr, blob, staleStr, blob, recentStr, []byte("\x01\x02plain cli metadata"))
	if err != nil {
		t.Fatalf("insert: %v", err)
	}
	db.Close()

	a := &Agy{baseDir: dir}
	sessions, err := a.ScanSessions(context.Background())
	if err != nil {
		t.Fatalf("ScanSessions: %v", err)
	}

	byID := make(map[string]provider.Session)
	for _, s := range sessions {
		byID[s.ID] = s
	}
	if byID["sess-mobile"].ClientUserAgent != mobileUA {
		t.Errorf("sess-mobile ClientUserAgent: got %q, want %q", byID["sess-mobile"].ClientUserAgent, mobileUA)
	}
	if !byID["sess-mobile"].IsActive {
		t.Errorf("sess-mobile IsActive: got false, want true")
	}
	if byID["sess-stale"].IsActive {
		t.Errorf("sess-stale IsActive: got true, want false (stale >10m)")
	}
	if byID["sess-cli"].ClientUserAgent != "" {
		t.Errorf("sess-cli ClientUserAgent: got %q, want empty", byID["sess-cli"].ClientUserAgent)
	}
	if byID["sess-cli"].IsActive {
		t.Errorf("sess-cli IsActive: got true, want false")
	}
	if byID["sess-cli"].ParentSessionID != "sess-mobile" {
		t.Errorf("sess-cli ParentSessionID: got %q, want sess-mobile", byID["sess-cli"].ParentSessionID)
	}
}

func TestParseTranscript_TokensAndExtractModelFromBlob(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "transcript.jsonl")
	lines := []string{
		`{"source":"USER_EXPLICIT","type":"USER_INPUT","content":"hi","created_at":"2026-11-26T22:00:00Z"}`,
		`{"source":"MODEL","type":"PLANNER_RESPONSE","input_tokens":1000,"output_tokens":200,"cache_read_tokens":5000}`,
		`{"source":"MODEL","type":"PLANNER_RESPONSE","input_tokens":500,"output_tokens":100,"cache_read_tokens":2500}`,
	}
	os.WriteFile(path, []byte(lines[0]+"\n"+lines[1]+"\n"+lines[2]+"\n"), 0644)

	info := parseTranscript(path)
	if info == nil {
		t.Fatal("expected non-nil info")
	}
	if info.tokens.InputTokens != 1500 || info.tokens.OutputTokens != 300 || info.tokens.CacheReadTokens != 7500 || info.tokens.TotalTokens != 9300 {
		t.Errorf("unexpected tokens: %+v", info.tokens)
	}

	blob := []byte("\x00\x12\x0dgemini-4-neon\x00request_id")
	if got := extractModelFromBlob(blob); got != "gemini-4-neon" {
		t.Errorf("extractModelFromBlob: got %q, want gemini-4-neon", got)
	}
	if got := extractModelFromBlob([]byte("no model here")); got != "" {
		t.Errorf("extractModelFromBlob empty: got %q", got)
	}
}
