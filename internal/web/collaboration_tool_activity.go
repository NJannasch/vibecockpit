package web

import (
	"context"
	"fmt"
	"strings"
	"time"

	"vibecockpit/internal/chat"
	"vibecockpit/internal/collaboration"
	"vibecockpit/internal/provider"
)

const liveToolActivityPoll = 750 * time.Millisecond

func (s *server) startLiveToolActivity(chatID string, trigger chat.Message, turn chat.Turn) {
	if s == nil || s.collab == nil || turn.ID == "" || strings.TrimSpace(turn.Tool) == "" {
		return
	}
	s.toolActivityMu.Lock()
	if stop := s.toolActivityStops[turn.ID]; stop != nil {
		stop()
	}
	ctx, cancel := context.WithCancel(s.ctx)
	s.toolActivityStops[turn.ID] = cancel
	s.toolActivityMu.Unlock()
	go s.runLiveToolActivity(ctx, chatID, trigger, turn)
}

func (s *server) stopLiveToolActivity(turnID string) {
	if s == nil || turnID == "" {
		return
	}
	s.toolActivityMu.Lock()
	if stop := s.toolActivityStops[turnID]; stop != nil {
		stop()
		delete(s.toolActivityStops, turnID)
	}
	s.toolActivityMu.Unlock()
}

func (s *server) runLiveToolActivity(ctx context.Context, chatID string, trigger chat.Message, turn chat.Turn) {
	ticker := time.NewTicker(liveToolActivityPoll)
	defer ticker.Stop()
	seen := make(map[string]struct{})
	for {
		events := s.providerEventsForTurn(turn)
		results := make(map[string]provider.Event)
		for _, event := range events {
			if event.Kind == provider.EventToolResult && event.ParentCallID != "" {
				results[event.ParentCallID] = event
			}
		}
		for _, event := range events {
			if event.Kind != provider.EventToolCall {
				continue
			}
			id := firstNonEmpty(event.ID, event.CallID)
			if id == "" {
				continue
			}
			result, hasResult := results[event.CallID]
			seenKey := id
			if hasResult {
				seenKey += ":completed"
			}
			if _, ok := seen[seenKey]; ok {
				continue
			}
			seen[seenKey] = struct{}{}
			var resultPtr *provider.Event
			if hasResult {
				resultPtr = &result
			}
			s.postLiveToolActivity(chatID, trigger, turn, event, resultPtr)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (s *server) postLiveToolActivity(chatID string, trigger chat.Message, turn chat.Turn, event provider.Event, result *provider.Event) {
	name := strings.TrimSpace(event.ToolName)
	if name == "" {
		name = "unknown"
	}
	summary := toolCallSummary(event, result)
	if summary == "" {
		summary = strings.TrimSpace(event.ToolCategory)
	}
	if summary == "" {
		summary = "observed"
	}
	verb := "Using"
	if result != nil {
		verb = "Completed"
		if strings.EqualFold(result.Status, "error") {
			verb = "Failed"
		}
	}
	content := fmt.Sprintf("%s %s · %s", verb, name, summary)
	threadID := firstNonEmpty(trigger.ThreadID, trigger.ID)
	if threadID == "" {
		return
	}
	_, _, _ = s.collab.AddMessage(collaboration.Message{
		ConversationID: chatID,
		ThreadID:       threadID,
		ReplyToID:      threadID,
		ActorID:        "agent-" + turn.Tool,
		ActorKind:      "agent",
		Content:        content,
		Status:         "tool_call",
		AgentTurnID:    turn.ID,
	})
}
