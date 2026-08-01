package chat

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"vibecockpit/internal/sanitize"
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
		m.enqueueTurn(ctx, id, turn, message)
	}
	return &AsyncResponse{Message: message, Turn: turns[0], Turns: turns}, nil
}

func (m *Manager) executeTurn(item queuedTurn) {
	defer m.unregisterTurn(item.turn.ID)
	defer m.startNext(item.chatID, item.turn.Tool)
	ctx, chatID, turn, trigger := item.ctx, item.chatID, item.turn, item.message
	m.mu.Lock()
	snapshot, err := m.loadChat(chatID)
	m.mu.Unlock()
	if err != nil {
		message := Message{ID: messageID(), Role: "assistant", Content: "Error: " + err.Error(), Timestamp: time.Now().UTC().Format(time.RFC3339), Tool: turn.Tool, Model: turn.Model, AuthorID: "agent:" + turn.Tool, AuthorKind: "agent", Status: "failed", AgentTurnID: turn.ID, ThreadID: trigger.ThreadID, ReplyToID: trigger.ReplyToID}
		m.finishTurn(chatID, turn.ID, message, "failed", err.Error())
		return
	}
	started := time.Now().UTC()
	m.updateTurn(chatID, turn.ID, func(t *Turn) {
		t.Status = "running"
		t.StartedAt = started.Format(time.RFC3339)
	})
	var progressMu sync.Mutex
	var lastProgress string
	var lastProgressAt time.Time
	progress := func(value string) {
		value = sanitize.Text(strings.TrimSpace(value))
		if len(value) > 360 {
			value = value[:360] + "..."
		}
		if value == "" {
			return
		}
		now := time.Now()
		progressMu.Lock()
		if value == lastProgress || (!lastProgressAt.IsZero() && now.Sub(lastProgressAt) < 400*time.Millisecond) {
			progressMu.Unlock()
			return
		}
		lastProgress, lastProgressAt = value, now
		progressMu.Unlock()
		m.updateTurn(chatID, turn.ID, func(current *Turn) {
			current.Progress = value
		})
	}
	response, err := m.runAgentContext(ctx, m.chatDir(chatID), turn.Tool, turn.Model, m.buildAsyncPrompt(snapshot), progress, turn.SessionID)
	completed := time.Now().UTC()
	if err != nil {
		if ctx.Err() != nil {
			message := Message{ID: messageID(), Role: "assistant", Content: "Turn cancelled.", Timestamp: completed.Format(time.RFC3339), Tool: turn.Tool, Model: turn.Model, AuthorID: "agent:" + turn.Tool, AuthorKind: "agent", Status: "cancelled", AgentTurnID: turn.ID, ThreadID: trigger.ThreadID, ReplyToID: trigger.ReplyToID}
			m.finishTurn(chatID, turn.ID, message, "cancelled", "cancelled")
			return
		}
		message := Message{ID: messageID(), Role: "assistant", Content: "Error: " + err.Error(), Timestamp: completed.Format(time.RFC3339), Tool: turn.Tool, Model: turn.Model, AuthorID: "agent:" + turn.Tool, AuthorKind: "agent", Status: "failed", AgentTurnID: turn.ID, ThreadID: trigger.ThreadID, ReplyToID: trigger.ReplyToID}
		m.finishTurn(chatID, turn.ID, message, "failed", err.Error())
		return
	}
	message := Message{ID: messageID(), Role: "assistant", Content: response, Timestamp: completed.Format(time.RFC3339), Tool: turn.Tool, Model: turn.Model, AuthorID: "agent:" + turn.Tool, AuthorKind: "agent", Status: "responded", AgentTurnID: turn.ID, ThreadID: trigger.ThreadID, ReplyToID: trigger.ReplyToID}
	m.finishTurn(chatID, turn.ID, message, "responded", "")
}

func (m *Manager) registerTurn(id string, cancel context.CancelFunc) {
	m.turnMu.Lock()
	defer m.turnMu.Unlock()
	m.turnCancels[id] = cancel
}

func turnQueueKey(chatID, tool string) string { return chatID + "\x00" + tool }

func (m *Manager) enqueueTurn(parent context.Context, chatID string, turn Turn, message Message) {
	ctx, cancel := context.WithCancel(parent)
	m.registerTurn(turn.ID, cancel)
	item := queuedTurn{ctx: ctx, chatID: chatID, turn: turn, message: message}
	key := turnQueueKey(chatID, turn.Tool)
	m.turnMu.Lock()
	m.turnQueues[key] = append(m.turnQueues[key], item)
	start := !m.turnRunning[key]
	if start {
		m.turnRunning[key] = true
		// The item being launched is no longer waiting in the queue. Keeping
		// only later submissions here prevents the completion handoff from
		// executing the current turn a second time.
		delete(m.turnQueues, key)
	}
	m.turnMu.Unlock()
	if start {
		go m.executeTurn(item)
	}
}

func (m *Manager) startNext(chatID, tool string) {
	key := turnQueueKey(chatID, tool)
	m.turnMu.Lock()
	queue := m.turnQueues[key]
	if len(queue) == 0 {
		delete(m.turnQueues, key)
		m.turnRunning[key] = false
		m.turnMu.Unlock()
		return
	}
	item := queue[0]
	if len(queue) == 1 {
		delete(m.turnQueues, key)
	} else {
		m.turnQueues[key] = queue[1:]
	}
	m.turnMu.Unlock()
	go m.executeTurn(item)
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
	var previous Turn
	var found bool
	for i := range c.ActiveTurns {
		if c.ActiveTurns[i].ID == turnID {
			previous = c.ActiveTurns[i]
			update(&c.ActiveTurns[i])
			updated = c.ActiveTurns[i]
			found = true
			c.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
			_ = m.saveChat(c)
			break
		}
	}
	observer := m.turnObserver
	progressObserver := m.progressObserver
	m.mu.Unlock()
	if !found {
		return
	}
	message := Message{ID: updated.MessageID, Role: "user", AuthorID: "local-user", AuthorKind: "human", Status: "sent"}
	if observer != nil && updated.Status != previous.Status {
		observer(chatID, message, updated)
	}
	if progressObserver != nil && updated.Progress != "" && updated.Progress != previous.Progress {
		progressObserver(chatID, message, updated)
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
