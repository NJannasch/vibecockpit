package chat

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

type AsyncResponse struct {
	Message Message `json:"message"`
	Turn    Turn    `json:"turn"`
	Turns   []Turn  `json:"turns,omitempty"`
}

func (m *Manager) SendMessageAsync(ctx context.Context, id string, opts SendOpts) (*AsyncResponse, error) {
	if strings.TrimSpace(opts.Content) == "" {
		return nil, fmt.Errorf("content is required")
	}
	m.mu.Lock()
	c, err := m.loadChat(id)
	if err != nil {
		m.mu.Unlock()
		return nil, err
	}
	tool := opts.Tool
	if tool == "" {
		tool = c.Tool
	}
	agentTools := append([]string(nil), opts.Tools...)
	if len(agentTools) == 0 {
		agentTools = append(agentTools, c.AgentTools...)
	}
	if len(agentTools) == 0 {
		agentTools = []string{tool}
	}
	model := opts.Model
	if model == "" {
		model = c.Model
	}
	now := time.Now().UTC()
	message := Message{
		ID: opts.MessageID, Role: "user", Content: strings.TrimSpace(opts.Content),
		Timestamp: now.Format(time.RFC3339), Tool: tool, Model: model,
		AuthorID: "local-user", AuthorKind: "human", Status: "sent",
		Context: append([]ContextRef(nil), opts.Context...),
	}
	if message.ID == "" {
		message.ID = messageID()
	}
	message.ThreadID = opts.ThreadID
	message.ReplyToID = opts.ReplyToID
	turns := make([]Turn, 0, len(agentTools))
	for _, agentTool := range agentTools {
		if agentTool == "" {
			continue
		}
		turns = append(turns, Turn{ID: turnID(), MessageID: message.ID, Status: "queued", Tool: agentTool, Model: model, Project: c.Project})
	}
	if len(turns) == 0 {
		turns = []Turn{{ID: turnID(), MessageID: message.ID, Status: "queued", Tool: tool, Model: model, Project: c.Project}}
	}
	c.Messages = append(c.Messages, message)
	c.ActiveTurns = append(c.ActiveTurns, turns...)
	c.UpdatedAt = now.Format(time.RFC3339)
	mcpServers := opts.MCPServers
	if mcpServers == nil {
		mcpServers = c.MCPServers
	}
	for _, turn := range turns {
		if err := m.ensureMCPWithServers(m.chatDir(id), turn.Tool, mcpServers); err != nil {
			fmt.Fprintf(os.Stderr, "Warning: could not write MCP config for chat: %v\n", err)
		}
	}
	if err := m.saveChat(c); err != nil {
		m.mu.Unlock()
		return nil, err
	}
	m.mu.Unlock()
	for _, turn := range turns {
		m.notifyTurn(id, message, turn)
		turnCtx, cancel := context.WithCancel(ctx)
		m.registerTurn(turn.ID, cancel)
		go m.executeTurn(turnCtx, id, turn, message, c)
	}
	return &AsyncResponse{Message: message, Turn: turns[0], Turns: turns}, nil
}

func (m *Manager) executeTurn(ctx context.Context, chatID string, turn Turn, trigger Message, snapshot *Chat) {
	defer m.unregisterTurn(turn.ID)
	started := time.Now().UTC()
	m.updateTurn(chatID, turn.ID, func(t *Turn) {
		t.Status = "running"
		t.StartedAt = started.Format(time.RFC3339)
	})
	response, err := m.runAgentContext(ctx, m.chatDir(chatID), turn.Tool, turn.Model, m.buildAsyncPrompt(snapshot))
	completed := time.Now().UTC()
	if err != nil {
		if ctx.Err() != nil {
			message := Message{ID: messageID(), Role: "assistant", Content: "Turn cancelled.", Timestamp: completed.Format(time.RFC3339), Tool: turn.Tool, Model: turn.Model, AuthorID: "agent:" + turn.Tool, AuthorKind: "agent", Status: "cancelled", AgentTurnID: turn.ID}
			m.finishTurn(chatID, turn.ID, message, "cancelled", "cancelled")
			return
		}
		message := Message{ID: messageID(), Role: "assistant", Content: "Error: " + err.Error(), Timestamp: completed.Format(time.RFC3339), Tool: turn.Tool, Model: turn.Model, AuthorID: "agent:" + turn.Tool, AuthorKind: "agent", Status: "failed", AgentTurnID: turn.ID}
		m.finishTurn(chatID, turn.ID, message, "failed", err.Error())
		return
	}
	message := Message{ID: messageID(), Role: "assistant", Content: response, Timestamp: completed.Format(time.RFC3339), Tool: turn.Tool, Model: turn.Model, AuthorID: "agent:" + turn.Tool, AuthorKind: "agent", Status: "responded", AgentTurnID: turn.ID}
	m.finishTurn(chatID, turn.ID, message, "responded", "")
}

