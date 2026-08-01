package chat

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"vibecockpit/internal/config"
	"vibecockpit/internal/runner"
)

type Message struct {
	ID          string       `json:"id,omitempty"`
	Role        string       `json:"role"`
	Content     string       `json:"content"`
	Timestamp   string       `json:"timestamp"`
	Tool        string       `json:"tool,omitempty"`
	Model       string       `json:"model,omitempty"`
	AuthorID    string       `json:"authorId,omitempty"`
	AuthorKind  string       `json:"authorKind,omitempty"`
	Status      string       `json:"status,omitempty"`
	AgentTurnID string       `json:"agentTurnId,omitempty"`
	ThreadID    string       `json:"threadId,omitempty"`
	ReplyToID   string       `json:"replyToId,omitempty"`
	Context     []ContextRef `json:"context,omitempty"`
}

type ContextRef struct {
	Kind     string `json:"kind"`
	ID       string `json:"id,omitempty"`
	Label    string `json:"label"`
	Route    string `json:"route,omitempty"`
	Snapshot string `json:"snapshot,omitempty"`
}

type Turn struct {
	ID               string  `json:"id"`
	MessageID        string  `json:"messageId"`
	Status           string  `json:"status"`
	Tool             string  `json:"tool"`
	Model            string  `json:"model,omitempty"`
	Project          string  `json:"project,omitempty"`
	SessionID        string  `json:"sessionId,omitempty"`
	CostUSD          float64 `json:"costUsd,omitempty"`
	InputTokens      int64   `json:"inputTokens,omitempty"`
	OutputTokens     int64   `json:"outputTokens,omitempty"`
	CacheReadTokens  int64   `json:"cacheReadTokens,omitempty"`
	CacheWriteTokens int64   `json:"cacheWriteTokens,omitempty"`
	ReasoningTokens  int64   `json:"reasoningTokens,omitempty"`
	TotalTokens      int64   `json:"totalTokens,omitempty"`
	StartedAt        string  `json:"startedAt,omitempty"`
	CompletedAt      string  `json:"completedAt,omitempty"`
	Error            string  `json:"error,omitempty"`
	Progress         string  `json:"progress,omitempty"`
}

type Participant struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Kind  string `json:"kind"`
	Tool  string `json:"tool,omitempty"`
	Model string `json:"model,omitempty"`
}

type Chat struct {
	ID            string        `json:"id"`
	Name          string        `json:"name"`
	Tool          string        `json:"tool"`
	Model         string        `json:"model"`
	Project       string        `json:"project,omitempty"`
	MCPServers    []string      `json:"mcpServers,omitempty"`
	Messages      []Message     `json:"messages"`
	Kind          string        `json:"kind,omitempty"`
	Participants  []Participant `json:"participants,omitempty"`
	AgentTools    []string      `json:"agentTools,omitempty"`
	Watchers      []string      `json:"watchers,omitempty"`
	WatcherEvents []string      `json:"watcherEvents,omitempty"`
	ActiveTurns   []Turn        `json:"activeTurns,omitempty"`
	CreatedAt     string        `json:"createdAt"`
	UpdatedAt     string        `json:"updatedAt"`
}

type SendOpts struct {
	Content    string       `json:"content"`
	ThreadID   string       `json:"threadId,omitempty"`
	ReplyToID  string       `json:"replyToId,omitempty"`
	MessageID  string       `json:"-"`
	Tool       string       `json:"tool,omitempty"`
	Model      string       `json:"model,omitempty"`
	MCPServers []string     `json:"mcpServers,omitempty"`
	Context    []ContextRef `json:"context,omitempty"`
	SessionID  string       `json:"sessionId,omitempty"`
	Tools      []string     `json:"tools,omitempty"`
}

type Manager struct {
	mu               sync.Mutex
	chatsDir         string
	cfg              *config.Config
	turnMu           sync.Mutex
	turnCancels      map[string]context.CancelFunc
	turnQueues       map[string][]queuedTurn
	turnRunning      map[string]bool
	turnObserver     func(string, Message, Turn)
	progressObserver func(string, Message, Turn)
}

