package web

import (
	"fmt"
	"strings"

	"vibecockpit/internal/collaboration"
	"vibecockpit/internal/runner"
)

// migrateLegacyChats imports the pre-collaboration JSON chat snapshots once.
// The legacy files remain in place as a compatibility cache; the SQLite event
// log becomes the source used by the new Chat surface.
func (s *server) agentAvailable(tool string) bool {
	tc := runner.ToolConfigFor(tool)
	return runner.ResolveBin(s.cfg, tool, tc.Bin) != ""
}

func (s *server) migrateLegacyChats() {
	if s.collab == nil || s.chatMgr == nil {
		return
	}
	legacyChats, err := s.chatMgr.ListChats()
	if err != nil {
		fmt.Printf("collaboration migration skipped: %v\n", err)
		return
	}
	for _, legacy := range legacyChats {
		if legacy.ID == "" || s.collab.HasConversation(legacy.ID) {
			if legacy.ID != "" {
				_ = s.syncCollaborationAgentRoster(legacy.ID)
			}
			continue
		}
		tools := append([]string(nil), legacy.AgentTools...)
		if len(tools) == 0 && legacy.Tool != "" {
			tools = []string{legacy.Tool}
		}
		members := []collaboration.Membership{{ConversationID: legacy.ID, ActorID: localActorID, Role: "owner"}}
		seenTools := make(map[string]bool)
		for _, tool := range tools {
			if tool == "" || seenTools[tool] {
				continue
			}
			seenTools[tool] = true
			actorID := "agent-" + tool
			_ = s.collab.UpsertAgentProfile(collaboration.AgentProfile{ID: tool, ActorID: actorID, Provider: tool, Available: s.agentAvailable(tool)})
			members = append(members, collaboration.Membership{ConversationID: legacy.ID, ActorID: actorID, Role: "bot"})
		}
		conversation := collaboration.Conversation{ID: legacy.ID, Kind: legacy.Kind, Name: legacy.Name, Project: legacy.Project, CreatedAt: legacy.CreatedAt, UpdatedAt: legacy.UpdatedAt}
		if _, _, err := s.collab.CreateConversation(conversation, members); err != nil {
			fmt.Printf("collaboration migration for %s skipped: %v\n", legacy.ID, err)
			continue
		}
		_ = s.syncCollaborationAgentRoster(legacy.ID)
		messageIDs := make(map[string]string, len(legacy.Messages))
		for _, message := range legacy.Messages {
			id := message.ID
			if id == "" {
				id = collaboration.NewMessageID()
			}
			actorID, actorKind := message.AuthorID, message.AuthorKind
			if actorID == "" && message.Role == "assistant" {
				actorID = "agent-" + message.Tool
			}
			if actorID == "" {
				actorID = localActorID
			}
			actorID = strings.Replace(actorID, "agent:", "agent-", 1)
			if actorKind == "" {
				if message.Role == "assistant" {
					actorKind = "agent"
				} else {
					actorKind = "human"
				}
			}
			if actorKind == "agent" {
				tool := strings.TrimPrefix(actorID, "agent-")
				_ = s.collab.UpsertAgentProfile(collaboration.AgentProfile{ID: tool, ActorID: actorID, Provider: tool, Available: s.agentAvailable(tool)})
			} else {
				_ = s.collab.EnsureActor(collaboration.Actor{ID: actorID, Kind: actorKind, Name: actorID})
			}
			refs := make([]collaboration.ContextRef, 0, len(message.Context))
			for _, ref := range message.Context {
				refs = append(refs, collaboration.ContextRef{Kind: ref.Kind, EntityID: ref.ID, Label: ref.Label, Route: ref.Route, Snapshot: ref.Snapshot})
			}
			_, _, _ = s.collab.AddMessage(collaboration.Message{ID: id, ConversationID: legacy.ID, ThreadID: message.ThreadID, ReplyToID: message.ReplyToID, ActorID: actorID, ActorKind: actorKind, Content: message.Content, Status: message.Status, AgentTurnID: message.AgentTurnID, CreatedAt: message.Timestamp, Context: refs})
			if message.ID != "" {
				messageIDs[message.ID] = id
			}
		}
		for _, turn := range legacy.ActiveTurns {
			actorID := "agent-" + turn.Tool
			_ = s.collab.UpsertAgentProfile(collaboration.AgentProfile{ID: turn.Tool, ActorID: actorID, Provider: turn.Tool, Available: s.agentAvailable(turn.Tool)})
			messageID := messageIDs[turn.MessageID]
			if messageID == "" {
				messageID = turn.MessageID
			}
			_, _, _ = s.collab.CreateTurn(collaboration.Turn{ID: turn.ID, ConversationID: legacy.ID, MessageID: messageID, AgentID: actorID, Provider: turn.Tool, Model: turn.Model, Status: turn.Status, Error: turn.Error, CreatedAt: turn.StartedAt, StartedAt: turn.StartedAt, CompletedAt: turn.CompletedAt})
		}
	}
	if recovered, err := s.collab.RecoverInFlightTurns(); err == nil && recovered > 0 {
		fmt.Printf("collaboration recovery: marked %d interrupted turn(s)\n", recovered)
	}
}
