package config

import (
	"os"
	"os/exec"
	"path/filepath"
	"sync"

	"gopkg.in/yaml.v3"
)

type Config struct {
	Version           string                    `yaml:"version,omitempty"`
	Terminal          string                    `yaml:"terminal"`
	CustomTermCmd     string                    `yaml:"custom_terminal_cmd,omitempty"`
	NewProjectDir     string                    `yaml:"new_project_dir"`
	Theme             string                    `yaml:"theme,omitempty"`
	SortBy            string                    `yaml:"sort_by,omitempty"`
	GroupBy           string                    `yaml:"group_by,omitempty"`
	DisabledProviders []string                  `yaml:"disabled_providers,omitempty"`
	ProviderPaths     map[string]string         `yaml:"provider_paths,omitempty"`
	PluginConfigs     map[string]map[string]any `yaml:"plugins,omitempty"`
	RemoteSources     []map[string]any          `yaml:"remote_sources,omitempty"`
	ExtraPath         []string                  `yaml:"extra_path,omitempty"`
	AgentPrompt       string                    `yaml:"agent_prompt,omitempty"`
	ToolConfigFiles   map[string]string         `yaml:"tool_config_files,omitempty"`
	EnableMCP         bool                      `yaml:"enable_mcp,omitempty"`
	EnableScanner     bool                      `yaml:"enable_scanner,omitempty"`
	ScanSkipRules     []string                  `yaml:"scan_skip_rules,omitempty"`
	ScanExtraHints    []string                  `yaml:"scan_extra_hints,omitempty"`

	GitHubSync []GitHubSyncConfig      `yaml:"github_sync,omitempty"`
	Webhooks   []WebhookConfig         `yaml:"webhooks,omitempty"`
	Harness    HarnessConfig           `yaml:"harness,omitempty"`
	Roles      map[string]RolePreset   `yaml:"roles,omitempty"`
	Templates  map[string]TaskTemplate `yaml:"templates,omitempty"`
	MCPServers map[string]MCPServerDef `yaml:"mcp_servers,omitempty"`
	Telegram   TelegramConfig          `yaml:"telegram,omitempty"`
}

// TelegramConfig controls the optional collaboration adapter. BotToken should
// normally come from VIBECOCKPIT_TELEGRAM_BOT_TOKEN rather than config.yaml.
type TelegramConfig struct {
	Enabled              bool              `yaml:"enabled,omitempty" json:"enabled"`
	BotToken             string            `yaml:"bot_token,omitempty" json:"-"`
	ConversationID       string            `yaml:"conversation_id,omitempty" json:"conversationId,omitempty"`
	Conversations        map[string]string `yaml:"conversations,omitempty" json:"conversations,omitempty"` // external chat/topic key -> local conversation ID
	AttachmentDir        string            `yaml:"attachment_dir,omitempty" json:"-"`
	AttachmentMaxBytes   int64             `yaml:"attachment_max_bytes,omitempty" json:"attachmentMaxBytes,omitempty"`
	RateLimitPerMinute   int               `yaml:"rate_limit_per_minute,omitempty" json:"rateLimitPerMinute,omitempty"`
	AllowedUsers         []string          `yaml:"allowed_users,omitempty" json:"allowedUsers,omitempty"`
	AllowedGroups        []string          `yaml:"allowed_groups,omitempty" json:"allowedGroups,omitempty"`
	RequireMentionGroups bool              `yaml:"require_mention_in_groups,omitempty" json:"requireMentionInGroups,omitempty"`
	PollTimeoutSeconds   int               `yaml:"poll_timeout_seconds,omitempty" json:"pollTimeoutSeconds,omitempty"`
	APIBaseURL           string            `yaml:"api_base_url,omitempty" json:"-"`
}

// RolePreset is a named agent specialization (triage, implement, critic,
// fixer, ...). A task's Role field references one of these by name;
// explicit task fields always win over the preset.
type RolePreset struct {
	Tool          string   `yaml:"tool,omitempty" json:"tool,omitempty"`
	Model         string   `yaml:"model,omitempty" json:"model,omitempty"`
	PromptFile    string   `yaml:"prompt_file,omitempty" json:"promptFile,omitempty"`
	Prompt        string   `yaml:"prompt,omitempty" json:"prompt,omitempty"`
	MCP           []string `yaml:"mcp,omitempty" json:"mcp,omitempty"`
	Env           []string `yaml:"env,omitempty" json:"env,omitempty"` // variable names to pass through
	Readonly      bool     `yaml:"readonly,omitempty" json:"readonly,omitempty"`
	MaxIterations int      `yaml:"max_iterations,omitempty" json:"maxIterations,omitempty"`
}

// TaskTemplate is a named playbook: pre-fills a new task's role, tool,
// model, priority, description prompt and acceptance criteria. Applied
// at creation time; explicit values always win over the template.
type TaskTemplate struct {
	Role        string   `yaml:"role,omitempty" json:"role,omitempty"`
	Tool        string   `yaml:"tool,omitempty" json:"tool,omitempty"`
	Model       string   `yaml:"model,omitempty" json:"model,omitempty"`
	Priority    string   `yaml:"priority,omitempty" json:"priority,omitempty"`
	Description string   `yaml:"description,omitempty" json:"description,omitempty"` // prompt prefix
	Acceptance  []string `yaml:"acceptance,omitempty" json:"acceptance,omitempty"`
	MCP         []string `yaml:"mcp,omitempty" json:"mcp,omitempty"`
}

