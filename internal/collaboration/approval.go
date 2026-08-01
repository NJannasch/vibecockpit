package collaboration

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"
)

const (
	ApprovalPending  = "pending"
	ApprovalApproved = "approved"
	ApprovalDenied   = "denied"
	ApprovalExpired  = "expired"
)

const (
	ApprovalScopeOnce         = "once"
	ApprovalScopeConversation = "conversation"
)

func NormalizeApprovalScope(value string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "", ApprovalScopeOnce, "turn":
		return ApprovalScopeOnce, nil
	case ApprovalScopeConversation:
		return ApprovalScopeConversation, nil
	default:
		return "", fmt.Errorf("unknown approval scope %q", value)
	}
}

var approvalCapabilityNames = map[string]struct{}{
	"destructive": {}, "github": {}, "network": {},
	"sensitive-read": {}, "terminal": {}, "write": {},
}

// NormalizeApprovalCapabilities keeps policy labels bounded and stable so
// clients can render and audit them without trusting arbitrary input.
func NormalizeApprovalCapabilities(values []string) ([]string, error) {
	seen := make(map[string]struct{}, len(values))
	result := make([]string, 0, len(values))
	for _, value := range values {
		value = strings.TrimSpace(strings.ToLower(value))
		if value == "" {
			continue
		}
		if _, ok := approvalCapabilityNames[value]; !ok {
			return nil, fmt.Errorf("unknown approval capability %q", value)
		}
		if _, ok := seen[value]; ok {
			continue
		}
		seen[value] = struct{}{}
		result = append(result, value)
	}
	sort.Strings(result)
	return result, nil
}

// ApprovalActionKey is a stable, non-sensitive identity for the execution
// request a human approved. It prevents a conversation-scoped grant from being
// reused for a different provider, target set, session, or context selection.
func ApprovalActionKey(tool, model string, mcpServers, tools []string, sessionID string, context []ContextRef) string {
	values := struct {
		Tool       string   `json:"tool"`
		Model      string   `json:"model"`
		MCPServers []string `json:"mcpServers"`
		Tools      []string `json:"tools"`
		SessionID  string   `json:"sessionId"`
		Context    []string `json:"context"`
	}{
		Tool: strings.ToLower(strings.TrimSpace(tool)), Model: strings.TrimSpace(model),
		MCPServers: normalizeApprovalActionList(mcpServers), Tools: normalizeApprovalActionList(tools),
		SessionID: strings.TrimSpace(sessionID), Context: approvalContextKeys(context),
	}
	payload, _ := json.Marshal(values)
	sum := sha256.Sum256(payload)
	return hex.EncodeToString(sum[:])
}

func normalizeApprovalActionList(values []string) []string {
	seen := make(map[string]struct{}, len(values))
	result := make([]string, 0, len(values))
	for _, value := range values {
		value = strings.ToLower(strings.TrimSpace(value))
		if value == "" {
			continue
		}
		if _, ok := seen[value]; ok {
			continue
		}
		seen[value] = struct{}{}
		result = append(result, value)
	}
	sort.Strings(result)
	return result
}

func approvalContextKeys(context []ContextRef) []string {
	result := make([]string, 0, len(context))
	for _, ref := range context {
		kind := strings.ToLower(strings.TrimSpace(ref.Kind))
		id := strings.TrimSpace(ref.EntityID)
		if kind == "" && id == "" {
			continue
		}
		result = append(result, kind+":"+id)
	}
	sort.Strings(result)
	return result
}