type queuedTurn struct {
	ctx     context.Context
	chatID  string
	turn    Turn
	message Message
}

func NewManager(cfg *config.Config) *Manager {
	return &Manager{
		chatsDir:    chatsDir(),
		cfg:         cfg,
		turnCancels: make(map[string]context.CancelFunc),
		turnQueues:  make(map[string][]queuedTurn),
		turnRunning: make(map[string]bool),
	}
}

func chatsDir() string {
	if xdg := os.Getenv("XDG_CONFIG_HOME"); xdg != "" {
		return filepath.Join(xdg, "vibecockpit", "chats")
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".config", "vibecockpit", "chats")
}

func (m *Manager) ListChats() ([]Chat, error) {
	entries, err := os.ReadDir(m.chatsDir)
	if err != nil {
		if os.IsNotExist(err) {
			return []Chat{}, nil
		}
		return nil, err
	}

	var chats []Chat
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		c, err := m.loadChat(e.Name())
		if err != nil {
			continue
		}
		chats = append(chats, *c)
	}
	return chats, nil
}

func (m *Manager) GetChat(id string) (*Chat, error) {
	return m.loadChat(id)
}

// SetAgentTools updates the durable activation roster for a chat projection.
func (m *Manager) SetAgentTools(id string, tools []string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	c, err := m.loadChat(id)
	if err != nil {
		return err
	}
	seen := make(map[string]struct{}, len(tools))
	c.AgentTools = c.AgentTools[:0]
	for _, tool := range tools {
		tool = strings.TrimSpace(tool)
		if tool == "" {
			continue
		}
		key := strings.ToLower(tool)
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}
		c.AgentTools = append(c.AgentTools, tool)
	}
	c.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
	return m.saveChat(c)
}

// SetAgentWatchers updates the durable projection used by channel/group
// activation. Watchers are intentionally separate from membership: an agent
// can be linked to a room but only watch it when explicitly configured.
func (m *Manager) SetAgentWatchers(id string, watchers []string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	c, err := m.loadChat(id)
	if err != nil {
		return err
	}
	seen := make(map[string]struct{}, len(watchers))
	c.Watchers = c.Watchers[:0]
	for _, watcher := range watchers {
		watcher = strings.TrimSpace(watcher)
		if watcher == "" {
			continue
		}
		key := strings.ToLower(watcher)
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}
		c.Watchers = append(c.Watchers, watcher)
	}
	sort.Strings(c.Watchers)
	c.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
	return m.saveChat(c)
}

// SetWatcherEvents updates the durable event filter for the watcher roster.
// An empty list means all supported event types for backward compatibility.
func (m *Manager) SetWatcherEvents(id string, events []string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	c, err := m.loadChat(id)
	if err != nil {
		return err
	}
	seen := make(map[string]struct{}, len(events))
	c.WatcherEvents = c.WatcherEvents[:0]
	for _, event := range events {
		event = strings.ToLower(strings.TrimSpace(event))
		if event == "" {
			continue
		}
		if _, ok := seen[event]; ok {
			continue
		}
		seen[event] = struct{}{}
		c.WatcherEvents = append(c.WatcherEvents, event)
	}
	sort.Strings(c.WatcherEvents)
	c.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
	return m.saveChat(c)
}

func (m *Manager) CreateChat(name, tool, model, project string, mcpServers []string) (*Chat, error) {
	return m.CreateChatWithOptions(name, tool, model, project, mcpServers, "dm", nil)
}

