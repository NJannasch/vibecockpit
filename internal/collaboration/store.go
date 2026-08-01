package collaboration

// Package collaboration is the durable local collaboration layer. It keeps
// the event log and the read projections in one SQLite transaction so the UI
// can recover conversations and turn state after a restart.

import (
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode"

	_ "modernc.org/sqlite"
)

const schemaVersion = 1

type Actor struct {
	ID        string `json:"id"`
	Kind      string `json:"kind"`
	Name      string `json:"name"`
	Provider  string `json:"provider,omitempty"`
	Model     string `json:"model,omitempty"`
	CreatedAt string `json:"createdAt"`
}

type AgentProfile struct {
	ID           string   `json:"id"`
	ActorID      string   `json:"actorId"`
	Provider     string   `json:"provider"`
	Model        string   `json:"model,omitempty"`
	Role         string   `json:"role,omitempty"`
	Available    bool     `json:"available"`
	Capabilities []string `json:"capabilities,omitempty"`
	CreatedAt    string   `json:"createdAt"`
}

type Conversation struct {
	ID             string           `json:"id"`
	Kind           string           `json:"kind"`
	Visibility     string           `json:"visibility"`
	Name           string           `json:"name"`
	Topic          string           `json:"topic,omitempty"`
	Project        string           `json:"project,omitempty"`
	Host           string           `json:"host,omitempty"`
	Policy         CapabilityPolicy `json:"policy"`
	CreatedAt      string           `json:"createdAt"`
	UpdatedAt      string           `json:"updatedAt"`
	AgentCount     int              `json:"agentCount"`
	MessageCount   int              `json:"messageCount"`
	UnreadCount    int              `json:"unreadCount"`
	LatestSequence int64            `json:"latestSequence"`
}

type Thread struct {
	ID             string `json:"id"`
	ConversationID string `json:"conversationId"`
	RootMessageID  string `json:"rootMessageId"`
	State          string `json:"state"`
	ReplyCount     int    `json:"replyCount"`
	CreatedAt      string `json:"createdAt"`
	UpdatedAt      string `json:"updatedAt"`
}

type Reaction struct {
	MessageID string `json:"messageId"`
	ActorID   string `json:"actorId"`
	Kind      string `json:"kind"`
	CreatedAt string `json:"createdAt"`
}

type Membership struct {
	ConversationID string `json:"conversationId"`
	ActorID        string `json:"actorId"`
	Role           string `json:"role"`
}

type ContextRef struct {
	Kind         string `json:"kind"`
	EntityID     string `json:"entityId,omitempty"`
	Label        string `json:"label"`
	Route        string `json:"route,omitempty"`
	Snapshot     string `json:"snapshot,omitempty"`
	Source       string `json:"source,omitempty"`
	Sensitive    bool   `json:"sensitive,omitempty"`
	Availability string `json:"availability,omitempty"`
	Resolved     bool   `json:"resolved,omitempty"`
	Authorized   bool   `json:"authorized,omitempty"`
	Reason       string `json:"reason,omitempty"`
}

type Attachment struct {
	ID             string `json:"id"`
	ConversationID string `json:"conversationId"`
	ThreadID       string `json:"threadId,omitempty"`
	MessageID      string `json:"messageId"`
	Name           string `json:"name"`
	MediaType      string `json:"mediaType,omitempty"`
	SizeBytes      int64  `json:"sizeBytes,omitempty"`
	SHA256         string `json:"sha256,omitempty"`
	Status         string `json:"status"`
	Sensitivity    string `json:"sensitivity,omitempty"`
	ExternalSource string `json:"externalSource,omitempty"`
	ExternalFileID string `json:"externalFileId,omitempty"`
	CreatedAt      string `json:"createdAt"`
	Route          string `json:"route,omitempty"`
	StoragePath    string `json:"-"`
}

type Message struct {
	ID                     string       `json:"id"`
	ConversationID         string       `json:"conversationId"`
	ThreadID               string       `json:"threadId,omitempty"`
	ReplyToID              string       `json:"replyToId,omitempty"`
	ActorID                string       `json:"actorId"`
	ActorKind              string       `json:"actorKind"`
	Content                string       `json:"content"`
	Status                 string       `json:"status"`
	AgentTurnID            string       `json:"agentTurnId,omitempty"`
	CreatedAt              string       `json:"createdAt"`
	EditedAt               string       `json:"editedAt,omitempty"`
	DeletedAt              string       `json:"deletedAt,omitempty"`
	ExternalSource         string       `json:"externalSource,omitempty"`
	ExternalConversationID string       `json:"externalConversationId,omitempty"`
	ExternalMessageID      string       `json:"externalMessageId,omitempty"`
	Context                []ContextRef `json:"context,omitempty"`
	Reactions              []Reaction   `json:"reactions,omitempty"`
	Attachments            []Attachment `json:"attachments,omitempty"`
}

type Turn struct {
	ID               string  `json:"id"`
	ConversationID   string  `json:"conversationId"`
	MessageID        string  `json:"messageId"`
	AgentID          string  `json:"agentId"`
	Provider         string  `json:"provider"`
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
	Status           string  `json:"status"`
	Error            string  `json:"error,omitempty"`
	CreatedAt        string  `json:"createdAt"`
	StartedAt        string  `json:"startedAt,omitempty"`
	CompletedAt      string  `json:"completedAt,omitempty"`
	Progress         string  `json:"progress,omitempty"`
}

type Event struct {
	Sequence       int64           `json:"sequence"`
	ID             string          `json:"id"`
	Kind           string          `json:"kind"`
	Version        int             `json:"version"`
	ConversationID string          `json:"conversationId,omitempty"`
	ThreadID       string          `json:"threadId,omitempty"`
	ActorID        string          `json:"actorId"`
	CreatedAt      string          `json:"createdAt"`
	Payload        json.RawMessage `json:"payload"`
}

type Draft struct {
	ConversationID string       `json:"conversationId"`
	ActorID        string       `json:"actorId"`
	Content        string       `json:"content"`
	ThreadID       string       `json:"threadId,omitempty"`
	ReplyToID      string       `json:"replyToId,omitempty"`
	Context        []ContextRef `json:"context,omitempty"`
	UpdatedAt      string       `json:"updatedAt"`
}

type ReadState struct {
	ConversationID string `json:"conversationId"`
	ActorID        string `json:"actorId"`
	LastSequence   int64  `json:"lastSequence"`
	MessageID      string `json:"messageId,omitempty"`
	UpdatedAt      string `json:"updatedAt"`
}

type Approval struct {
	ID             string   `json:"id"`
	ConversationID string   `json:"conversationId"`
	ThreadID       string   `json:"threadId,omitempty"`
	MessageID      string   `json:"messageId"`
	RequestedBy    string   `json:"requestedBy"`
	Capabilities   []string `json:"capabilities"`
	Reason         string   `json:"reason,omitempty"`
	State          string   `json:"state"`
	Scope          string   `json:"scope,omitempty"`
	Tool           string   `json:"tool,omitempty"`
	Model          string   `json:"model,omitempty"`
	MCPServers     []string `json:"mcpServers,omitempty"`
	Tools          []string `json:"tools,omitempty"`
	ActionKey      string   `json:"actionKey,omitempty"`
	CreatedAt      string   `json:"createdAt"`
	ExpiresAt      string   `json:"expiresAt,omitempty"`
	DecidedAt      string   `json:"decidedAt,omitempty"`
	DecidedBy      string   `json:"decidedBy,omitempty"`
	ResumeState    string   `json:"resumeState,omitempty"`
	ResumeTurnID   string   `json:"resumeTurnId,omitempty"`
	ResumedAt      string   `json:"resumedAt,omitempty"`
	ResumeError    string   `json:"resumeError,omitempty"`
}

type ApprovalGrant struct {
	ID             string   `json:"id"`
	ConversationID string   `json:"conversationId"`
	ApprovalID     string   `json:"approvalId"`
	Capabilities   []string `json:"capabilities"`
	Scope          string   `json:"scope"`
	CreatedBy      string   `json:"createdBy"`
	CreatedAt      string   `json:"createdAt"`
	ExpiresAt      string   `json:"expiresAt"`
	ActionKey      string   `json:"actionKey,omitempty"`
}

type Store struct {
	db      *sql.DB
	path    string
	eventMu sync.RWMutex
	onEvent func(Event)
}

func DefaultPath() (string, error) {
	base := os.Getenv("XDG_CONFIG_HOME")
	if base == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		base = filepath.Join(home, ".config")
	}
	return filepath.Join(base, "vibecockpit", "collaboration.db"), nil
}

