package collaboration

import (
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
)

const contextManifestBudget = 24 * 1024

type ContextManifestItem struct {
	Kind       string `json:"kind"`
	EntityID   string `json:"entityId,omitempty"`
	Label      string `json:"label"`
	Route      string `json:"route,omitempty"`
	Source     string `json:"source"`
	Snapshot   string `json:"snapshot,omitempty"`
	Authorized bool   `json:"authorized"`
	Sensitive  bool   `json:"sensitive,omitempty"`
	Truncated  bool   `json:"truncated,omitempty"`
	Reason     string `json:"reason,omitempty"`
}

type ContextManifest struct {
	ID             string                `json:"id"`
	ConversationID string                `json:"conversationId"`
	MessageID      string                `json:"messageId"`
	TurnID         string                `json:"turnId,omitempty"`
	CreatedAt      string                `json:"createdAt"`
	BudgetBytes    int                   `json:"budgetBytes"`
	TruncatedCount int                   `json:"truncatedCount"`
	Items          []ContextManifestItem `json:"items"`
}

var contextSecretPattern = regexp.MustCompile(`(?i)(api[_-]?key|access[_-]?token|secret|password|private[_-]?key)\s*[:=]\s*["']?[^\s,"']+`)

func sanitizeContextSnapshot(value string) (string, bool) {
	value = strings.TrimSpace(value)
	if value == "" {
		return "", false
	}
	redacted := contextSecretPattern.ReplaceAllStringFunc(value, func(match string) string {
		idx := strings.IndexAny(match, ":=")
		if idx < 0 {
			return "[redacted]"
		}
		return match[:idx+1] + "[redacted]"
	})
	return redacted, redacted != value
}

func BuildContextManifest(conversation Conversation, message Message, turnID string) ContextManifest {
	manifest := ContextManifest{
		ID: newID("manifest"), ConversationID: conversation.ID, MessageID: message.ID,
		TurnID: turnID, CreatedAt: now(), BudgetBytes: contextManifestBudget,
		Items: make([]ContextManifestItem, 0, len(message.Context)+2),
	}
	add := func(item ContextManifestItem) {
		if item.Snapshot != "" {
			var redacted bool
			item.Snapshot, redacted = sanitizeContextSnapshot(item.Snapshot)
			if redacted {
				item.Sensitive = true
				item.Reason = "secret-like value redacted"
			}
		}
		remaining := contextManifestBudget - manifestBytes(manifest.Items)
		if remaining <= 0 {
			manifest.TruncatedCount++
			return
		}
		if len(item.Snapshot) > remaining {
			item.Snapshot = item.Snapshot[:remaining] + "..."
			item.Truncated = true
			manifest.TruncatedCount++
		}
		manifest.Items = append(manifest.Items, item)
	}
	add(ContextManifestItem{Kind: "message", EntityID: message.ID, Label: "Triggering message", Source: "trigger", Snapshot: message.Content, Authorized: true})
	if conversation.Project != "" || conversation.Host != "" {
		scope := strings.TrimSpace(strings.Join([]string{conversation.Project, conversation.Host}, " · "))
		add(ContextManifestItem{Kind: "scope", EntityID: conversation.ID, Label: "Conversation scope", Source: "inherited", Snapshot: scope, Authorized: true})
	}
	for _, ref := range message.Context {
		kind := strings.TrimSpace(ref.Kind)
		if kind == "" {
			kind = "context"
		}
		label := strings.TrimSpace(ref.Label)
		if label == "" {
			label = ref.EntityID
		}
		sensitive := kind == "sensitive_resource" || kind == "sensitive-read" || strings.Contains(strings.ToLower(label), "sensitive")
		add(ContextManifestItem{Kind: kind, EntityID: ref.EntityID, Label: label, Route: ref.Route, Source: "explicit", Snapshot: ref.Snapshot, Authorized: true, Sensitive: sensitive})
	}
	return manifest
}

