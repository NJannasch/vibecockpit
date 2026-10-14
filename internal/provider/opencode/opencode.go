package opencode

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"time"

	_ "modernc.org/sqlite"

	"vibecockpit/internal/provider"
)

type OpenCode struct {
	dbPath string
}

func New() *OpenCode {
	home, _ := os.UserHomeDir()
	return &OpenCode{
		dbPath: filepath.Join(home, ".local", "share", "opencode", "opencode.db"),
	}
}

func (o *OpenCode) Available() bool {
	_, err := os.Stat(o.dbPath)
	return err == nil
}

func (o *OpenCode) Name() string { return "opencode" }
func (o *OpenCode) Icon() string { return "●" }

func (o *OpenCode) ResumeCommand(s provider.Session) (string, []string) {
	return "opencode", nil
}

func (o *OpenCode) NewCommand(dir string) (string, []string) {
	return "opencode", nil
}

func (o *OpenCode) ScanSessions(ctx context.Context) ([]provider.Session, error) {
	db, err := o.open(true)
	if err != nil {
		return nil, err
	}
	defer db.Close()

	tables, err := schemaTables(ctx, db)
	if err != nil {
		return nil, err
	}
	byID := map[string]provider.Session{}
	if tables["session"] {
		sessions, err := scanV1(ctx, db)
		if err != nil {
			return nil, fmt.Errorf("OpenCode V1: %w", err)
		}
		for _, session := range sessions {
			byID[session.ID] = session
		}
	}
	if tables["session_v2"] {
		sessions, err := scanV2(ctx, db)
		if err != nil {
			return nil, fmt.Errorf("OpenCode V2: %w", err)
		}
		for _, session := range sessions {
			old, exists := byID[session.ID]
			if !exists || !session.Modified.Before(old.Modified) {
				byID[session.ID] = session
			}
		}
	}
	if !tables["session"] && !tables["session_v2"] {
		return nil, fmt.Errorf("OpenCode: no supported session tables")
	}
	sessions := make([]provider.Session, 0, len(byID))
	for _, session := range byID {
		sessions = append(sessions, session)
	}
	sort.Slice(sessions, func(i, j int) bool {
		if sessions[i].Modified.Equal(sessions[j].Modified) {
			return sessions[i].ID < sessions[j].ID
		}
		return sessions[i].Modified.After(sessions[j].Modified)
	})
	return sessions, nil
}

func schemaTables(ctx context.Context, db *sql.DB) (map[string]bool, error) {
	rows, err := db.QueryContext(ctx, "SELECT name FROM sqlite_master WHERE type = 'table'")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	tables := map[string]bool{}
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, err
		}
		tables[name] = true
	}
	return tables, rows.Err()
}

