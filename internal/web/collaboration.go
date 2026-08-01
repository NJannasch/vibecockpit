package web

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"vibecockpit/internal/board"
	"vibecockpit/internal/chat"
	"vibecockpit/internal/collaboration"
	"vibecockpit/internal/harness"
	"vibecockpit/internal/runner"
	"vibecockpit/internal/sanitize"
	"vibecockpit/internal/scheduler"
)

const localActorID = "local-user"

type collaborationConversationResponse struct {
	Conversation   collaboration.Conversation      `json:"conversation"`
	Members        []collaboration.Membership      `json:"members"`
	Messages       []collaboration.Message         `json:"messages"`
	Turns          []collaboration.Turn            `json:"turns"`
	Threads        []collaboration.Thread          `json:"threads"`
	Approvals      []collaboration.Approval        `json:"approvals"`
	ApprovalGrants []collaboration.ApprovalGrant   `json:"approvalGrants"`
	Manifests      []collaboration.ContextManifest `json:"contextManifests"`
	Artifacts      []collaboration.Artifact        `json:"artifacts"`
}

func contextRefsForAgent(refs []collaboration.ContextRef) []chat.ContextRef {
	result := make([]chat.ContextRef, 0, len(refs))
	for _, ref := range refs {
		if ref.Resolved && !ref.Authorized {
			continue
		}
		result = append(result, chat.ContextRef{Kind: ref.Kind, ID: ref.EntityID, Label: ref.Label, Route: ref.Route, Snapshot: ref.Snapshot})
	}
	return result
}

func (s *server) collaborationReady(w http.ResponseWriter) bool {
	if s.collab == nil {
		jsonError(w, "collaboration store is unavailable", http.StatusServiceUnavailable)
		return false
	}
	return true
}

