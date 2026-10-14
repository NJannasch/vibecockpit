package opencode

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"testing"
)

const legacySchema = `CREATE TABLE project(id TEXT PRIMARY KEY, worktree TEXT);
CREATE TABLE session(id TEXT PRIMARY KEY, title TEXT, directory TEXT, time_created INTEGER, time_updated INTEGER, project_id TEXT);
CREATE TABLE message(id TEXT PRIMARY KEY, session_id TEXT, time_created INTEGER, data TEXT);`
const v2Schema = `CREATE TABLE session_v2(id TEXT PRIMARY KEY, title TEXT, directory TEXT, time_created INTEGER, time_updated INTEGER);
CREATE TABLE session_message(id TEXT PRIMARY KEY, session_id TEXT, type TEXT, seq INTEGER, time_created INTEGER, time_updated INTEGER, data TEXT);`

func fixture(t *testing.T, schemas ...string) (*OpenCode, *sql.DB) {
	t.Helper()
	o := &OpenCode{dbPath: filepath.Join(t.TempDir(), "opencode.db")}
	db, err := o.open(false)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	for _, schema := range schemas {
		execSQL(t, db, schema)
	}
	return o, db
}
func execSQL(t *testing.T, db *sql.DB, query string, args ...any) {
	t.Helper()
	if _, err := db.Exec(query, args...); err != nil {
		t.Fatal(err)
	}
}
func legacy(t *testing.T, db *sql.DB, id, title string, updated int) {
	t.Helper()
	execSQL(t, db, `INSERT INTO session VALUES (?,?,?,100,?,'p')`, id, title, "/projects/old", updated)
}
func next(t *testing.T, db *sql.DB, id, title string, updated int) {
	t.Helper()
	execSQL(t, db, `INSERT INTO session_v2(id,title,directory,time_created,time_updated) VALUES (?,?,?,100,?)`, id, title, "/projects/new", updated)
}