func scanV1(ctx context.Context, db *sql.DB) ([]provider.Session, error) {
	rows, err := db.QueryContext(ctx, `
		SELECT
			s.id, s.title, s.directory, s.time_created, s.time_updated,
			p.worktree,
			(SELECT COUNT(*) FROM message WHERE session_id = s.id) as msg_count,
			(SELECT data FROM message
			 WHERE session_id = s.id AND json_extract(data, '$.role') = 'assistant'
			 ORDER BY time_created DESC LIMIT 1) as last_assistant,
			(SELECT data FROM message
			 WHERE session_id = s.id AND json_extract(data, '$.role') = 'user'
			 ORDER BY time_created ASC LIMIT 1) as first_user
		FROM session s
		LEFT JOIN project p ON s.project_id = p.id
		ORDER BY s.time_updated DESC
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var sessions []provider.Session
	for rows.Next() {
		var (
			id, title, directory, worktree   sql.NullString
			timeCreated, timeUpdated         sql.NullInt64
			msgCount                         int
			lastAssistantData, firstUserData sql.NullString
		)
		if err := rows.Scan(&id, &title, &directory, &timeCreated, &timeUpdated,
			&worktree, &msgCount, &lastAssistantData, &firstUserData); err != nil {
			return nil, err
		}

		projectPath := directory.String
		if projectPath == "" {
			projectPath = worktree.String
		}

		tokens := extractTokens(lastAssistantData)
		s := provider.Session{
			ID:           id.String,
			Provider:     "opencode",
			ProjectName:  filepath.Base(projectPath),
			ProjectPath:  projectPath,
			Summary:      title.String,
			Model:        extractModel(lastAssistantData),
			FirstPrompt:  extractPrompt(firstUserData),
			MessageCount: msgCount,
			Tokens:       tokens,
		}

		if timeCreated.Valid {
			s.Created = time.UnixMilli(timeCreated.Int64)
		}
		if timeUpdated.Valid {
			s.Modified = time.UnixMilli(timeUpdated.Int64)
		}

		sessions = append(sessions, s)
	}

	return sessions, rows.Err()
}

func (o *OpenCode) DeleteSession(sessionID string) error {
	db, err := o.open(false)
	if err != nil {
		return err
	}
	defer db.Close()

	// V2 has additional relationships and event state. Never partially delete
	// a migrated session through the legacy deletion path.
	tables, err := schemaTables(context.Background(), db)
	if err != nil {
		return err
	}
	if tables["session_v2"] {
		var exists bool
		if err := db.QueryRow("SELECT EXISTS(SELECT 1 FROM session_v2 WHERE id = ?)", sessionID).Scan(&exists); err != nil {
			return err
		}
		if exists {
			return fmt.Errorf("delete this OpenCode V2 session in OpenCode; V2 deletion is not supported")
		}
	}
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	for _, table := range []string{"part", "message", "todo", "session_diff"} {
		if _, err := tx.Exec("DELETE FROM "+table+" WHERE session_id = ?", sessionID); err != nil {
			return fmt.Errorf("deleting from %s: %w", table, err)
		}
	}
	if _, err := tx.Exec("DELETE FROM session WHERE id = ?", sessionID); err != nil {
		return fmt.Errorf("deleting session: %w", err)
	}

	return tx.Commit()
}

func (o *OpenCode) open(readOnly bool) (*sql.DB, error) {
	dsn := o.dbPath
	if readOnly {
		dsn += "?mode=ro"
	}
	return sql.Open("sqlite", dsn)
}

func extractModel(data sql.NullString) string {
	if !data.Valid {
		return ""
	}
	var msg struct {
		ProviderID string `json:"providerID"`
		ModelID    string `json:"modelID"`
		Model      struct {
			ProviderID string `json:"providerID"`
			ModelID    string `json:"modelID"`
			ID         string `json:"id"`
		} `json:"model"`
	}
	if json.Unmarshal([]byte(data.String), &msg) != nil {
		return ""
	}
	pid := msg.ProviderID
	mid := msg.ModelID
	if mid == "" {
		pid = msg.Model.ProviderID
		mid = msg.Model.ModelID
		if mid == "" {
			mid = msg.Model.ID
		}
	}
	if mid == "" {
		return ""
	}
	if pid != "" {
		return pid + "/" + mid
	}
	return mid
}

func extractTokens(data sql.NullString) provider.TokenUsage {
	if !data.Valid {
		return provider.TokenUsage{}
	}
	var msg struct {
		Tokens struct {
			Input     int64 `json:"input"`
			Output    int64 `json:"output"`
			Reasoning int64 `json:"reasoning"`
			Cache     struct {
				Read  int64 `json:"read"`
				Write int64 `json:"write"`
			} `json:"cache"`
		} `json:"tokens"`
	}
	if json.Unmarshal([]byte(data.String), &msg) != nil {
		return provider.TokenUsage{}
	}
	t := msg.Tokens
	return provider.TokenUsage{
		InputTokens:      t.Input,
		OutputTokens:     t.Output,
		CacheReadTokens:  t.Cache.Read,
		CacheWriteTokens: t.Cache.Write,
		ReasoningTokens:  t.Reasoning,
		TotalTokens:      t.Input + t.Output + t.Reasoning,
	}
}

func extractPrompt(data sql.NullString) string {
	if !data.Valid {
		return ""
	}
	var msg struct {
		Content string `json:"content"`
		Text    string `json:"text"`
	}
	if json.Unmarshal([]byte(data.String), &msg) == nil {
		if msg.Text != "" {
			return msg.Text
		}
		return msg.Content
	}
	return ""
}
