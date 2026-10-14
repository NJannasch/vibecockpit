package opencode

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"vibecockpit/internal/provider"
)

// V2 stores conversation records and lifecycle events together. Only user and
// assistant records contribute to the conversational message count.
func scanV2(ctx context.Context, db *sql.DB) ([]provider.Session, error) {
	rows, err := db.QueryContext(ctx, "PRAGMA table_info(session_v2)")
	if err != nil {
		return nil, err
	}
	columns := map[string]bool{}
	for rows.Next() {
		var cid, notNull, pk int
		var name, typ string
		var defaultValue any
		if err := rows.Scan(&cid, &name, &typ, &notNull, &defaultValue, &pk); err != nil {
			rows.Close()
			return nil, err
		}
		columns[name] = true
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return nil, err
	}
	// Aggregates were added during V2 development; older schemas can still be
	// read, falling back to the latest assistant's metadata when absent.
	optional := []string{"model", "cost", "tokens_input", "tokens_output", "tokens_reasoning", "tokens_cache_read", "tokens_cache_write"}
	expressions := make([]string, len(optional))
	for i, name := range optional {
		expressions[i] = "NULL"
		if columns[name] {
			expressions[i] = "s." + name
		}
	}
	query := `SELECT s.id, s.title, s.directory, s.time_created, s.time_updated,
 (SELECT COUNT(*) FROM session_message WHERE session_id=s.id AND type IN ('user','assistant')),
 (SELECT data FROM session_message WHERE session_id=s.id AND type='assistant' ORDER BY seq DESC, id DESC LIMIT 1),
 (SELECT data FROM session_message WHERE session_id=s.id AND type='user' ORDER BY seq ASC, id ASC LIMIT 1), ` + strings.Join(expressions, ",") + ` FROM session_v2 s`
	rows, err = db.QueryContext(ctx, query)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var sessions []provider.Session
	for rows.Next() {
		var id, title, directory, assistant, user, model sql.NullString
		var created, updated sql.NullInt64
		var count int
		var cost sql.NullFloat64
		var input, output, reasoning, cacheRead, cacheWrite sql.NullInt64
		if err := rows.Scan(&id, &title, &directory, &created, &updated, &count, &assistant, &user, &model, &cost, &input, &output, &reasoning, &cacheRead, &cacheWrite); err != nil {
			return nil, err
		}
		tokens := extractTokens(assistant)
		if input.Valid {
			tokens.InputTokens = input.Int64
		}
		if output.Valid {
			tokens.OutputTokens = output.Int64
		}
		if reasoning.Valid {
			tokens.ReasoningTokens = reasoning.Int64
		}
		if cacheRead.Valid {
			tokens.CacheReadTokens = cacheRead.Int64
		}
		if cacheWrite.Valid {
			tokens.CacheWriteTokens = cacheWrite.Int64
		}
		tokens.TotalTokens = tokens.InputTokens + tokens.OutputTokens + tokens.ReasoningTokens
		modelName := extractModel(assistant)
		if model.Valid {
			// Session model is a direct object, unlike the assistant's nested model.
			var value json.RawMessage
			if json.Unmarshal([]byte(model.String), &value) == nil {
				if name := extractModel(sql.NullString{String: fmt.Sprintf(`{"model":%s}`, value), Valid: true}); name != "" {
					modelName = name
				}
			}
		}
		session := provider.Session{ID: id.String, Provider: "opencode", ProjectPath: directory.String, ProjectName: filepath.Base(directory.String), Summary: title.String, FirstPrompt: extractPrompt(user), Model: modelName, MessageCount: count, Tokens: tokens, EstCostUSD: cost.Float64}
		if created.Valid {
			session.Created = time.UnixMilli(created.Int64)
		}
		if updated.Valid {
			session.Modified = time.UnixMilli(updated.Int64)
		}
		sessions = append(sessions, session)
	}
	return sessions, rows.Err()
}
