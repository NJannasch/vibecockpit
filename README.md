<p align="center">
  <img src="assets/cockpit-compact.svg" alt="VibeCockpit — Take your workflow and context to any coding agent" width="680"/>
</p>

<h1 align="center">VibeCockpit</h1>

<p align="center">
  <strong>Take your workflow and context to whatever coding agent you want to use.</strong><br>
  One local binary to browse sessions, search cross-tool transcript memory, inspect skills &amp; configs, and plug your history into any agent via MCP.
</p>

<p align="center">
  <a href="https://github.com/NJannasch/vibecockpit/releases"><img src="https://img.shields.io/github/v/release/NJannasch/vibecockpit?style=flat-square&color=3b5bdb" alt="Release"></a>
  <img src="https://img.shields.io/badge/Go-1.25+-00ADD8?style=flat-square&logo=go&logoColor=white" alt="Go">
  <img src="https://img.shields.io/badge/Svelte-5-ff3e00?style=flat-square&logo=svelte&logoColor=white" alt="Svelte">
  <img src="https://img.shields.io/badge/Platforms-Linux%20%7C%20macOS-lightgrey?style=flat-square" alt="Platforms">
  <a href="LICENSE"><img src="https://img.shields.io/badge/License-MIT-green?style=flat-square" alt="License"></a>
  <a href="https://vibecockpit.dev"><img src="https://img.shields.io/badge/Demo%20%26%20Site-vibecockpit.dev-3b5bdb?style=flat-square" alt="Website"></a>
  <a href="https://njannasch.dev/blog/switching-coding-agents-without-amnesia-vibecockpit/"><img src="https://img.shields.io/badge/Deep%20Dive-njannasch.dev-10b981?style=flat-square" alt="Engineering Write-up"></a>
</p>

---

## Why VibeCockpit?

Coding agents move fast. Today you might use **Claude Code**, tomorrow **Agy CLI**, **Codex**, **OpenCode**, **Cursor**, or **Gemini** — and each tool traps your conversation history, prompts, and decisions in its own local format.

**VibeCockpit** keeps your context portable and yours:
- **Search every past transcript across all tools** in milliseconds (local SQLite FTS5).
- **Give your new agent instant recall** of what you built in your previous agent via the built-in **MCP server** and **Agent Skill (`SKILL.md`)**.
- **See your entire AI workspace in one place** — sessions, `SKILL.md` files, `AGENTS.md` / `CLAUDE.md` instructions, MCP servers, usage heatmaps, and secret scans.
- **Resume where you left off** with one click in the Web UI or `vibecockpit resume --cwd` from your shell.