func TestLegacyOnly(t *testing.T) {
	o, db := fixture(t, legacySchema)
	execSQL(t, db, `INSERT INTO project VALUES('p','/projects/fallback')`)
	legacy(t, db, "old", "Legacy", 200)
	execSQL(t, db, `UPDATE session SET directory=''`)
	execSQL(t, db, `INSERT INTO message VALUES ('u','old',101,'{"role":"user","content":"Hello"}'),('a','old',102,'{"role":"assistant","providerID":"local","modelID":"qwen","tokens":{"input":10,"output":5}}')`)
	sessions, err := o.ScanSessions(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(sessions) != 1 {
		t.Fatalf("got %d sessions", len(sessions))
	}
	s := sessions[0]
	if s.ProjectPath != "/projects/fallback" || s.FirstPrompt != "Hello" || s.Model != "local/qwen" || s.MessageCount != 2 || s.Tokens.TotalTokens != 15 {
		t.Fatalf("unexpected session: %+v", s)
	}
}

func TestV2OnlyMinimalSchema(t *testing.T) {
	o, db := fixture(t, v2Schema)
	next(t, db, "new", "V2", 200)
	// Sequence defines conversation order, even if timestamps/IDs disagree.
	execSQL(t, db, `INSERT INTO session_message VALUES
 ('u2','new','user',3,100,100,'{"text":"Later"}'),
 ('u1','new','user',1,300,300,'{"text":"First prompt"}'),
 ('a1','new','assistant',2,400,400,'{"model":{"id":"old","providerID":"local"}}'),
 ('a2','new','assistant',4,200,200,'{"model":{"id":"qwen","providerID":"local"},"tokens":{"input":11,"output":7,"reasoning":2,"cache":{"read":3,"write":4}}}'),
 ('i','new','idle',5,500,500,'{}'),
 ('c','new','compaction',6,600,600,'{}')`)
	sessions, err := o.ScanSessions(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(sessions) != 1 {
		t.Fatalf("got %d sessions", len(sessions))
	}
	s := sessions[0]
	if s.Model != "local/qwen" || s.FirstPrompt != "First prompt" || s.MessageCount != 4 || s.Tokens.TotalTokens != 20 || s.Tokens.CacheReadTokens != 3 || s.Tokens.CacheWriteTokens != 4 || s.Created.UnixMilli() != 100 || s.Modified.UnixMilli() != 200 {
		t.Fatalf("unexpected session: %+v", s)
	}
}

func TestMixedSchemasDeduplicateAndSort(t *testing.T) {
	o, db := fixture(t, legacySchema, v2Schema)
	legacy(t, db, "shared", "v1", 200)
	next(t, db, "shared", "v2", 200)
	legacy(t, db, "legacy-newer", "newer-v1", 400)
	next(t, db, "legacy-newer", "stale-v2", 300)
	legacy(t, db, "old-only", "old", 100)
	next(t, db, "new-only", "new", 500)
	sessions, err := o.ScanSessions(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	wantIDs := []string{"new-only", "legacy-newer", "shared", "old-only"}
	wantTitles := []string{"new", "newer-v1", "v2", "old"}
	if len(sessions) != len(wantIDs) {
		t.Fatalf("got %d sessions", len(sessions))
	}
	for i, s := range sessions {
		if s.ID != wantIDs[i] || s.Summary != wantTitles[i] {
			t.Fatalf("session %d: %+v", i, s)
		}
	}
}

func TestV2AggregateMetadata(t *testing.T) {
	o, db := fixture(t, v2Schema)
	for _, column := range []string{"model TEXT", "cost REAL", "tokens_input INTEGER", "tokens_output INTEGER", "tokens_reasoning INTEGER", "tokens_cache_read INTEGER", "tokens_cache_write INTEGER"} {
		execSQL(t, db, "ALTER TABLE session_v2 ADD COLUMN "+column)
	}
	next(t, db, "new", "V2", 200)
	execSQL(t, db, `UPDATE session_v2 SET model='{"providerID":"local","id":"current"}',cost=0.25,tokens_input=100,tokens_output=20,tokens_reasoning=0,tokens_cache_read=50,tokens_cache_write=7`)
	execSQL(t, db, `INSERT INTO session_message VALUES('a','new','assistant',1,1,1,'{"model":{"providerID":"local","id":"previous"},"tokens":{"input":1,"reasoning":99}}')`)
	sessions, err := o.ScanSessions(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	s := sessions[0]
	if s.Model != "local/current" || s.EstCostUSD != 0.25 || s.Tokens.TotalTokens != 120 || s.Tokens.ReasoningTokens != 0 || s.Tokens.CacheReadTokens != 50 {
		t.Fatalf("unexpected session: %+v", s)
	}
}

func TestV2MalformedPayloadAndEmptySession(t *testing.T) {
	o, db := fixture(t, v2Schema)
	next(t, db, "bad", "Bad", 200)
	next(t, db, "empty", "Empty", 100)
	execSQL(t, db, `INSERT INTO session_message VALUES('a','bad','assistant',1,1,1,'not-json'),('u','bad','user',2,2,2,'not-json')`)
	sessions, err := o.ScanSessions(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(sessions) != 2 || sessions[0].Model != "" || sessions[0].FirstPrompt != "" || sessions[1].MessageCount != 0 {
		t.Fatalf("unexpected sessions: %+v", sessions)
	}
}

func TestDeleteV2DoesNotPartiallyDeleteLegacy(t *testing.T) {
	o, db := fixture(t, legacySchema, v2Schema)
	legacy(t, db, "shared", "v1", 100)
	next(t, db, "shared", "v2", 200)
	if err := o.DeleteSession("shared"); err == nil {
		t.Fatal("expected unsupported V2 deletion error")
	}
	for _, table := range []string{"session", "session_v2"} {
		var n int
		if err := db.QueryRow("SELECT count(*) FROM " + table).Scan(&n); err != nil || n != 1 {
			t.Fatalf("%s changed: count=%d err=%v", table, n, err)
		}
	}
}

func TestSchemaErrors(t *testing.T) {
	for _, schema := range []string{"", `CREATE TABLE session_v2(id TEXT)`} {
		o, _ := fixture(t, schema)
		if _, err := o.ScanSessions(context.Background()); err == nil {
			t.Fatal("expected unsupported/incomplete schema error")
		}
	}
}

// Opt-in smoke test reads an existing database without printing session content.
func TestExistingDatabaseReadOnly(t *testing.T) {
	path := os.Getenv("VIBECOCKPIT_TEST_OPENCODE_DB")
	if path == "" {
		t.Skip("no existing database supplied")
	}
	o := &OpenCode{dbPath: path}
	sessions, err := o.ScanSessions(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, s := range sessions {
		if seen[s.ID] {
			t.Fatal("duplicate ID")
		}
		seen[s.ID] = true
	}
	db, err := o.open(true)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	tables, err := schemaTables(context.Background(), db)
	if err != nil {
		t.Fatal(err)
	}
	var query string
	if tables["session"] && tables["session_v2"] {
		query = "SELECT count(*) FROM (SELECT id FROM session UNION SELECT id FROM session_v2)"
	} else if tables["session_v2"] {
		query = "SELECT count(*) FROM session_v2"
	} else {
		query = "SELECT count(*) FROM session"
	}
	var want int
	if err := db.QueryRow(query).Scan(&want); err != nil {
		t.Fatal(err)
	}
	if len(sessions) != want {
		t.Fatalf("got %d sessions, want %d", len(sessions), want)
	}
	t.Logf("Read %d unique sessions successfully", len(sessions))
}
