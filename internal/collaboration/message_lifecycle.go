package collaboration

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"
)

type MessageRevision struct {
	ID        string `json:"id"`
	MessageID string `json:"messageId"`
	Revision  int    `json:"revision"`
	ActorID   string `json:"actorId"`
	Content   string `json:"content"`
	Kind      string `json:"kind"`
	CreatedAt string `json:"createdAt"`
}

const maxMessageContent = 20000

// EditMessage replaces a human-authored message while retaining the previous
// content in the append-only revision table. Only the author or a conversation
// owner/admin may edit, and deleted messages are immutable.
func (s *Store) EditMessage(messageID, actorID, content string) (Message, Event, error) {
	content = strings.TrimSpace(content)
	if messageID == "" || actorID == "" {
		return Message{}, Event{}, errors.New("message and actor are required")
	}
	if content == "" {
		return Message{}, Event{}, errors.New("message content is required")
	}
	if len(content) > maxMessageContent {
		return Message{}, Event{}, fmt.Errorf("message content exceeds %d bytes", maxMessageContent)
	}
	tx, err := s.db.Begin()
	if err != nil {
		return Message{}, Event{}, err
	}
	defer tx.Rollback()
	message, err := loadMessageTx(tx, messageID)
	if err != nil {
		return Message{}, Event{}, err
	}
	if err := authorizeMessageMutationTx(tx, message, actorID); err != nil {
		return Message{}, Event{}, err
	}
	if message.DeletedAt != "" || message.Status == "deleted" {
		return Message{}, Event{}, errors.New("deleted messages cannot be edited")
	}
	if message.Content == content {
		return Message{}, Event{}, errors.New("message content is unchanged")
	}
	revision, err := nextRevisionTx(tx, message.ID)
	if err != nil {
		return Message{}, Event{}, err
	}
	createdAt := now()
	if _, err := tx.Exec(`INSERT INTO message_revisions(id, message_id, revision, actor_id, content, kind, created_at) VALUES (?, ?, ?, ?, ?, ?, ?)`, newID("revision"), message.ID, revision, actorID, message.Content, "edit", createdAt); err != nil {
		return Message{}, Event{}, err
	}
	if _, err := tx.Exec(`UPDATE messages SET content = ?, edited_at = ?, status = 'sent' WHERE id = ?`, content, createdAt, message.ID); err != nil {
		return Message{}, Event{}, err
	}
	if _, err := tx.Exec(`DELETE FROM message_fts WHERE message_id = ?`, message.ID); err != nil {
		return Message{}, Event{}, err
	}
	if _, err := tx.Exec(`INSERT INTO message_fts(message_id, conversation_id, content) VALUES (?, ?, ?)`, message.ID, message.ConversationID, content); err != nil {
		return Message{}, Event{}, err
	}
	if _, err := tx.Exec(`UPDATE conversations SET updated_at = ? WHERE id = ?`, createdAt, message.ConversationID); err != nil {
		return Message{}, Event{}, err
	}
	event, err := appendEventTx(tx, "message.edited", message.ConversationID, message.ThreadID, actorID, map[string]any{"messageId": message.ID, "revision": revision})
	if err != nil {
		return Message{}, Event{}, err
	}
	if err := tx.Commit(); err != nil {
		return Message{}, Event{}, err
	}
	s.emitEvent(event)
	updated, err := s.GetMessage(message.ID, actorID)
	if err != nil {
		return Message{}, Event{}, err
	}
	return updated, event, nil
}