func (m *Manager) registerTurn(id string, cancel context.CancelFunc) {
	m.turnMu.Lock()
	defer m.turnMu.Unlock()
	m.turnCancels[id] = cancel
}

func (m *Manager) unregisterTurn(id string) {
	m.turnMu.Lock()
	defer m.turnMu.Unlock()
	delete(m.turnCancels, id)
}

func (m *Manager) CancelTurn(chatID, turnID string) error {
	m.mu.Lock()
	c, err := m.loadChat(chatID)
	m.mu.Unlock()
	if err != nil {
		return err
	}
	found := false
	for _, turn := range c.ActiveTurns {
		if turn.ID == turnID && (turn.Status == "queued" || turn.Status == "running") {
			found = true
			break
		}
	}
	if !found {
		return fmt.Errorf("active turn %q not found", turnID)
	}
	m.turnMu.Lock()
	cancel := m.turnCancels[turnID]
	m.turnMu.Unlock()
	if cancel == nil {
		return fmt.Errorf("turn %q is no longer cancellable", turnID)
	}
	cancel()
	return nil
}

func (m *Manager) buildAsyncPrompt(c *Chat) string {
	clone := *c
	clone.Messages = append([]Message(nil), c.Messages...)
	return m.buildPrompt(&clone)
}

func (m *Manager) chatDir(id string) string { return filepath.Join(m.chatsDir, id) }

func (m *Manager) updateTurn(chatID, turnID string, update func(*Turn)) {
	m.mu.Lock()
	c, err := m.loadChat(chatID)
	if err != nil {
		m.mu.Unlock()
		return
	}
	var updated Turn
	var found bool
	for i := range c.ActiveTurns {
		if c.ActiveTurns[i].ID == turnID {
			update(&c.ActiveTurns[i])
			updated = c.ActiveTurns[i]
			found = true
			c.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
			_ = m.saveChat(c)
			break
		}
	}
	observer := m.turnObserver
	m.mu.Unlock()
	if found && observer != nil {
		observer(chatID, Message{ID: updated.MessageID, Role: "user", AuthorID: "local-user", AuthorKind: "human", Status: "sent"}, updated)
	}
}

func (m *Manager) finishTurn(chatID, turnID string, message Message, status, turnError string) {
	m.mu.Lock()
	c, err := m.loadChat(chatID)
	if err != nil {
		m.mu.Unlock()
		return
	}
	now := time.Now().UTC().Format(time.RFC3339)
	var completed Turn
	var found bool
	for i := range c.ActiveTurns {
		if c.ActiveTurns[i].ID == turnID {
			c.ActiveTurns[i].Status = status
			c.ActiveTurns[i].CompletedAt = now
			c.ActiveTurns[i].Error = turnError
			completed = c.ActiveTurns[i]
			found = true
			break
		}
	}
	c.Messages = append(c.Messages, message)
	c.UpdatedAt = now
	_ = m.saveChat(c)
	observer := m.turnObserver
	m.mu.Unlock()
	if found && observer != nil {
		observer(chatID, message, completed)
	}
}

func (m *Manager) notifyTurn(chatID string, message Message, turn Turn) {
	m.mu.Lock()
	observer := m.turnObserver
	m.mu.Unlock()
	if observer != nil {
		observer(chatID, message, turn)
	}
}

var idMu sync.Mutex
var idCounter uint64

func nextID(prefix string) string {
	idMu.Lock()
	defer idMu.Unlock()
	idCounter++
	return fmt.Sprintf("%s-%d-%d", prefix, time.Now().UnixNano(), idCounter)
}

func messageID() string { return nextID("msg") }
func turnID() string    { return nextID("turn") }