func (s *server) handleCollaborationProfiles(w http.ResponseWriter, _ *http.Request) {
	if !s.collaborationReady(w) {
		return
	}
	profiles, err := s.collab.ListAgentProfiles()
	if err != nil {
		jsonError(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(profiles)
}

func (s *server) handleCollaborationConversations(w http.ResponseWriter, _ *http.Request) {
	if !s.collaborationReady(w) {
		return
	}
	conversations, err := s.collab.ListConversations(localActorID)
	if err != nil {
		jsonError(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(conversations)
}

func (s *server) handleDiscoverCollaborationConversations(w http.ResponseWriter, _ *http.Request) {
	if !s.collaborationReady(w) {
		return
	}
	conversations, err := s.collab.ListOpenConversations(localActorID)
	if err != nil {
		jsonError(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(conversations)
}

func (s *server) handleJoinCollaborationConversation(w http.ResponseWriter, r *http.Request) {
	if !s.collaborationReady(w) {
		return
	}
	member, event, err := s.collab.JoinConversation(r.PathValue("id"), localActorID)
	if err != nil {
		status := http.StatusConflict
		if strings.Contains(err.Error(), "no rows") {
			status = http.StatusNotFound
		}
		jsonError(w, err.Error(), status)
		return
	}
	if err := s.syncCollaborationAgentRoster(r.PathValue("id")); err != nil {
		jsonError(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"member": member, "event": event})
}

func (s *server) handleCreateCollaborationConversation(w http.ResponseWriter, r *http.Request) {
	if !s.collaborationReady(w) {
		return
	}
	var req struct {
		ID         string                         `json:"id"`
		Kind       string                         `json:"kind"`
		Visibility string                         `json:"visibility"`
		Name       string                         `json:"name"`
		Topic      string                         `json:"topic"`
		Project    string                         `json:"project"`
		Host       string                         `json:"host"`
		Tool       string                         `json:"tool"`
		Model      string                         `json:"model"`
		MCPServers []string                       `json:"mcpServers"`
		AgentIDs   []string                       `json:"agentIds"`
		Policy     collaboration.CapabilityPolicy `json:"policy"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || strings.TrimSpace(req.Name) == "" {
		jsonError(w, "name is required", http.StatusBadRequest)
		return
	}
	if req.Kind == "" {
		req.Kind = "dm"
	}
	if req.Tool == "" {
		req.Tool = "claude"
	}
	if len(req.AgentIDs) == 0 {
		req.AgentIDs = []string{req.Tool}
	}
	profiles, err := s.collab.ListAgentProfiles()
	if err != nil {
		jsonError(w, err.Error(), http.StatusInternalServerError)
		return
	}
	known := make(map[string]collaboration.AgentProfile, len(profiles))
	for _, profile := range profiles {
		known[profile.ID] = profile
	}
	members := []collaboration.Membership{{ConversationID: req.ID, ActorID: localActorID, Role: "owner"}}
	for _, agentID := range req.AgentIDs {
		profile, ok := known[agentID]
		if !ok {
			jsonError(w, fmt.Sprintf("unknown agent %q", agentID), http.StatusBadRequest)
			return
		}
		members = append(members, collaboration.Membership{ConversationID: req.ID, ActorID: profile.ActorID, Role: "bot"})
	}
	conversation, event, err := s.collab.CreateConversation(collaboration.Conversation{
		ID: req.ID, Kind: req.Kind, Visibility: req.Visibility, Name: strings.TrimSpace(req.Name), Topic: req.Topic,
		Project: req.Project, Host: req.Host,
		Policy: req.Policy,
	}, members)
	if err != nil {
		jsonError(w, err.Error(), http.StatusConflict)
		return
	}
	if _, err := s.chatMgr.CreateChatWithID(conversation.ID, conversation.Name, req.Tool, req.Model, req.Project, req.MCPServers, conversation.Kind, req.AgentIDs); err != nil {
		jsonError(w, err.Error(), http.StatusInternalServerError)
		return
	}
	_ = s.chatMgr.SetAgentWatchers(conversation.ID, conversation.Policy.Watchers)
	_ = s.chatMgr.SetWatcherEvents(conversation.ID, conversation.Policy.WatcherEvents)
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"conversation": conversation, "event": event})
}

func (s *server) syncCollaborationAgentRoster(conversationID string) error {
	if s.collab == nil {
		return errors.New("collaboration store is unavailable")
	}
	conversation, members, err := s.collab.GetConversation(conversationID, localActorID)
	if err != nil {
		return err
	}
	tools := make([]string, 0, len(members))
	for _, member := range members {
		if strings.HasPrefix(member.ActorID, "agent-") {
			tools = append(tools, strings.TrimPrefix(member.ActorID, "agent-"))
		}
	}
	if err := s.chatMgr.SetAgentTools(conversationID, tools); err != nil {
		return err
	}
	if err := s.chatMgr.SetAgentWatchers(conversationID, conversation.Policy.Watchers); err != nil {
		return err
	}
	return s.chatMgr.SetWatcherEvents(conversationID, conversation.Policy.WatcherEvents)
}

func (s *server) handleCreateCollaborationTask(w http.ResponseWriter, r *http.Request) {
	if !s.collaborationReady(w) {
		return
	}
	conversationID := r.PathValue("id")
	messageID := r.PathValue("messageId")
	message, err := s.collab.GetMessage(messageID, localActorID)
	if err != nil || message.ConversationID != conversationID {
		jsonError(w, "thread message not found", http.StatusNotFound)
		return
	}
	var req struct {
		Board       string   `json:"board"`
		Title       string   `json:"title"`
		Priority    string   `json:"priority"`
		Description string   `json:"description"`
		Tool        string   `json:"tool"`
		Model       string   `json:"model"`
		Role        string   `json:"role"`
		Template    string   `json:"template"`
		Acceptance  []string `json:"acceptance"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		jsonError(w, "invalid task request", http.StatusBadRequest)
		return
	}
	req.Board = strings.TrimSpace(req.Board)
	if req.Board == "" {
		jsonError(w, "board is required", http.StatusBadRequest)
		return
	}
	boards, _ := s.discoverBoards()
	b := board.FindBoard(boards, req.Board)
	if b == nil {
		jsonError(w, "board not found", http.StatusNotFound)
		return
	}
	title := strings.TrimSpace(req.Title)
	if title == "" {
		title = strings.TrimSpace(strings.SplitN(message.Content, "\n", 2)[0])
		if len(title) > 120 {
			title = title[:120]
		}
	}
	if title == "" {
		jsonError(w, "title is required", http.StatusBadRequest)
		return
	}
	description := strings.TrimSpace(req.Description)
	if description == "" {
		description = strings.TrimSpace(message.Content)
	}
	description += "\n\nSource thread: /chat?conversation=" + url.QueryEscape(conversationID) + "&thread=" + url.QueryEscape(messageID)
	if len(message.Context) > 0 {
		description += "\n\nContext:"
		for _, ref := range message.Context {
			line := "\n- " + strings.TrimSpace(ref.Label)
			if ref.Snapshot != "" {
				line += ": " + strings.TrimSpace(ref.Snapshot)
			}
			description += line
		}
	}
	threadID := message.ThreadID
	if threadID == "" {
		threadID = messageID
	}
	b.AddTask(title, req.Priority, description)
	task := &b.Tasks[len(b.Tasks)-1]
	task.Tool, task.Model, task.Role, task.Acceptance = req.Tool, req.Model, req.Role, req.Acceptance
	task.CreatedBy = "chat"
	task.ChatConversationID = conversationID
	task.ChatMessageID = messageID
	task.ChatThreadID = threadID
	if req.Template != "" {
		tmpl, templateErr := s.templateByName(req.Template)
		if templateErr != nil {
			jsonError(w, templateErr.Error(), http.StatusBadRequest)
			return
		}
		harness.ApplyTemplate(task, *tmpl)
	}
	if err := b.Save(); err != nil {
		jsonError(w, err.Error(), http.StatusInternalServerError)
		return
	}
	route := "/planner/" + url.PathEscape(b.Name) + "?task=" + url.QueryEscape(task.ID)
	artifact, artifactEvent, artifactErr := s.collab.CreateArtifact(collaboration.Artifact{
		ConversationID: conversationID, MessageID: messageID, ThreadID: threadID,
		Kind: "board_task", Title: task.Title, EntityID: b.Name + ":" + task.ID, Route: route,
		Summary: b.Name + " · " + task.Status + " · " + task.Priority,
	}, localActorID)
	response := map[string]any{"task": task, "artifact": artifact, "artifactEvent": artifactEvent}
	if artifactErr != nil {
		response["artifactError"] = artifactErr.Error()
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusCreated)
	_ = json.NewEncoder(w).Encode(response)
}

func (s *server) handleUpdateCollaborationPolicy(w http.ResponseWriter, r *http.Request) {
	if !s.collaborationReady(w) {
		return
	}
	var req collaboration.CapabilityPolicy
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		jsonError(w, "invalid conversation policy", http.StatusBadRequest)
		return
	}
	policy, event, err := s.collab.UpdateConversationPolicy(r.PathValue("id"), localActorID, req)
	if err != nil {
		status := http.StatusConflict
		if strings.Contains(err.Error(), "access denied") || strings.Contains(err.Error(), "owner or admin") {
			status = http.StatusForbidden
		}
		jsonError(w, err.Error(), status)
		return
	}
	_ = s.chatMgr.SetAgentWatchers(r.PathValue("id"), policy.Watchers)
	_ = s.chatMgr.SetWatcherEvents(r.PathValue("id"), policy.WatcherEvents)
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"policy": policy, "event": event})
}

func (s *server) handleAddCollaborationMember(w http.ResponseWriter, r *http.Request) {
	if !s.collaborationReady(w) {
		return
	}
	var req map[string]string
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		jsonError(w, "invalid member request", http.StatusBadRequest)
		return
	}
	agentID := strings.TrimSpace(strings.TrimPrefix(req["agentId"], "agent-"))
	if agentID == "" {
		jsonError(w, "agentId is required", http.StatusBadRequest)
		return
	}
	profiles, err := s.collab.ListAgentProfiles()
	if err != nil {
		jsonError(w, err.Error(), http.StatusInternalServerError)
		return
	}
	var actorID string
	for _, profile := range profiles {
		if profile.ID == agentID {
			actorID = profile.ActorID
			break
		}
	}
	if actorID == "" {
		jsonError(w, "agent profile not found", http.StatusNotFound)
		return
	}
	conversationID := r.PathValue("id")
	member, event, err := s.collab.AddMember(conversationID, localActorID, actorID, "bot")
	if err != nil {
		jsonError(w, err.Error(), http.StatusConflict)
		return
	}
	if err := s.syncCollaborationAgentRoster(conversationID); err != nil {
		jsonError(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"member": member, "event": event})
}

func (s *server) handleRemoveCollaborationMember(w http.ResponseWriter, r *http.Request) {
	if !s.collaborationReady(w) {
		return
	}
	actorID := strings.TrimSpace(r.PathValue("actorId"))
	if !strings.HasPrefix(actorID, "agent-") {
		jsonError(w, "only agent members can be removed here", http.StatusBadRequest)
		return
	}
	conversationID := r.PathValue("id")
	member, event, err := s.collab.RemoveMember(conversationID, localActorID, actorID)
	if err != nil {
		jsonError(w, err.Error(), http.StatusConflict)
		return
	}
	if err := s.syncCollaborationAgentRoster(conversationID); err != nil {
		jsonError(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"member": member, "event": event})
}

func (s *server) handleCreateCollaborationArtifact(w http.ResponseWriter, r *http.Request) {
	if !s.collaborationReady(w) {
		return
	}
	var artifact collaboration.Artifact
	if err := json.NewDecoder(r.Body).Decode(&artifact); err != nil {
		jsonError(w, "invalid artifact", http.StatusBadRequest)
		return
	}
	artifact.ConversationID = r.PathValue("id")
	created, event, err := s.collab.CreateArtifact(artifact, localActorID)
	if err != nil {
		status := http.StatusConflict
		if strings.Contains(err.Error(), "access denied") {
			status = http.StatusForbidden
		} else if strings.Contains(err.Error(), "not found") {
			status = http.StatusNotFound
		}
		jsonError(w, err.Error(), status)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"artifact": created, "event": event})
}

func (s *server) handleGetCollaborationConversation(w http.ResponseWriter, r *http.Request) {
	if !s.collaborationReady(w) {
		return
	}
	id := r.PathValue("id")
	conversation, members, err := s.collab.GetConversation(id, localActorID)
	if err != nil {
		jsonError(w, "conversation not found", http.StatusNotFound)
		return
	}
	messages, err := s.collab.ListMessages(id, localActorID, queryLimit(r, 100))
	if err != nil {
		jsonError(w, err.Error(), http.StatusInternalServerError)
		return
	}
	turns, err := s.collab.ListTurns(id, localActorID)
	if err != nil {
		jsonError(w, err.Error(), http.StatusInternalServerError)
		return
	}
	threads, err := s.collab.ListThreads(id, localActorID)
	if err != nil {
		jsonError(w, err.Error(), http.StatusInternalServerError)
		return
	}
	approvals, err := s.collab.ListApprovals(id, localActorID)
	if err != nil {
		jsonError(w, err.Error(), http.StatusInternalServerError)
		return
	}
	approvalGrants, err := s.collab.ListApprovalGrants(id, localActorID)
	if err != nil {
		jsonError(w, err.Error(), http.StatusInternalServerError)
		return
	}
	manifests, err := s.collab.ListContextManifests(id, localActorID)
	if err != nil {
		jsonError(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	artifacts, err := s.collab.ListArtifacts(id, localActorID)
	if err != nil {
		jsonError(w, err.Error(), http.StatusInternalServerError)
		return
	}
	_ = json.NewEncoder(w).Encode(collaborationConversationResponse{Conversation: conversation, Members: members, Messages: messages, Turns: turns, Threads: threads, Approvals: approvals, ApprovalGrants: approvalGrants, Manifests: manifests, Artifacts: artifacts})
}

func (s *server) handleDeleteCollaborationConversation(w http.ResponseWriter, r *http.Request) {
	if !s.collaborationReady(w) {
		return
	}
	id := r.PathValue("id")
	if err := s.collab.DeleteConversation(id, localActorID); err != nil {
		jsonError(w, err.Error(), http.StatusNotFound)
		return
	}
	_ = s.chatMgr.DeleteChat(id)
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "id": id})
}

func (s *server) handleEditCollaborationMessage(w http.ResponseWriter, r *http.Request) {
	if !s.collaborationReady(w) {
		return
	}
	var req struct {
		Content string `json:"content"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		jsonError(w, "invalid message", http.StatusBadRequest)
		return
	}
	message, event, err := s.collab.EditMessage(r.PathValue("messageId"), localActorID, req.Content)
	if err != nil {
		status := collaborationMessageMutationStatus(err)
		jsonError(w, err.Error(), status)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"message": message, "event": event})
}

func (s *server) handleDeleteCollaborationMessage(w http.ResponseWriter, r *http.Request) {
	if !s.collaborationReady(w) {
		return
	}
	message, event, err := s.collab.DeleteMessage(r.PathValue("messageId"), localActorID)
	if err != nil {
		status := collaborationMessageMutationStatus(err)
		jsonError(w, err.Error(), status)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"message": message, "event": event})
}

func (s *server) handleListCollaborationMessageRevisions(w http.ResponseWriter, r *http.Request) {
	if !s.collaborationReady(w) {
		return
	}
	revisions, err := s.collab.ListMessageRevisions(r.PathValue("messageId"), localActorID)
	if err != nil {
		jsonError(w, err.Error(), collaborationMessageMutationStatus(err))
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(revisions)
}

func collaborationMessageMutationStatus(err error) int {
	if errors.Is(err, sql.ErrNoRows) || strings.Contains(err.Error(), "not found") {
		return http.StatusNotFound
	}
	if strings.Contains(err.Error(), "access denied") || strings.Contains(err.Error(), "requires author") {
		return http.StatusForbidden
	}
	return http.StatusConflict
}

func (s *server) handleSetCollaborationReaction(w http.ResponseWriter, r *http.Request) {
	if !s.collaborationReady(w) {
		return
	}
	var req struct {
		Kind string `json:"kind"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || strings.TrimSpace(req.Kind) == "" {
		jsonError(w, "reaction kind is required", http.StatusBadRequest)
		return
	}
	reaction, event, err := s.collab.SetReaction(r.PathValue("messageId"), localActorID, req.Kind)
	if err != nil {
		jsonError(w, err.Error(), http.StatusConflict)
		return
	}
	// A watched channel/group treats a human reaction as a lightweight signal
	// to inspect the message. The trigger is persisted in the same thread so
	// the agent response, progress, approvals, and artifacts remain auditable.
	s.dispatchReactionWatchers(r.PathValue("messageId"), reaction, event)
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"reaction": reaction, "event": event})
}

