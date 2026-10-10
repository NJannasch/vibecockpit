package inventory

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

type toolDef struct {
	ID          string
	Name        string
	Binary      string
	ConfigDir   string // relative to home
	DataDir     string // relative to home
	VersionFlag string
	InstallHint string
}

var toolDefs = []toolDef{
	{
		ID: "dsh", Name: "DeepSeek Harness", Binary: "dsh",
		ConfigDir: ".dsh", DataDir: ".dsh/sessions", VersionFlag: "--version",
		InstallHint: "npm install -g @deepseek-ai/dsh",
	},
	{
		ID: "claude", Name: "Claude Code", Binary: "claude",
		ConfigDir: ".claude", DataDir: ".claude/projects",
		VersionFlag: "--version",
		InstallHint: "npm install -g @anthropic-ai/claude-code",
	},
	{
		ID: "codex", Name: "Codex CLI", Binary: "codex",
		ConfigDir: ".codex", DataDir: ".codex",
		VersionFlag: "--version",
		InstallHint: "npm install -g @openai/codex",
	},
	{
		ID: "copilot", Name: "Copilot CLI", Binary: "github-copilot",
		ConfigDir: ".copilot", DataDir: ".copilot/session-state",
		VersionFlag: "--version",
		InstallHint: "npm install -g @github/copilot",
	},
	{
		ID: "gemini", Name: "Gemini CLI", Binary: "gemini",
		ConfigDir: ".gemini", DataDir: ".gemini/tmp",
		VersionFlag: "--version",
		InstallHint: "npm install -g @google/gemini-cli",
	},
	{
		ID: "opencode", Name: "OpenCode", Binary: "opencode",
		ConfigDir: ".config/opencode", DataDir: ".local/share/opencode",
		VersionFlag: "--version",
		InstallHint: "go install github.com/opencode-ai/opencode@latest",
	},
	{
		ID: "cursor-cli", Name: "Cursor Agent (CLI)", Binary: "agent",
		ConfigDir: ".cursor", DataDir: ".cursor/chats",
		VersionFlag: "--version",
	},
	{
		ID: "cursor-ide", Name: "Cursor (IDE)", Binary: "cursor",
		ConfigDir: ".config/Cursor", DataDir: ".config/Cursor/User/globalStorage",
		VersionFlag: "--version",
		InstallHint: "Download from cursor.com",
	},
	{
		ID: "antigravity", Name: "Antigravity", Binary: "antigravity",
		ConfigDir: ".gemini/antigravity", DataDir: ".gemini/antigravity/conversations",
		VersionFlag: "--version",
		InstallHint: "Download from developers.google.com/gemini",
	},
	{
		ID: "agy", Name: "Agy CLI", Binary: "agy",
		ConfigDir: ".gemini/antigravity-cli", DataDir: ".gemini/antigravity-cli/conversations",
		VersionFlag: "--version",
		InstallHint: "npm install -g agy",
	},
	{
		ID: "kimi", Name: "Kimi Code", Binary: "kimi",
		ConfigDir: ".kimi-code", DataDir: ".kimi-code/sessions",
		VersionFlag: "--version",
		InstallHint: "curl -fsSL https://code.kimi.com/kimi-code/install.sh | bash",
	},
	{
		ID: "aider", Name: "Aider", Binary: "aider",
		VersionFlag: "--version",
		InstallHint: "pip install aider-chat",
	},
	{
		ID: "goose", Name: "Goose", Binary: "goose",
		ConfigDir:   ".config/goose",
		VersionFlag: "--version",
		InstallHint: "Download from github.com/block/goose/releases",
	},
	{
		ID: "amp", Name: "Amp", Binary: "amp",
		ConfigDir:   ".config/amp",
		VersionFlag: "--version",
		InstallHint: "npm install -g @sourcegraph/amp",
	},
	{
		ID: "devin", Name: "Devin", Binary: "devin",
		ConfigDir:   ".config/devin",
		VersionFlag: "--version",
		InstallHint: "Download from devin.ai",
	},
	{
		ID: "amazonq", Name: "Amazon Q Developer", Binary: "q",
		ConfigDir:   ".aws/amazonq",
		VersionFlag: "--version",
		InstallHint: "Download from aws.amazon.com/q/developer",
	},
	{
		ID: "continue", Name: "Continue.dev", Binary: "continue",
		ConfigDir: ".continue",
	},
	{
		ID: "windsurf", Name: "Windsurf", Binary: "windsurf",
		ConfigDir:   ".codeium/windsurf",
		InstallHint: "Download from windsurf.com",
	},
	{
		ID: "trae", Name: "Trae", Binary: "trae",
		InstallHint: "Download from trae.ai",
	},
	{
		ID: "kilo", Name: "Kilo Code", Binary: "kilo",
		ConfigDir: ".config/kilo",
	},
	{
		ID: "qwen", Name: "Qwen Code", Binary: "qwen",
		ConfigDir: ".qwen",
	},
}

func InstallHint(binary string) string {
	for _, def := range toolDefs {
		if def.Binary == binary {
			return def.InstallHint
		}
	}
	return ""
}

func init() {
	if runtime.GOOS == "darwin" {
		for i := range toolDefs {
			if toolDefs[i].ID == "cursor-ide" {
				toolDefs[i].ConfigDir = "Library/Application Support/Cursor"
				toolDefs[i].DataDir = "Library/Application Support/Cursor/User/globalStorage"
			}
		}
	}
}

func scanTools() []ToolInfo {
	home, _ := os.UserHomeDir()
	tools := make([]ToolInfo, 0, len(toolDefs))

	for _, def := range toolDefs {
		t := ToolInfo{
			ID:          def.ID,
			Name:        def.Name,
			InstallHint: def.InstallHint,
		}

		if bin, err := exec.LookPath(def.Binary); err == nil {
			t.Installed = true
			t.BinaryPath = bin
			t.Version = getVersion(bin, def.VersionFlag)
		}

		if def.ConfigDir != "" {
			dir := filepath.Join(home, def.ConfigDir)
			if def.ID == "dsh" && os.Getenv("DSH_HOME") != "" {
				dir = os.Getenv("DSH_HOME")
			}
			if info, err := os.Stat(dir); err == nil && info.IsDir() {
				t.ConfigDir = dir
				if !t.Installed {
					t.Installed = true
				}
			}
		}

		if def.DataDir != "" {
			dir := filepath.Join(home, def.DataDir)
			if def.ID == "dsh" && os.Getenv("DSH_HOME") != "" {
				dir = filepath.Join(os.Getenv("DSH_HOME"), "sessions")
			}
			if info, err := os.Stat(dir); err == nil && info.IsDir() {
				t.DataDir = dir
			}
		}

		tools = append(tools, t)
	}

	return tools
}

func getVersion(bin, flag string) string {
	if flag == "" {
		return ""
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, bin, flag).CombinedOutput()
	if err != nil {
		return ""
	}
	v := strings.TrimSpace(string(out))
	// Take first line only
	if i := strings.IndexByte(v, '\n'); i > 0 {
		v = v[:i]
	}
	if len(v) > 100 {
		v = v[:100]
	}
	return v
}
