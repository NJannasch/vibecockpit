package web

import (
	"context"
	"encoding/json"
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
	"vibecockpit/internal/sanitize"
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
	s.toolActivityStops = make(map[string]context.CancelFunc)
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
				InputTokens: turn.InputTokens, OutputTokens: turn.OutputTokens, CacheReadTokens: turn.CacheReadTokens, CacheWriteTokens: turn.CacheWriteTokens, ReasoningTokens: turn.ReasoningTokens, TotalTokens: turn.TotalTokens,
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
			if turn.Status == "running" {
				s.startLiveToolActivity(chatID, message, turn)
			} else {
				s.stopLiveToolActivity(turn.ID)
			}
			if turn.Status != "running" && message.Role == "assistant" {
				events := s.providerEventsForTurn(turn)
				refs := make([]collaboration.ContextRef, 0, len(message.Context)+1)
				for _, ref := range message.Context {
					refs = append(refs, collaboration.ContextRef{Kind: ref.Kind, EntityID: ref.ID, Label: ref.Label, Route: ref.Route, Snapshot: ref.Snapshot})
				}
				if len(refs) < 32 {
					refs = append(refs, causalityContextRef(collaboration.Message{ID: turn.MessageID}, durableTurn, events))
				}
				triggerMessage, triggerErr := s.collab.GetMessage(turn.MessageID, localActorID)
				externalConversationID := ""
				if triggerErr == nil {
					externalConversationID = triggerMessage.ExternalConversationID
				}
				if _, _, err := s.collab.AddMessage(collaboration.Message{
					ID: message.ID, ConversationID: chatID, ThreadID: message.ThreadID, ReplyToID: message.ReplyToID,
					ActorID: "agent-" + turn.Tool, ActorKind: "agent", Content: message.Content,
					Status: message.Status, AgentTurnID: turn.ID, CreatedAt: message.Timestamp, Context: refs,
					ExternalConversationID: externalConversationID,
				}); err != nil {
					fmt.Fprintf(os.Stderr, "collaboration agent message projection failed: %v\n", err)
				}
				if triggerErr == nil {
					createCollaborationArtifacts(s.collab, chatID, message, triggerMessage, durableTurn, events)
					if session, ok := s.providerSessionForTurn(turn); ok {
						createUsageArtifact(s.collab, chatID, message, durableTurn, session)
						s.createBehaviorFindingArtifacts(s.collab, chatID, message, durableTurn, session)
					}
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
				InputTokens: turn.InputTokens, OutputTokens: turn.OutputTokens, CacheReadTokens: turn.CacheReadTokens, CacheWriteTokens: turn.CacheWriteTokens, ReasoningTokens: turn.ReasoningTokens, TotalTokens: turn.TotalTokens,
				Status: turn.Status, Error: turn.Error, Progress: turn.Progress,
				CreatedAt: time.Now().UTC().Format(time.RFC3339Nano),
				StartedAt: turn.StartedAt, CompletedAt: turn.CompletedAt,
			})
		})
	}
	s.terminals.SetEventHandler(func(event terminal.AuditEvent) {
		s.auditLog.Log("terminal."+event.Kind, map[string]any{"initiator": "web", "terminal": event.Info}, nil, 1)
	})
	s.startTelegramAdapter()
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
		if session.Provider != turn.Tool || session.ProjectPath != turn.Project {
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
		turn.InputTokens = best.Tokens.InputTokens
		turn.OutputTokens = best.Tokens.OutputTokens
		turn.CacheReadTokens = best.Tokens.CacheReadTokens
		turn.CacheWriteTokens = best.Tokens.CacheWriteTokens
		turn.ReasoningTokens = best.Tokens.ReasoningTokens
		turn.TotalTokens = best.Tokens.TotalTokens
	}
	return turn
}