func (s *server) dispatchReactionWatchers(messageID string, reaction collaboration.Reaction, reactionEvent collaboration.Event) {
	if s.collab == nil || s.chatMgr == nil {
		return
	}
	original, err := s.collab.GetMessage(messageID, localActorID)
	if err != nil {
		return
	}
	conversation, _, err := s.collab.GetConversation(original.ConversationID, localActorID)
	if err != nil || (conversation.Kind != "channel" && conversation.Kind != "group") || !conversation.Policy.Watches("reaction") {
		return
	}
	legacy, err := s.chatMgr.GetChat(conversation.ID)
	if err != nil || len(legacy.Watchers) == 0 {
		return
	}
	threadID := firstNonEmpty(original.ThreadID, original.ID)
	triggerID := collaboration.NewMessageID()
	content := fmt.Sprintf("Human reaction :%s on this message. Inspect the thread and respond if useful.", sanitize.Text(reaction.Kind))
	_ = s.collab.EnsureActor(collaboration.Actor{ID: "system-reactions", Kind: "system", Name: "Chat reactions"})
	trigger, _, err := s.collab.AddMessage(collaboration.Message{
		ID: triggerID, ConversationID: conversation.ID, ThreadID: threadID, ReplyToID: original.ID,
		ActorID: "system-reactions", ActorKind: "system", Content: content, Status: "sent",
		ExternalSource: "reaction", ExternalMessageID: reactionEvent.ID, Context: original.Context,
	})
	if err != nil {
		return
	}
	s.dispatchWatchersForMessage(conversation.ID, trigger, "reaction")
}

// dispatchWatchersForMessage feeds a durable system or human signal through
// the same Chat turn path as an authored message. This keeps scheduled,
// reaction, and integration events in the originating thread instead of
// creating a second automation pathway with different policy semantics.
func (s *server) dispatchWatchersForMessage(conversationID string, message collaboration.Message, eventType string) {
	if s.collab == nil || s.chatMgr == nil {
		return
	}
	conversation, _, err := s.collab.GetConversation(conversationID, localActorID)
	if err != nil || !conversation.Policy.Watches(eventType) {
		return
	}
	legacy, err := s.chatMgr.GetChat(conversationID)
	if err != nil || len(legacy.Watchers) == 0 {
		return
	}
	// A watcher always answers in the originating Slack-style thread. Root
	// messages do not carry a thread ID yet, so use the durable message itself
	// as the thread root rather than letting the response leak into the main
	// timeline.
	threadID := firstNonEmpty(message.ThreadID, message.ID)
	replyToID := firstNonEmpty(message.ReplyToID, message.ID)
	_, _ = s.chatMgr.SendMessageAsync(s.ctx, conversationID, chat.SendOpts{
		Content: message.Content, ThreadID: threadID, ReplyToID: replyToID, MessageID: message.ID,
		Tool: legacy.Tool, Model: legacy.Model, MCPServers: legacy.MCPServers,
		Context: contextRefsForAgent(message.Context), Tools: legacy.Watchers,
	})
}

func (s *server) handleRemoveCollaborationReaction(w http.ResponseWriter, r *http.Request) {
	if !s.collaborationReady(w) {
		return
	}
	event, err := s.collab.RemoveReaction(r.PathValue("messageId"), localActorID, r.URL.Query().Get("kind"))
	if err != nil {
		jsonError(w, err.Error(), http.StatusConflict)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "event": event})
}