func (s *Store) GetMessage(messageID, actorID string) (Message, error) {
	var message Message
	if err := s.db.QueryRow(`SELECT id, conversation_id, thread_id, reply_to_id, actor_id, actor_kind, content, status, agent_turn_id, created_at, edited_at, deleted_at, external_source, external_conversation_id, external_message_id FROM messages WHERE id = ?`, messageID).Scan(&message.ID, &message.ConversationID, &message.ThreadID, &message.ReplyToID, &message.ActorID, &message.ActorKind, &message.Content, &message.Status, &message.AgentTurnID, &message.CreatedAt, &message.EditedAt, &message.DeletedAt, &message.ExternalSource, &message.ExternalConversationID, &message.ExternalMessageID); err != nil {
		return Message{}, err
	}
	if err := s.requireMembership(message.ConversationID, actorID); err != nil {
		return Message{}, err
	}
	var err error
	message.Context, err = s.loadContext(message.ID)
	if err != nil {
		return Message{}, err
	}
	message.Reactions, err = s.loadReactions(message.ID)
	if err != nil {
		return Message{}, err
	}
	message.Attachments, err = s.loadAttachments(message.ID)
	if err != nil {
		return Message{}, err
	}
	return message, nil
}

// FindMessageByExternal returns the first durable message for an external producer ID,
// scoped to conversations visible to actorID. It lets asynchronous producers
// recover their thread root after a server restart.
func (s *Store) FindMessageByExternal(source, externalID, actorID string) (Message, error) {
	var messageID string
	err := s.db.QueryRow(`SELECT m.id FROM messages m JOIN memberships mem ON mem.conversation_id = m.conversation_id AND mem.actor_id = ? WHERE m.external_source = ? AND m.external_message_id = ? ORDER BY m.created_at, m.id LIMIT 1`, actorID, source, externalID).Scan(&messageID)
	if err != nil {
		return Message{}, err
	}
	return s.GetMessage(messageID, actorID)
}