func manifestBytes(items []ContextManifestItem) int {
	total := 0
	for _, item := range items {
		total += len(item.Snapshot)
	}
	return total
}

func (s *Store) CreateContextManifest(manifest ContextManifest) (ContextManifest, Event, error) {
	if manifest.ConversationID == "" || manifest.MessageID == "" {
		return manifest, Event{}, errors.New("manifest conversation and message are required")
	}
	if manifest.ID == "" {
		manifest.ID = newID("manifest")
	}
	if manifest.CreatedAt == "" {
		manifest.CreatedAt = now()
	}
	if manifest.BudgetBytes <= 0 {
		manifest.BudgetBytes = contextManifestBudget
	}
	items, err := json.Marshal(manifest.Items)
	if err != nil {
		return manifest, Event{}, err
	}
	tx, err := s.db.Begin()
	if err != nil {
		return manifest, Event{}, err
	}
	defer tx.Rollback()
	var actorID string
	if err := tx.QueryRow(`SELECT actor_id FROM messages WHERE id = ? AND conversation_id = ?`, manifest.MessageID, manifest.ConversationID).Scan(&actorID); err != nil {
		return manifest, Event{}, err
	}
	if _, err := tx.Exec(`INSERT INTO context_manifests(id, conversation_id, message_id, turn_id, created_at, budget_bytes, truncated_count, items_json) VALUES (?, ?, ?, ?, ?, ?, ?, ?)`, manifest.ID, manifest.ConversationID, manifest.MessageID, manifest.TurnID, manifest.CreatedAt, manifest.BudgetBytes, manifest.TruncatedCount, string(items)); err != nil {
		return manifest, Event{}, err
	}
	event, err := appendEventTx(tx, "context.manifest.created", manifest.ConversationID, "", actorID, manifest)
	if err != nil {
		return manifest, Event{}, err
	}
	if err := tx.Commit(); err != nil {
		return manifest, Event{}, err
	}
	s.emitEvent(event)
	return manifest, event, nil
}

func (s *Store) ListContextManifests(conversationID, actorID string) ([]ContextManifest, error) {
	if err := s.requireMembership(conversationID, actorID); err != nil {
		return nil, err
	}
	rows, err := s.db.Query(`SELECT id, conversation_id, message_id, turn_id, created_at, budget_bytes, truncated_count, items_json FROM context_manifests WHERE conversation_id = ? ORDER BY created_at, id`, conversationID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var result []ContextManifest
	for rows.Next() {
		manifest, err := scanContextManifest(rows)
		if err != nil {
			return nil, err
		}
		result = append(result, manifest)
	}
	return result, rows.Err()
}

func (s *Store) GetContextManifest(id, actorID string) (ContextManifest, error) {
	manifest, err := scanContextManifest(s.db.QueryRow(`SELECT id, conversation_id, message_id, turn_id, created_at, budget_bytes, truncated_count, items_json FROM context_manifests WHERE id = ?`, id))
	if err != nil {
		return ContextManifest{}, err
	}
	if err := s.requireMembership(manifest.ConversationID, actorID); err != nil {
		return ContextManifest{}, err
	}
	return manifest, nil
}

func scanContextManifest(scanner interface{ Scan(...any) error }) (ContextManifest, error) {
	var manifest ContextManifest
	var itemsJSON string
	if err := scanner.Scan(&manifest.ID, &manifest.ConversationID, &manifest.MessageID, &manifest.TurnID, &manifest.CreatedAt, &manifest.BudgetBytes, &manifest.TruncatedCount, &itemsJSON); err != nil {
		return ContextManifest{}, err
	}
	if itemsJSON != "" {
		if err := json.Unmarshal([]byte(itemsJSON), &manifest.Items); err != nil {
			return ContextManifest{}, fmt.Errorf("decode context manifest: %w", err)
		}
	}
	return manifest, nil
}
