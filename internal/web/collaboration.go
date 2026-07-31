package web

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"vibecockpit/internal/chat"
	"vibecockpit/internal/collaboration"
)

const localActorID = "local-user"

type collaborationConversationResponse struct {
	Conversation collaboration.Conversation `json:"conversation"`
	Members      []collaboration.Membership `json:"members"`
	Messages     []collaboration.Message    `json:"messages"`
	Turns        []collaboration.Turn       `json:"turns"`
	Threads      []collaboration.Thread     `json:"threads"`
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

func (s *server) handleCreateCollaborationConversation(w http.ResponseWriter, r *http.Request) {
	if !s.collaborationReady(w) {
		return
	}
	var req struct {
		ID         string   `json:"id"`
		Kind       string   `json:"kind"`
		Name       string   `json:"name"`
		Topic      string   `json:"topic"`
		Project    string   `json:"project"`
		Host       string   `json:"host"`
		Tool       string   `json:"tool"`
		Model      string   `json:"model"`
		MCPServers []string `json:"mcpServers"`
		AgentIDs   []string `json:"agentIds"`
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
		ID: req.ID, Kind: req.Kind, Name: strings.TrimSpace(req.Name), Topic: req.Topic,
		Project: req.Project, Host: req.Host,
	}, members)
	if err != nil {
		jsonError(w, err.Error(), http.StatusConflict)
		return
	}
	if _, err := s.chatMgr.CreateChatWithID(conversation.ID, conversation.Name, req.Tool, req.Model, req.Project, req.MCPServers, conversation.Kind, req.AgentIDs); err != nil {
		jsonError(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"conversation": conversation, "event": event})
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
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(collaborationConversationResponse{Conversation: conversation, Members: members, Messages: messages, Turns: turns, Threads: threads})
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
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"reaction": reaction, "event": event})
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
	var req struct {
		Content    string                     `json:"content"`
		ThreadID   string                     `json:"threadId"`
		ReplyToID  string                     `json:"replyToId"`
		Tool       string                     `json:"tool"`
		Model      string                     `json:"model"`
		MCPServers []string                   `json:"mcpServers"`
		Context    []collaboration.ContextRef `json:"context"`
		Tools      []string                   `json:"tools"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || strings.TrimSpace(req.Content) == "" {
		jsonError(w, "content is required", http.StatusBadRequest)
		return
	}
	if _, _, err := s.collab.GetConversation(id, localActorID); err != nil {
		jsonError(w, "conversation not found", http.StatusNotFound)
		return
	}
	messageID := collaboration.NewMessageID()
	stored, event, err := s.collab.AddMessage(collaboration.Message{
		ID: messageID, ConversationID: id, ThreadID: req.ThreadID, ReplyToID: req.ReplyToID,
		ActorID: localActorID, ActorKind: "human", Content: strings.TrimSpace(req.Content), Status: "sent",
		Context: req.Context,
	})
	if err != nil {
		jsonError(w, err.Error(), http.StatusConflict)
		return
	}
	legacyContext := make([]chat.ContextRef, 0, len(req.Context))
	for _, ref := range req.Context {
		legacyContext = append(legacyContext, chat.ContextRef{Kind: ref.Kind, ID: ref.EntityID, Label: ref.Label, Route: ref.Route, Snapshot: ref.Snapshot})
	}
	result, err := s.chatMgr.SendMessageAsync(s.ctx, id, chat.SendOpts{
		Content: req.Content, ThreadID: req.ThreadID, ReplyToID: req.ReplyToID, MessageID: messageID,
		Tool: req.Tool, Model: req.Model, MCPServers: req.MCPServers, Context: legacyContext, Tools: req.Tools,
	})
	if err != nil {
		jsonError(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusAccepted)
	_ = json.NewEncoder(w).Encode(map[string]any{"message": stored, "event": event, "turn": result.Turn, "turns": result.Turns})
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