func (s *Store) CreateApproval(approval Approval) (Approval, Event, error) {
	if approval.ConversationID == "" || approval.MessageID == "" || approval.RequestedBy == "" {
		return approval, Event{}, errors.New("conversation, message, and requester are required")
	}
	caps, err := NormalizeApprovalCapabilities(approval.Capabilities)
	if err != nil {
		return approval, Event{}, err
	}
	if len(caps) == 0 {
		return approval, Event{}, errors.New("at least one approval capability is required")
	}
	approval.Capabilities = caps
	if approval.ID == "" {
		approval.ID = newID("approval")
	}
	if approval.State == "" {
		approval.State = ApprovalPending
	}
	if approval.State != ApprovalPending {
		return approval, Event{}, errors.New("new approvals must be pending")
	}
	approval.Scope, err = NormalizeApprovalScope(approval.Scope)
	if err != nil {
		return approval, Event{}, err
	}
	if approval.CreatedAt == "" {
		approval.CreatedAt = now()
	}
	if approval.ExpiresAt == "" {
		approval.ExpiresAt = time.Now().UTC().Add(24 * time.Hour).Format(time.RFC3339Nano)
	}
	capabilities, err := json.Marshal(approval.Capabilities)
	if err != nil {
		return approval, Event{}, err
	}
	servers, err := json.Marshal(approval.MCPServers)
	if err != nil {
		return approval, Event{}, err
	}
	tools, err := json.Marshal(approval.Tools)
	if err != nil {
		return approval, Event{}, err
	}
	tx, err := s.db.Begin()
	if err != nil {
		return approval, Event{}, err
	}
	defer tx.Rollback()
	var messageConversation string
	if err := tx.QueryRow(`SELECT conversation_id FROM messages WHERE id = ?`, approval.MessageID).Scan(&messageConversation); err != nil {
		return approval, Event{}, err
	}
	if messageConversation != approval.ConversationID {
		return approval, Event{}, errors.New("approval message is not in the conversation")
	}
	var allowed int
	if err := tx.QueryRow(`SELECT COUNT(*) FROM memberships WHERE conversation_id = ? AND actor_id = ?`, approval.ConversationID, approval.RequestedBy).Scan(&allowed); err != nil || allowed == 0 {
		return approval, Event{}, errors.New("conversation access denied")
	}
	if _, err := tx.Exec(`INSERT INTO approvals(id, conversation_id, thread_id, message_id, requested_by, capabilities_json, reason, state, scope, tool, model, mcp_servers_json, tools_json, action_key, created_at, expires_at, decided_at, decided_by, resume_state, resume_turn_id, resumed_at, resume_error) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, approval.ID, approval.ConversationID, approval.ThreadID, approval.MessageID, approval.RequestedBy, string(capabilities), approval.Reason, approval.State, approval.Scope, approval.Tool, approval.Model, string(servers), string(tools), approval.ActionKey, approval.CreatedAt, approval.ExpiresAt, approval.DecidedAt, approval.DecidedBy, approval.ResumeState, approval.ResumeTurnID, approval.ResumedAt, approval.ResumeError); err != nil {
		return approval, Event{}, err
	}
	event, err := appendEventTx(tx, "approval.created", approval.ConversationID, approval.ThreadID, approval.RequestedBy, approval)
	if err != nil {
		return approval, Event{}, err
	}
	if err := tx.Commit(); err != nil {
		return approval, Event{}, err
	}
	s.emitEvent(event)
	return approval, event, nil
}

func (s *Store) GetApproval(id, actorID string) (Approval, error) {
	var approval Approval
	if err := scanApproval(s.db.QueryRow(`SELECT id, conversation_id, thread_id, message_id, requested_by, capabilities_json, reason, state, scope, tool, model, mcp_servers_json, tools_json, action_key, created_at, expires_at, decided_at, decided_by, resume_state, resume_turn_id, resumed_at, resume_error FROM approvals WHERE id = ?`, id), &approval); err != nil {
		return Approval{}, err
	}
	if err := s.requireMembership(approval.ConversationID, actorID); err != nil {
		return Approval{}, err
	}
	return approval, nil
}

func (s *Store) ListApprovals(conversationID, actorID string) ([]Approval, error) {
	if err := s.requireMembership(conversationID, actorID); err != nil {
		return nil, err
	}
	rows, err := s.db.Query(`SELECT id, conversation_id, thread_id, message_id, requested_by, capabilities_json, reason, state, scope, tool, model, mcp_servers_json, tools_json, action_key, created_at, expires_at, decided_at, decided_by, resume_state, resume_turn_id, resumed_at, resume_error FROM approvals WHERE conversation_id = ? ORDER BY created_at, id`, conversationID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var result []Approval
	for rows.Next() {
		var approval Approval
		if err := scanApproval(rows, &approval); err != nil {
			return nil, err
		}
		result = append(result, approval)
	}
	return result, rows.Err()
}

func (s *Store) DecideApproval(id, actorID, decision string, scopes ...string) (Approval, Event, error) {
	decision = strings.ToLower(strings.TrimSpace(decision))
	if decision != ApprovalApproved && decision != ApprovalDenied {
		return Approval{}, Event{}, errors.New("decision must be approved or denied")
	}
	tx, err := s.db.Begin()
	if err != nil {
		return Approval{}, Event{}, err
	}
	defer tx.Rollback()
	var approval Approval
	if err := scanApproval(tx.QueryRow(`SELECT id, conversation_id, thread_id, message_id, requested_by, capabilities_json, reason, state, scope, tool, model, mcp_servers_json, tools_json, action_key, created_at, expires_at, decided_at, decided_by, resume_state, resume_turn_id, resumed_at, resume_error FROM approvals WHERE id = ?`, id), &approval); err != nil {
		return Approval{}, Event{}, err
	}
	var allowed int
	if err := tx.QueryRow(`SELECT COUNT(*) FROM memberships WHERE conversation_id = ? AND actor_id = ?`, approval.ConversationID, actorID).Scan(&allowed); err != nil || allowed == 0 {
		return Approval{}, Event{}, errors.New("conversation access denied")
	}
	if approval.State != ApprovalPending {
		return approval, Event{}, fmt.Errorf("approval is already %s", approval.State)
	}
	if approval.ExpiresAt != "" {
		if expires, parseErr := time.Parse(time.RFC3339Nano, approval.ExpiresAt); parseErr == nil && time.Now().UTC().After(expires) {
			approval.State, approval.DecidedAt, approval.DecidedBy = ApprovalExpired, now(), "system"
			if _, err := tx.Exec(`UPDATE approvals SET state = ?, decided_at = ?, decided_by = ? WHERE id = ? AND state = ?`, approval.State, approval.DecidedAt, approval.DecidedBy, id, ApprovalPending); err != nil {
				return Approval{}, Event{}, err
			}
			event, err := appendEventTx(tx, "approval.expired", approval.ConversationID, approval.ThreadID, approval.DecidedBy, approval)
			if err != nil {
				return Approval{}, Event{}, err
			}
			if err := tx.Commit(); err != nil {
				return Approval{}, Event{}, err
			}
			s.emitEvent(event)
			return approval, event, errors.New("approval expired")
		}
	}
	if len(scopes) > 0 && strings.TrimSpace(scopes[0]) != "" {
		approval.Scope, err = NormalizeApprovalScope(scopes[0])
		if err != nil {
			return Approval{}, Event{}, err
		}
	}
	approval.State, approval.DecidedAt, approval.DecidedBy = decision, now(), actorID
	if _, err := tx.Exec(`UPDATE approvals SET state = ?, scope = ?, decided_at = ?, decided_by = ? WHERE id = ? AND state = ?`, approval.State, approval.Scope, approval.DecidedAt, approval.DecidedBy, id, ApprovalPending); err != nil {
		return Approval{}, Event{}, err
	}
	if _, err := tx.Exec(`UPDATE messages SET status = ? WHERE id = ?`, approval.State, approval.MessageID); err != nil {
		return Approval{}, Event{}, err
	}
	event, err := appendEventTx(tx, "approval.decided", approval.ConversationID, approval.ThreadID, actorID, approval)
	if err != nil {
		return Approval{}, Event{}, err
	}
	var grantEvent Event
	if decision == ApprovalApproved && approval.Scope == ApprovalScopeConversation {
		grantID := newID("grant")
		capabilities, marshalErr := json.Marshal(approval.Capabilities)
		if marshalErr != nil {
			return Approval{}, Event{}, marshalErr
		}
		if _, err := tx.Exec(`INSERT INTO approval_grants(id, conversation_id, approval_id, capabilities_json, scope, created_by, created_at, expires_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?)`, grantID, approval.ConversationID, approval.ID, string(capabilities), approval.Scope, actorID, approval.DecidedAt, approval.ExpiresAt); err != nil {
			return Approval{}, Event{}, err
		}
		grantEvent, err = appendEventTx(tx, "approval.grant.created", approval.ConversationID, approval.ThreadID, actorID, ApprovalGrant{ID: grantID, ConversationID: approval.ConversationID, ApprovalID: approval.ID, Capabilities: approval.Capabilities, Scope: approval.Scope, CreatedBy: actorID, CreatedAt: approval.DecidedAt, ExpiresAt: approval.ExpiresAt, ActionKey: approval.ActionKey})
		if err != nil {
			return Approval{}, Event{}, err
		}
	}
	if err := tx.Commit(); err != nil {
		return Approval{}, Event{}, err
	}
	s.emitEvent(event)
	if grantEvent.ID != "" {
		s.emitEvent(grantEvent)
	}
	return approval, event, nil
}

func (s *Store) ListApprovalGrants(conversationID, actorID string) ([]ApprovalGrant, error) {
	if err := s.requireMembership(conversationID, actorID); err != nil {
		return nil, err
	}
	rows, err := s.db.Query(`SELECT g.id, g.conversation_id, g.approval_id, g.capabilities_json, g.scope, g.created_by, g.created_at, g.expires_at, COALESCE(a.action_key, '') FROM approval_grants g LEFT JOIN approvals a ON a.id = g.approval_id WHERE g.conversation_id = ? ORDER BY g.created_at, g.id`, conversationID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var result []ApprovalGrant
	nowTime := time.Now().UTC()
	for rows.Next() {
		var grant ApprovalGrant
		var capabilitiesJSON string
		if err := rows.Scan(&grant.ID, &grant.ConversationID, &grant.ApprovalID, &capabilitiesJSON, &grant.Scope, &grant.CreatedBy, &grant.CreatedAt, &grant.ExpiresAt, &grant.ActionKey); err != nil {
			return nil, err
		}
		if err := json.Unmarshal([]byte(capabilitiesJSON), &grant.Capabilities); err != nil {
			return nil, err
		}
		if expires, parseErr := time.Parse(time.RFC3339Nano, grant.ExpiresAt); parseErr == nil && nowTime.After(expires) {
			continue
		}
		result = append(result, grant)
	}
	return result, rows.Err()
}

func (s *Store) RevokeApprovalGrant(id, actorID string) (Event, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return Event{}, err
	}
	defer tx.Rollback()
	var conversationID, approvalID string
	if err := tx.QueryRow(`SELECT conversation_id, approval_id FROM approval_grants WHERE id = ?`, id).Scan(&conversationID, &approvalID); err != nil {
		return Event{}, err
	}
	var allowed int
	if err := tx.QueryRow(`SELECT COUNT(*) FROM memberships WHERE conversation_id = ? AND actor_id = ?`, conversationID, actorID).Scan(&allowed); err != nil || allowed == 0 {
		return Event{}, errors.New("conversation access denied")
	}
	if _, err := tx.Exec(`DELETE FROM approval_grants WHERE id = ?`, id); err != nil {
		return Event{}, err
	}
	event, err := appendEventTx(tx, "approval.grant.revoked", conversationID, "", actorID, map[string]string{"grantId": id, "approvalId": approvalID})
	if err != nil {
		return Event{}, err
	}
	if err := tx.Commit(); err != nil {
		return Event{}, err
	}
	s.emitEvent(event)
	return event, nil
}

func (s *Store) ActiveApprovalCapabilities(conversationID, actorID string, capabilities []string, actionKeys ...string) ([]string, error) {
	grants, err := s.ListApprovalGrants(conversationID, actorID)
	if err != nil {
		return nil, err
	}
	wanted := make(map[string]struct{}, len(capabilities))
	for _, capability := range capabilities {
		wanted[capability] = struct{}{}
	}
	requestedActionKey := ""
	if len(actionKeys) > 0 {
		requestedActionKey = strings.TrimSpace(actionKeys[0])
	}
	seen := make(map[string]struct{})
	for _, grant := range grants {
		if grant.ActionKey != requestedActionKey {
			continue
		}
		for _, capability := range grant.Capabilities {
			if _, ok := wanted[capability]; ok {
				seen[capability] = struct{}{}
			}
		}
	}
	result := make([]string, 0, len(seen))
	for capability := range seen {
		result = append(result, capability)
	}
	sort.Strings(result)
	return result, nil
}

const (
	ApprovalResumeStarting = "starting"
	ApprovalResumeResumed  = "resumed"
	ApprovalResumeFailed   = "failed"
)

// ClaimApprovalResume makes the post-approval handoff idempotent. Only one
// request can transition an approved approval into starting; retries observe
// the existing state instead of launching another agent turn.
func (s *Store) ClaimApprovalResume(id, actorID string) (Approval, Event, bool, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return Approval{}, Event{}, false, err
	}
	defer tx.Rollback()
	var approval Approval
	if err := scanApproval(tx.QueryRow(`SELECT id, conversation_id, thread_id, message_id, requested_by, capabilities_json, reason, state, scope, tool, model, mcp_servers_json, tools_json, action_key, created_at, expires_at, decided_at, decided_by, resume_state, resume_turn_id, resumed_at, resume_error FROM approvals WHERE id = ?`, id), &approval); err != nil {
		return Approval{}, Event{}, false, err
	}
	var allowed int
	if err := tx.QueryRow(`SELECT COUNT(*) FROM memberships WHERE conversation_id = ? AND actor_id = ?`, approval.ConversationID, actorID).Scan(&allowed); err != nil || allowed == 0 {
		return Approval{}, Event{}, false, errors.New("conversation access denied")
	}
	if approval.State != ApprovalApproved {
		return approval, Event{}, false, fmt.Errorf("approval is %s", approval.State)
	}
	if approval.ResumeState == ApprovalResumeStarting || approval.ResumeState == ApprovalResumeResumed {
		return approval, Event{}, false, nil
	}
	approval.ResumeState, approval.ResumeError = ApprovalResumeStarting, ""
	if _, err := tx.Exec(`UPDATE approvals SET resume_state = ?, resume_error = ? WHERE id = ? AND state = ? AND resume_state IN (?, ?)`, approval.ResumeState, approval.ResumeError, id, ApprovalApproved, "", ApprovalResumeFailed); err != nil {
		return Approval{}, Event{}, false, err
	}
	event, err := appendEventTx(tx, "approval.resume_started", approval.ConversationID, approval.ThreadID, actorID, approval)
	if err != nil {
		return Approval{}, Event{}, false, err
	}
	if err := tx.Commit(); err != nil {
		return Approval{}, Event{}, false, err
	}
	s.emitEvent(event)
	return approval, event, true, nil
}

func (s *Store) MarkApprovalResumed(id, actorID, turnID string) (Approval, Event, error) {
	turnID = strings.TrimSpace(turnID)
	if turnID == "" {
		return Approval{}, Event{}, errors.New("turn id is required")
	}
	tx, err := s.db.Begin()
	if err != nil {
		return Approval{}, Event{}, err
	}
	defer tx.Rollback()
	var approval Approval
	if err := scanApproval(tx.QueryRow(`SELECT id, conversation_id, thread_id, message_id, requested_by, capabilities_json, reason, state, scope, tool, model, mcp_servers_json, tools_json, action_key, created_at, expires_at, decided_at, decided_by, resume_state, resume_turn_id, resumed_at, resume_error FROM approvals WHERE id = ?`, id), &approval); err != nil {
		return Approval{}, Event{}, err
	}
	var allowed int
	if err := tx.QueryRow(`SELECT COUNT(*) FROM memberships WHERE conversation_id = ? AND actor_id = ?`, approval.ConversationID, actorID).Scan(&allowed); err != nil || allowed == 0 {
		return Approval{}, Event{}, errors.New("conversation access denied")
	}
	if approval.State != ApprovalApproved {
		return Approval{}, Event{}, fmt.Errorf("approval is %s", approval.State)
	}
	if approval.ResumeState == ApprovalResumeResumed {
		return approval, Event{}, nil
	}
	approval.ResumeState, approval.ResumeTurnID, approval.ResumedAt, approval.ResumeError = ApprovalResumeResumed, turnID, now(), ""
	if _, err := tx.Exec(`UPDATE approvals SET resume_state = ?, resume_turn_id = ?, resumed_at = ?, resume_error = ? WHERE id = ? AND state = ?`, approval.ResumeState, approval.ResumeTurnID, approval.ResumedAt, approval.ResumeError, id, ApprovalApproved); err != nil {
		return Approval{}, Event{}, err
	}
	event, err := appendEventTx(tx, "approval.resumed", approval.ConversationID, approval.ThreadID, actorID, approval)
	if err != nil {
		return Approval{}, Event{}, err
	}
	if err := tx.Commit(); err != nil {
		return Approval{}, Event{}, err
	}
	s.emitEvent(event)
	return approval, event, nil
}

func (s *Store) MarkApprovalResumeFailed(id, actorID, resumeError string) (Approval, Event, error) {
	resumeError = strings.TrimSpace(resumeError)
	if len(resumeError) > 1000 {
		resumeError = resumeError[:1000] + "..."
	}
	tx, err := s.db.Begin()
	if err != nil {
		return Approval{}, Event{}, err
	}
	defer tx.Rollback()
	var approval Approval
	if err := scanApproval(tx.QueryRow(`SELECT id, conversation_id, thread_id, message_id, requested_by, capabilities_json, reason, state, scope, tool, model, mcp_servers_json, tools_json, action_key, created_at, expires_at, decided_at, decided_by, resume_state, resume_turn_id, resumed_at, resume_error FROM approvals WHERE id = ?`, id), &approval); err != nil {
		return Approval{}, Event{}, err
	}
	var allowed int
	if err := tx.QueryRow(`SELECT COUNT(*) FROM memberships WHERE conversation_id = ? AND actor_id = ?`, approval.ConversationID, actorID).Scan(&allowed); err != nil || allowed == 0 {
		return Approval{}, Event{}, errors.New("conversation access denied")
	}
	if approval.ResumeState != ApprovalResumeStarting {
		return approval, Event{}, nil
	}
	approval.ResumeState, approval.ResumeError = ApprovalResumeFailed, resumeError
	if _, err := tx.Exec(`UPDATE approvals SET resume_state = ?, resume_error = ? WHERE id = ? AND state = ? AND resume_state = ?`, approval.ResumeState, approval.ResumeError, id, ApprovalApproved, ApprovalResumeStarting); err != nil {
		return Approval{}, Event{}, err
	}
	event, err := appendEventTx(tx, "approval.resume_failed", approval.ConversationID, approval.ThreadID, actorID, approval)
	if err != nil {
		return Approval{}, Event{}, err
	}
	if err := tx.Commit(); err != nil {
		return Approval{}, Event{}, err
	}
	s.emitEvent(event)
	return approval, event, nil
}

// RecoverApprovalResumes makes a process crash visible and retryable.
func (s *Store) RecoverApprovalResumes() (int, error) {
	result, err := s.db.Exec(`UPDATE approvals SET resume_state = ?, resume_error = ? WHERE state = ? AND resume_state = ?`, ApprovalResumeFailed, "server restarted before approval resume completed", ApprovalApproved, ApprovalResumeStarting)
	if err != nil {
		return 0, err
	}
	n, _ := result.RowsAffected()
	return int(n), nil
}

func scanApproval(scanner interface{ Scan(...any) error }, approval *Approval) error {
	var capabilitiesJSON, serversJSON, toolsJSON string
	if err := scanner.Scan(&approval.ID, &approval.ConversationID, &approval.ThreadID, &approval.MessageID, &approval.RequestedBy, &capabilitiesJSON, &approval.Reason, &approval.State, &approval.Scope, &approval.Tool, &approval.Model, &serversJSON, &toolsJSON, &approval.ActionKey, &approval.CreatedAt, &approval.ExpiresAt, &approval.DecidedAt, &approval.DecidedBy, &approval.ResumeState, &approval.ResumeTurnID, &approval.ResumedAt, &approval.ResumeError); err != nil {
		return err
	}
	if err := json.Unmarshal([]byte(capabilitiesJSON), &approval.Capabilities); err != nil {
		return err
	}
	if serversJSON != "" {
		if err := json.Unmarshal([]byte(serversJSON), &approval.MCPServers); err != nil {
			return err
		}
	}
	if toolsJSON != "" {
		if err := json.Unmarshal([]byte(toolsJSON), &approval.Tools); err != nil {
			return err
		}
	}
	return nil
}