func (s *server) providerSessionForTurn(turn chat.Turn) (provider.Session, bool) {
	if s.sessionCache == nil || len(s.providers) == 0 || strings.TrimSpace(turn.Tool) == "" {
		return provider.Session{}, false
	}
	var started time.Time
	if turn.StartedAt != "" {
		started, _ = time.Parse(time.RFC3339Nano, turn.StartedAt)
	}
	sessions := s.sessionCache.getSessions(false)
	var session provider.Session
	for _, candidate := range sessions {
		if candidate.Provider != turn.Tool {
			continue
		}
		if turn.SessionID != "" {
			if candidate.ID == turn.SessionID {
				session = candidate
				break
			}
			continue
		}
		if turn.Project != "" && candidate.ProjectPath != turn.Project {
			continue
		}
		if !started.IsZero() && !candidate.Modified.IsZero() && candidate.Modified.Before(started.Add(-2*time.Minute)) {
			continue
		}
		if session.ID == "" || candidate.Modified.After(session.Modified) {
			session = candidate
		}
	}
	if session.ID == "" {
		return provider.Session{}, false
	}
	return session, true
}

func (s *server) providerEventsForTurn(turn chat.Turn) []provider.Event {
	session, ok := s.providerSessionForTurn(turn)
	if !ok {
		return nil
	}
	var started time.Time
	if turn.StartedAt != "" {
		started, _ = time.Parse(time.RFC3339Nano, turn.StartedAt)
	}
	for _, candidate := range s.providers {
		if candidate.Name() != session.Provider {
			continue
		}
		eventProvider, ok := candidate.(provider.EventProvider)
		if !ok {
			return nil
		}
		batch, err := eventProvider.ExtractEvents(s.ctx, session, provider.EventCursor{})
		if err != nil {
			return nil
		}
		result := make([]provider.Event, 0, 64)
		for _, event := range batch.Events {
			if event.Kind != provider.EventToolCall && event.Kind != provider.EventToolResult {
				continue
			}
			if !started.IsZero() && !event.Timestamp.IsZero() && event.Timestamp.Before(started.Add(-2*time.Minute)) {
				continue
			}
			result = append(result, event)
			if len(result) >= 64 {
				return result
			}
		}
		return result
	}
	return nil
}

func causalityContextRef(trigger collaboration.Message, turn collaboration.Turn, events []provider.Event) collaboration.ContextRef {
	toolCalls, sensitiveCalls, externalCalls, resourceCount := 0, 0, 0, 0
	domains := make(map[string]struct{})
	for _, event := range events {
		if event.Kind != provider.EventToolCall {
			continue
		}
		toolCalls++
		if event.Sensitive {
			sensitiveCalls++
		}
		resourceCount += len(event.ResourcePaths)
		if event.ToolCategory == "network" || len(event.ExternalDomains) > 0 {
			externalCalls++
		}
		for _, domain := range event.ExternalDomains {
			if strings.TrimSpace(domain) != "" {
				domains[domain] = struct{}{}
			}
		}
	}
	parts := []string{"message " + shortEvidenceID(trigger.ID), "turn " + shortEvidenceID(turn.ID)}
	parts = append(parts, fmt.Sprintf("%d tool calls", toolCalls))
	if resourceCount > 0 {
		parts = append(parts, fmt.Sprintf("%d resource references", resourceCount))
	}
	if sensitiveCalls > 0 {
		parts = append(parts, fmt.Sprintf("%d sensitive actions", sensitiveCalls))
	}
	if externalCalls > 0 {
		parts = append(parts, fmt.Sprintf("%d external actions", externalCalls))
	}
	if len(domains) > 0 {
		parts = append(parts, fmt.Sprintf("%d external domain(s)", len(domains)))
	}
	parts = append(parts, "temporal correlation only")
	route := "/behavior"
	if turn.Provider != "" && turn.SessionID != "" {
		route = "/behavior/traces/" + url.PathEscape(turn.Provider) + "/" + url.PathEscape(turn.SessionID)
	}
	return collaboration.ContextRef{
		Kind: "causality", EntityID: turn.ID, Label: "Causality chain", Route: route,
		Snapshot: strings.Join(parts, " → "), Source: "behavior", Sensitive: sensitiveCalls > 0,
		Resolved: true, Authorized: true,
	}
}

func shortEvidenceID(value string) string {
	value = strings.TrimSpace(value)
	if len(value) > 12 {
		return value[:12] + "…"
	}
	if value == "" {
		return "unknown"
	}
	return value
}

