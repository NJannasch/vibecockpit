package collaboration

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"
)

type Artifact struct {
	ID             string `json:"id"`
	ConversationID string `json:"conversationId"`
	ThreadID       string `json:"threadId,omitempty"`
	MessageID      string `json:"messageId"`
	TurnID         string `json:"turnId,omitempty"`
	Kind           string `json:"kind"`
	Title          string `json:"title"`
	EntityID       string `json:"entityId,omitempty"`
	Route          string `json:"route,omitempty"`
	MediaType      string `json:"mediaType,omitempty"`
	Sensitivity    string `json:"sensitivity,omitempty"`
	Summary        string `json:"summary,omitempty"`
	CreatedAt      string `json:"createdAt"`
}

func (s *Store) CreateArtifact(artifact Artifact, actorID string) (Artifact, Event, error) {
	artifact.ConversationID = strings.TrimSpace(artifact.ConversationID)
	artifact.MessageID = strings.TrimSpace(artifact.MessageID)
	artifact.TurnID = strings.TrimSpace(artifact.TurnID)
	artifact.Kind = strings.ToLower(strings.TrimSpace(artifact.Kind))
	artifact.Title = strings.TrimSpace(artifact.Title)
	artifact.EntityID = strings.TrimSpace(artifact.EntityID)
	artifact.Route = strings.TrimSpace(artifact.Route)
	artifact.MediaType = strings.TrimSpace(artifact.MediaType)
	artifact.Sensitivity = strings.ToLower(strings.TrimSpace(artifact.Sensitivity))
	artifact.Summary = strings.TrimSpace(artifact.Summary)
	if artifact.ConversationID == "" || artifact.MessageID == "" || artifact.Kind == "" || artifact.Title == "" {
		return artifact, Event{}, errors.New("artifact conversation, message, kind and title are required")
	}
	if len(artifact.Kind) > 80 || len(artifact.Title) > 180 || len(artifact.EntityID) > 512 || len(artifact.Route) > 512 || len(artifact.MediaType) > 120 || len(artifact.Sensitivity) > 40 || len(artifact.Summary) > 4096 {
		return artifact, Event{}, errors.New("artifact metadata is too long")
	}
	if artifact.Route != "" && (!strings.HasPrefix(artifact.Route, "/") || strings.HasPrefix(artifact.Route, "//") || strings.ContainsAny(artifact.Route, "\r\n")) {
		return artifact, Event{}, errors.New("artifact routes must point to a local cockpit path")
	}
	if artifact.Sensitivity == "" {
		artifact.Sensitivity = "normal"
	}
	if artifact.ID == "" {
		artifact.ID = newID("artifact")
	}
	if artifact.CreatedAt == "" {
		artifact.CreatedAt = now()
	}

	tx, err := s.db.Begin()
	if err != nil {
		return artifact, Event{}, err
	}
	defer tx.Rollback()
	if err := requireMembershipTx(tx, artifact.ConversationID, actorID); err != nil {
		return artifact, Event{}, err
	}
	var threadID string
	if err := tx.QueryRow(`SELECT thread_id FROM messages WHERE id = ? AND conversation_id = ?`, artifact.MessageID, artifact.ConversationID).Scan(&threadID); err != nil {
		return artifact, Event{}, fmt.Errorf("artifact message not found: %w", err)
	}
	if artifact.ThreadID == "" {
		artifact.ThreadID = threadID
	}
	if artifact.TurnID != "" {
		var turnConversation string
		if err := tx.QueryRow(`SELECT conversation_id FROM agent_turns WHERE id = ?`, artifact.TurnID).Scan(&turnConversation); err != nil {
			return artifact, Event{}, fmt.Errorf("artifact turn not found: %w", err)
		}
		if turnConversation != artifact.ConversationID {
			return artifact, Event{}, errors.New("artifact turn does not belong to conversation")
		}
	}
	result, err := tx.Exec(`INSERT OR IGNORE INTO artifacts(id, conversation_id, thread_id, message_id, turn_id, kind, title, entity_id, route, media_type, sensitivity, summary, created_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, artifact.ID, artifact.ConversationID, artifact.ThreadID, artifact.MessageID, artifact.TurnID, artifact.Kind, artifact.Title, artifact.EntityID, artifact.Route, artifact.MediaType, artifact.Sensitivity, artifact.Summary, artifact.CreatedAt)
	if err != nil {
		return artifact, Event{}, err
	}
	if n, _ := result.RowsAffected(); n == 0 {
		if err := tx.QueryRow(`SELECT id, conversation_id, thread_id, message_id, turn_id, kind, title, entity_id, route, media_type, sensitivity, summary, created_at FROM artifacts WHERE conversation_id = ? AND message_id = ? AND turn_id = ? AND kind = ? AND entity_id = ? AND title = ?`, artifact.ConversationID, artifact.MessageID, artifact.TurnID, artifact.Kind, artifact.EntityID, artifact.Title).Scan(artifactScanArgs(&artifact)...); err != nil {
			return artifact, Event{}, err
		}
		return artifact, Event{}, nil
	}
	event, err := appendEventTx(tx, "artifact.created", artifact.ConversationID, artifact.ThreadID, actorID, artifact)
	if err != nil {
		return artifact, Event{}, err
	}
	if err := tx.Commit(); err != nil {
		return artifact, Event{}, err
	}
	s.emitEvent(event)
	return artifact, event, nil
}

func (s *Store) ListArtifacts(conversationID, actorID string) ([]Artifact, error) {
	if err := s.requireMembership(conversationID, actorID); err != nil {
		return nil, err
	}
	rows, err := s.db.Query(`SELECT id, conversation_id, thread_id, message_id, turn_id, kind, title, entity_id, route, media_type, sensitivity, summary, created_at FROM artifacts WHERE conversation_id = ? ORDER BY created_at, id`, conversationID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := make([]Artifact, 0)
	for rows.Next() {
		var artifact Artifact
		if err := rows.Scan(artifactScanArgs(&artifact)...); err != nil {
			return nil, err
		}
		result = append(result, artifact)
	}
	return result, rows.Err()
}

func artifactScanArgs(artifact *Artifact) []any {
	return []any{&artifact.ID, &artifact.ConversationID, &artifact.ThreadID, &artifact.MessageID, &artifact.TurnID, &artifact.Kind, &artifact.Title, &artifact.EntityID, &artifact.Route, &artifact.MediaType, &artifact.Sensitivity, &artifact.Summary, &artifact.CreatedAt}
}

func requireMembershipTx(tx *sql.Tx, conversationID, actorID string) error {
	if conversationID == "" || actorID == "" {
		return errors.New("conversation and actor are required")
	}
	var allowed int
	if err := tx.QueryRow(`SELECT COUNT(*) FROM memberships WHERE conversation_id = ? AND actor_id = ?`, conversationID, actorID).Scan(&allowed); err != nil {
		return err
	}
	if allowed == 0 {
		return fmt.Errorf("conversation access denied")
	}
	return nil
}
