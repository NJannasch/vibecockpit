package web

import (
	"context"
	"fmt"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"strings"

	"time"
	"vibecockpit/internal/audit"
	"vibecockpit/internal/chat"
	"vibecockpit/internal/collaboration"
	"vibecockpit/internal/config"
	"vibecockpit/internal/harness"
	"vibecockpit/internal/provider"
	"vibecockpit/internal/runner"
	"vibecockpit/internal/scanner"
	"vibecockpit/internal/scheduler"
	"vibecockpit/internal/terminal"
)

func newServerState(cfg *config.Config, providers []provider.Provider, opts StartOpts) *server {
	if cfg == nil {
		cfg = config.Default()
	}
	ctx, cancel := context.WithCancel(context.Background())
	isDemo := len(providers) == 1 && providers[0].Name() == "demo"
	s := &server{ctx: ctx, cancel: cancel, cfg: cfg, providers: providers, version: opts.Version, cacheTTL: 10 * time.Second, inventoryTTL: 60 * time.Second, demoMode: isDemo, bindAddr: opts.Bind, authToken: opts.Token, auditLog: audit.NewLogger(), sessionCache: newScanCache(providers, ctx), scheduler: scheduler.New(cfg), chatMgr: chat.NewManager(cfg), ghSync: harness.NewGitHubSync(cfg), dispatcher: harness.NewDispatcher(cfg), webhooks: harness.NewWebhookReceiver(cfg), terminals: terminal.New(8), lastSeenAgents: make(map[string]string), schedulerThreads: make(map[string]string), secretScanner: func() *scanner.Scanner {
		if cfg.EnableScanner {
			return scanner.New(providers, scanner.Config{SkipRules: cfg.ScanSkipRules, ExtraHints: cfg.ScanExtraHints})
		}
		return nil
	}()}
	s.collabHub = newCollaborationHub()
	if store, err := collaboration.Open(""); err == nil {
		s.collab = store
		s.collab.SetEventHandler(s.publishCollaboration)
		for _, tool := range runner.SupportedTools() {
			tc := runner.ToolConfigFor(tool)
			_ = s.collab.UpsertAgentProfile(collaboration.AgentProfile{
				ID: tool, ActorID: "agent-" + tool, Provider: tool,
				Available: runner.ResolveBin(cfg, tool, tc.Bin) != "",
			})
		}
	} else {
		fmt.Fprintf(os.Stderr, "collaboration store disabled: %v\n", err)
	}
	s.scheduler.SetRunObserver(s.handleSchedulerRunEvent)
	runner.SetRunObserver(s.handleRunnerRunEvent)
	s.webhooks.SetEventObserver(s.handleGitHubWebhookEvent)
	s.migrateLegacyChats()
	if s.collab != nil {
		s.chatMgr.SetTurnObserver(func(chatID string, message chat.Message, turn chat.Turn) {
			if !s.collab.HasConversation(chatID) {
				return
			}
			turn = s.enrichChatTurnTelemetry(turn)
			durableTurn := collaboration.Turn{
				ID: turn.ID, ConversationID: chatID, MessageID: turn.MessageID,
				AgentID: "agent-" + turn.Tool, Provider: turn.Tool, Model: turn.Model,
				Project: turn.Project, SessionID: turn.SessionID, CostUSD: turn.CostUSD,
				Status: turn.Status, Error: turn.Error, Progress: turn.Progress, CreatedAt: time.Now().UTC().Format(time.RFC3339Nano),
				StartedAt: turn.StartedAt, CompletedAt: turn.CompletedAt,
			}
			if turn.Status == "queued" {
				if _, _, err := s.collab.CreateTurn(durableTurn); err != nil {
					fmt.Fprintf(os.Stderr, "collaboration turn projection failed: %v\n", err)
				}
				if conversation, _, err := s.collab.GetConversation(chatID, localActorID); err == nil {
					refs := make([]collaboration.ContextRef, 0, len(message.Context))
					if durableMessage, messageErr := s.collab.GetMessage(message.ID, localActorID); messageErr == nil {
						refs = durableMessage.Context
					} else {
						for _, ref := range message.Context {
							refs = append(refs, collaboration.ContextRef{Kind: ref.Kind, EntityID: ref.ID, Label: ref.Label, Route: ref.Route, Snapshot: ref.Snapshot})
						}
					}
					manifest := collaboration.BuildContextManifest(conversation, collaboration.Message{ID: message.ID, ConversationID: chatID, ActorID: localActorID, ActorKind: "human", Content: message.Content, Context: refs}, turn.ID)
					if _, _, err := s.collab.CreateContextManifest(manifest); err != nil {
						fmt.Fprintf(os.Stderr, "collaboration context manifest failed: %v\n", err)
					}
				}
				_, _, _ = s.collab.SetReaction(turn.MessageID, "agent-"+turn.Tool, "claimed")
				return
			}
			if turn.Status != "running" && message.Role == "assistant" {
				refs := make([]collaboration.ContextRef, 0, len(message.Context))
				for _, ref := range message.Context {
					refs = append(refs, collaboration.ContextRef{Kind: ref.Kind, EntityID: ref.ID, Label: ref.Label, Route: ref.Route, Snapshot: ref.Snapshot})
				}
				if _, _, err := s.collab.AddMessage(collaboration.Message{
					ID: message.ID, ConversationID: chatID, ThreadID: message.ThreadID, ReplyToID: message.ReplyToID,
					ActorID: "agent-" + turn.Tool, ActorKind: "agent", Content: message.Content,
					Status: message.Status, AgentTurnID: turn.ID, CreatedAt: message.Timestamp, Context: refs,
				}); err != nil {
					fmt.Fprintf(os.Stderr, "collaboration agent message projection failed: %v\n", err)
				}
				if triggerMessage, messageErr := s.collab.GetMessage(turn.MessageID, localActorID); messageErr == nil {
					createCollaborationArtifacts(s.collab, chatID, message, triggerMessage, durableTurn)
				}
			}
			_, _, _ = s.collab.UpdateTurn(durableTurn)
			reactionKind := "completed"
			if turn.Status == "failed" {
				reactionKind = "failed"
			} else if turn.Status == "cancelled" || turn.Status == "interrupted" {
				reactionKind = "cancelled"
			}
			_, _, _ = s.collab.SetReaction(turn.MessageID, "agent-"+turn.Tool, reactionKind)
		})
	}
	if s.collab != nil {
		s.chatMgr.SetTurnProgressObserver(func(chatID string, _ chat.Message, turn chat.Turn) {
			if !s.collab.HasConversation(chatID) || turn.Progress == "" {
				return
			}
			_, _, _ = s.collab.UpdateTurn(collaboration.Turn{
				ID: turn.ID, ConversationID: chatID, MessageID: turn.MessageID,
				AgentID: "agent-" + turn.Tool, Provider: turn.Tool, Model: turn.Model,
				Project: turn.Project, SessionID: turn.SessionID, CostUSD: turn.CostUSD,
				Status: turn.Status, Error: turn.Error, Progress: turn.Progress,
				CreatedAt: time.Now().UTC().Format(time.RFC3339Nano),
				StartedAt: turn.StartedAt, CompletedAt: turn.CompletedAt,
			})
		})
	}
	s.terminals.SetEventHandler(func(event terminal.AuditEvent) {
		s.auditLog.Log("terminal."+event.Kind, map[string]any{"initiator": "web", "terminal": event.Info}, nil, 1)
	})
	return s
}