func (s *server) handleAddCollaborationMessage(w http.ResponseWriter, r *http.Request) {
	if !s.collaborationReady(w) {
		return
	}
	id := r.PathValue("id")
	if r.Body != nil && strings.HasPrefix(strings.ToLower(r.Header.Get("Content-Type")), "multipart/form-data") {
		r.Body = http.MaxBytesReader(w, r.Body, maxCollaborationAttachmentBytes*4)
	}
	req, err := s.decodeCollaborationMessageRequest(r)
	if err != nil || (strings.TrimSpace(req.Content) == "" && len(req.Attachments) == 0) {
		if len(req.Attachments) > 0 {
			cleanupCollaborationAttachments(req.Attachments)
		}
		if err == nil {
			err = errors.New("content or attachment is required")
		}
		jsonError(w, err.Error(), http.StatusBadRequest)
		return
	}
	attachmentsCommitted := false
	defer func() {
		if !attachmentsCommitted {
			cleanupCollaborationAttachments(req.Attachments)
		}
	}()
	if strings.TrimSpace(req.Content) == "" {
		req.Content = "Please inspect the attached file(s)."
	}
	req.SessionID = strings.TrimSpace(req.SessionID)
	if len(req.SessionID) > 200 {
		jsonError(w, "sessionId is too long", http.StatusBadRequest)
		return
	}
	conversation, _, err := s.collab.GetConversation(id, localActorID)
	if err != nil {
		jsonError(w, "conversation not found", http.StatusNotFound)
		return
	}
	idempotencyKey := strings.TrimSpace(r.Header.Get("Idempotency-Key"))
	idempotencyScope := "conversation:" + id + ":message"
	messageID := collaboration.NewMessageID()
	idempotencyReserved := false
	if idempotencyKey != "" {
		reserved, err := s.collab.ReserveIdempotency(idempotencyScope, idempotencyKey, messageID)
		if err != nil {
			jsonError(w, err.Error(), http.StatusBadRequest)
			return
		}
		if !reserved {
			message, event, state, lookupErr := s.collab.LookupIdempotency(idempotencyScope, idempotencyKey, localActorID)
			if lookupErr != nil {
				jsonError(w, lookupErr.Error(), http.StatusConflict)
				return
			}
			if state == "ready" {
				response := map[string]any{"message": message, "event": event, "status": message.Status, "idempotent": true}
				if approvals, err := s.collab.ListApprovals(id, localActorID); err == nil {
					for _, approval := range approvals {
						if approval.MessageID == message.ID {
							response["approval"] = approval
							break
						}
					}
				}
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusAccepted)
				_ = json.NewEncoder(w).Encode(response)
				return
			}
			if state == "pending" {
				jsonError(w, "a request with this Idempotency-Key is still being committed", http.StatusConflict)
				return
			}
			reserved, err = s.collab.ReserveIdempotency(idempotencyScope, idempotencyKey, messageID)
			if err != nil || !reserved {
				if err == nil {
					err = fmt.Errorf("request with this Idempotency-Key is already in progress")
				}
				jsonError(w, err.Error(), http.StatusConflict)
				return
			}
		}
		idempotencyReserved = true
	}
	var agentTargets []string
	if legacyChat, chatErr := s.chatMgr.GetChat(id); chatErr == nil {
		agentTargets = collaborationAgentTargets(legacyChat, req.Content, req.ReplyToID, req.Tools)
	} else {
		agentTargets = append([]string(nil), req.Tools...)
	}
	if req.SessionID != "" {
		if len(agentTargets) != 1 || !s.hasProviderSession(agentTargets[0], req.SessionID) {
			jsonError(w, "provider session is not available for this agent", http.StatusBadRequest)
			return
		}
	}
	turnThreadID := req.ThreadID
	turnReplyToID := req.ReplyToID
	if turnThreadID == "" && len(agentTargets) > 0 {
		turnThreadID = messageID
		turnReplyToID = messageID
	}
	contextRefs, err := collaboration.NormalizeContextRefs(req.Context)
	if err != nil {
		if idempotencyReserved {
			_ = s.collab.ReleaseIdempotency(idempotencyScope, idempotencyKey, messageID)
		}
		jsonError(w, err.Error(), http.StatusBadRequest)
		return
	}
	contextRefs = s.resolveCollaborationContext(contextRefs)
	for _, attachment := range req.Attachments {
		if len(contextRefs) >= 32 {
			break
		}
		label := attachment.Name
		if label == "" {
			label = "attachment"
		}
		contextRefs = append(contextRefs, collaboration.ContextRef{Kind: "attachment", EntityID: attachment.ID, Label: label, Route: "/api/collaboration/attachments/" + url.PathEscape(attachment.ID), Snapshot: fmt.Sprintf("%s · %d bytes · quarantined", attachment.MediaType, attachment.SizeBytes), Source: "upload", Sensitive: attachment.Sensitivity == "sensitive", Resolved: true, Authorized: true})
	}
	actionTool := strings.TrimSpace(req.Tool)
	if actionTool == "" && len(agentTargets) > 0 {
		actionTool = agentTargets[0]
	}
	actionKey := collaboration.ApprovalActionKey(actionTool, req.Model, req.MCPServers, agentTargets, req.SessionID, contextRefs)
	requestedCapabilities := append([]string(nil), req.Capabilities...)
	if len(agentTargets) > 0 && collaboration.ContextRequiresSensitiveApproval(contextRefs) {
		requestedCapabilities = append(requestedCapabilities, "sensitive-read")
	}
	capabilities, err := collaboration.NormalizeApprovalCapabilities(requestedCapabilities)
	if err != nil {
		jsonError(w, err.Error(), http.StatusBadRequest)
		if idempotencyReserved {
			_ = s.collab.ReleaseIdempotency(idempotencyScope, idempotencyKey, messageID)
		}
		return
	}
	approvalCapabilities, blockedCapabilities := conversation.Policy.ApprovalCapabilities(capabilities)
	grantedCapabilities, grantErr := s.collab.ActiveApprovalCapabilities(id, localActorID, capabilities, actionKey)
	if grantErr != nil {
		jsonError(w, grantErr.Error(), http.StatusInternalServerError)
		if idempotencyReserved {
			_ = s.collab.ReleaseIdempotency(idempotencyScope, idempotencyKey, messageID)
		}
		return
	}
	if len(grantedCapabilities) > 0 {
		granted := make(map[string]struct{}, len(grantedCapabilities))
		for _, capability := range grantedCapabilities {
			granted[capability] = struct{}{}
		}
		filtered := approvalCapabilities[:0]
		for _, capability := range approvalCapabilities {
			if _, ok := granted[capability]; !ok {
				filtered = append(filtered, capability)
			}
		}
		approvalCapabilities = filtered
	}
	if len(capabilities) > 0 && len(contextRefs) < 32 {
		parts := []string{"requested: " + strings.Join(capabilities, ", ")}
		if len(approvalCapabilities) > 0 {
			parts = append(parts, "approval: "+strings.Join(approvalCapabilities, ", "))
		}
		if len(grantedCapabilities) > 0 {
			parts = append(parts, "granted: "+strings.Join(grantedCapabilities, ", "))
		}
		contextRefs = append(contextRefs, collaboration.ContextRef{
			Kind: "policy", EntityID: "capabilities:" + messageID, Label: "Execution policy",
			Snapshot: strings.Join(parts, " · "), Source: "policy", Resolved: true, Authorized: true,
			Sensitive: containsCapability(capabilities, "sensitive-read"),
		})
	}
	if len(blockedCapabilities) > 0 && len(agentTargets) > 0 {
		if idempotencyReserved {
			_ = s.collab.ReleaseIdempotency(idempotencyScope, idempotencyKey, messageID)
		}
		jsonError(w, "conversation policy denies: "+strings.Join(blockedCapabilities, ", "), http.StatusForbidden)
		return
	}
	messageStatus := "sent"
	if len(approvalCapabilities) > 0 && len(agentTargets) > 0 {
		messageStatus = "waiting_approval"
	}
	stored, event, err := s.collab.AddMessage(collaboration.Message{
		ID: messageID, ConversationID: id, ThreadID: req.ThreadID, ReplyToID: req.ReplyToID,
		ActorID: localActorID, ActorKind: "human", Content: strings.TrimSpace(req.Content), Status: messageStatus,
		Context: contextRefs, Attachments: req.Attachments,
	})
	if err != nil {
		if idempotencyReserved {
			_ = s.collab.ReleaseIdempotency(idempotencyScope, idempotencyKey, messageID)
		}
		jsonError(w, err.Error(), http.StatusConflict)
		return
	}
	attachmentsCommitted = true
	if idempotencyReserved {
		if err := s.collab.FinalizeIdempotency(idempotencyScope, idempotencyKey, messageID, event.ID); err != nil {
			jsonError(w, err.Error(), http.StatusInternalServerError)
			return
		}
	}
	if len(approvalCapabilities) > 0 && len(agentTargets) > 0 {
		approval, approvalEvent, err := s.collab.CreateApproval(collaboration.Approval{
			ConversationID: id, ThreadID: turnThreadID, MessageID: stored.ID, RequestedBy: localActorID,
			Capabilities: approvalCapabilities, Reason: strings.TrimSpace(req.Reason), Tool: req.Tool, Model: req.Model,
			MCPServers: req.MCPServers, Tools: agentTargets, ActionKey: actionKey,
		})
		if err != nil {
			jsonError(w, err.Error(), http.StatusConflict)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusAccepted)
		_ = json.NewEncoder(w).Encode(map[string]any{"message": stored, "event": event, "approval": approval, "approvalEvent": approvalEvent, "status": "waiting_approval"})
		return
	}
	if len(agentTargets) == 0 {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusAccepted)
		_ = json.NewEncoder(w).Encode(map[string]any{"message": stored, "event": event, "status": "sent"})
		return
	}
	legacyContext := contextRefsForAgent(contextRefs)
	result, err := s.chatMgr.SendMessageAsync(s.ctx, id, chat.SendOpts{
		Content: req.Content, ThreadID: turnThreadID, ReplyToID: turnReplyToID, MessageID: messageID,
		Tool: req.Tool, Model: req.Model, MCPServers: req.MCPServers, Context: legacyContext, Tools: agentTargets, SessionID: req.SessionID,
	})
	if err != nil {
		jsonError(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusAccepted)
	_ = json.NewEncoder(w).Encode(map[string]any{"message": stored, "event": event, "turn": result.Turn, "turns": result.Turns})
}