func toolCallSummary(event provider.Event, result *provider.Event) string {
	parts := make([]string, 0, 3)
	if category := strings.TrimSpace(event.ToolCategory); category != "" {
		parts = append(parts, category)
	}
	if len(event.Arguments) > 0 {
		if raw, err := json.Marshal(event.Arguments); err == nil {
			args := strings.TrimSpace(sanitize.Text(string(raw)))
			if len(args) > 700 {
				args = args[:700] + "..."
			}
			parts = append(parts, args)
		}
	}
	if result != nil {
		status := strings.TrimSpace(result.Status)
		if status == "success" || status == "ok" {
			status = "completed"
		}
		preview := strings.TrimSpace(sanitize.Text(result.ResultPreview))
		if len(preview) > 500 {
			preview = preview[:500] + "..."
		}
		if status != "" {
			parts = append(parts, status)
		}
		if preview != "" {
			parts = append(parts, preview)
		}
	}
	return strings.TrimSpace(strings.Join(parts, " · "))
}

func createToolCallArtifacts(store *collaboration.Store, chatID string, reply chat.Message, turn collaboration.Turn, events []provider.Event) {
	if store == nil || len(events) == 0 {
		return
	}
	results := make(map[string]provider.Event)
	for _, event := range events {
		if event.Kind == provider.EventToolResult && event.ParentCallID != "" {
			results[event.ParentCallID] = event
		}
	}
	routeSession := turn.SessionID
	for _, event := range events {
		if event.Kind != provider.EventToolCall {
			continue
		}
		name := strings.TrimSpace(event.ToolName)
		if name == "" {
			name = "unknown"
		}
		entityID := firstNonEmpty(event.ID, event.CallID)
		if entityID == "" {
			continue
		}
		result, hasResult := results[event.CallID]
		var resultPtr *provider.Event
		if hasResult {
			resultPtr = &result
		}
		status := "observed"
		if hasResult && result.Status == "error" {
			status = "error"
		} else if hasResult {
			status = "completed"
		}
		summary := toolCallSummary(event, resultPtr)
		if summary == "" {
			summary = status
		}
		sensitivity := "normal"
		if event.Sensitive {
			sensitivity = "sensitive"
		}
		if routeSession == "" {
			routeSession = event.SessionID
		}
		route := "/behavior"
		if event.Provider != "" && routeSession != "" {
			route = "/behavior/traces/" + url.PathEscape(event.Provider) + "/" + url.PathEscape(routeSession)
		}
		_, _, _ = store.CreateArtifact(collaboration.Artifact{
			ConversationID: chatID, ThreadID: reply.ThreadID, MessageID: reply.ID, TurnID: turn.ID, Kind: "tool_call",
			Title: "Tool call · " + name, EntityID: entityID,
			Route: route, Sensitivity: sensitivity, Summary: summary,
		}, localActorID)
	}
}

func createCollaborationArtifacts(store *collaboration.Store, chatID string, reply chat.Message, trigger collaboration.Message, turn collaboration.Turn, events []provider.Event) {
	message := collaboration.Message{ID: reply.ID, ConversationID: chatID, ThreadID: reply.ThreadID, ReplyToID: reply.ReplyToID}
	causality := causalityContextRef(trigger, turn, events)
	if causality.EntityID != "" {
		_, _, _ = store.CreateArtifact(collaboration.Artifact{
			ConversationID: chatID, ThreadID: message.ThreadID, MessageID: message.ID, TurnID: turn.ID,
			Kind: "causality", Title: causality.Label, EntityID: causality.EntityID, Route: causality.Route,
			Sensitivity: map[bool]string{true: "sensitive", false: "normal"}[causality.Sensitive], Summary: causality.Snapshot,
		}, localActorID)
	}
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
			Route: "/sessions?q=" + url.QueryEscape(turn.SessionID), Summary: summary,
		}, localActorID); err != nil {
			fmt.Fprintf(os.Stderr, "collaboration session artifact projection failed: %v\n", err)
		}
	}
	createToolCallArtifacts(store, chatID, reply, turn, events)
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
		case kind == "finding" || kind == "board_task" || kind == "session" || kind == "policy":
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

