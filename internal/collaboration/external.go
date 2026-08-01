package collaboration

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"
)

// UpsertExternalMapping binds one adapter conversation to one local
// conversation. Reusing an external conversation for a different local room
// is rejected so an adapter cannot accidentally cross-post private content.
func (s *Store) UpsertExternalMapping(adapter, externalConversationID, conversationID string) error {
	adapter = strings.TrimSpace(adapter)
	externalConversationID = strings.TrimSpace(externalConversationID)
	conversationID = strings.TrimSpace(conversationID)
	if adapter == "" || externalConversationID == "" || conversationID == "" {
		return errors.New("adapter, external conversation, and conversation are required")
	}
	var existing string
	err := s.db.QueryRow(`SELECT conversation_id FROM external_mappings WHERE adapter = ? AND external_conversation_id = ?`, adapter, externalConversationID).Scan(&existing)
	if err == nil {
		if existing != conversationID {
			return fmt.Errorf("external conversation is already mapped to another conversation")
		}
		return nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	_, err = s.db.Exec(`INSERT INTO external_mappings(adapter, external_conversation_id, conversation_id, created_at) VALUES (?, ?, ?, ?)`, adapter, externalConversationID, conversationID, now())
	return err
}

func (s *Store) ExternalConversation(adapter, conversationID string) (string, error) {
	var externalID string
	err := s.db.QueryRow(`SELECT external_conversation_id FROM external_mappings WHERE adapter = ? AND conversation_id = ? ORDER BY created_at LIMIT 1`, adapter, conversationID).Scan(&externalID)
	return externalID, err
}