func containsCapability(values []string, wanted string) bool {
	for _, value := range values {
		if value == wanted {
			return true
		}
	}
	return false
}

func (s *server) hasProviderSession(tool, sessionID string) bool {
	tool = strings.TrimSpace(tool)
	sessionID = strings.TrimSpace(sessionID)
	if tool == "" || sessionID == "" {
		return false
	}
	if s.sessionCache == nil {
		return true
	}
	for _, session := range s.sessionCache.getSessions(false) {
		if session.Provider == tool && session.ID == sessionID {
			return true
		}
	}
	return false
}

// handleExternalCollaborationMessage is the transport-neutral inbound
// adapter boundary. Telegram, Slack bridges, or a local relay can translate
// their native update into this small payload without gaining direct access
// to the collaboration store. The normal conversation membership, watcher,
// thread, and deduplication rules still apply.
func (s *server) handleExternalCollaborationMessage(w http.ResponseWriter, r *http.Request) {
	if !s.collaborationReady(w) {
		return
	}
	adapter := strings.ToLower(strings.TrimSpace(r.PathValue("adapter")))
	if !validExternalAdapterID(adapter) {
		jsonError(w, "invalid adapter", http.StatusBadRequest)
		return
	}
	var req struct {
		ConversationID       string `json:"conversationId"`
		ExternalConversation string `json:"externalConversationId"`
		ExternalMessage      string `json:"externalMessageId"`
		Sender               string `json:"sender"`
		Content              string `json:"content"`
		ThreadID             string `json:"threadId"`
		ReplyToID            string `json:"replyToId"`
		Attachments          []struct {
			Name           string `json:"name"`
			MediaType      string `json:"mediaType"`
			SizeBytes      int64  `json:"sizeBytes"`
			SHA256         string `json:"sha256"`
			ExternalFileID string `json:"externalFileId"`
			Sensitivity    string `json:"sensitivity"`
		} `json:"attachments"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		jsonError(w, "invalid adapter message", http.StatusBadRequest)
		return
	}
	req.ConversationID = strings.TrimSpace(req.ConversationID)
	req.ExternalConversation = strings.TrimSpace(req.ExternalConversation)
	req.ExternalMessage = strings.TrimSpace(req.ExternalMessage)
	req.Sender = strings.TrimSpace(req.Sender)
	req.Content = strings.TrimSpace(sanitize.Text(req.Content))
	if req.ConversationID == "" || req.ExternalConversation == "" || req.ExternalMessage == "" || (req.Content == "" && len(req.Attachments) == 0) {
		jsonError(w, "conversationId, externalConversationId, externalMessageId, and content or attachments are required", http.StatusBadRequest)
		return
	}
	if len(req.Attachments) > maxCollaborationAttachmentCount {
		jsonError(w, fmt.Sprintf("at most %d attachments may be sent", maxCollaborationAttachmentCount), http.StatusBadRequest)
		return
	}
	if len(req.Content) > 20000 {
		jsonError(w, "external message is too large", http.StatusRequestEntityTooLarge)
		return
	}
	conversation, _, err := s.collab.GetConversation(req.ConversationID, localActorID)
	if err != nil {
		jsonError(w, "conversation not found", http.StatusNotFound)
		return
	}
	if err := s.collab.UpsertExternalMapping(adapter, req.ExternalConversation, conversation.ID); err != nil {
		jsonError(w, err.Error(), http.StatusConflict)
		return
	}
	if existing, lookupErr := s.collab.FindMessageByExternal(adapter, req.ExternalMessage, localActorID); lookupErr == nil && existing.ConversationID == conversation.ID {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_ = json.NewEncoder(w).Encode(map[string]any{"message": existing, "idempotent": true})
		return
	}
	actorID := "external-" + adapter
	actorName := strings.Title(strings.ReplaceAll(adapter, "-", " "))
	if req.Sender != "" {
		actorName += " · " + req.Sender
	}
	if err := s.collab.EnsureActor(collaboration.Actor{ID: actorID, Kind: "external", Name: actorName}); err != nil {
		jsonError(w, err.Error(), http.StatusInternalServerError)
		return
	}
	threadID := strings.TrimSpace(req.ThreadID)
	replyToID := strings.TrimSpace(req.ReplyToID)
	if replyToID != "" {
		reply, replyErr := s.collab.GetMessage(replyToID, localActorID)
		if replyErr != nil || reply.ConversationID != conversation.ID {
			jsonError(w, "reply target not found", http.StatusBadRequest)
			return
		}
		if threadID == "" {
			threadID = firstNonEmpty(reply.ThreadID, reply.ID)
		}
	}
	attachments := make([]collaboration.Attachment, 0, len(req.Attachments))
	for _, input := range req.Attachments {
		name := strings.TrimSpace(input.Name)
		fileID := strings.TrimSpace(input.ExternalFileID)
		if name == "" || fileID == "" {
			jsonError(w, "external attachments require name and externalFileId", http.StatusBadRequest)
			return
		}
		if input.SizeBytes < 0 || input.SizeBytes > 100*1024*1024 {
			jsonError(w, "external attachment size is outside the supported range", http.StatusBadRequest)
			return
		}
		attachments = append(attachments, collaboration.Attachment{
			Name: name, MediaType: strings.TrimSpace(input.MediaType), SizeBytes: input.SizeBytes,
			SHA256: strings.TrimSpace(input.SHA256), Status: "remote", Sensitivity: strings.TrimSpace(input.Sensitivity),
			ExternalSource: adapter, ExternalFileID: fileID,
		})
	}
	message, event, err := s.collab.AddMessage(collaboration.Message{
		ConversationID: conversation.ID, ThreadID: threadID, ReplyToID: replyToID,
		ActorID: actorID, ActorKind: "external", Content: req.Content, Status: "sent", Attachments: attachments,
		ExternalSource: adapter, ExternalConversationID: req.ExternalConversation, ExternalMessageID: req.ExternalMessage,
	})
	if err != nil {
		jsonError(w, err.Error(), http.StatusConflict)
		return
	}
	s.dispatchWatchersForMessage(conversation.ID, message, "message")
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusAccepted)
	_ = json.NewEncoder(w).Encode(map[string]any{"message": message, "event": event, "externalConversationId": req.ExternalConversation})
}

func (s *server) handleExternalCollaborationOutbox(w http.ResponseWriter, r *http.Request) {
	if !s.collaborationReady(w) {
		return
	}
	adapter := strings.ToLower(strings.TrimSpace(r.PathValue("adapter")))
	if !validExternalAdapterID(adapter) {
		jsonError(w, "invalid adapter", http.StatusBadRequest)
		return
	}
	conversationID := strings.TrimSpace(r.URL.Query().Get("conversationId"))
	if conversationID == "" {
		jsonError(w, "conversationId is required", http.StatusBadRequest)
		return
	}
	if _, _, err := s.collab.GetConversation(conversationID, localActorID); err != nil {
		jsonError(w, "conversation not found", http.StatusNotFound)
		return
	}
	externalConversationID, err := s.collab.ExternalConversation(adapter, conversationID)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			jsonError(w, "external conversation is not mapped", http.StatusNotFound)
			return
		}
		jsonError(w, err.Error(), http.StatusInternalServerError)
		return
	}
	if err := s.collab.SyncExternalOutbox(adapter, conversationID, externalConversationID); err != nil {
		jsonError(w, err.Error(), http.StatusInternalServerError)
		return
	}
	after := strings.TrimSpace(r.URL.Query().Get("after"))
	items, err := s.collab.ClaimExternalOutbox(adapter, conversationID, localActorID, after, queryLimit(r, 100))
	if err != nil {
		jsonError(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"messages": items, "externalConversationId": externalConversationID})
}

func (s *server) handleExternalCollaborationReceipt(w http.ResponseWriter, r *http.Request) {
	if !s.collaborationReady(w) {
		return
	}
	adapter := strings.ToLower(strings.TrimSpace(r.PathValue("adapter")))
	messageID := strings.TrimSpace(r.PathValue("messageId"))
	if !validExternalAdapterID(adapter) || messageID == "" {
		jsonError(w, "invalid adapter or message", http.StatusBadRequest)
		return
	}
	message, err := s.collab.GetMessage(messageID, localActorID)
	if err != nil {
		jsonError(w, "message not found", http.StatusNotFound)
		return
	}
	if _, err := s.collab.ExternalConversation(adapter, message.ConversationID); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			jsonError(w, "external conversation is not mapped", http.StatusNotFound)
			return
		}
		jsonError(w, err.Error(), http.StatusInternalServerError)
		return
	}
	var req struct {
		Success bool   `json:"success"`
		Error   string `json:"error"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		jsonError(w, "invalid delivery receipt", http.StatusBadRequest)
		return
	}
	if err := s.collab.CompleteExternalDelivery(adapter, messageID, req.Success, strings.TrimSpace(sanitize.Text(req.Error))); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			jsonError(w, "delivery not found", http.StatusNotFound)
			return
		}
		jsonError(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"messageId": messageID, "status": map[bool]string{true: "delivered", false: "failed"}[req.Success]})
}

