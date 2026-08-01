package collaboration

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

const (
	idempotencyReady   = "ready"
	idempotencyPending = "pending"
)

// ReserveIdempotency claims a client-supplied key. The reservation points at a
// message ID until AddMessage commits, then FinalizeIdempotency swaps it to the
// durable event ID. This closes the duplicate-dispatch race without requiring
// the HTTP handler to guess an event ID before the store transaction runs.
func (s *Store) ReserveIdempotency(scope, key, reservation string) (bool, error) {
	if err := validateIdempotency(scope, key, reservation); err != nil {
		return false, err
	}
	result, err := s.db.Exec(`INSERT OR IGNORE INTO idempotency(scope, key, event_id, created_at) VALUES (?, ?, ?, ?)`, scope, key, reservation, now())
	if err != nil {
		return false, err
	}
	n, err := result.RowsAffected()
	return n > 0, err
}

func (s *Store) FinalizeIdempotency(scope, key, reservation, eventID string) error {
	if err := validateIdempotency(scope, key, reservation); err != nil {
		return err
	}
	if strings.TrimSpace(eventID) == "" {
		return errors.New("event id is required")
	}
	result, err := s.db.Exec(`UPDATE idempotency SET event_id = ? WHERE scope = ? AND key = ? AND event_id = ?`, eventID, scope, key, reservation)
	if err != nil {
		return err
	}
	if n, _ := result.RowsAffected(); n == 0 {
		var existing string
		err := s.db.QueryRow(`SELECT event_id FROM idempotency WHERE scope = ? AND key = ?`, scope, key).Scan(&existing)
		if errors.Is(err, sql.ErrNoRows) || existing != eventID {
			return fmt.Errorf("idempotency reservation is not owned")
		}
	}
	return nil
}

func (s *Store) ReleaseIdempotency(scope, key, reservation string) error {
	if err := validateIdempotency(scope, key, reservation); err != nil {
		return err
	}
	_, err := s.db.Exec(`DELETE FROM idempotency WHERE scope = ? AND key = ? AND event_id = ?`, scope, key, reservation)
	return err
}

// LookupIdempotency returns ready when the original message/event is durable,
// pending when its message committed but its event finalization is still in
// flight, and an empty state when the reservation is stale or absent.
func (s *Store) LookupIdempotency(scope, key, actorID string) (Message, Event, string, error) {
	if strings.TrimSpace(scope) == "" || strings.TrimSpace(key) == "" {
		return Message{}, Event{}, "", nil
	}
	var eventID string
	if err := s.db.QueryRow(`SELECT event_id FROM idempotency WHERE scope = ? AND key = ?`, scope, key).Scan(&eventID); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return Message{}, Event{}, "", nil
		}
		return Message{}, Event{}, "", err
	}
	event, eventErr := s.eventByID(eventID, actorID)
	if eventErr == nil {
		var payload Message
		if err := json.Unmarshal(event.Payload, &payload); err != nil || payload.ID == "" {
			return Message{}, Event{}, idempotencyPending, nil
		}
		message, err := s.GetMessage(payload.ID, actorID)
		if err != nil {
			return Message{}, Event{}, "", err
		}
		return message, event, idempotencyReady, nil
	}
	// A process can crash after AddMessage commits and before finalization. The
	// reservation token is the message ID in that narrow window; repair it by
	// finding the committed message.created event before declaring it pending.
	message, messageErr := s.GetMessage(eventID, actorID)
	if messageErr != nil {
		if errors.Is(messageErr, sql.ErrNoRows) {
			_ = s.ReleaseIdempotency(scope, key, eventID)
			return Message{}, Event{}, "", nil
		}
		return Message{}, Event{}, "", messageErr
	}
	created, createdErr := s.findMessageCreatedEvent(message.ID, actorID)
	if createdErr == nil {
		if err := s.FinalizeIdempotency(scope, key, eventID, created.ID); err != nil {
			return Message{}, Event{}, "", err
		}
		return message, created, idempotencyReady, nil
	}
	return message, Event{}, idempotencyPending, nil
}

func (s *Store) eventByID(eventID, actorID string) (Event, error) {
	var event Event
	var payload string
	err := s.db.QueryRow(`SELECT sequence, id, kind, version, conversation_id, thread_id, actor_id, created_at, payload_json FROM events WHERE id = ?`, eventID).Scan(&event.Sequence, &event.ID, &event.Kind, &event.Version, &event.ConversationID, &event.ThreadID, &event.ActorID, &event.CreatedAt, &payload)
	if err != nil {
		return Event{}, err
	}
	if event.ConversationID != "" {
		if err := s.requireMembership(event.ConversationID, actorID); err != nil {
			return Event{}, err
		}
	}
	event.Payload = json.RawMessage(payload)
	return event, nil
}

func (s *Store) findMessageCreatedEvent(messageID, actorID string) (Event, error) {
	rows, err := s.db.Query(`SELECT sequence, id, kind, version, conversation_id, thread_id, actor_id, created_at, payload_json FROM events WHERE kind = 'message.created' AND payload_json LIKE ? ORDER BY sequence DESC LIMIT 8`, `%"id":"`+messageID+`"%`)
	if err != nil {
		return Event{}, err
	}
	defer rows.Close()
	for rows.Next() {
		var event Event
		var payload string
		if err := rows.Scan(&event.Sequence, &event.ID, &event.Kind, &event.Version, &event.ConversationID, &event.ThreadID, &event.ActorID, &event.CreatedAt, &payload); err != nil {
			return Event{}, err
		}
		var message Message
		if json.Unmarshal([]byte(payload), &message) != nil || message.ID != messageID {
			continue
		}
		if err := s.requireMembership(event.ConversationID, actorID); err != nil {
			return Event{}, err
		}
		event.Payload = json.RawMessage(payload)
		return event, nil
	}
	if err := rows.Err(); err != nil {
		return Event{}, err
	}
	return Event{}, sql.ErrNoRows
}

func validateIdempotency(scope, key, reservation string) error {
	if strings.TrimSpace(scope) == "" || strings.TrimSpace(key) == "" || strings.TrimSpace(reservation) == "" {
		return errors.New("idempotency scope, key, and reservation are required")
	}
	if len(scope) > 256 || len(key) > 256 || len(reservation) > 256 {
		return errors.New("idempotency values are too long")
	}
	return nil
}