func (m *Manager) CreateChatWithOptions(name, tool, model, project string, mcpServers []string, kind string, agentTools []string) (*Chat, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	id := generateID(name)
	chatDir := filepath.Join(m.chatsDir, id)

	if _, err := os.Stat(chatDir); err == nil {
		id = fmt.Sprintf("%s-%d", id, time.Now().Unix())
		chatDir = filepath.Join(m.chatsDir, id)
	}

	if err := os.MkdirAll(chatDir, 0755); err != nil {
		return nil, err
	}

	if tool == "" {
		tool = "claude"
	}
	if mcpServers == nil {
		mcpServers = []string{"vibecockpit"}
	}
	if kind == "" {
		kind = "dm"
	}
	if len(agentTools) == 0 {
		agentTools = []string{tool}
	}
	now := time.Now().UTC().Format(time.RFC3339)
	c := &Chat{
		ID:           id,
		Name:         name,
		Tool:         tool,
		Model:        model,
		Project:      project,
		MCPServers:   mcpServers,
		Messages:     []Message{},
		Kind:         kind,
		Participants: []Participant{{ID: "local-user", Name: "You", Kind: "human"}},
		AgentTools:   agentTools,
		CreatedAt:    now,
		UpdatedAt:    now,
	}

	if err := m.ensureMCP(chatDir, tool); err != nil {
		fmt.Fprintf(os.Stderr, "Warning: could not write MCP config for chat: %v\n", err)
	}

	return c, m.saveChat(c)
}

func (m *Manager) DeleteChat(id string) error {
	chatDir := filepath.Join(m.chatsDir, id)
	if _, err := os.Stat(chatDir); os.IsNotExist(err) {
		return fmt.Errorf("chat %q not found", id)
	}
	return os.RemoveAll(chatDir)
}

// CreateChatWithID creates a legacy-compatible chat directory for a durable
// collaboration conversation. Existing chats are returned unchanged.
func (m *Manager) CreateChatWithID(id, name, tool, model, project string, mcpServers []string, kind string, agentTools []string) (*Chat, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if c, err := m.loadChat(id); err == nil {
		return c, nil
	}
	if id == "" {
		return nil, fmt.Errorf("chat id is required")
	}
	if tool == "" {
		tool = "claude"
	}
	if kind == "" {
		kind = "dm"
	}
	if len(agentTools) == 0 {
		agentTools = []string{tool}
	}
	if mcpServers == nil {
		mcpServers = []string{"vibecockpit"}
	}
	if err := os.MkdirAll(filepath.Join(m.chatsDir, id), 0755); err != nil {
		return nil, err
	}
	now := time.Now().UTC().Format(time.RFC3339)
	c := &Chat{ID: id, Name: name, Tool: tool, Model: model, Project: project, MCPServers: mcpServers, Messages: []Message{}, Kind: kind, Participants: []Participant{{ID: "local-user", Name: "You", Kind: "human"}}, AgentTools: agentTools, CreatedAt: now, UpdatedAt: now}
	if err := m.ensureMCP(filepath.Join(m.chatsDir, id), tool); err != nil {
		fmt.Fprintf(os.Stderr, "Warning: could not write MCP config for chat: %v\n", err)
	}
	return c, m.saveChat(c)
}

func (m *Manager) SetTurnObserver(observer func(string, Message, Turn)) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.turnObserver = observer
}

func (m *Manager) SetTurnProgressObserver(observer func(string, Message, Turn)) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.progressObserver = observer
}

func (m *Manager) SendMessage(id string, opts SendOpts) (*Message, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	c, err := m.loadChat(id)
	if err != nil {
		return nil, err
	}

	tool := opts.Tool
	if tool == "" {
		tool = c.Tool
	}
	model := opts.Model
	if model == "" {
		model = c.Model
	}

	now := time.Now().UTC().Format(time.RFC3339)
	userMsg := Message{Role: "user", Content: opts.Content, Timestamp: now, Tool: tool, Model: model}
	c.Messages = append(c.Messages, userMsg)

	chatDir := filepath.Join(m.chatsDir, id)

	mcpServers := opts.MCPServers
	if mcpServers == nil {
		mcpServers = c.MCPServers
	}
	if err := m.ensureMCPWithServers(chatDir, tool, mcpServers); err != nil {
		fmt.Fprintf(os.Stderr, "Warning: could not write MCP config for chat: %v\n", err)
	}

	prompt := m.buildPrompt(c)
	response, err := m.runAgent(chatDir, tool, model, prompt)
	if err != nil {
		c.UpdatedAt = now
		_ = m.saveChat(c)
		return nil, fmt.Errorf("agent error: %w", err)
	}

	assistantMsg := Message{
		Role:      "assistant",
		Content:   response,
		Timestamp: time.Now().UTC().Format(time.RFC3339),
		Tool:      tool,
		Model:     model,
	}
	c.Messages = append(c.Messages, assistantMsg)
	c.UpdatedAt = time.Now().UTC().Format(time.RFC3339)

	if err := m.saveChat(c); err != nil {
		return nil, err
	}
	return &assistantMsg, nil
}

