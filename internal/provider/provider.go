package provider

import (
	"context"
	"time"
)

// EventCursor identifies the point up to which a provider transcript has been read.
type EventCursor struct {
	SourceVersion string `json:"sourceVersion,omitempty"`
	Offset        int64  `json:"offset,omitempty"`
	Fingerprint   string `json:"fingerprint,omitempty"`
}

type EventKind string

const (
	EventSessionStart EventKind = "session_start"
	EventUserMessage  EventKind = "user_message"
	EventAssistant    EventKind = "assistant_message"
	EventToolCall     EventKind = "tool_call"
	EventToolResult   EventKind = "tool_result"
	EventDelegation   EventKind = "delegation"
	EventError        EventKind = "error"
	EventSessionEnd   EventKind = "session_end"
)

type Event struct {
	ID              string         `json:"id"`
	Provider        string         `json:"provider"`
	SessionID       string         `json:"sessionId"`
	ParentSessionID string         `json:"parentSessionId,omitempty"`
	AgentID         string         `json:"agentId,omitempty"`
	ParentAgentID   string         `json:"parentAgentId,omitempty"`
	TurnID          string         `json:"turnId,omitempty"`
	TraceID         string         `json:"traceId,omitempty"`
	StepID          string         `json:"stepId,omitempty"`
	ResourcePaths   []string       `json:"resourcePaths,omitempty"`
	ExternalDomains []string       `json:"externalDomains,omitempty"`
	Sensitive       bool           `json:"sensitive,omitempty"`
	Sequence        int64          `json:"sequence"`
	Timestamp       time.Time      `json:"timestamp,omitempty"`
	Kind            EventKind      `json:"kind"`
	ToolName        string         `json:"toolName,omitempty"`
	ToolNamespace   string         `json:"toolNamespace,omitempty"`
	ToolCategory    string         `json:"toolCategory,omitempty"`
	CallID          string         `json:"callId,omitempty"`
	ParentCallID    string         `json:"parentCallId,omitempty"`
	Arguments       map[string]any `json:"arguments,omitempty"`
	Text            string         `json:"text,omitempty"`
	ResultPreview   string         `json:"resultPreview,omitempty"`
	ResultHash      string         `json:"resultHash,omitempty"`
	Status          string         `json:"status,omitempty"`
	DurationMS      int64          `json:"durationMs,omitempty"`
	ErrorType       string         `json:"errorType,omitempty"`
	SourceOffset    int64          `json:"sourceOffset,omitempty"`
}

type EventBatch struct {
	Events      []Event     `json:"events"`
	NextCursor  EventCursor `json:"nextCursor"`
	Complete    bool        `json:"complete"`
	Diagnostics []string    `json:"diagnostics,omitempty"`
}

// EventProvider is optional so existing providers do not need transcript parsing first.
type EventProvider interface {
	ExtractEvents(context.Context, Session, EventCursor) (EventBatch, error)
}

type TokenUsage struct {
	InputTokens      int64 `json:"inputTokens"`
	OutputTokens     int64 `json:"outputTokens"`
	CacheReadTokens  int64 `json:"cacheReadTokens,omitempty"`
	CacheWriteTokens int64 `json:"cacheWriteTokens,omitempty"`
	ReasoningTokens  int64 `json:"reasoningTokens,omitempty"`
	TotalTokens      int64 `json:"totalTokens"`
}

type Session struct {
	ID           string     `json:"id"`
	Provider     string     `json:"provider"`
	ProjectName  string     `json:"projectName"`
	ProjectPath  string     `json:"projectPath"`
	Summary      string     `json:"summary,omitempty"`
	FirstPrompt  string     `json:"firstPrompt,omitempty"`
	Model        string     `json:"model,omitempty"`
	GitBranch    string     `json:"gitBranch,omitempty"`
	MessageCount int        `json:"messageCount"`
	Tokens       TokenUsage `json:"tokens,omitempty"`
	EstCostUSD   float64    `json:"estCostUsd,omitempty"`
	Modified     time.Time  `json:"modified"`
	Created      time.Time  `json:"created"`
	IsActive     bool       `json:"isActive"`
	ActivePID    int        `json:"activePID,omitempty"`
	DataPath     string     `json:"-"`
}

type Provider interface {
	Name() string
	Icon() string
	ScanSessions(ctx context.Context) ([]Session, error)
	ResumeCommand(session Session) (bin string, args []string)
	NewCommand(dir string) (bin string, args []string)
	DeleteSession(sessionID string) error
}
