package collaboration

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
)

type ExternalMapping struct {
	Adapter                string `json:"adapter"`
	ExternalConversationID string `json:"externalConversationId"`
	ConversationID         string `json:"conversationId"`
	CreatedAt              string `json:"createdAt"`
}

type ExternalDelivery struct {
	Adapter                string  `json:"adapter"`
	ConversationID         string  `json:"conversationId"`
	ExternalConversationID string  `json:"externalConversationId"`
	Message                Message `json:"message"`
	Status                 string  `json:"status"`
	Attempts               int     `json:"attempts"`
	LastError              string  `json:"lastError,omitempty"`
	ClaimedAt              string  `json:"claimedAt,omitempty"`
	DeliveredAt            string  `json:"deliveredAt,omitempty"`
}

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

// SyncExternalOutbox materializes current agent/system replies for an adapter.
// Inbound messages from that adapter are excluded to prevent echo loops.
func (s *Store) MappedConversation(adapter, externalConversationID string) (string, error) {
	var conversationID string
	err := s.db.QueryRow(`SELECT conversation_id FROM external_mappings WHERE adapter = ? AND external_conversation_id = ?`, strings.TrimSpace(adapter), strings.TrimSpace(externalConversationID)).Scan(&conversationID)
	return conversationID, err
}

func (s *Store) ListExternalMappings(adapter string) ([]ExternalMapping, error) {
	rows, err := s.db.Query(`SELECT adapter, external_conversation_id, conversation_id, created_at FROM external_mappings WHERE adapter = ? ORDER BY created_at, external_conversation_id`, strings.TrimSpace(adapter))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var result []ExternalMapping
	for rows.Next() {
		var mapping ExternalMapping
		if err := rows.Scan(&mapping.Adapter, &mapping.ExternalConversationID, &mapping.ConversationID, &mapping.CreatedAt); err != nil {
			return nil, err
		}
		result = append(result, mapping)
	}
	return result, rows.Err()
}

func (s *Store) SyncExternalOutbox(adapter, conversationID, externalConversationID string) error {
	adapter = strings.TrimSpace(adapter)
	conversationID = strings.TrimSpace(conversationID)
	externalConversationID = strings.TrimSpace(externalConversationID)
	if adapter == "" || conversationID == "" || externalConversationID == "" {
		return errors.New("adapter, conversation, and external conversation are required")
	}
	_, err := s.db.Exec(`INSERT OR IGNORE INTO external_deliveries(adapter, conversation_id, external_conversation_id, message_id, status, attempts, last_error, claimed_at, delivered_at, created_at, updated_at)
		SELECT ?, m.conversation_id, ?, m.id, 'pending', 0, '', '', '', m.created_at, m.created_at
		FROM messages m JOIN external_mappings em ON em.adapter = ? AND em.external_conversation_id = ? AND em.conversation_id = m.conversation_id
		WHERE m.conversation_id = ? AND m.created_at >= em.created_at AND (m.actor_kind IN ('agent', 'system') OR m.status = 'waiting_approval') AND m.external_source <> ? AND (m.external_conversation_id = ? OR m.external_conversation_id = '')`, adapter, externalConversationID, adapter, externalConversationID, conversationID, adapter, externalConversationID)
	return err
}

// ClaimExternalOutbox atomically claims pending/failed deliveries. Stale
// claims return to pending so a crashed adapter process can recover.
func (s *Store) ClaimExternalOutbox(adapter, conversationID, actorID, after string, limit int) ([]ExternalDelivery, error) {
	if limit <= 0 || limit > 200 {
		limit = 100
	}
	nowValue := now()
	staleBefore := time.Now().UTC().Add(-5 * time.Minute).Format(time.RFC3339Nano)
	tx, err := s.db.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`UPDATE external_deliveries SET status = 'pending', claimed_at = '', updated_at = ? WHERE adapter = ? AND conversation_id = ? AND status = 'claimed' AND claimed_at <> '' AND claimed_at < ?`, nowValue, adapter, conversationID, staleBefore); err != nil {
		return nil, err
	}
	rows, err := tx.Query(`SELECT d.adapter, d.conversation_id, d.external_conversation_id, d.message_id, d.attempts, d.last_error
		FROM external_deliveries d JOIN messages m ON m.id = d.message_id
		WHERE d.adapter = ? AND d.conversation_id = ? AND (d.status = 'pending' OR d.status = 'failed') AND (? = '' OR m.created_at > ?)
		ORDER BY m.created_at, m.id LIMIT ?`, adapter, conversationID, after, after, limit)
	if err != nil {
		return nil, err
	}
	type pending struct {
		adapter, conversationID, externalConversationID, messageID, lastError string
		attempts                                                              int
	}
	var selected []pending
	for rows.Next() {
		var item pending
		if err := rows.Scan(&item.adapter, &item.conversationID, &item.externalConversationID, &item.messageID, &item.attempts, &item.lastError); err != nil {
			rows.Close()
			return nil, err
		}
		selected = append(selected, item)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()
	result := make([]ExternalDelivery, 0, len(selected))
	for _, item := range selected {
		attempts := item.attempts + 1
		if _, err := tx.Exec(`UPDATE external_deliveries SET status = 'claimed', attempts = ?, claimed_at = ?, updated_at = ? WHERE adapter = ? AND message_id = ? AND (status = 'pending' OR status = 'failed')`, attempts, nowValue, nowValue, adapter, item.messageID); err != nil {
			return nil, err
		}
		result = append(result, ExternalDelivery{Adapter: item.adapter, ConversationID: item.conversationID, ExternalConversationID: item.externalConversationID, Status: "claimed", Attempts: attempts, LastError: item.lastError, ClaimedAt: nowValue})
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	for i := range result {
		message, err := s.GetMessage(selected[i].messageID, actorID)
		if err != nil {
			_ = s.CompleteExternalDelivery(adapter, selected[i].messageID, false, err.Error())
			return nil, err
		}
		result[i].Message = message
	}
	return result, nil
}

// CompleteExternalDelivery records an adapter receipt. Failures remain
// claimable on the next poll; delivered messages are terminal and idempotent.
func (s *Store) CompleteExternalDelivery(adapter, messageID string, success bool, errorText string) error {
	adapter = strings.TrimSpace(adapter)
	messageID = strings.TrimSpace(messageID)
	if adapter == "" || messageID == "" {
		return errors.New("adapter and message are required")
	}
	if len(errorText) > 1000 {
		errorText = errorText[:1000]
	}
	nowValue := now()
	status, deliveredAt := "failed", ""
	if success {
		status, deliveredAt, errorText = "delivered", nowValue, ""
	}
	result, err := s.db.Exec(`UPDATE external_deliveries SET status = ?, last_error = ?, claimed_at = '', delivered_at = CASE WHEN ? = 'delivered' THEN ? ELSE delivered_at END, updated_at = ? WHERE adapter = ? AND message_id = ? AND status <> 'delivered'`, status, errorText, status, deliveredAt, nowValue, adapter, messageID)
	if err != nil {
		return err
	}
	if n, err := result.RowsAffected(); err != nil {
		return err
	} else if n == 0 {
		var exists int
		if err := s.db.QueryRow(`SELECT 1 FROM external_deliveries WHERE adapter = ? AND message_id = ?`, adapter, messageID).Scan(&exists); err != nil {
			return err
		}
	}
	return nil
}