func (m *Manager) buildPrompt(c *Chat) string {
	var parts []string

	parts = append(parts, "You are in an interactive chat session. Format your responses in Markdown. You have access to VibeCockpit MCP tools for managing boards, tasks, scheduled jobs, sessions, and costs. Use them when the user asks you to create tickets, schedule jobs, check status, etc. You can also create and edit files in the working directory.\n")

	if c.Project != "" {
		parts = append(parts, fmt.Sprintf("Working directory: %s\n", c.Project))
	}

	if len(c.Messages) > 1 {
		parts = append(parts, "Conversation so far:")
		limit := len(c.Messages)
		if limit > 20 {
			limit = 20
			parts = append(parts, fmt.Sprintf("(showing last %d messages)\n", limit))
		}
		for _, msg := range c.Messages[len(c.Messages)-limit:] {
			prefix := "User"
			if msg.Role == "assistant" {
				prefix = "Assistant"
			}
			content := msg.Content
			if len(content) > 500 {
				content = content[:500] + "..."
			}
			if context := formatContext(msg.Context); context != "" {
				content += "\nAttached context:\n" + context
			}
			parts = append(parts, fmt.Sprintf("%s: %s", prefix, content))
		}
		parts = append(parts, "\nRespond to the latest user message above.")
	} else {
		latest := c.Messages[len(c.Messages)-1]
		content := "User: " + latest.Content
		if context := formatContext(latest.Context); context != "" {
			content += "\nAttached context:\n" + context
		}
		parts = append(parts, content)
		parts = append(parts, "\nRespond to the user's message.")
	}

	return strings.Join(parts, "\n")
}

func formatContext(refs []ContextRef) string {
	if len(refs) == 0 {
		return ""
	}
	parts := make([]string, 0, len(refs))
	for _, ref := range refs {
		label := strings.TrimSpace(ref.Label)
		if label == "" {
			label = strings.TrimSpace(ref.ID)
		}
		if label == "" {
			label = "context"
		}
		kind := strings.TrimSpace(ref.Kind)
		if kind == "" {
			kind = "reference"
		}
		snapshot := strings.TrimSpace(ref.Snapshot)
		if len(snapshot) > 2000 {
			snapshot = snapshot[:2000] + "..."
		}
		if snapshot == "" {
			parts = append(parts, fmt.Sprintf("- %s (%s)", label, kind))
		} else {
			parts = append(parts, fmt.Sprintf("- %s (%s): %s", label, kind, snapshot))
		}
	}
	return strings.Join(parts, "\n")
}

func (m *Manager) runAgent(chatDir, tool, model, prompt string) (string, error) {
	return m.runAgentContext(context.Background(), chatDir, tool, model, prompt, nil, "")
}