func Open(path string) (*Store, error) {
	if path == "" {
		var err error
		path, err = DefaultPath()
		if err != nil {
			return nil, err
		}
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, err
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	s := &Store{db: db, path: path}
	for _, pragma := range []string{"PRAGMA busy_timeout = 5000", "PRAGMA foreign_keys = ON", "PRAGMA journal_mode = WAL"} {
		if _, err := db.Exec(pragma); err != nil {
			_ = db.Close()
			return nil, err
		}
	}
	if err := s.migrate(); err != nil {
		_ = db.Close()
		return nil, err
	}
	if err := s.EnsureActor(Actor{ID: "local-user", Kind: "human", Name: "You"}); err != nil {
		_ = db.Close()
		return nil, err
	}
	if _, err := s.RecoverInFlightTurns(); err != nil {
		_ = db.Close()
		return nil, err
	}
	if _, err := s.RecoverApprovalResumes(); err != nil {
		_ = db.Close()
		return nil, err
	}
	return s, nil
}

func (s *Store) Path() string { return s.path }

// SetEventHandler registers a best-effort notification hook for committed
// events. SQLite remains the source of truth; consumers can use Replay after
// reconnecting or when a live notification is missed.
func (s *Store) SetEventHandler(handler func(Event)) {
	s.eventMu.Lock()
	s.onEvent = handler
	s.eventMu.Unlock()
}

func (s *Store) emitEvent(event Event) {
	if event.ID == "" {
		return
	}
	s.eventMu.RLock()
	handler := s.onEvent
	s.eventMu.RUnlock()
	if handler != nil {
		handler(event)
	}
}

func (s *Store) Close() error {
	if s == nil || s.db == nil {
		return nil
	}
	return s.db.Close()
}

func (s *Store) migrate() error {
	statements := []string{
		`CREATE TABLE IF NOT EXISTS schema_meta (key TEXT PRIMARY KEY, value TEXT NOT NULL)`,
		`CREATE TABLE IF NOT EXISTS actors (id TEXT PRIMARY KEY, kind TEXT NOT NULL, name TEXT NOT NULL, provider TEXT NOT NULL DEFAULT '', model TEXT NOT NULL DEFAULT '', created_at TEXT NOT NULL)`,
		`CREATE TABLE IF NOT EXISTS agent_profiles (id TEXT PRIMARY KEY, actor_id TEXT NOT NULL REFERENCES actors(id), provider TEXT NOT NULL, model TEXT NOT NULL DEFAULT '', role TEXT NOT NULL DEFAULT '', available INTEGER NOT NULL DEFAULT 0, capabilities_json TEXT NOT NULL DEFAULT '[]', created_at TEXT NOT NULL)`,
		`CREATE TABLE IF NOT EXISTS conversations (id TEXT PRIMARY KEY, kind TEXT NOT NULL, visibility TEXT NOT NULL DEFAULT 'private', name TEXT NOT NULL, topic TEXT NOT NULL DEFAULT '', project TEXT NOT NULL DEFAULT '', host TEXT NOT NULL DEFAULT '', dm_key TEXT UNIQUE, created_at TEXT NOT NULL, updated_at TEXT NOT NULL)`,
		`CREATE TABLE IF NOT EXISTS conversation_policies (conversation_id TEXT PRIMARY KEY REFERENCES conversations(id) ON DELETE CASCADE, policy_json TEXT NOT NULL, updated_at TEXT NOT NULL)`,
		`CREATE TABLE IF NOT EXISTS memberships (conversation_id TEXT NOT NULL REFERENCES conversations(id) ON DELETE CASCADE, actor_id TEXT NOT NULL REFERENCES actors(id), role TEXT NOT NULL, PRIMARY KEY (conversation_id, actor_id))`,
		`CREATE TABLE IF NOT EXISTS messages (id TEXT PRIMARY KEY, conversation_id TEXT NOT NULL REFERENCES conversations(id) ON DELETE CASCADE, thread_id TEXT NOT NULL DEFAULT '', reply_to_id TEXT NOT NULL DEFAULT '', actor_id TEXT NOT NULL REFERENCES actors(id), actor_kind TEXT NOT NULL, content TEXT NOT NULL, status TEXT NOT NULL DEFAULT 'sent', agent_turn_id TEXT NOT NULL DEFAULT '', created_at TEXT NOT NULL, edited_at TEXT NOT NULL DEFAULT '', deleted_at TEXT NOT NULL DEFAULT '', external_source TEXT NOT NULL DEFAULT '', external_conversation_id TEXT NOT NULL DEFAULT '', external_message_id TEXT NOT NULL DEFAULT '')`,
		`CREATE TABLE IF NOT EXISTS attachments (id TEXT PRIMARY KEY, conversation_id TEXT NOT NULL REFERENCES conversations(id) ON DELETE CASCADE, thread_id TEXT NOT NULL DEFAULT '', message_id TEXT NOT NULL REFERENCES messages(id) ON DELETE CASCADE, name TEXT NOT NULL, media_type TEXT NOT NULL DEFAULT '', size_bytes INTEGER NOT NULL DEFAULT 0, sha256 TEXT NOT NULL DEFAULT '', storage_path TEXT NOT NULL, status TEXT NOT NULL DEFAULT 'quarantined', sensitivity TEXT NOT NULL DEFAULT '', external_source TEXT NOT NULL DEFAULT '', external_file_id TEXT NOT NULL DEFAULT '', created_at TEXT NOT NULL)`,
		`CREATE TABLE IF NOT EXISTS message_revisions (id TEXT PRIMARY KEY, message_id TEXT NOT NULL REFERENCES messages(id) ON DELETE CASCADE, revision INTEGER NOT NULL, actor_id TEXT NOT NULL REFERENCES actors(id), content TEXT NOT NULL, kind TEXT NOT NULL, created_at TEXT NOT NULL, UNIQUE(message_id, revision))`,
		`CREATE TABLE IF NOT EXISTS context_refs (message_id TEXT NOT NULL REFERENCES messages(id) ON DELETE CASCADE, ordinal INTEGER NOT NULL, kind TEXT NOT NULL, entity_id TEXT NOT NULL, label TEXT NOT NULL, route TEXT NOT NULL, snapshot TEXT NOT NULL, source TEXT NOT NULL, sensitive INTEGER NOT NULL, availability TEXT NOT NULL, resolved INTEGER NOT NULL, authorized INTEGER NOT NULL, reason TEXT NOT NULL, PRIMARY KEY (message_id, ordinal))`,
		`CREATE TABLE IF NOT EXISTS context_manifests (id TEXT PRIMARY KEY, conversation_id TEXT NOT NULL REFERENCES conversations(id) ON DELETE CASCADE, message_id TEXT NOT NULL REFERENCES messages(id) ON DELETE CASCADE, turn_id TEXT NOT NULL DEFAULT '', created_at TEXT NOT NULL, budget_bytes INTEGER NOT NULL, truncated_count INTEGER NOT NULL DEFAULT 0, items_json TEXT NOT NULL)`,
		`CREATE TABLE IF NOT EXISTS threads (id TEXT PRIMARY KEY, conversation_id TEXT NOT NULL REFERENCES conversations(id) ON DELETE CASCADE, root_message_id TEXT NOT NULL REFERENCES messages(id) ON DELETE CASCADE, state TEXT NOT NULL DEFAULT 'open', created_at TEXT NOT NULL, updated_at TEXT NOT NULL, UNIQUE(conversation_id, root_message_id))`,
		`CREATE TABLE IF NOT EXISTS reactions (message_id TEXT NOT NULL REFERENCES messages(id) ON DELETE CASCADE, actor_id TEXT NOT NULL REFERENCES actors(id), kind TEXT NOT NULL, created_at TEXT NOT NULL, PRIMARY KEY (message_id, actor_id, kind))`,
		`CREATE TABLE IF NOT EXISTS agent_turns (id TEXT PRIMARY KEY, conversation_id TEXT NOT NULL REFERENCES conversations(id) ON DELETE CASCADE, message_id TEXT NOT NULL REFERENCES messages(id), agent_id TEXT NOT NULL REFERENCES actors(id), provider TEXT NOT NULL, model TEXT NOT NULL DEFAULT '', project TEXT NOT NULL DEFAULT '', session_id TEXT NOT NULL DEFAULT '', cost_usd REAL NOT NULL DEFAULT 0, input_tokens INTEGER NOT NULL DEFAULT 0, output_tokens INTEGER NOT NULL DEFAULT 0, cache_read_tokens INTEGER NOT NULL DEFAULT 0, cache_write_tokens INTEGER NOT NULL DEFAULT 0, reasoning_tokens INTEGER NOT NULL DEFAULT 0, total_tokens INTEGER NOT NULL DEFAULT 0, status TEXT NOT NULL, error TEXT NOT NULL DEFAULT '', progress TEXT NOT NULL DEFAULT "", created_at TEXT NOT NULL, started_at TEXT NOT NULL DEFAULT '', completed_at TEXT NOT NULL DEFAULT '')`,
		`CREATE TABLE IF NOT EXISTS events (sequence INTEGER PRIMARY KEY AUTOINCREMENT, id TEXT NOT NULL UNIQUE, kind TEXT NOT NULL, version INTEGER NOT NULL, conversation_id TEXT NOT NULL DEFAULT '', thread_id TEXT NOT NULL DEFAULT '', actor_id TEXT NOT NULL, created_at TEXT NOT NULL, payload_json TEXT NOT NULL)`,
		`CREATE TABLE IF NOT EXISTS idempotency (scope TEXT NOT NULL, key TEXT NOT NULL, event_id TEXT NOT NULL, created_at TEXT NOT NULL, PRIMARY KEY (scope, key))`,
		`CREATE TABLE IF NOT EXISTS external_mappings (adapter TEXT NOT NULL, external_conversation_id TEXT NOT NULL, conversation_id TEXT NOT NULL REFERENCES conversations(id) ON DELETE CASCADE, created_at TEXT NOT NULL, PRIMARY KEY (adapter, external_conversation_id))`,
		`CREATE INDEX IF NOT EXISTS idx_external_mappings_conversation ON external_mappings(adapter, conversation_id)`,
		`CREATE TABLE IF NOT EXISTS external_deliveries (adapter TEXT NOT NULL, conversation_id TEXT NOT NULL REFERENCES conversations(id) ON DELETE CASCADE, external_conversation_id TEXT NOT NULL, message_id TEXT NOT NULL REFERENCES messages(id) ON DELETE CASCADE, status TEXT NOT NULL DEFAULT 'pending', attempts INTEGER NOT NULL DEFAULT 0, last_error TEXT NOT NULL DEFAULT '', claimed_at TEXT NOT NULL DEFAULT '', delivered_at TEXT NOT NULL DEFAULT '', created_at TEXT NOT NULL, updated_at TEXT NOT NULL, PRIMARY KEY (adapter, message_id))`,
		`CREATE INDEX IF NOT EXISTS idx_external_deliveries_claim ON external_deliveries(adapter, conversation_id, status, updated_at)`,
		`CREATE INDEX IF NOT EXISTS idx_memberships_actor ON memberships(actor_id)`,
		`CREATE INDEX IF NOT EXISTS idx_messages_conversation ON messages(conversation_id, created_at, id)`,
		`CREATE INDEX IF NOT EXISTS idx_turns_state ON agent_turns(status, conversation_id, created_at)`,
		`CREATE INDEX IF NOT EXISTS idx_threads_conversation ON threads(conversation_id, updated_at)`,
		`CREATE INDEX IF NOT EXISTS idx_context_manifests_conversation ON context_manifests(conversation_id, created_at)`,
		`CREATE TABLE IF NOT EXISTS context_backlinks (id TEXT PRIMARY KEY, kind TEXT NOT NULL, entity_id TEXT NOT NULL, label TEXT NOT NULL, conversation_id TEXT NOT NULL REFERENCES conversations(id) ON DELETE CASCADE, thread_id TEXT NOT NULL, message_id TEXT NOT NULL REFERENCES messages(id) ON DELETE CASCADE, turn_id TEXT NOT NULL, route TEXT NOT NULL, created_at TEXT NOT NULL, UNIQUE(kind, entity_id, conversation_id, message_id, turn_id))`,
		`CREATE TABLE IF NOT EXISTS artifacts (id TEXT PRIMARY KEY, conversation_id TEXT NOT NULL REFERENCES conversations(id) ON DELETE CASCADE, thread_id TEXT NOT NULL DEFAULT "", message_id TEXT NOT NULL REFERENCES messages(id) ON DELETE CASCADE, turn_id TEXT NOT NULL DEFAULT "", kind TEXT NOT NULL, title TEXT NOT NULL, entity_id TEXT NOT NULL DEFAULT "", route TEXT NOT NULL DEFAULT "", media_type TEXT NOT NULL DEFAULT "", sensitivity TEXT NOT NULL DEFAULT 'normal', summary TEXT NOT NULL DEFAULT "", created_at TEXT NOT NULL, UNIQUE(conversation_id, message_id, turn_id, kind, entity_id, title))`,
		`CREATE INDEX IF NOT EXISTS idx_artifacts_conversation ON artifacts(conversation_id, created_at, id)`,
		`CREATE INDEX IF NOT EXISTS idx_artifacts_message ON artifacts(message_id, created_at, id)`,
		`CREATE INDEX IF NOT EXISTS idx_context_backlinks_entity ON context_backlinks(kind, entity_id, created_at)`,
		`CREATE INDEX IF NOT EXISTS idx_events_conversation ON events(conversation_id, sequence)`,
		`CREATE TABLE IF NOT EXISTS drafts (conversation_id TEXT NOT NULL REFERENCES conversations(id) ON DELETE CASCADE, actor_id TEXT NOT NULL REFERENCES actors(id), content TEXT NOT NULL DEFAULT '', thread_id TEXT NOT NULL DEFAULT '', reply_to_id TEXT NOT NULL DEFAULT '', context_json TEXT NOT NULL DEFAULT '[]', updated_at TEXT NOT NULL, PRIMARY KEY (conversation_id, actor_id))`,
		`CREATE TABLE IF NOT EXISTS read_state (conversation_id TEXT NOT NULL REFERENCES conversations(id) ON DELETE CASCADE, actor_id TEXT NOT NULL REFERENCES actors(id), last_sequence INTEGER NOT NULL DEFAULT 0, message_id TEXT NOT NULL DEFAULT '', updated_at TEXT NOT NULL, PRIMARY KEY (conversation_id, actor_id))`,
		`CREATE INDEX IF NOT EXISTS idx_read_state_actor ON read_state(actor_id, updated_at)`,
		`CREATE INDEX IF NOT EXISTS idx_message_revisions_message ON message_revisions(message_id, revision)`,
		`CREATE TABLE IF NOT EXISTS approvals (id TEXT PRIMARY KEY, conversation_id TEXT NOT NULL REFERENCES conversations(id) ON DELETE CASCADE, thread_id TEXT NOT NULL DEFAULT '', message_id TEXT NOT NULL REFERENCES messages(id) ON DELETE CASCADE, requested_by TEXT NOT NULL REFERENCES actors(id), capabilities_json TEXT NOT NULL, reason TEXT NOT NULL DEFAULT '', state TEXT NOT NULL, scope TEXT NOT NULL DEFAULT 'once', tool TEXT NOT NULL DEFAULT '', model TEXT NOT NULL DEFAULT '', mcp_servers_json TEXT NOT NULL DEFAULT '[]', tools_json TEXT NOT NULL DEFAULT '[]', action_key TEXT NOT NULL DEFAULT '', created_at TEXT NOT NULL, expires_at TEXT NOT NULL DEFAULT '', decided_at TEXT NOT NULL DEFAULT '', decided_by TEXT NOT NULL DEFAULT '', resume_state TEXT NOT NULL DEFAULT '', resume_turn_id TEXT NOT NULL DEFAULT '', resumed_at TEXT NOT NULL DEFAULT '', resume_error TEXT NOT NULL DEFAULT '')`,
		`CREATE TABLE IF NOT EXISTS approval_grants (id TEXT PRIMARY KEY, conversation_id TEXT NOT NULL REFERENCES conversations(id) ON DELETE CASCADE, approval_id TEXT NOT NULL REFERENCES approvals(id) ON DELETE CASCADE, capabilities_json TEXT NOT NULL, scope TEXT NOT NULL, created_by TEXT NOT NULL REFERENCES actors(id), created_at TEXT NOT NULL, expires_at TEXT NOT NULL)`,
		`CREATE INDEX IF NOT EXISTS idx_approval_grants_conversation ON approval_grants(conversation_id, expires_at, created_at)`,
		`CREATE VIRTUAL TABLE IF NOT EXISTS message_fts USING fts5(message_id UNINDEXED, conversation_id UNINDEXED, content)`,
	}
	for _, statement := range statements {
		if _, err := s.db.Exec(statement); err != nil {
			return fmt.Errorf("collaboration migration: %w", err)
		}
	}
	// CREATE TABLE IF NOT EXISTS does not add columns to databases created by
	// earlier versions. Keep upgrades explicit and idempotent so existing local
	// collaboration history remains readable after a binary update.
	for _, column := range []struct{ name, definition string }{{name: "visibility", definition: "TEXT NOT NULL DEFAULT 'private'"}} {
		if err := s.ensureColumn("conversations", column.name, column.definition); err != nil {
			return fmt.Errorf("collaboration migration: %w", err)
		}
	}
	for _, column := range []struct {
		name       string
		definition string
	}{
		{name: "project", definition: "TEXT NOT NULL DEFAULT ''"},
		{name: "session_id", definition: "TEXT NOT NULL DEFAULT ''"},
		{name: "cost_usd", definition: "REAL NOT NULL DEFAULT 0"},
		{name: "input_tokens", definition: "INTEGER NOT NULL DEFAULT 0"},
		{name: "output_tokens", definition: "INTEGER NOT NULL DEFAULT 0"},
		{name: "cache_read_tokens", definition: "INTEGER NOT NULL DEFAULT 0"},
		{name: "cache_write_tokens", definition: "INTEGER NOT NULL DEFAULT 0"},
		{name: "reasoning_tokens", definition: "INTEGER NOT NULL DEFAULT 0"},
		{name: "total_tokens", definition: "INTEGER NOT NULL DEFAULT 0"},
		{name: "progress", definition: "TEXT NOT NULL DEFAULT ''"},
	} {
		if err := s.ensureColumn("agent_turns", column.name, column.definition); err != nil {
			return fmt.Errorf("collaboration migration: %w", err)
		}
	}
	for _, column := range []struct {
		name       string
		definition string
	}{
		{name: "action_key", definition: "TEXT NOT NULL DEFAULT ''"},
		{name: "resume_state", definition: "TEXT NOT NULL DEFAULT ''"},
		{name: "resume_turn_id", definition: "TEXT NOT NULL DEFAULT ''"},
		{name: "resumed_at", definition: "TEXT NOT NULL DEFAULT ''"},
		{name: "resume_error", definition: "TEXT NOT NULL DEFAULT ''"},
	} {
		if err := s.ensureColumn("approvals", column.name, column.definition); err != nil {
			return fmt.Errorf("collaboration migration: %w", err)
		}
	}
	for _, column := range []struct {
		name       string
		definition string
	}{
		{name: "edited_at", definition: "TEXT NOT NULL DEFAULT ''"},
		{name: "deleted_at", definition: "TEXT NOT NULL DEFAULT ''"},
		{name: "external_source", definition: "TEXT NOT NULL DEFAULT ''"},
		{name: "external_conversation_id", definition: "TEXT NOT NULL DEFAULT ''"},
		{name: "external_message_id", definition: "TEXT NOT NULL DEFAULT ''"},
	} {
		if err := s.ensureColumn("messages", column.name, column.definition); err != nil {
			return fmt.Errorf("collaboration migration: %w", err)
		}
	}
	for _, column := range []struct {
		name       string
		definition string
	}{
		{name: "source", definition: "TEXT NOT NULL DEFAULT 0"},
		{name: "sensitive", definition: "INTEGER NOT NULL DEFAULT 0"},
		{name: "availability", definition: "TEXT NOT NULL DEFAULT 0"},
		{name: "resolved", definition: "INTEGER NOT NULL DEFAULT 0"},
		{name: "authorized", definition: "INTEGER NOT NULL DEFAULT 0"},
		{name: "reason", definition: "TEXT NOT NULL DEFAULT 0"},
	} {
		if err := s.ensureColumn("context_refs", column.name, column.definition); err != nil {
			return fmt.Errorf("collaboration migration: %w", err)
		}
	}
	_, err := s.db.Exec(`INSERT INTO schema_meta(key, value) VALUES ('version', ?) ON CONFLICT(key) DO UPDATE SET value = excluded.value`, schemaVersion)
	return err
}

func (s *Store) ensureColumn(table, column, definition string) error {
	rows, err := s.db.Query(`PRAGMA table_info(` + table + `)`)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var cid int
		var name, columnType string
		var notNull, pk int
		var defaultValue any
		if err := rows.Scan(&cid, &name, &columnType, &notNull, &defaultValue, &pk); err != nil {
			return err
		}
		if name == column {
			return rows.Err()
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	_, err = s.db.Exec(`ALTER TABLE ` + table + ` ADD COLUMN ` + column + ` ` + definition)
	return err
}

func (s *Store) EnsureActor(actor Actor) error {
	if actor.ID == "" {
		return errors.New("actor id is required")
	}
	if actor.Kind == "" {
		actor.Kind = "system"
	}
	if actor.Name == "" {
		actor.Name = actor.ID
	}
	if actor.CreatedAt == "" {
		actor.CreatedAt = now()
	}
	_, err := s.db.Exec(`INSERT INTO actors(id, kind, name, provider, model, created_at) VALUES (?, ?, ?, ?, ?, ?) ON CONFLICT(id) DO UPDATE SET kind=excluded.kind, name=excluded.name, provider=excluded.provider, model=excluded.model`, actor.ID, actor.Kind, actor.Name, actor.Provider, actor.Model, actor.CreatedAt)
	return err
}

func (s *Store) UpsertAgentProfile(profile AgentProfile) error {
	if profile.ID == "" || profile.Provider == "" {
		return errors.New("agent profile id and provider are required")
	}
	if profile.ActorID == "" {
		profile.ActorID = "agent-" + profile.ID
	}
	if profile.CreatedAt == "" {
		profile.CreatedAt = now()
	}
	if err := s.EnsureActor(Actor{ID: profile.ActorID, Kind: "agent", Name: profile.ID, Provider: profile.Provider, Model: profile.Model}); err != nil {
		return err
	}
	caps, _ := json.Marshal(profile.Capabilities)
	_, err := s.db.Exec(`INSERT INTO agent_profiles(id, actor_id, provider, model, role, available, capabilities_json, created_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?) ON CONFLICT(id) DO UPDATE SET actor_id=excluded.actor_id, provider=excluded.provider, model=excluded.model, role=excluded.role, available=excluded.available, capabilities_json=excluded.capabilities_json`, profile.ID, profile.ActorID, profile.Provider, profile.Model, profile.Role, boolInt(profile.Available), string(caps), profile.CreatedAt)
	return err
}

func (s *Store) ListAgentProfiles() ([]AgentProfile, error) {
	rows, err := s.db.Query(`SELECT id, actor_id, provider, model, role, available, capabilities_json, created_at FROM agent_profiles ORDER BY provider, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var result []AgentProfile
	for rows.Next() {
		var p AgentProfile
		var available int
		var caps string
		if err := rows.Scan(&p.ID, &p.ActorID, &p.Provider, &p.Model, &p.Role, &available, &caps, &p.CreatedAt); err != nil {
			return nil, err
		}
		p.Available = available != 0
		_ = json.Unmarshal([]byte(caps), &p.Capabilities)
		result = append(result, p)
	}
	return result, rows.Err()
}

func (s *Store) CreateConversation(c Conversation, members []Membership) (Conversation, Event, error) {
	if c.ID == "" {
		c.ID = newID("conv")
	}
	if c.Kind == "" {
		c.Kind = "channel"
	}
	if c.Name == "" {
		c.Name = "Conversation"
	}
	if c.CreatedAt == "" {
		c.CreatedAt = now()
	}
	if c.UpdatedAt == "" {
		c.UpdatedAt = c.CreatedAt
	}
	if c.Visibility == "" {
		c.Visibility = "private"
	}
	if c.Kind == "dm" {
		c.Visibility = "private"
	}
	if c.Visibility != "open" && c.Visibility != "private" {
		return c, Event{}, errors.New("visibility must be open or private")
	}
	if len(c.Policy.RequireApproval) == 0 && len(c.Policy.Denied) == 0 && len(c.Policy.Watchers) == 0 {
		c.Policy = DefaultCapabilityPolicy()
	} else {
		var policyErr error
		c.Policy, policyErr = NormalizeCapabilityPolicy(c.Policy)
		if policyErr != nil {
			return c, Event{}, policyErr
		}
	}
	if c.Kind == "dm" {
		ids := make([]string, 0, len(members))
		for _, member := range members {
			ids = append(ids, member.ActorID)
		}
		sort.Strings(ids)
		cKey := strings.Join(ids, ",")
		if cKey == "" {
			return c, Event{}, errors.New("a DM needs at least one member")
		}
		cKey = "dm:" + cKey
		cKeyValue := cKey
		var existing Conversation
		row := s.db.QueryRow(`SELECT c.id, c.kind, c.visibility, c.name, c.topic, c.project, c.host, COALESCE((SELECT policy_json FROM conversation_policies p WHERE p.conversation_id = c.id), '{}'), c.created_at, c.updated_at FROM conversations c WHERE c.dm_key = ?`, cKeyValue)
		if err := scanConversation(row, &existing); err == nil {
			return existing, Event{}, nil
		}
		cKey = cKeyValue
		return s.createConversation(c, members, &cKey)
	}
	return s.createConversation(c, members, nil)
}

func (s *Store) createConversation(c Conversation, members []Membership, dmKey *string) (Conversation, Event, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return c, Event{}, err
	}
	defer tx.Rollback()
	var key any
	if dmKey != nil {
		key = *dmKey
	}
	policyJSON, err := encodeCapabilityPolicy(c.Policy)
	if err != nil {
		return c, Event{}, err
	}
	if _, err := tx.Exec(`INSERT INTO conversations(id, kind, visibility, name, topic, project, host, dm_key, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, c.ID, c.Kind, c.Visibility, c.Name, c.Topic, c.Project, c.Host, key, c.CreatedAt, c.UpdatedAt); err != nil {
		return c, Event{}, err
	}
	if _, err := tx.Exec(`INSERT INTO conversation_policies(conversation_id, policy_json, updated_at) VALUES (?, ?, ?)`, c.ID, policyJSON, c.UpdatedAt); err != nil {
		return c, Event{}, err
	}
	for _, member := range members {
		if member.Role == "" {
			member.Role = "member"
		}
		if _, err := tx.Exec(`INSERT INTO memberships(conversation_id, actor_id, role) VALUES (?, ?, ?)`, c.ID, member.ActorID, member.Role); err != nil {
			return c, Event{}, err
		}
	}
	event, err := appendEventTx(tx, "conversation.created", c.ID, "", "local-user", map[string]any{"conversation": c, "members": members})
	if err != nil {
		return c, Event{}, err
	}
	if err := tx.Commit(); err != nil {
		return c, Event{}, err
	}
	s.emitEvent(event)
	return c, event, nil
}

func (s *Store) ListConversations(actorID string) ([]Conversation, error) {
	rows, err := s.db.Query(`SELECT c.id, c.kind, c.visibility, c.name, c.topic, c.project, c.host, COALESCE((SELECT policy_json FROM conversation_policies p WHERE p.conversation_id = c.id), '{}'), c.created_at, c.updated_at, (SELECT COUNT(*) FROM memberships am WHERE am.conversation_id = c.id AND am.actor_id LIKE 'agent-%'), (SELECT COUNT(*) FROM messages cm WHERE cm.conversation_id = c.id), (SELECT COUNT(*) FROM events ue WHERE ue.conversation_id = c.id AND ue.kind = 'message.created' AND ue.sequence > COALESCE((SELECT last_sequence FROM read_state rs WHERE rs.conversation_id = c.id AND rs.actor_id = ?), 0)), COALESCE((SELECT MAX(sequence) FROM events le WHERE le.conversation_id = c.id), 0) FROM conversations c JOIN memberships m ON m.conversation_id = c.id WHERE m.actor_id = ? ORDER BY c.updated_at DESC`, actorID, actorID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var result []Conversation
	for rows.Next() {
		var c Conversation
		if err := scanConversationMeta(rows, &c); err != nil {
			return nil, err
		}
		result = append(result, c)
	}
	return result, rows.Err()
}

// ListOpenConversations returns open channel-like conversations the actor
// has not joined yet. It intentionally exposes metadata only; messages remain
// unavailable until JoinConversation succeeds.
func (s *Store) ListOpenConversations(actorID string) ([]Conversation, error) {
	if actorID == "" {
		return nil, errors.New("actor id is required")
	}
	rows, err := s.db.Query(`SELECT c.id, c.kind, c.visibility, c.name, c.topic, c.project, c.host, COALESCE((SELECT policy_json FROM conversation_policies p WHERE p.conversation_id = c.id), '{}'), c.created_at, c.updated_at, (SELECT COUNT(*) FROM memberships am WHERE am.conversation_id = c.id AND am.actor_id LIKE 'agent-%'), (SELECT COUNT(*) FROM messages cm WHERE cm.conversation_id = c.id), 0, COALESCE((SELECT MAX(sequence) FROM events le WHERE le.conversation_id = c.id), 0) FROM conversations c WHERE c.visibility = 'open' AND c.kind IN ('channel', 'group') AND NOT EXISTS (SELECT 1 FROM memberships m WHERE m.conversation_id = c.id AND m.actor_id = ?) ORDER BY c.updated_at DESC`, actorID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var result []Conversation
	for rows.Next() {
		var c Conversation
		if err := scanConversationMeta(rows, &c); err != nil {
			return nil, err
		}
		result = append(result, c)
	}
	return result, rows.Err()
}

// JoinConversation adds an actor to an open channel. Joining is idempotent so
// reconnects and repeated clicks cannot create duplicate memberships.
func (s *Store) JoinConversation(conversationID, actorID string) (Membership, Event, error) {
	if conversationID == "" || actorID == "" {
		return Membership{}, Event{}, errors.New("conversation and actor are required")
	}
	tx, err := s.db.Begin()
	if err != nil {
		return Membership{}, Event{}, err
	}
	defer tx.Rollback()
	var visibility, kind string
	if err := tx.QueryRow(`SELECT visibility, kind FROM conversations WHERE id = ?`, conversationID).Scan(&visibility, &kind); err != nil {
		return Membership{}, Event{}, err
	}
	if visibility != "open" || (kind != "channel" && kind != "group") {
		return Membership{}, Event{}, errors.New("only open channels can be joined")
	}
	var actorExists string
	if err := tx.QueryRow(`SELECT id FROM actors WHERE id = ?`, actorID).Scan(&actorExists); err != nil {
		return Membership{}, Event{}, err
	}
	var existing string
	if err := tx.QueryRow(`SELECT role FROM memberships WHERE conversation_id = ? AND actor_id = ?`, conversationID, actorID).Scan(&existing); err == nil {
		return Membership{ConversationID: conversationID, ActorID: actorID, Role: existing}, Event{}, nil
	}
	member := Membership{ConversationID: conversationID, ActorID: actorID, Role: "member"}
	if _, err := tx.Exec(`INSERT INTO memberships(conversation_id, actor_id, role) VALUES (?, ?, ?)`, member.ConversationID, member.ActorID, member.Role); err != nil {
		return Membership{}, Event{}, err
	}
	event, err := appendEventTx(tx, "membership.joined", conversationID, "", actorID, member)
	if err != nil {
		return Membership{}, Event{}, err
	}
	if err := tx.Commit(); err != nil {
		return Membership{}, Event{}, err
	}
	s.emitEvent(event)
	return member, event, nil
}

// HasConversation is used by the event bridge to ignore legacy chats that do
// not have a durable collaboration projection yet.
func (s *Store) HasConversation(id string) bool {
	if s == nil || id == "" {
		return false
	}
	var one int
	return s.db.QueryRow(`SELECT 1 FROM conversations WHERE id = ?`, id).Scan(&one) == nil
}

func (s *Store) GetConversation(id, actorID string) (Conversation, []Membership, error) {
	var c Conversation
	row := s.db.QueryRow(`SELECT c.id, c.kind, c.visibility, c.name, c.topic, c.project, c.host, COALESCE((SELECT policy_json FROM conversation_policies p WHERE p.conversation_id = c.id), '{}'), c.created_at, c.updated_at, (SELECT COUNT(*) FROM memberships am WHERE am.conversation_id = c.id AND am.actor_id LIKE 'agent-%'), (SELECT COUNT(*) FROM messages cm WHERE cm.conversation_id = c.id), (SELECT COUNT(*) FROM events ue WHERE ue.conversation_id = c.id AND ue.kind = 'message.created' AND ue.sequence > COALESCE((SELECT last_sequence FROM read_state rs WHERE rs.conversation_id = c.id AND rs.actor_id = ?), 0)), COALESCE((SELECT MAX(sequence) FROM events le WHERE le.conversation_id = c.id), 0) FROM conversations c JOIN memberships own ON own.conversation_id = c.id AND own.actor_id = ? WHERE c.id = ?`, actorID, actorID, id)
	if err := scanConversationMeta(row, &c); err != nil {
		return c, nil, err
	}
	rows, err := s.db.Query(`SELECT conversation_id, actor_id, role FROM memberships WHERE conversation_id = ? ORDER BY actor_id`, id)
	if err != nil {
		return c, nil, err
	}
	defer rows.Close()
	var members []Membership
	for rows.Next() {
		var member Membership
		if err := rows.Scan(&member.ConversationID, &member.ActorID, &member.Role); err != nil {
			return c, nil, err
		}
		members = append(members, member)
	}
	return c, members, rows.Err()
}

// UpdateConversationPolicy changes the risk gate for a conversation. Only the
// owner or an admin can loosen or tighten it, and the change is auditable.
func (s *Store) UpdateConversationPolicy(conversationID, actorID string, policy CapabilityPolicy) (CapabilityPolicy, Event, error) {
	if conversationID == "" || actorID == "" {
		return CapabilityPolicy{}, Event{}, errors.New("conversation and actor are required")
	}
	normalized, err := NormalizeCapabilityPolicy(policy)
	if err != nil {
		return CapabilityPolicy{}, Event{}, err
	}
	policyJSON, err := encodeCapabilityPolicy(normalized)
	if err != nil {
		return CapabilityPolicy{}, Event{}, err
	}
	tx, err := s.db.Begin()
	if err != nil {
		return CapabilityPolicy{}, Event{}, err
	}
	defer tx.Rollback()
	var role string
	if err := tx.QueryRow(`SELECT role FROM memberships WHERE conversation_id = ? AND actor_id = ?`, conversationID, actorID).Scan(&role); err != nil {
		return CapabilityPolicy{}, Event{}, errors.New("conversation access denied")
	}
	if !policyUpdateRole(role) {
		return CapabilityPolicy{}, Event{}, errPolicyAccessDenied
	}
	updatedAt := now()
	if _, err := tx.Exec(`INSERT INTO conversation_policies(conversation_id, policy_json, updated_at) VALUES (?, ?, ?) ON CONFLICT(conversation_id) DO UPDATE SET policy_json = excluded.policy_json, updated_at = excluded.updated_at`, conversationID, policyJSON, updatedAt); err != nil {
		return CapabilityPolicy{}, Event{}, err
	}
	event, err := appendEventTx(tx, "conversation.policy.updated", conversationID, "", actorID, normalized)
	if err != nil {
		return CapabilityPolicy{}, Event{}, err
	}
	if err := tx.Commit(); err != nil {
		return CapabilityPolicy{}, Event{}, err
	}
	s.emitEvent(event)
	return normalized, event, nil
}

// AddMember adds a conversation member when the requester owns or administers
// the conversation. Membership changes are durable events so live clients can
// reconcile their participant list without polling.
func (s *Store) AddMember(conversationID, requesterID, memberID, role string) (Membership, Event, error) {
	if conversationID == "" || requesterID == "" || memberID == "" {
		return Membership{}, Event{}, errors.New("conversation, requester, and member are required")
	}
	if role == "" {
		role = "bot"
	}
	if role != "bot" && role != "member" && role != "guest" && role != "admin" {
		return Membership{}, Event{}, errors.New("unsupported membership role")
	}
	tx, err := s.db.Begin()
	if err != nil {
		return Membership{}, Event{}, err
	}
	defer tx.Rollback()
	var requesterRole string
	if err := tx.QueryRow(`SELECT role FROM memberships WHERE conversation_id = ? AND actor_id = ?`, conversationID, requesterID).Scan(&requesterRole); err != nil {
		return Membership{}, Event{}, err
	}
	if requesterRole != "owner" && requesterRole != "admin" {
		return Membership{}, Event{}, errors.New("membership changes require owner access")
	}
	var actorID string
	if err := tx.QueryRow(`SELECT id FROM actors WHERE id = ?`, memberID).Scan(&actorID); err != nil {
		return Membership{}, Event{}, err
	}
	member := Membership{ConversationID: conversationID, ActorID: memberID, Role: role}
	if _, err := tx.Exec(`INSERT INTO memberships(conversation_id, actor_id, role) VALUES (?, ?, ?)`, member.ConversationID, member.ActorID, member.Role); err != nil {
		return Membership{}, Event{}, err
	}
	event, err := appendEventTx(tx, "membership.added", conversationID, "", requesterID, member)
	if err != nil {
		return Membership{}, Event{}, err
	}
	if err := tx.Commit(); err != nil {
		return Membership{}, Event{}, err
	}
	s.emitEvent(event)
	return member, event, nil
}

func (s *Store) RemoveMember(conversationID, requesterID, memberID string) (Membership, Event, error) {
	if conversationID == "" || requesterID == "" || memberID == "" {
		return Membership{}, Event{}, errors.New("conversation, requester, and member are required")
	}
	tx, err := s.db.Begin()
	if err != nil {
		return Membership{}, Event{}, err
	}
	defer tx.Rollback()
	var requesterRole, memberRole string
	if err := tx.QueryRow(`SELECT role FROM memberships WHERE conversation_id = ? AND actor_id = ?`, conversationID, requesterID).Scan(&requesterRole); err != nil {
		return Membership{}, Event{}, err
	}
	if requesterRole != "owner" && requesterRole != "admin" {
		return Membership{}, Event{}, errors.New("membership changes require owner access")
	}
	if err := tx.QueryRow(`SELECT role FROM memberships WHERE conversation_id = ? AND actor_id = ?`, conversationID, memberID).Scan(&memberRole); err != nil {
		return Membership{}, Event{}, err
	}
	if memberRole == "owner" {
		return Membership{}, Event{}, errors.New("conversation owner cannot be removed")
	}
	member := Membership{ConversationID: conversationID, ActorID: memberID, Role: memberRole}
	if _, err := tx.Exec(`DELETE FROM memberships WHERE conversation_id = ? AND actor_id = ?`, conversationID, memberID); err != nil {
		return Membership{}, Event{}, err
	}
	event, err := appendEventTx(tx, "membership.removed", conversationID, "", requesterID, member)
	if err != nil {
		return Membership{}, Event{}, err
	}
	if err := tx.Commit(); err != nil {
		return Membership{}, Event{}, err
	}
	s.emitEvent(event)
	return member, event, nil
}

func (s *Store) DeleteConversation(id, actorID string) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var role string
	if err := tx.QueryRow(`SELECT role FROM memberships WHERE conversation_id = ? AND actor_id = ?`, id, actorID).Scan(&role); err != nil {
		return err
	}
	if role != "owner" && role != "admin" {
		return errors.New("conversation deletion requires owner access")
	}
	event, err := appendEventTx(tx, "conversation.deleted", id, "", actorID, map[string]string{"conversationId": id})
	if err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM conversations WHERE id = ?`, id); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	s.emitEvent(event)
	return nil
}

func (s *Store) AddMessage(message Message) (Message, Event, error) {
	if message.ID == "" {
		message.ID = newID("msg")
	}
	if message.CreatedAt == "" {
		message.CreatedAt = now()
	}
	if message.Status == "" {
		message.Status = "sent"
	}
	tx, err := s.db.Begin()
	if err != nil {
		return message, Event{}, err
	}
	defer tx.Rollback()
	var threadEvent Event
	if message.ThreadID != "" {
		rootID := message.ReplyToID
		if rootID == "" {
			rootID = message.ThreadID
		}
		var rootConversation string
		if err := tx.QueryRow(`SELECT conversation_id FROM messages WHERE id = ?`, rootID).Scan(&rootConversation); err != nil || rootConversation != message.ConversationID {
			return message, Event{}, fmt.Errorf("thread root is not in conversation")
		}
	}
	if _, err := tx.Exec(`INSERT INTO messages(id, conversation_id, thread_id, reply_to_id, actor_id, actor_kind, content, status, agent_turn_id, created_at, external_source, external_conversation_id, external_message_id) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, message.ID, message.ConversationID, message.ThreadID, message.ReplyToID, message.ActorID, message.ActorKind, message.Content, message.Status, message.AgentTurnID, message.CreatedAt, message.ExternalSource, message.ExternalConversationID, message.ExternalMessageID); err != nil {
		return message, Event{}, err
	}
	for i := range message.Attachments {
		attachment, err := normalizeAttachment(message.Attachments[i], message.ConversationID, message.ID, message.ThreadID)
		if err != nil {
			return message, Event{}, err
		}
		if _, err := tx.Exec(`INSERT INTO attachments(id, conversation_id, thread_id, message_id, name, media_type, size_bytes, sha256, storage_path, status, sensitivity, external_source, external_file_id, created_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, attachment.ID, attachment.ConversationID, attachment.ThreadID, attachment.MessageID, attachment.Name, attachment.MediaType, attachment.SizeBytes, attachment.SHA256, attachment.StoragePath, attachment.Status, attachment.Sensitivity, attachment.ExternalSource, attachment.ExternalFileID, attachment.CreatedAt); err != nil {
			return message, Event{}, err
		}
		message.Attachments[i] = attachment
	}
	for i, ref := range message.Context {
		if len(ref.Snapshot) > 4096 {
			ref.Snapshot = ref.Snapshot[:4096] + "..."
		}
		if _, err := tx.Exec(`INSERT INTO context_refs(message_id, ordinal, kind, entity_id, label, route, snapshot, source, sensitive, availability, resolved, authorized, reason) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, message.ID, i, ref.Kind, ref.EntityID, ref.Label, ref.Route, ref.Snapshot, ref.Source, boolInt(ref.Sensitive), ref.Availability, boolInt(ref.Resolved), boolInt(ref.Authorized), ref.Reason); err != nil {
			return message, Event{}, err
		}
	}
	if _, err := tx.Exec(`INSERT INTO message_fts(message_id, conversation_id, content) VALUES (?, ?, ?)`, message.ID, message.ConversationID, message.Content); err != nil {
		return message, Event{}, err
	}
	if message.ThreadID != "" {
		rootID := message.ReplyToID
		if rootID == "" {
			rootID = message.ThreadID
		}
		result, err := tx.Exec(`INSERT OR IGNORE INTO threads(id, conversation_id, root_message_id, state, created_at, updated_at) VALUES (?, ?, ?, 'open', ?, ?)`, message.ThreadID, message.ConversationID, rootID, message.CreatedAt, message.CreatedAt)
		if err != nil {
			return message, Event{}, err
		}
		if n, _ := result.RowsAffected(); n > 0 {
			var err error
			threadEvent, err = appendEventTx(tx, "thread.created", message.ConversationID, message.ThreadID, message.ActorID, map[string]string{"threadId": message.ThreadID, "rootMessageId": rootID})
			if err != nil {
				return message, Event{}, err
			}
		} else if _, err := tx.Exec(`UPDATE threads SET updated_at = ? WHERE id = ?`, message.CreatedAt, message.ThreadID); err != nil {
			return message, Event{}, err
		}
	}
	event, err := appendEventTx(tx, "message.created", message.ConversationID, message.ThreadID, message.ActorID, message)
	if err != nil {
		return message, Event{}, err
	}
	if _, err := tx.Exec(`UPDATE conversations SET updated_at = ? WHERE id = ?`, message.CreatedAt, message.ConversationID); err != nil {
		return message, Event{}, err
	}
	if err := tx.Commit(); err != nil {
		return message, Event{}, err
	}
	if threadEvent.ID != "" {
		s.emitEvent(threadEvent)
	}
	s.emitEvent(event)
	return message, event, nil
}

func (s *Store) ListMessages(conversationID, actorID string, limit int) ([]Message, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	var allowed int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM memberships WHERE conversation_id = ? AND actor_id = ?`, conversationID, actorID).Scan(&allowed); err != nil {
		return nil, err
	}
	if allowed == 0 {
		return nil, fmt.Errorf("conversation access denied")
	}
	rows, err := s.db.Query(`SELECT id, conversation_id, thread_id, reply_to_id, actor_id, actor_kind, content, status, agent_turn_id, created_at, edited_at, deleted_at, external_source, external_conversation_id, external_message_id FROM messages WHERE conversation_id = ? ORDER BY created_at DESC, rowid DESC LIMIT ?`, conversationID, limit)
	if err != nil {
		return nil, err
	}
	var result []Message
	for rows.Next() {
		var message Message
		if err := rows.Scan(&message.ID, &message.ConversationID, &message.ThreadID, &message.ReplyToID, &message.ActorID, &message.ActorKind, &message.Content, &message.Status, &message.AgentTurnID, &message.CreatedAt, &message.EditedAt, &message.DeletedAt, &message.ExternalSource, &message.ExternalConversationID, &message.ExternalMessageID); err != nil {
			return nil, err
		}
		result = append(result, message)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()
	for i := range result {
		result[i].Context, err = s.loadContext(result[i].ID)
		if err != nil {
			return nil, err
		}
		result[i].Reactions, err = s.loadReactions(result[i].ID)
		if err != nil {
			return nil, err
		}
		result[i].Attachments, err = s.loadAttachments(result[i].ID)
		if err != nil {
			return nil, err
		}
	}
	for i, j := 0, len(result)-1; i < j; i, j = i+1, j-1 {
		result[i], result[j] = result[j], result[i]
	}
	return result, nil
}

// RecoverInFlightTurns makes a restart visible. A local process cannot safely
// claim a subprocess that no longer exists, so queued/running work is marked
// interrupted and can be retried explicitly by a future runner.
func (s *Store) RecoverInFlightTurns() (int, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	rows, err := tx.Query(`SELECT id, conversation_id, message_id, agent_id, provider, model, project, session_id, cost_usd, input_tokens, output_tokens, cache_read_tokens, cache_write_tokens, reasoning_tokens, total_tokens, status, error, progress, created_at, started_at, completed_at FROM agent_turns WHERE status IN ('queued', 'running') ORDER BY created_at, id`)
	if err != nil {
		return 0, err
	}
	var turns []Turn
	var interruptedEvents []Event
	for rows.Next() {
		var turn Turn
		if err := rows.Scan(&turn.ID, &turn.ConversationID, &turn.MessageID, &turn.AgentID, &turn.Provider, &turn.Model, &turn.Project, &turn.SessionID, &turn.CostUSD, &turn.InputTokens, &turn.OutputTokens, &turn.CacheReadTokens, &turn.CacheWriteTokens, &turn.ReasoningTokens, &turn.TotalTokens, &turn.Status, &turn.Error, &turn.Progress, &turn.CreatedAt, &turn.StartedAt, &turn.CompletedAt); err != nil {
			rows.Close()
			return 0, err
		}
		turns = append(turns, turn)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return 0, err
	}
	rows.Close()
	for _, turn := range turns {
		turn.Status = "interrupted"
		turn.Error = "server restarted before completion"
		turn.CompletedAt = now()
		if _, err := tx.Exec(`UPDATE agent_turns SET status = ?, error = ?, completed_at = ? WHERE id = ? AND status IN ('queued', 'running')`, turn.Status, turn.Error, turn.CompletedAt, turn.ID); err != nil {
			return 0, err
		}
		event, err := appendEventTx(tx, "agent_turn.interrupted", turn.ConversationID, "", turn.AgentID, turn)
		if err != nil {
			return 0, err
		}
		interruptedEvents = append(interruptedEvents, event)
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	for _, event := range interruptedEvents {
		s.emitEvent(event)
	}
	return len(turns), nil
}

func (s *Store) ListTurns(conversationID, actorID string) ([]Turn, error) {
	var allowed int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM memberships WHERE conversation_id = ? AND actor_id = ?`, conversationID, actorID).Scan(&allowed); err != nil {
		return nil, err
	}
	if allowed == 0 {
		return nil, fmt.Errorf("conversation access denied")
	}
	rows, err := s.db.Query(`SELECT id, conversation_id, message_id, agent_id, provider, model, project, session_id, cost_usd, input_tokens, output_tokens, cache_read_tokens, cache_write_tokens, reasoning_tokens, total_tokens, status, error, progress, created_at, started_at, completed_at FROM agent_turns WHERE conversation_id = ? ORDER BY created_at, id`, conversationID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var result []Turn
	for rows.Next() {
		var turn Turn
		if err := rows.Scan(&turn.ID, &turn.ConversationID, &turn.MessageID, &turn.AgentID, &turn.Provider, &turn.Model, &turn.Project, &turn.SessionID, &turn.CostUSD, &turn.InputTokens, &turn.OutputTokens, &turn.CacheReadTokens, &turn.CacheWriteTokens, &turn.ReasoningTokens, &turn.TotalTokens, &turn.Status, &turn.Error, &turn.Progress, &turn.CreatedAt, &turn.StartedAt, &turn.CompletedAt); err != nil {
			return nil, err
		}
		result = append(result, turn)
	}
	return result, rows.Err()
}

func (s *Store) loadContext(messageID string) ([]ContextRef, error) {
	rows, err := s.db.Query(`SELECT kind, entity_id, label, route, snapshot, source, sensitive, availability, resolved, authorized, reason FROM context_refs WHERE message_id = ? ORDER BY ordinal`, messageID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var result []ContextRef
	for rows.Next() {
		var ref ContextRef
		var sensitive, resolved, authorized int
		if err := rows.Scan(&ref.Kind, &ref.EntityID, &ref.Label, &ref.Route, &ref.Snapshot, &ref.Source, &sensitive, &ref.Availability, &resolved, &authorized, &ref.Reason); err != nil {
			return nil, err
		}
		ref.Sensitive = sensitive != 0
		ref.Resolved = resolved != 0
		ref.Authorized = authorized != 0
		result = append(result, ref)
	}
	return result, rows.Err()
}

func (s *Store) loadReactions(messageID string) ([]Reaction, error) {
	rows, err := s.db.Query(`SELECT message_id, actor_id, kind, created_at FROM reactions WHERE message_id = ? ORDER BY created_at, actor_id, kind`, messageID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var result []Reaction
	for rows.Next() {
		var reaction Reaction
		if err := rows.Scan(&reaction.MessageID, &reaction.ActorID, &reaction.Kind, &reaction.CreatedAt); err != nil {
			return nil, err
		}
		result = append(result, reaction)
	}
	return result, rows.Err()
}

func (s *Store) ListThreads(conversationID, actorID string) ([]Thread, error) {
	var allowed int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM memberships WHERE conversation_id = ? AND actor_id = ?`, conversationID, actorID).Scan(&allowed); err != nil {
		return nil, err
	}
	if allowed == 0 {
		return nil, fmt.Errorf("conversation access denied")
	}
	rows, err := s.db.Query(`SELECT t.id, t.conversation_id, t.root_message_id, t.state, COUNT(m.id), t.created_at, t.updated_at FROM threads t LEFT JOIN messages m ON m.thread_id = t.id WHERE t.conversation_id = ? GROUP BY t.id, t.conversation_id, t.root_message_id, t.state, t.created_at, t.updated_at ORDER BY t.updated_at, t.id`, conversationID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var result []Thread
	for rows.Next() {
		var thread Thread
		if err := rows.Scan(&thread.ID, &thread.ConversationID, &thread.RootMessageID, &thread.State, &thread.ReplyCount, &thread.CreatedAt, &thread.UpdatedAt); err != nil {
			return nil, err
		}
		result = append(result, thread)
	}
	return result, rows.Err()
}

func (s *Store) SetReaction(messageID, actorID, kind string) (Reaction, Event, error) {
	if strings.TrimSpace(kind) == "" {
		return Reaction{}, Event{}, errors.New("reaction kind is required")
	}
	tx, err := s.db.Begin()
	if err != nil {
		return Reaction{}, Event{}, err
	}
	defer tx.Rollback()
	var conversationID string
	if err := tx.QueryRow(`SELECT conversation_id FROM messages WHERE id = ?`, messageID).Scan(&conversationID); err != nil {
		return Reaction{}, Event{}, err
	}
	var allowed int
	if err := tx.QueryRow(`SELECT COUNT(*) FROM memberships WHERE conversation_id = ? AND actor_id = ?`, conversationID, actorID).Scan(&allowed); err != nil || allowed == 0 {
		return Reaction{}, Event{}, fmt.Errorf("conversation access denied")
	}
	created := now()
	if _, err := tx.Exec(`INSERT INTO reactions(message_id, actor_id, kind, created_at) VALUES (?, ?, ?, ?) ON CONFLICT(message_id, actor_id, kind) DO UPDATE SET created_at = excluded.created_at`, messageID, actorID, kind, created); err != nil {
		return Reaction{}, Event{}, err
	}
	reaction := Reaction{MessageID: messageID, ActorID: actorID, Kind: kind, CreatedAt: created}
	event, err := appendEventTx(tx, "reaction.set", conversationID, "", actorID, reaction)
	if err != nil {
		return Reaction{}, Event{}, err
	}
	if err := tx.Commit(); err != nil {
		return Reaction{}, Event{}, err
	}
	s.emitEvent(event)
	return reaction, event, nil
}

func (s *Store) RemoveReaction(messageID, actorID, kind string) (Event, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return Event{}, err
	}
	defer tx.Rollback()
	var conversationID string
	if err := tx.QueryRow(`SELECT conversation_id FROM messages WHERE id = ?`, messageID).Scan(&conversationID); err != nil {
		return Event{}, err
	}
	if _, err := tx.Exec(`DELETE FROM reactions WHERE message_id = ? AND actor_id = ? AND kind = ?`, messageID, actorID, kind); err != nil {
		return Event{}, err
	}
	event, err := appendEventTx(tx, "reaction.removed", conversationID, "", actorID, Reaction{MessageID: messageID, ActorID: actorID, Kind: kind})
	if err != nil {
		return Event{}, err
	}
	if err := tx.Commit(); err != nil {
		return Event{}, err
	}
	s.emitEvent(event)
	return event, nil
}

func (s *Store) CreateTurn(turn Turn) (Turn, Event, error) {
	if turn.ID == "" {
		turn.ID = newID("turn")
	}
	if turn.CreatedAt == "" {
		turn.CreatedAt = now()
	}
	if turn.Status == "" {
		turn.Status = "queued"
	}
	tx, err := s.db.Begin()
	if err != nil {
		return turn, Event{}, err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`INSERT INTO agent_turns(id, conversation_id, message_id, agent_id, provider, model, project, session_id, cost_usd, input_tokens, output_tokens, cache_read_tokens, cache_write_tokens, reasoning_tokens, total_tokens, status, error, progress, created_at, started_at, completed_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, turn.ID, turn.ConversationID, turn.MessageID, turn.AgentID, turn.Provider, turn.Model, turn.Project, turn.SessionID, turn.CostUSD, turn.InputTokens, turn.OutputTokens, turn.CacheReadTokens, turn.CacheWriteTokens, turn.ReasoningTokens, turn.TotalTokens, turn.Status, turn.Error, turn.Progress, turn.CreatedAt, turn.StartedAt, turn.CompletedAt); err != nil {
		return turn, Event{}, err
	}
	event, err := appendEventTx(tx, "agent_turn.queued", turn.ConversationID, "", turn.AgentID, turn)
	if err != nil {
		return turn, Event{}, err
	}
	if err := tx.Commit(); err != nil {
		return turn, Event{}, err
	}
	s.emitEvent(event)
	return turn, event, nil
}

func (s *Store) UpdateTurn(turn Turn) (Turn, Event, error) {
	if turn.ID == "" {
		return turn, Event{}, errors.New("turn id is required")
	}
	tx, err := s.db.Begin()
	if err != nil {
		return turn, Event{}, err
	}
	defer tx.Rollback()
	result, err := tx.Exec(`UPDATE agent_turns SET project = ?, session_id = ?, cost_usd = ?, input_tokens = ?, output_tokens = ?, cache_read_tokens = ?, cache_write_tokens = ?, reasoning_tokens = ?, total_tokens = ?, status = ?, error = ?, progress = ?, started_at = ?, completed_at = ? WHERE id = ?`, turn.Project, turn.SessionID, turn.CostUSD, turn.InputTokens, turn.OutputTokens, turn.CacheReadTokens, turn.CacheWriteTokens, turn.ReasoningTokens, turn.TotalTokens, turn.Status, turn.Error, turn.Progress, turn.StartedAt, turn.CompletedAt, turn.ID)
	if err != nil {
		return turn, Event{}, err
	}
	if n, _ := result.RowsAffected(); n == 0 {
		return turn, Event{}, sql.ErrNoRows
	}
	event, err := appendEventTx(tx, "agent_turn."+turn.Status, turn.ConversationID, "", turn.AgentID, turn)
	if err != nil {
		return turn, Event{}, err
	}
	if err := tx.Commit(); err != nil {
		return turn, Event{}, err
	}
	s.emitEvent(event)
	return turn, event, nil
}

func (s *Store) Replay(after int64, conversationID, actorID string, limit int) ([]Event, error) {
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	query := `SELECT e.sequence, e.id, e.kind, e.version, e.conversation_id, e.thread_id, e.actor_id, e.created_at, e.payload_json FROM events e`
	args := []any{after}
	if conversationID != "" {
		query += ` JOIN memberships m ON m.conversation_id = e.conversation_id AND m.actor_id = ? WHERE e.sequence > ? AND e.conversation_id = ?`
		args = []any{actorID, after, conversationID}
	} else {
		query += ` WHERE e.sequence > ? AND (e.conversation_id = '' OR EXISTS (SELECT 1 FROM memberships m WHERE m.conversation_id = e.conversation_id AND m.actor_id = ?))`
		args = []any{after, actorID}
	}
	query += ` ORDER BY e.sequence LIMIT ?`
	args = append(args, limit)
	rows, err := s.db.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var events []Event
	for rows.Next() {
		var event Event
		var payload string
		if err := rows.Scan(&event.Sequence, &event.ID, &event.Kind, &event.Version, &event.ConversationID, &event.ThreadID, &event.ActorID, &event.CreatedAt, &payload); err != nil {
			return nil, err
		}
		event.Payload = json.RawMessage(payload)
		events = append(events, event)
	}
	return events, rows.Err()
}

func scanConversationMeta(scanner interface{ Scan(...any) error }, c *Conversation) error {
	var policyJSON string
	if err := scanner.Scan(&c.ID, &c.Kind, &c.Visibility, &c.Name, &c.Topic, &c.Project, &c.Host, &policyJSON, &c.CreatedAt, &c.UpdatedAt, &c.AgentCount, &c.MessageCount, &c.UnreadCount, &c.LatestSequence); err != nil {
		return err
	}
	c.Policy = decodeCapabilityPolicy(policyJSON)
	return nil
}

func NewMessageID() string { return newID("msg") }

func (s *Store) Search(actorID, query string, limit int) ([]Message, error) {
	if strings.TrimSpace(query) == "" {
		return []Message{}, nil
	}
	if limit <= 0 || limit > 100 {
		limit = 20
	}
	terms := make([]string, 0, len(strings.Fields(query)))
	var token strings.Builder
	flush := func() {
		if token.Len() > 0 {
			terms = append(terms, token.String()+"*")
			token.Reset()
		}
	}
	for _, r := range query {
		if unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_' {
			token.WriteRune(r)
		} else {
			flush()
		}
	}
	flush()
	if len(terms) == 0 {
		return []Message{}, nil
	}
	ftsQuery := strings.Join(terms, " ")
	rows, err := s.db.Query(`SELECT m.id, m.conversation_id, m.thread_id, m.reply_to_id, m.actor_id, m.actor_kind, m.content, m.status, m.agent_turn_id, m.created_at, m.edited_at, m.deleted_at, m.external_source, m.external_conversation_id, m.external_message_id FROM message_fts f JOIN messages m ON m.id = f.message_id JOIN memberships mem ON mem.conversation_id = m.conversation_id AND mem.actor_id = ? WHERE f.content MATCH ? AND m.deleted_at = '' ORDER BY m.created_at DESC LIMIT ?`, actorID, ftsQuery, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var result []Message
	for rows.Next() {
		var message Message
		if err := rows.Scan(&message.ID, &message.ConversationID, &message.ThreadID, &message.ReplyToID, &message.ActorID, &message.ActorKind, &message.Content, &message.Status, &message.AgentTurnID, &message.CreatedAt, &message.EditedAt, &message.DeletedAt, &message.ExternalSource, &message.ExternalConversationID, &message.ExternalMessageID); err != nil {
			return nil, err
		}
		result = append(result, message)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for i := range result {
		result[i].Attachments, err = s.loadAttachments(result[i].ID)
		if err != nil {
			return nil, err
		}
	}
	return result, nil
}

func (s *Store) GetDraft(conversationID, actorID string) (Draft, error) {
	if err := s.requireMembership(conversationID, actorID); err != nil {
		return Draft{}, err
	}
	var draft Draft
	var contextJSON string
	err := s.db.QueryRow(`SELECT conversation_id, actor_id, content, thread_id, reply_to_id, context_json, updated_at FROM drafts WHERE conversation_id = ? AND actor_id = ?`, conversationID, actorID).Scan(&draft.ConversationID, &draft.ActorID, &draft.Content, &draft.ThreadID, &draft.ReplyToID, &contextJSON, &draft.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return Draft{ConversationID: conversationID, ActorID: actorID}, nil
	}
	if err != nil {
		return Draft{}, err
	}
	if contextJSON != "" {
		_ = json.Unmarshal([]byte(contextJSON), &draft.Context)
	}
	return draft, nil
}

func (s *Store) SaveDraft(draft Draft) error {
	if err := s.requireMembership(draft.ConversationID, draft.ActorID); err != nil {
		return err
	}
	if draft.UpdatedAt == "" {
		draft.UpdatedAt = now()
	}
	contextJSON, err := json.Marshal(draft.Context)
	if err != nil {
		return err
	}
	_, err = s.db.Exec(`INSERT INTO drafts(conversation_id, actor_id, content, thread_id, reply_to_id, context_json, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?) ON CONFLICT(conversation_id, actor_id) DO UPDATE SET content = excluded.content, thread_id = excluded.thread_id, reply_to_id = excluded.reply_to_id, context_json = excluded.context_json, updated_at = excluded.updated_at`, draft.ConversationID, draft.ActorID, draft.Content, draft.ThreadID, draft.ReplyToID, string(contextJSON), draft.UpdatedAt)
	return err
}

func (s *Store) DeleteDraft(conversationID, actorID string) error {
	if err := s.requireMembership(conversationID, actorID); err != nil {
		return err
	}
	_, err := s.db.Exec(`DELETE FROM drafts WHERE conversation_id = ? AND actor_id = ?`, conversationID, actorID)
	return err
}

func (s *Store) GetReadState(conversationID, actorID string) (ReadState, error) {
	if err := s.requireMembership(conversationID, actorID); err != nil {
		return ReadState{}, err
	}
	var state ReadState
	err := s.db.QueryRow(`SELECT conversation_id, actor_id, last_sequence, message_id, updated_at FROM read_state WHERE conversation_id = ? AND actor_id = ?`, conversationID, actorID).Scan(&state.ConversationID, &state.ActorID, &state.LastSequence, &state.MessageID, &state.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return ReadState{ConversationID: conversationID, ActorID: actorID}, nil
	}
	return state, err
}

func (s *Store) MarkRead(state ReadState) error {
	if err := s.requireMembership(state.ConversationID, state.ActorID); err != nil {
		return err
	}
	if state.UpdatedAt == "" {
		state.UpdatedAt = now()
	}
	_, err := s.db.Exec(`INSERT INTO read_state(conversation_id, actor_id, last_sequence, message_id, updated_at) VALUES (?, ?, ?, ?, ?) ON CONFLICT(conversation_id, actor_id) DO UPDATE SET last_sequence = MAX(read_state.last_sequence, excluded.last_sequence), message_id = CASE WHEN excluded.last_sequence >= read_state.last_sequence THEN excluded.message_id ELSE read_state.message_id END, updated_at = excluded.updated_at`, state.ConversationID, state.ActorID, state.LastSequence, state.MessageID, state.UpdatedAt)
	return err
}

func (s *Store) requireMembership(conversationID, actorID string) error {
	if conversationID == "" || actorID == "" {
		return errors.New("conversation and actor are required")
	}
	var allowed int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM memberships WHERE conversation_id = ? AND actor_id = ?`, conversationID, actorID).Scan(&allowed); err != nil {
		return err
	}
	if allowed == 0 {
		return fmt.Errorf("conversation access denied")
	}
	return nil
}

func appendEventTx(tx *sql.Tx, kind, conversationID, threadID, actorID string, payload any) (Event, error) {
	data, err := json.Marshal(payload)
	if err != nil {
		return Event{}, err
	}
	event := Event{ID: newID("event"), Kind: kind, Version: 1, ConversationID: conversationID, ThreadID: threadID, ActorID: actorID, CreatedAt: now(), Payload: data}
	result, err := tx.Exec(`INSERT INTO events(id, kind, version, conversation_id, thread_id, actor_id, created_at, payload_json) VALUES (?, ?, ?, ?, ?, ?, ?, ?)`, event.ID, event.Kind, event.Version, event.ConversationID, event.ThreadID, event.ActorID, event.CreatedAt, string(event.Payload))
	if err != nil {
		return Event{}, err
	}
	event.Sequence, err = result.LastInsertId()
	return event, err
}

func scanConversation(scanner interface{ Scan(...any) error }, c *Conversation) error {
	var policyJSON string
	if err := scanner.Scan(&c.ID, &c.Kind, &c.Visibility, &c.Name, &c.Topic, &c.Project, &c.Host, &policyJSON, &c.CreatedAt, &c.UpdatedAt); err != nil {
		return err
	}
	c.Policy = decodeCapabilityPolicy(policyJSON)
	return nil
}

func boolInt(value bool) int {
	if value {
		return 1
	}
	return 0
}

func now() string { return time.Now().UTC().Format(time.RFC3339Nano) }

func newID(prefix string) string {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return fmt.Sprintf("%s-%d", prefix, time.Now().UnixNano())
	}
	return prefix + "-" + hex.EncodeToString(b)
}