func createUsageArtifact(store *collaboration.Store, chatID string, reply chat.Message, turn collaboration.Turn, session provider.Session) {
	if store == nil || session.ID == "" || session.Tokens.TotalTokens == 0 {
		return
	}
	summary := fmt.Sprintf("%d total tokens", session.Tokens.TotalTokens)
	if session.Tokens.InputTokens > 0 || session.Tokens.OutputTokens > 0 {
		summary = fmt.Sprintf("%d input · %d output · %d total", session.Tokens.InputTokens, session.Tokens.OutputTokens, session.Tokens.TotalTokens)
	}
	if session.Tokens.CacheReadTokens > 0 || session.Tokens.CacheWriteTokens > 0 {
		summary += fmt.Sprintf(" · cache %d read / %d write", session.Tokens.CacheReadTokens, session.Tokens.CacheWriteTokens)
	}
	if session.EstCostUSD > 0 {
		summary += fmt.Sprintf(" · ~$%.4f estimated", session.EstCostUSD)
	}
	_, _, _ = store.CreateArtifact(collaboration.Artifact{
		ConversationID: chatID, ThreadID: reply.ThreadID, MessageID: reply.ID, TurnID: turn.ID,
		Kind: "usage", Title: "Usage evidence", EntityID: session.ID,
		Route: "/costs?session=" + url.QueryEscape(session.ID), Summary: summary,
	}, localActorID)
}

func (s *server) createBehaviorFindingArtifacts(store *collaboration.Store, chatID string, reply chat.Message, turn collaboration.Turn, session provider.Session) {
	if s == nil || s.behavior == nil || store == nil || session.ID == "" {
		return
	}
	findings, err := s.behavior.Findings(500)
	if err != nil {
		return
	}
	for _, finding := range findings {
		if finding.Provider != session.Provider || finding.SessionID != session.ID || finding.ID == "" {
			continue
		}
		sensitivity := "normal"
		lowerType := strings.ToLower(finding.Type + " " + finding.Title)
		if strings.Contains(lowerType, "sensitive") || strings.Contains(lowerType, "secret") {
			sensitivity = "sensitive"
		}
		summary := finding.Severity + " · " + sanitize.Text(finding.Detail)
		_, _, _ = store.CreateArtifact(collaboration.Artifact{
			ConversationID: chatID, ThreadID: reply.ThreadID, MessageID: reply.ID, TurnID: turn.ID,
			Kind: "finding", Title: finding.Title, EntityID: finding.ID,
			Route:       "/behavior/traces/" + url.PathEscape(finding.Provider) + "/" + url.PathEscape(finding.SessionID) + "?finding=" + url.QueryEscape(finding.ID),
			Sensitivity: sensitivity, Summary: summary,
		}, localActorID)
		// Findings can be watched like reactions and scheduled signals. The
		// external ID makes this projection idempotent across repeated scans.
		if _, err := store.FindMessageByExternal("finding", finding.ID, localActorID); err != nil {
			_ = store.EnsureActor(collaboration.Actor{ID: "system-findings", Kind: "system", Name: "Behavior findings"})
			findingMessage, _, messageErr := store.AddMessage(collaboration.Message{
				ConversationID: chatID, ThreadID: reply.ThreadID, ReplyToID: reply.ID,
				ActorID: "system-findings", ActorKind: "system",
				Content: "Behavior finding detected · " + sanitize.Text(finding.Title) + "\n\nSeverity: " + sanitize.Text(finding.Severity) + "\n" + sanitize.Text(finding.Detail),
				Status:  "needs_review", ExternalSource: "finding", ExternalMessageID: finding.ID,
				Context: []collaboration.ContextRef{{Kind: "finding", EntityID: finding.ID, Label: finding.Title, Route: "/behavior/traces/" + url.PathEscape(finding.Provider) + "/" + url.PathEscape(finding.SessionID) + "?finding=" + url.QueryEscape(finding.ID), Source: "behavior", Sensitive: sensitivity == "sensitive", Resolved: true, Authorized: true}},
			})
			if messageErr == nil {
				s.dispatchWatchersForMessage(chatID, findingMessage, "finding")
			}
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