func (m *Manager) runAgentContext(ctx context.Context, chatDir, tool, model, prompt string, progress func(string), sessionID string) (string, error) {
	tc := runner.ToolConfigFor(tool)
	binPath := runner.ResolveBin(m.cfg, tool, tc.Bin)
	if binPath == "" {
		return "", fmt.Errorf("could not find %q in PATH", tc.Bin)
	}

	args := runner.BuildArgsWithSession(tc, model, prompt, false, sessionID)
	cmd := exec.CommandContext(ctx, binPath, args...)
	cmd.Dir = chatDir
	cmd.Env = runner.BuildEnvForChat(m.cfg, binPath)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return "", err
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		return "", err
	}
	if err := cmd.Start(); err != nil {
		return "", err
	}

	var output bytes.Buffer
	var outputMu sync.Mutex
	record := func(reader io.Reader) {
		scanner := bufio.NewScanner(reader)
		scanner.Buffer(make([]byte, 4096), 256*1024)
		for scanner.Scan() {
			line := scanner.Text()
			outputMu.Lock()
			output.WriteString(line)
			output.WriteByte('\n')
			outputMu.Unlock()
			if progress != nil {
				if trimmed := strings.TrimSpace(line); trimmed != "" {
					progress(trimmed)
				}
			}
		}
	}
	var readers sync.WaitGroup
	readers.Add(2)
	go func() { defer readers.Done(); record(stdout) }()
	go func() { defer readers.Done(); record(stderr) }()
	waitErr := cmd.Wait()
	readers.Wait()

	response := strings.TrimSpace(output.String())
	if waitErr != nil {
		if response != "" {
			return response, nil
		}
		return "", waitErr
	}
	return response, nil
}

func (m *Manager) ensureMCP(chatDir, tool string) error {
	tc := runner.ToolConfigFor(tool)
	return runner.EnsureMCPConfigPublic(chatDir, tc)
}

func (m *Manager) ensureMCPWithServers(chatDir, tool string, _ []string) error {
	tc := runner.ToolConfigFor(tool)
	return runner.EnsureMCPConfigPublic(chatDir, tc)
}

func (m *Manager) loadChat(id string) (*Chat, error) {
	path := filepath.Join(m.chatsDir, id, "chat.json")
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var c Chat
	if err := json.Unmarshal(data, &c); err != nil {
		return nil, err
	}
	return &c, nil
}

func (m *Manager) saveChat(c *Chat) error {
	dir := filepath.Join(m.chatsDir, c.ID)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, "chat.json"), data, 0644)
}

type ChatFile struct {
	Name     string `json:"name"`
	Path     string `json:"path"`
	Size     int64  `json:"size"`
	Modified string `json:"modified"`
	IsDir    bool   `json:"isDir"`
}

func (m *Manager) ListFiles(id string) ([]ChatFile, error) {
	chatDir := filepath.Join(m.chatsDir, id)
	if _, err := os.Stat(chatDir); os.IsNotExist(err) {
		return nil, fmt.Errorf("chat %q not found", id)
	}

	var files []ChatFile
	entries, err := os.ReadDir(chatDir)
	if err != nil {
		return nil, err
	}
	for _, e := range entries {
		name := e.Name()
		if name == "chat.json" || name == ".mcp.json" || strings.HasPrefix(name, ".") {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		files = append(files, ChatFile{
			Name:     name,
			Path:     filepath.Join(chatDir, name),
			Size:     info.Size(),
			Modified: info.ModTime().UTC().Format(time.RFC3339),
			IsDir:    e.IsDir(),
		})
	}
	return files, nil
}

func (m *Manager) ReadFile(id, filename string) (string, error) {
	chatDir := filepath.Join(m.chatsDir, id)
	path := filepath.Join(chatDir, filepath.Clean(filename))
	if !strings.HasPrefix(path, chatDir) {
		return "", fmt.Errorf("invalid path")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	if len(data) > 512*1024 {
		data = data[:512*1024]
	}
	return string(data), nil
}

func generateID(name string) string {
	id := strings.ToLower(name)
	id = strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= '0' && r <= '9' {
			return r
		}
		if r == ' ' || r == '-' || r == '_' {
			return '-'
		}
		return -1
	}, id)
	for strings.Contains(id, "--") {
		id = strings.ReplaceAll(id, "--", "-")
	}
	id = strings.Trim(id, "-")
	if len(id) > 30 {
		id = id[:30]
	}
	if id == "" {
		id = "chat"
	}
	return id
}