func validExternalAdapterID(value string) bool {
	if value == "" || len(value) > 40 {
		return false
	}
	for _, r := range value {
		if (r < 'a' || r > 'z') && (r < '0' || r > '9') && r != '-' && r != '_' {
			return false
		}
	}
	return true
}

func (s *server) decideCollaborationApproval(id, decision, scope string) (map[string]any, error) {
	approval, event, err := s.collab.DecideApproval(id, localActorID, decision, scope)
	if err != nil {
		// A browser retry can arrive after the decision committed but before the
		// response reached it. Treat an already-approved request as resumable
		// state, not as a second decision.
		if strings.Contains(err.Error(), "approval is already approved") {
			approval, err = s.collab.GetApproval(id, localActorID)
			if err != nil {
				return nil, err
			}
		} else {
			return nil, err
		}
	}
	response := map[string]any{"approval": approval, "event": event}
	if approval.State != collaboration.ApprovalApproved {
		return response, nil
	}
	claimedApproval, resumeEvent, claimed, err := s.collab.ClaimApprovalResume(approval.ID, localActorID)
	if err != nil {
		return nil, err
	}
	approval = claimedApproval
	response["approval"] = approval
	if resumeEvent.ID != "" {
		response["resumeEvent"] = resumeEvent
	}
	if !claimed {
		response["status"] = map[string]string{
			collaboration.ApprovalResumeStarting: "resuming",
			collaboration.ApprovalResumeResumed:  "resumed",
			collaboration.ApprovalResumeFailed:   "resume_failed",
		}[approval.ResumeState]
		response["_httpStatus"] = http.StatusAccepted
		return response, nil
	}
	message, err := s.collab.GetMessage(approval.MessageID, localActorID)
	if err != nil {
		_, _, _ = s.collab.MarkApprovalResumeFailed(approval.ID, localActorID, err.Error())
		return nil, err
	}
	legacyContext := contextRefsForAgent(message.Context)
	result, err := s.chatMgr.SendMessageAsync(s.ctx, approval.ConversationID, chat.SendOpts{
		Content: message.Content, ThreadID: approval.ThreadID, ReplyToID: firstNonEmpty(message.ReplyToID, approval.ThreadID), MessageID: message.ID,
		Tool: approval.Tool, Model: approval.Model, MCPServers: approval.MCPServers, Context: legacyContext, Tools: approval.Tools,
	})
	if err != nil {
		_, _, _ = s.collab.MarkApprovalResumeFailed(approval.ID, localActorID, err.Error())
		return nil, err
	}
	if resumed, resumeEvent, markErr := s.collab.MarkApprovalResumed(approval.ID, localActorID, result.Turn.ID); markErr == nil {
		approval = resumed
		response["approval"] = approval
		response["resumeEvent"] = resumeEvent
	}
	response["turn"] = result.Turn
	response["turns"] = result.Turns
	response["status"] = "resumed"
	return response, nil
}

