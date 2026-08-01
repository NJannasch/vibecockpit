package collaboration

import (
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
)

const contextManifestBudget = 24 * 1024
const maxContextRefs = 32
const maxContextFieldBytes = 4096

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

type ContextBacklink struct {
	ID             string `json:"id"`
	Kind           string `json:"kind"`
	EntityID       string `json:"entityId"`
	Label          string `json:"label"`
	ConversationID string `json:"conversationId"`
	ThreadID       string `json:"threadId,omitempty"`
	MessageID      string `json:"messageId"`
	TurnID         string `json:"turnId,omitempty"`
	Route          string `json:"route,omitempty"`
	CreatedAt      string `json:"createdAt"`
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

// NormalizeContextRefs bounds and redacts client-provided display metadata
// before it is persisted or passed to a provider. A reference is a pointer,
// not an authorization grant; resolution remains a server-side concern.
func NormalizeContextRefs(refs []ContextRef) ([]ContextRef, error) {
	if len(refs) > maxContextRefs {
		return nil, fmt.Errorf("at most %d context references may be attached", maxContextRefs)
	}
	result := make([]ContextRef, 0, len(refs))
	for _, input := range refs {
		ref := input
		ref.Kind = strings.ToLower(strings.TrimSpace(strings.ReplaceAll(ref.Kind, "\x00", "")))
		if ref.Kind == "" {
			ref.Kind = "context"
		}
		ref.EntityID = strings.TrimSpace(strings.ReplaceAll(ref.EntityID, "\x00", ""))
		ref.Label = strings.TrimSpace(strings.ReplaceAll(ref.Label, "\x00", ""))
		if ref.Label == "" {
			ref.Label = ref.EntityID
		}
		if ref.Label == "" {
			return nil, errors.New("context references require a label or entity id")
		}
		if len(ref.Kind) > 80 || len(ref.EntityID) > 512 || len(ref.Label) > 180 || len(ref.Route) > 512 {
			return nil, errors.New("context reference metadata is too long")
		}
		if ref.Route != "" {
			if !strings.HasPrefix(ref.Route, "/") || strings.HasPrefix(ref.Route, "//") || strings.ContainsAny(ref.Route, "\r\n") {
				return nil, errors.New("context reference routes must point to a local cockpit path")
			}
		}
		ref.Route = strings.TrimSpace(strings.ReplaceAll(ref.Route, "\x00", ""))
		ref.Snapshot, _ = sanitizeContextSnapshot(ref.Snapshot)
		// Resolution metadata is server-owned; client-supplied values must never
		// grant access or make an unverified reference look authoritative.
		ref.Source, ref.Availability, ref.Reason = "", "", ""
		ref.Sensitive, ref.Resolved, ref.Authorized = false, false, false
		if len(ref.Snapshot) > maxContextFieldBytes {
			ref.Snapshot = ref.Snapshot[:maxContextFieldBytes] + "..."
		}
		result = append(result, ref)
	}
	return result, nil
}

// ContextRequiresSensitiveApproval identifies references whose use should be
// covered by the explicit sensitive-read preflight capability.
func ContextRequiresSensitiveApproval(refs []ContextRef) bool {
	for _, ref := range refs {
		kind := strings.ToLower(ref.Kind)
		label := strings.ToLower(ref.Label)
		if ref.Sensitive || kind == "sensitive_resource" || kind == "sensitive-read" || strings.Contains(kind, "secret") || strings.Contains(label, "credential") || strings.Contains(label, "secret") || strings.Contains(label, "sensitive") {
			return true
		}
	}
	return false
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
		authorized := true
		if ref.Resolved {
			authorized = ref.Authorized
		}
		source := ref.Source
		if source == "" {
			source = "explicit"
		}
		reason := ref.Reason
		if !authorized && reason == "" {
			reason = "reference is no longer available or authorized"
		}
		add(ContextManifestItem{Kind: kind, EntityID: ref.EntityID, Label: label, Route: ref.Route, Source: source, Snapshot: ref.Snapshot, Authorized: authorized, Sensitive: sensitive || ref.Sensitive, Reason: reason, Truncated: false})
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
	var actorID, threadID string
	if err := tx.QueryRow(`SELECT actor_id, thread_id FROM messages WHERE id = ? AND conversation_id = ?`, manifest.MessageID, manifest.ConversationID).Scan(&actorID, &threadID); err != nil {
		return manifest, Event{}, err
	}
	if _, err := tx.Exec(`INSERT INTO context_manifests(id, conversation_id, message_id, turn_id, created_at, budget_bytes, truncated_count, items_json) VALUES (?, ?, ?, ?, ?, ?, ?, ?)`, manifest.ID, manifest.ConversationID, manifest.MessageID, manifest.TurnID, manifest.CreatedAt, manifest.BudgetBytes, manifest.TruncatedCount, string(items)); err != nil {
		return manifest, Event{}, err
	}
	for _, item := range manifest.Items {
		if item.EntityID == "" || item.Kind == "message" || item.Kind == "scope" || !item.Authorized {
			continue
		}
		backlink := ContextBacklink{ID: newID("backlink"), Kind: item.Kind, EntityID: item.EntityID, Label: item.Label, ConversationID: manifest.ConversationID, ThreadID: threadID, MessageID: manifest.MessageID, TurnID: manifest.TurnID, Route: item.Route, CreatedAt: manifest.CreatedAt}
		if _, err := tx.Exec(`INSERT OR IGNORE INTO context_backlinks(id, kind, entity_id, label, conversation_id, thread_id, message_id, turn_id, route, created_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, backlink.ID, backlink.Kind, backlink.EntityID, backlink.Label, backlink.ConversationID, backlink.ThreadID, backlink.MessageID, backlink.TurnID, backlink.Route, backlink.CreatedAt); err != nil {
			return manifest, Event{}, err
		}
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

func (s *Store) ListContextBacklinks(kind, entityID, actorID string, limit int) ([]ContextBacklink, error) {
	if strings.TrimSpace(kind) == "" || strings.TrimSpace(entityID) == "" {
		return nil, errors.New("backlink kind and entity id are required")
	}
	if limit <= 0 || limit > 100 {
		limit = 50
	}
	rows, err := s.db.Query(`SELECT b.id, b.kind, b.entity_id, b.label, b.conversation_id, b.thread_id, b.message_id, b.turn_id, b.route, b.created_at FROM context_backlinks b JOIN memberships m ON m.conversation_id = b.conversation_id AND m.actor_id = ? WHERE b.kind = ? AND b.entity_id = ? ORDER BY b.created_at DESC, b.id DESC LIMIT ?`, actorID, strings.ToLower(strings.TrimSpace(kind)), strings.TrimSpace(entityID), limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := make([]ContextBacklink, 0)
	for rows.Next() {
		var backlink ContextBacklink
		if err := rows.Scan(&backlink.ID, &backlink.Kind, &backlink.EntityID, &backlink.Label, &backlink.ConversationID, &backlink.ThreadID, &backlink.MessageID, &backlink.TurnID, &backlink.Route, &backlink.CreatedAt); err != nil {
			return nil, err
		}
		result = append(result, backlink)
	}
	return result, rows.Err()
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