// MCPServerDef is a named MCP server that roles/tasks/jobs can inject
// into the agent's tool config. Exactly one of Command or URL is set.
type MCPServerDef struct {
	Command string   `yaml:"command,omitempty" json:"command,omitempty"`
	Args    []string `yaml:"args,omitempty" json:"args,omitempty"`
	URL     string   `yaml:"url,omitempty" json:"url,omitempty"`
}

// DefaultRolePrompts are built-in prompts for the standard roles, used
// when a role has neither prompt nor prompt_file configured.
var DefaultRolePrompts = map[string]string{
	"triage":    `You are a triage agent. Analyze the task and improve its definition on the board via the vibecockpit MCP tools: clarify the description (problem, repro, scope) and add concrete acceptance criteria — use "run:" prefixed commands for automatable checks. Do NOT modify any code. Finish by moving the task back to the backlog column.`,
	"implement": `You are an implementation agent. Complete the task described below end-to-end: explore the codebase, make the changes, and verify them against the acceptance criteria. Commit your work with a descriptive message when done.`,
	"critic":    `You are a code review agent. Review the changes on the current branch (git diff main...HEAD) against the task's acceptance criteria. Look for correctness issues, missing tests, and violations of project conventions. Do NOT modify code — report your verdict. End your response with exactly one line: VERDICT: PASS or VERDICT: FAIL followed by reasoning.`,
	"fixer":     `You are a fixer agent. A previous attempt or CI run failed. Read the task description and the failure context below, then make the minimal changes needed to make all acceptance criteria pass. Commit your fixes when done.`,
}

// RolePresetFor resolves a role name to its preset: user-defined roles
// from the config win, built-in roles fall back to a preset carrying
// just the default prompt. ok is false for unknown roles.
func (c *Config) RolePresetFor(name string) (preset RolePreset, ok bool) {
	if p, found := c.Roles[name]; found {
		return p, true
	}
	if prompt, found := DefaultRolePrompts[name]; found {
		return RolePreset{Prompt: prompt}, true
	}
	return RolePreset{}, false
}

// GitHubSyncConfig describes one repo whose issues/PRs are mirrored onto
// a board by the harness poller.
type GitHubSyncConfig struct {
	Repo            string `yaml:"repo" json:"repo"`                       // owner/name
	Board           string `yaml:"board" json:"board"`                     // target board name
	Label           string `yaml:"label,omitempty" json:"label,omitempty"` // only sync issues with this label
	IntervalMinutes int    `yaml:"interval_minutes,omitempty" json:"intervalMinutes,omitempty"`
	AutoDispatch    bool   `yaml:"auto_dispatch,omitempty" json:"autoDispatch,omitempty"`
	Playbook        string `yaml:"playbook,omitempty" json:"playbook,omitempty"` // template applied to newly synced tasks
}

// HarnessConfig holds limits for the auto-dispatch loop.
type HarnessConfig struct {
	MaxConcurrent int     `yaml:"max_concurrent,omitempty" json:"maxConcurrent,omitempty"`
	CostCap       float64 `yaml:"cost_cap,omitempty" json:"costCap,omitempty"`
}

// WebhookConfig declares one inbound webhook endpoint, reachable at
// POST /api/webhooks/{name}. The HMAC secret is read from the
// environment variable named by SecretEnv (never stored in config).
type WebhookConfig struct {
	Name      string `yaml:"name" json:"name"`                                // endpoint slug, e.g. "github"
	Source    string `yaml:"source" json:"source"`                            // "github" (more sources later)
	SecretEnv string `yaml:"secret_env,omitempty" json:"secretEnv,omitempty"` // env var holding the HMAC secret
	Board     string `yaml:"board" json:"board"`                              // target board for created tasks
}

var Models = []string{
	"claude-opus-4-7",
	"claude-opus-4-6[1m]",
	"claude-opus-4-6",
	"claude-sonnet-4-6",
	"claude-haiku-4-5-20251001",
}

var allTerminals = []string{
	"kitty",
	"alacritty",
	"wezterm",
	"ghostty",
	"hyper",
	"gnome-terminal",
	"konsole",
	"xterm",
	"iterm2",
	"terminal.app",
}

var (
	availableOnce      sync.Once
	availableTerminals []string
)

func AvailableTerminals() []string {
	availableOnce.Do(func() {
		availableTerminals = []string{"default"}
		for _, t := range allTerminals {
			if _, err := exec.LookPath(t); err == nil {
				availableTerminals = append(availableTerminals, t)
			}
		}
		availableTerminals = append(availableTerminals, "custom")
	})
	return availableTerminals
}

func Default() *Config {
	home, _ := os.UserHomeDir()
	return &Config{
		Terminal:      "default",
		NewProjectDir: filepath.Join(home, "Documents", "Workspace"),
		Theme:         "light",
		SortBy:        "modified",
	}
}

func Load() *Config {
	cfg := Default()
	data, err := os.ReadFile(Path())
	if err != nil {
		return cfg
	}
	_ = yaml.Unmarshal(data, cfg)
	return cfg
}

func (c *Config) Save() error {
	p := Path()
	if err := os.MkdirAll(filepath.Dir(p), 0755); err != nil {
		return err
	}
	data, err := yaml.Marshal(c)
	if err != nil {
		return err
	}
	return os.WriteFile(p, data, 0644)
}

func Path() string {
	if xdg := os.Getenv("XDG_CONFIG_HOME"); xdg != "" {
		return filepath.Join(xdg, "vibecockpit", "config.yaml")
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".config", "vibecockpit", "config.yaml")
}