func (s *server) handleDecideCollaborationApproval(w http.ResponseWriter, r *http.Request) {
	if !s.collaborationReady(w) {
		return
	}
	var req struct {
		Decision string `json:"decision"`
		Scope    string `json:"scope"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		jsonError(w, "invalid approval decision", http.StatusBadRequest)
		return
	}
	response, err := s.decideCollaborationApproval(r.PathValue("id"), req.Decision, req.Scope)
	if err != nil {
		status := http.StatusConflict
		if strings.Contains(err.Error(), "no rows") {
			status = http.StatusNotFound
		}
		jsonError(w, err.Error(), status)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	if code, ok := response["_httpStatus"].(int); ok {
		delete(response, "_httpStatus")
		w.WriteHeader(code)
	}
	_ = json.NewEncoder(w).Encode(response)
}

func (s *server) handleRevokeCollaborationGrant(w http.ResponseWriter, r *http.Request) {
	if !s.collaborationReady(w) {
		return
	}
	event, err := s.collab.RevokeApprovalGrant(r.PathValue("id"), localActorID)
	if err != nil {
		status := http.StatusConflict
		if strings.Contains(err.Error(), "no rows") {
			status = http.StatusNotFound
		}
		jsonError(w, err.Error(), status)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "event": event})
}

func (s *server) handleCollaborationReplay(w http.ResponseWriter, r *http.Request) {
	if !s.collaborationReady(w) {
		return
	}
	after, _ := strconv.ParseInt(r.URL.Query().Get("after"), 10, 64)
	events, err := s.collab.Replay(after, r.URL.Query().Get("conversationId"), localActorID, queryLimit(r, 100))
	if err != nil {
		jsonError(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(events)
}

func (s *server) handleCollaborationSearch(w http.ResponseWriter, r *http.Request) {
	if !s.collaborationReady(w) {
		return
	}
	results, err := s.collab.Search(localActorID, r.URL.Query().Get("q"), queryLimit(r, 20))
	if err != nil {
		jsonError(w, err.Error(), http.StatusBadRequest)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(results)
}

func (s *server) handleGetCollaborationDraft(w http.ResponseWriter, r *http.Request) {
	if !s.collaborationReady(w) {
		return
	}
	draft, err := s.collab.GetDraft(r.PathValue("id"), localActorID)
	if err != nil {
		jsonError(w, err.Error(), http.StatusNotFound)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(draft)
}

func (s *server) handleSaveCollaborationDraft(w http.ResponseWriter, r *http.Request) {
	if !s.collaborationReady(w) {
		return
	}
	var draft collaboration.Draft
	if err := json.NewDecoder(r.Body).Decode(&draft); err != nil {
		jsonError(w, "invalid draft", http.StatusBadRequest)
		return
	}
	draft.ConversationID = r.PathValue("id")
	draft.ActorID = localActorID
	if len(draft.Content) > 20000 {
		jsonError(w, "draft is too large", http.StatusRequestEntityTooLarge)
		return
	}
	if err := s.collab.SaveDraft(draft); err != nil {
		jsonError(w, err.Error(), http.StatusNotFound)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(draft)
}

func (s *server) handleDeleteCollaborationDraft(w http.ResponseWriter, r *http.Request) {
	if !s.collaborationReady(w) {
		return
	}
	if err := s.collab.DeleteDraft(r.PathValue("id"), localActorID); err != nil {
		jsonError(w, err.Error(), http.StatusNotFound)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
}

func (s *server) handleGetCollaborationRead(w http.ResponseWriter, r *http.Request) {
	if !s.collaborationReady(w) {
		return
	}
	state, err := s.collab.GetReadState(r.PathValue("id"), localActorID)
	if err != nil {
		jsonError(w, err.Error(), http.StatusNotFound)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(state)
}

func (s *server) handleMarkCollaborationRead(w http.ResponseWriter, r *http.Request) {
	if !s.collaborationReady(w) {
		return
	}
	var state collaboration.ReadState
	if err := json.NewDecoder(r.Body).Decode(&state); err != nil {
		jsonError(w, "invalid read state", http.StatusBadRequest)
		return
	}
	state.ConversationID = r.PathValue("id")
	state.ActorID = localActorID
	if state.LastSequence < 0 {
		state.LastSequence = 0
	}
	if err := s.collab.MarkRead(state); err != nil {
		jsonError(w, err.Error(), http.StatusNotFound)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(state)
}

func queryLimit(r *http.Request, fallback int) int {
	limit, err := strconv.Atoi(r.URL.Query().Get("limit"))
	if err != nil || limit <= 0 {
		return fallback
	}
	return limit
}

func (s *server) handleSchedulerRunEvent(event scheduler.RunEvent) {
	if s.collab == nil || strings.TrimSpace(event.Job.ConversationID) == "" {
		return
	}
	conversation, members, err := s.collab.GetConversation(event.Job.ConversationID, localActorID)
	if err != nil {
		return
	}
	actorID := "scheduler-" + event.Job.ID
	if err := s.collab.EnsureActor(collaboration.Actor{ID: actorID, Kind: "system", Name: "Scheduler · " + event.Job.Name}); err != nil {
		return
	}
	memberFound := false
	for _, member := range members {
		if member.ActorID == actorID {
			memberFound = true
			break
		}
	}
	if !memberFound {
		_, _, _ = s.collab.AddMember(conversation.ID, localActorID, actorID, "bot")
	}
	refs := schedulerContextRefs(event.Job, event.TaskID)
	if event.Phase == "started" {
		message, _, err := s.collab.AddMessage(collaboration.Message{
			ConversationID: conversation.ID, ActorID: actorID, ActorKind: "system",
			Content: scheduledPromptContent(event.Job), Status: "running",
			ExternalSource: "scheduler", ExternalMessageID: event.TaskID, Context: refs,
		})
		if err == nil {
			s.schedulerThreadsMu.Lock()
			s.schedulerThreads[event.TaskID] = message.ID
			s.schedulerThreadsMu.Unlock()
			s.dispatchWatchersForMessage(conversation.ID, message, "schedule")
		}
		return
	}
	s.schedulerThreadsMu.Lock()
	rootID := s.schedulerThreads[event.TaskID]
	delete(s.schedulerThreads, event.TaskID)
	if rootID == "" {
		if prior, lookupErr := s.collab.FindMessageByExternal("scheduler", event.TaskID, localActorID); lookupErr == nil {
			rootID = prior.ID
		}
	}
	content, status := scheduledResultContent(event)
	message, _, err := s.collab.AddMessage(collaboration.Message{
		ConversationID: conversation.ID, ThreadID: rootID, ReplyToID: rootID, ActorID: actorID, ActorKind: "system",
		Content: content, Status: status, ExternalSource: "scheduler", ExternalMessageID: event.TaskID, Context: refs,
	})
	if err != nil {
		return
	}
	_, _, _ = s.collab.CreateArtifact(collaboration.Artifact{
		ConversationID: conversation.ID, ThreadID: rootID, MessageID: message.ID, Kind: "scheduler_run",
		Title: "Scheduled run", EntityID: event.TaskID, Route: "/scheduler?job=" + url.QueryEscape(event.Job.ID),
		Summary: event.Job.Name + " · " + status,
	}, localActorID)
}

func isReviewRoleName(role string) bool {
	normalized := strings.ToLower(strings.TrimSpace(role))
	return normalized == "critic" || strings.Contains(normalized, "review")
}

func (s *server) handleRunnerRunEvent(event runner.RunEvent) {
	if strings.TrimSpace(event.TaskID) == "" {
		return
	}
	b, task := s.findBoardTask(event.TaskID)
	if b == nil || task == nil {
		return
	}
	if event.Phase == "completed" && (event.Review || isReviewRoleName(event.Role)) {
		status := "completed"
		title := "Review completed"
		switch event.Status {
		case "passed":
			title = "Review passed"
		case "failed":
			status = "needs_review"
			title = "Review failed"
		}
		content := title
		if event.Iteration > 0 {
			content += fmt.Sprintf(" · iteration %d", event.Iteration)
		}
		if output := strings.TrimSpace(sanitize.Text(event.Output)); output != "" {
			if len(output) > 9000 {
				output = output[:9000] + "\n... [truncated]"
			}
			content += "\n\nReview report:\n" + output
		}
		entityID := fmt.Sprintf("%s:review:%d:%s", event.TaskID, event.Iteration, event.Status)
		route := "/planner/" + url.PathEscape(b.Name) + "?task=" + url.QueryEscape(event.TaskID)
		s.postPlannerLinkedOutcome(task, b.Name, "review", title, entityID, route, content, status)
		return
	}
	if event.Phase != "acceptance" {
		return
	}

	status := "completed"
	title := "Acceptance checks passed"
	if event.Status != "passed" {
		status = "failed"
		title = "Acceptance checks failed"
	}
	content := fmt.Sprintf("%s · iteration %d\n\n", title, event.Iteration)
	if len(event.Failed) > 0 {
		content += "Failed criteria:\n"
		for _, criterion := range event.Failed {
			content += "- " + sanitize.Text(criterion) + "\n"
		}
	}
	if output := strings.TrimSpace(sanitize.Text(event.Output)); output != "" {
		if len(output) > 7000 {
			output = output[:7000] + "\n... [truncated]"
		}
		content += "\nOutput:\n" + output
	}
	entityID := fmt.Sprintf("%s:acceptance:%d:%s", event.TaskID, event.Iteration, event.Status)
	route := "/planner/" + url.PathEscape(b.Name) + "?task=" + url.QueryEscape(event.TaskID)
	s.postPlannerLinkedOutcome(task, b.Name, "acceptance", title, entityID, route, content, status)
}
func (s *server) handleBoardTaskMove(b *board.Board, task *board.Task, from, to string) {
	if s.collab == nil || b == nil || task == nil || from == to || strings.TrimSpace(task.ChatConversationID) == "" {
		return
	}
	conversation, members, err := s.collab.GetConversation(task.ChatConversationID, localActorID)
	if err != nil {
		return
	}
	actorID := "planner-" + b.Name
	if err := s.collab.EnsureActor(collaboration.Actor{ID: actorID, Kind: "system", Name: "Planner · " + b.Name}); err != nil {
		return
	}
	found := false
	for _, member := range members {
		if member.ActorID == actorID {
			found = true
			break
		}
	}
	if !found {
		_, _, _ = s.collab.AddMember(conversation.ID, localActorID, actorID, "bot")
	}
	rootID := task.ChatThreadID
	if rootID == "" {
		rootID = task.ChatMessageID
	}
	if rootID == "" {
		return
	}
	status := "sent"
	if to == "done" {
		status = "completed"
	} else if to == "review" || to == "failed" {
		status = "needs_review"
	}
	content := "Planner task updated · " + sanitize.Text(task.Title) + "\n\nStatus: " + from + " → " + to
	if task.Summary != "" {
		content += "\nSummary: " + sanitize.Text(task.Summary)
	}
	message, _, err := s.collab.AddMessage(collaboration.Message{
		ConversationID: conversation.ID, ThreadID: rootID, ReplyToID: rootID, ActorID: actorID, ActorKind: "system",
		Content: content, Status: status, ExternalSource: "planner", ExternalMessageID: b.Name + ":" + task.ID + ":" + to,
		Context: []collaboration.ContextRef{{Kind: "board_task", EntityID: b.Name + ":" + task.ID, Label: "Planner task · " + task.Title, Route: "/planner/" + url.PathEscape(b.Name) + "?task=" + url.QueryEscape(task.ID), Source: "planner", Resolved: true, Authorized: true}},
	})
	if err != nil {
		return
	}
	_, _, _ = s.collab.CreateArtifact(collaboration.Artifact{
		ConversationID: conversation.ID, ThreadID: rootID, MessageID: message.ID, Kind: "board_task_status",
		Title: "Planner task status", EntityID: b.Name + ":" + task.ID + ":" + to, Route: "/planner/" + url.PathEscape(b.Name) + "?task=" + url.QueryEscape(task.ID),
		Summary: from + " → " + to,
	}, localActorID)
}

func (s *server) handleGitHubWebhookEvent(event harness.WebhookEvent) {
	if strings.TrimSpace(event.TaskID) == "" {
		return
	}
	b, task := s.findBoardTask(event.TaskID)
	if b == nil || task == nil || strings.TrimSpace(task.ChatConversationID) == "" {
		return
	}
	status := "sent"
	if event.Status >= 400 {
		status = "failed"
	}
	title := "GitHub " + event.Event
	if event.Action != "" {
		title += " · " + event.Action
	}
	content := title
	if detail := strings.TrimSpace(sanitize.Text(event.Detail)); detail != "" {
		content += " · " + detail
	}
	if ref := strings.TrimSpace(sanitize.Text(event.ExternalRef)); ref != "" {
		content += "\n\nRef: " + ref
	}
	if externalURL := strings.TrimSpace(sanitize.Text(event.ExternalURL)); externalURL != "" {
		content += "\nGitHub: " + externalURL
	}
	route := "/planner/" + url.PathEscape(b.Name) + "?task=" + url.QueryEscape(event.TaskID)
	entityID := event.Event + ":" + event.TaskID + ":" + event.Action
	s.postPlannerLinkedOutcome(task, b.Name, "github_event", title, entityID, route, content, status)
}

func (s *server) postPlannerLinkedOutcome(task *board.Task, boardName, kind, title, entityID, route, content, status string) {
	if s.collab == nil || task == nil || strings.TrimSpace(task.ChatConversationID) == "" {
		return
	}
	conversation, members, err := s.collab.GetConversation(task.ChatConversationID, localActorID)
	if err != nil {
		return
	}
	source := "planner"
	actorPrefix := "planner"
	actorName := "Planner · "
	if strings.HasPrefix(kind, "github") {
		source = "github"
		actorPrefix = "github"
		actorName = "GitHub · "
	} else if kind == "review" {
		source = "review"
		actorPrefix = "reviewer"
		actorName = "Reviewer · "
	}
	actorID := actorPrefix + "-" + boardName
	if err := s.collab.EnsureActor(collaboration.Actor{ID: actorID, Kind: "system", Name: actorName + boardName}); err != nil {
		return
	}
	found := false
	for _, member := range members {
		if member.ActorID == actorID {
			found = true
			break
		}
	}
	if !found {
		_, _, _ = s.collab.AddMember(conversation.ID, localActorID, actorID, "bot")
	}
	rootID := task.ChatThreadID
	if rootID == "" {
		rootID = task.ChatMessageID
	}
	if rootID == "" {
		return
	}
	message, _, err := s.collab.AddMessage(collaboration.Message{
		ConversationID: conversation.ID, ThreadID: rootID, ReplyToID: rootID, ActorID: actorID, ActorKind: "system",
		Content: sanitize.Text(strings.TrimSpace(content)), Status: status, ExternalSource: source, ExternalMessageID: entityID,
		Context: []collaboration.ContextRef{{Kind: kind, EntityID: entityID, Label: title, Route: route, Source: source, Resolved: true, Authorized: true}},
	})
	if err != nil {
		return
	}
	_, _, _ = s.collab.CreateArtifact(collaboration.Artifact{
		ConversationID: conversation.ID, ThreadID: rootID, MessageID: message.ID, Kind: kind, Title: title, EntityID: entityID, Route: route, Summary: status,
	}, localActorID)
	if source == "github" {
		s.dispatchWatchersForMessage(conversation.ID, message, "webhook")
	}
}

func schedulerContextRefs(job scheduler.Job, taskID string) []collaboration.ContextRef {
	refs := []collaboration.ContextRef{{Kind: "scheduler", EntityID: job.ID, Label: "Scheduled job · " + job.Name, Route: "/scheduler?job=" + url.QueryEscape(job.ID), Source: "scheduler", Snapshot: job.Cron, Resolved: true, Authorized: true}}
	if taskID != "" {
		refs = append(refs, collaboration.ContextRef{Kind: "scheduler_run", EntityID: taskID, Label: "Scheduled run", Route: "/scheduler?job=" + url.QueryEscape(job.ID), Source: "scheduler", Resolved: true, Authorized: true})
	}
	return refs
}

func scheduledPromptContent(job scheduler.Job) string {
	return "Scheduled run started · " + job.Name + "\n\nSchedule: " + job.Cron + "\nPrompt:\n" + sanitize.Text(strings.TrimSpace(job.Prompt))
}

func scheduledResultContent(event scheduler.RunEvent) (string, string) {
	status := "completed"
	if event.Err != nil {
		status = "failed"
	}
	parts := []string{"Scheduled run " + status + " · " + event.Job.Name}
	if event.Err != nil {
		parts = append(parts, "Error: "+sanitize.Text(event.Err.Error()))
	}
	if event.Log != nil {
		output := strings.TrimSpace(event.Log.Status)
		if output == "" {
			output = strings.TrimSpace(event.Log.Stdout)
		}
		if output != "" {
			if len(output) > 12000 {
				output = output[:12000] + "\n... [truncated]"
			}
			parts = append(parts, "Output:\n"+sanitize.Text(output))
		}
	}
	return strings.Join(parts, "\n\n"), status
}