// DeleteMessage soft-deletes a message. The original body remains available
// only through the revision/audit path; normal reads and search see a marker.
func (s *Store) DeleteMessage(messageID, actorID string) (Message, Event, error) {
	if messageID == "" || actorID == "" {
		return Message{}, Event{}, errors.New("message and actor are required")
	}
	tx, err := s.db.Begin()
	if err != nil {
		return Message{}, Event{}, err
	}
	defer tx.Rollback()
	message, err := loadMessageTx(tx, messageID)
	if err != nil {
		return Message{}, Event{}, err
	}
	if err := authorizeMessageMutationTx(tx, message, actorID); err != nil {
		return Message{}, Event{}, err
	}
	if message.DeletedAt != "" || message.Status == "deleted" {
		return Message{}, Event{}, errors.New("message is already deleted")
	}
	revision, err := nextRevisionTx(tx, message.ID)
	if err != nil {
		return Message{}, Event{}, err
	}
	deletedAt := now()
	if _, err := tx.Exec(`INSERT INTO message_revisions(id, message_id, revision, actor_id, content, kind, created_at) VALUES (?, ?, ?, ?, ?, ?, ?)`, newID("revision"), message.ID, revision, actorID, message.Content, "delete", deletedAt); err != nil {
		return Message{}, Event{}, err
	}
	if _, err := tx.Exec(`UPDATE messages SET content = '[message deleted]', deleted_at = ?, status = 'deleted' WHERE id = ?`, deletedAt, message.ID); err != nil {
		return Message{}, Event{}, err
	}
	if _, err := tx.Exec(`DELETE FROM message_fts WHERE message_id = ?`, message.ID); err != nil {
		return Message{}, Event{}, err
	}
	if _, err := tx.Exec(`UPDATE conversations SET updated_at = ? WHERE id = ?`, deletedAt, message.ConversationID); err != nil {
		return Message{}, Event{}, err
	}
	event, err := appendEventTx(tx, "message.deleted", message.ConversationID, message.ThreadID, actorID, map[string]any{"messageId": message.ID, "revision": revision})
	if err != nil {
		return Message{}, Event{}, err
	}
	if err := tx.Commit(); err != nil {
		return Message{}, Event{}, err
	}
	s.emitEvent(event)
	updated, err := s.GetMessage(message.ID, actorID)
	if err != nil {
		return Message{}, Event{}, err
	}
	return updated, event, nil
}

func (s *Store) ListMessageRevisions(messageID, actorID string) ([]MessageRevision, error) {
	message, err := s.GetMessage(messageID, actorID)
	if err != nil {
		return nil, err
	}
	rows, err := s.db.Query(`SELECT id, message_id, revision, actor_id, content, kind, created_at FROM message_revisions WHERE message_id = ? ORDER BY revision`, message.ID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var revisions []MessageRevision
	for rows.Next() {
		var revision MessageRevision
		if err := rows.Scan(&revision.ID, &revision.MessageID, &revision.Revision, &revision.ActorID, &revision.Content, &revision.Kind, &revision.CreatedAt); err != nil {
			return nil, err
		}
		revisions = append(revisions, revision)
	}
	return revisions, rows.Err()
}

func loadMessageTx(tx *sql.Tx, messageID string) (Message, error) {
	var message Message
	err := tx.QueryRow(`SELECT id, conversation_id, thread_id, reply_to_id, actor_id, actor_kind, content, status, agent_turn_id, created_at, edited_at, deleted_at, external_source, external_conversation_id, external_message_id FROM messages WHERE id = ?`, messageID).Scan(&message.ID, &message.ConversationID, &message.ThreadID, &message.ReplyToID, &message.ActorID, &message.ActorKind, &message.Content, &message.Status, &message.AgentTurnID, &message.CreatedAt, &message.EditedAt, &message.DeletedAt, &message.ExternalSource, &message.ExternalConversationID, &message.ExternalMessageID)
	if err != nil {
		return message, err
	}
	message.Attachments, err = loadAttachmentsTx(tx, messageID)
	return message, err
}

func authorizeMessageMutationTx(tx *sql.Tx, message Message, actorID string) error {
	if actorID == message.ActorID {
		return nil
	}
	var role string
	if err := tx.QueryRow(`SELECT role FROM memberships WHERE conversation_id = ? AND actor_id = ?`, message.ConversationID, actorID).Scan(&role); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return errors.New("conversation access denied")
		}
		return err
	}
	if role != "owner" && role != "admin" {
		return errors.New("message mutation requires author or conversation admin")
	}
	return nil
}

func nextRevisionTx(tx *sql.Tx, messageID string) (int, error) {
	var revision int
	if err := tx.QueryRow(`SELECT COALESCE(MAX(revision), 0) + 1 FROM message_revisions WHERE message_id = ?`, messageID).Scan(&revision); err != nil {
		return 0, err
	}
	return revision, nil
}