// enrichChatTurnTelemetry correlates a completed local harness turn with the
// existing provider session index. The session cost is intentionally labeled
// as an estimate: direct subprocess execution does not expose provider-native
// billing events or a per-turn token ledger.
func (s *server) enrichChatTurnTelemetry(turn chat.Turn) chat.Turn {
	if s.sessionCache == nil || strings.TrimSpace(turn.Project) == "" {
		return turn
	}
	started, _ := time.Parse(time.RFC3339, turn.StartedAt)
	var best provider.Session
	found := false
	for _, session := range s.sessionCache.getSessions(false) {
		if session.Provider != turn.Tool || session.ProjectPath != turn.Project || session.EstCostUSD <= 0 {
			continue
		}
		if !started.IsZero() && !session.Modified.IsZero() && session.Modified.Before(started) {
			continue
		}
		if !found || session.Modified.After(best.Modified) {
			best, found = session, true
		}
	}
	if found {
		turn.SessionID = best.ID
		turn.CostUSD = best.EstCostUSD
	}
	return turn
}

func createCollaborationArtifacts(store *collaboration.Store, chatID string, reply chat.Message, trigger collaboration.Message, turn collaboration.Turn) {
	message := collaboration.Message{ID: reply.ID, ConversationID: chatID, ThreadID: reply.ThreadID, ReplyToID: reply.ReplyToID}
	if strings.TrimSpace(turn.SessionID) != "" {
		summary := strings.TrimSpace(turn.Provider)
		if turn.Model != "" {
			summary = firstNonEmpty(summary, turn.Model) + " / " + turn.Model
		}
		if turn.CostUSD > 0 {
			summary = strings.TrimSpace(summary + fmt.Sprintf(" · ~$%.2f session estimate", turn.CostUSD))
		}
		if _, _, err := store.CreateArtifact(collaboration.Artifact{
			ConversationID: chatID, ThreadID: message.ThreadID, MessageID: message.ID, TurnID: turn.ID,
			Kind: "session", Title: "Provider session", EntityID: turn.SessionID,
			Route: "/sessions?session=" + url.QueryEscape(turn.SessionID), Summary: summary,
		}, localActorID); err != nil {
			fmt.Fprintf(os.Stderr, "collaboration session artifact projection failed: %v\n", err)
		}
	}
	for _, ref := range trigger.Context {
		if !ref.Resolved || !ref.Authorized || strings.TrimSpace(ref.EntityID) == "" {
			continue
		}
		kind := strings.ToLower(strings.TrimSpace(ref.Kind))
		artifactKind := "link"
		switch {
		case kind == "terminal" || strings.HasPrefix(kind, "terminal_"):
			artifactKind = "terminal"
		case kind == "agent_run" || kind == "run":
			artifactKind = "report"
		case kind == "finding" || kind == "board_task" || kind == "session":
			artifactKind = kind
		}
		sensitivity := "normal"
		if ref.Sensitive {
			sensitivity = "sensitive"
		}
		_, _, err := store.CreateArtifact(collaboration.Artifact{
			ConversationID: chatID, ThreadID: message.ThreadID, MessageID: message.ID, TurnID: turn.ID,
			Kind: artifactKind, Title: ref.Label, EntityID: ref.EntityID, Route: ref.Route,
			Sensitivity: sensitivity, Summary: ref.Snapshot,
		}, localActorID)
		if err != nil {
			fmt.Fprintf(os.Stderr, "collaboration artifact projection failed: %v\n", err)
		}
	}
}

// NewServer constructs the application handler without binding a listener or
// starting background loops. It is intended for embedding and HTTP contract
// tests; Start adds production lifecycle and network binding around the same
// server state.
func NewServer(cfg *config.Config, providers []provider.Provider, opts StartOpts) (http.Handler, func() error, error) {
	s := newServerState(cfg, providers, opts)
	mux := http.NewServeMux()
	s.registerRoutes(mux)
	sub, err := fs.Sub(staticFiles, "static")
	if err != nil {
		return nil, nil, err
	}
	mux.Handle("/", spaHandler(http.FS(sub)))
	return bearerAuthMiddleware(opts.Token, mux), s.Close, nil
}