Single Go binary. Zero config. 100% local. See the live demo video at **[vibecockpit.dev](https://vibecockpit.dev)**.

---

## Quick Start

```bash
# Install or upgrade in place (Linux / macOS)
curl -fsSL https://raw.githubusercontent.com/NJannasch/vibecockpit/main/install.sh | bash

# Open the web dashboard (http://127.0.0.1:3456)
vibecockpit --web

# Or launch the terminal TUI
vibecockpit
```

No configuration needed — VibeCockpit automatically detects every supported tool installed on your machine.

---

## Connect Your Agents (MCP + Agent Skill)

Want **Agy**, **Claude Code**, **Codex**, **Cursor**, or **OpenCode** to recall decisions and code from your other agents?

### 1. Add the MCP server

Add this to your agent's MCP config (e.g. `~/.gemini/config/mcp_config.json`, `~/.cursor/mcp.json`, or `.mcp.json`):

```json
{
  "mcpServers": {
    "vibecockpit": {
      "command": "vibecockpit",
      "args": ["--mcp"]
    }
  }
}
```

> Enable MCP in `~/.config/vibecockpit/config.yaml` (`enable_mcp: true`, or toggle it in the Web UI Settings). All MCP responses are sanitized against 200+ gitleaks rules and logged locally.

### 2. Install the Agent Skill (`SKILL.md`)

Teach your agents *when* and *how* to query VibeCockpit (MCP tools first, `--json` CLI fallback, provider scoping, and dated-evidence guardrails):

```bash
mkdir -p ~/.agents/skills/vibecockpit && \
  curl -fsSL https://vibecockpit.dev/SKILL.md -o ~/.agents/skills/vibecockpit/SKILL.md
```

Source: [`skills/vibecockpit/SKILL.md`](skills/vibecockpit/SKILL.md)

---

## Supported Tools (12 Providers)

| Tool | Auto-detect | Resume | FTS5 Memory | Remote SSH |
|------|:-----------:|:------:|:-----------:|:----------:|
| [Claude Code](https://docs.anthropic.com/en/docs/claude-code) | ✅ | ✅ | ✅ Full | ✅ |
| **Agy CLI** (Antigravity CLI `.db` / `.pb` / `transcript.jsonl`) | ✅ | ✅ | ✅ Full | — |
| [Codex CLI](https://github.com/openai/codex) | ✅ | ✅ | Summary | ✅ |
| [OpenCode](https://opencode.ai) (V1 &amp; V2 storage) | ✅ | — | Summary | ✅ |
| [Gemini CLI](https://github.com/google-gemini/gemini-cli) | ✅ | — | Summary | ✅ |
| [GitHub Copilot CLI](https://docs.github.com/en/copilot/github-copilot-cli) | ✅ | ✅ | Summary | ✅ |
| [DeepSeek Harness](docs/deepseek-harness.md) (native v4 / zstd) | ✅ | Web | ✅ Full | — |
| Pi (`pi-coding-agent`) | ✅ | ✅ | ✅ Full | — |
| [Kimi Code](https://www.kimi.com/) | ✅ | ✅ | ✅ Full | ✅ |
| [Claude Desktop](https://claude.ai/download) (macOS) | ✅ | ✅ | ✅ Full | — |
| [Cursor Agent](https://www.cursor.com/) (CLI + IDE) | ✅ | ✅ | Summary | — |
| [Antigravity](https://idx.google.com/) (Google) | ✅ | ✅ | Summary | — |

> **FTS5 Memory:** `✅ Full` indexes full multi-turn transcripts (supporting `get_session_context`); `Summary` indexes session summary and first prompt.

Plus **15+ IDE extensions** across VS Code, Cursor, Windsurf, Trae, and Zed, and **custom remote agents** over SSH.

---

## What's Inside

- **Cross-tool FTS5 Memory** — Full-text search across past transcripts from every tool (`vibecockpit memory search`, Web UI, and MCP `search_memory` + `get_session_context`). Export/import your `memory.db` to move context between machines.
- **Skills &amp; Config Inventory** — Auto-discovers `SKILL.md` skills (`~/.agents/skills/`, `~/.claude/skills/`, `~/.codex/skills/`, project `.agents/skills/` &amp; `skills/`), `AGENTS.md` / `CLAUDE.md` / `.cursorrules`, MCP servers, and IDE extensions.
- **Usage &amp; 365-Day Heatmap** — Track sessions, tokens, estimated API-equivalent spend, and tool adoption milestones over time.
- **Secret Scanning** — Scan transcripts with 200+ gitleaks rules via Web UI, CLI (`vibecockpit secrets`), or MCP.
- **Web UI, Terminal TUI &amp; Scriptable CLI** — Calibrated Light/Dark Web UI (`⌘K` quick-jump), keyboard-driven Bubbletea TUI, and fast `--json` CLI subcommands.

---

## CLI Quick Reference

```bash
# Resume the latest session for the current repo
vibecockpit resume --cwd

# Search transcripts across every tool (FTS5: phrases, OR, NOT, prefix*)
vibecockpit memory search --limit 10 "cloudflare tunnel"
vibecockpit memory context --window 3 <session-id> <message-idx>

# Inspect discovered SKILL.md skills, AGENTS.md / CLAUDE.md, and MCP servers
vibecockpit inventory
vibecockpit inventory --type skills,instructions --json

# Fast provider-scoped session listing, usage, secret scan & health check
vibecockpit --list --provider agy --days 7 --json
vibecockpit costs --days 30
vibecockpit secrets --provider claude
vibecockpit doctor
```

---

## Privacy &amp; Network

- **100% local by default:** All session scanning, FTS5 indexing, and Web UI (`127.0.0.1:3456`) stay on your machine. VibeCockpit never modifies your session files (unless you explicitly delete a session).
- **Zero telemetry:** No analytics, no tracking, no personal API server.
- **Optional read-only GitHub checks:** The Web UI checks `api.github.com/repos/NJannasch/vibecockpit/releases/latest` (cached hourly, no OS/arch telemetry) to notify you of new releases, and refreshes bundled gitleaks rules from GitHub Raw. Both fail silently when offline.

---

<details>
<summary><strong>More install options &amp; autostart</strong></summary>

```bash
# With wget
wget -qO- https://raw.githubusercontent.com/NJannasch/vibecockpit/main/install.sh | bash

# Specific version or custom prefix
VERSION=v0.20.0 curl -fsSL https://raw.githubusercontent.com/NJannasch/vibecockpit/main/install.sh | bash
PREFIX=/opt curl -fsSL https://raw.githubusercontent.com/NJannasch/vibecockpit/main/install.sh | bash

# Start on login (systemd on Linux / launchd on macOS)
vibecockpit --autostart
vibecockpit --remove-autostart

# Uninstall
vibecockpit --uninstall

# Build from source (Docker handles Node + Go, or use `./build.sh local` with Node 22+ & Go 1.25+)
git clone https://github.com/NJannasch/vibecockpit && cd vibecockpit
./build.sh
```

> **macOS note:** The install script strips quarantine/provenance attributes automatically. For manual binary downloads, run `xattr -c ~/.local/bin/vibecockpit`.

</details>

<details>
<summary><strong>Configuration (~/.config/vibecockpit/config.yaml)</strong></summary>

Most settings can also be changed in the Web UI Settings page:

```yaml
terminal: default                 # auto-detected, or: kitty, alacritty, wezterm, ghostty, ...
theme: light                      # light | dark
enable_mcp: true                  # enable stdio (--mcp) and HTTP (/mcp) MCP server
new_project_dir: ~/Workspace      # workspace root scanned for skills & AGENTS.md / CLAUDE.md
sort_by: modified                 # modified | created | name | messages
group_by: none                    # none | provider | project | date

# Override binary paths (e.g. tools installed via nvm)
provider_paths:
  gemini: ~/.nvm/versions/node/v22.21.1/bin/gemini
  opencode: ~/.nvm/versions/node/v22.21.1/bin/opencode

# Optional: scan remote machines via SSH
remote_sources:
  - name: dev-box
    host: dev.example.com
    user: deploy
    method: ssh                   # or http (for remote VibeCockpit instances)
```

</details>

<details>
<summary><strong>Remote / Headless Hub &amp; MCP over HTTP</strong></summary>

Run VibeCockpit headless on a homelab server or VPS as a shared memory hub across multiple machines:

```bash
# On the server — non-loopback bind requires a bearer token
export VIBECOCKPIT_TOKEN=$(openssl rand -hex 32)
vibecockpit --web --bind 0.0.0.0 --port 3456 --autostart

# On a laptop — export and merge memory into the server
vibecockpit memory export ~/.cache/vc.db
curl -X POST -H "Authorization: Bearer $VIBECOCKPIT_TOKEN" \
  -F "file=@$HOME/.cache/vc.db" \
  http://server.local:3456/api/memory/import
```

With `enable_mcp: true`, the same MCP toolset is also served over [Streamable HTTP](https://modelcontextprotocol.io/specification/2025-03-26/basic/transports#streamable-http) at `POST /mcp` (use TLS via Caddy/nginx/Tailscale outside localhost):

```json
{
  "mcpServers": {
    "vibecockpit-remote": {
      "url": "https://vibecockpit.example.com/mcp",
      "headers": { "Authorization": "Bearer YOUR_TOKEN" }
    }
  }
}
```

</details>

<details>
<summary><strong>Data Locations &amp; TUI Shortcuts</strong></summary>

| Tool | Local Data Location |
|------|---------------------|
| Claude Code | `~/.claude/projects/*/sessions-index.json` + `*.jsonl` |
| Agy CLI | `~/.gemini/antigravity-cli/conversations/` (`.db` / `.pb`) |
| Claude Desktop | `~/Library/Application Support/Claude/claude-code-sessions/` (macOS) |
| Codex CLI | `~/.codex/state_5.sqlite` + `history.jsonl` |
| Copilot CLI | `~/.copilot/session-state/*/workspace.yaml` + `events.jsonl` |
| OpenCode | `~/.local/share/opencode/opencode.db` (V1 &amp; V2 schemas) |
| Gemini CLI | `~/.gemini/tmp/*/chats/*.json` |
| Cursor Agent | `~/.cursor/chats/` (CLI) &amp; `state.vscdb` (IDE) |
| DeepSeek Harness | `~/.dsh/sessions` (or `DSH_HOME`) |
| Kimi Code | `~/.kimi-code/session_index.jsonl` + `wire.jsonl` |
| Pi | `~/.pi/agent/sessions/` (or `PI_CODING_AGENT_DIR/sessions/`) |
| Antigravity | `~/.gemini/antigravity/brain/*/task.md.metadata.json` |

**TUI keys:** `↑`/`↓`/`j`/`k` navigate · `Enter` resume · `/` fuzzy search · `s` sort · `Tab` group · `n` new project · `d` delete · `q` quit.

</details>

<details>
<summary><strong>Contributing &amp; Development</strong></summary>

VibeCockpit is built with **Go 1.25+** (backend, CLI, TUI) and **Svelte 5 + Vite** (embedded Web UI).

```bash
git clone https://github.com/NJannasch/vibecockpit
cd vibecockpit

# Dev servers
vibecockpit --web --port 3456 &
cd frontend && npm ci && npm run dev

# Test & build
go test ./...
./build.sh local
```

To add a new provider: implement [`provider.Provider`](internal/provider/provider.go) under `internal/provider/<name>/` and register it in [`main.go`](main.go) → `buildRegistry()`.

</details>

## License

[MIT](LICENSE) — Nils Jannasch
