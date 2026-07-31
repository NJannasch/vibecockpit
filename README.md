<p align="center">
  <img src="assets/cockpit-compact.svg" alt="VibeCockpit — The cockpit for your copilots" width="680"/>
</p>

<h1 align="center">VibeCockpit</h1>

<p align="center">
  <strong>The cockpit for your copilots.</strong><br>
  Browse, search, and resume AI coding sessions across all your tools — from one dashboard.
</p>

<p align="center">
  <a href="https://github.com/NJannasch/vibecockpit/releases"><img src="https://img.shields.io/github/v/release/NJannasch/vibecockpit?style=flat-square&color=7c3aed" alt="Release"></a>
  <img src="https://img.shields.io/badge/Go-1.24+-00ADD8?style=flat-square&logo=go&logoColor=white" alt="Go">
  <img src="https://img.shields.io/badge/Svelte-5-ff3e00?style=flat-square&logo=svelte&logoColor=white" alt="Svelte">
  <img src="https://img.shields.io/badge/Platforms-Linux%20%7C%20macOS-lightgrey?style=flat-square" alt="Platforms">
  <a href="LICENSE"><img src="https://img.shields.io/badge/License-MIT-green?style=flat-square" alt="License"></a>
  <a href="https://vibecockpit.dev"><img src="https://img.shields.io/badge/Website-vibecockpit.dev-7c3aed?style=flat-square" alt="Website"></a>
</p>

---

## Why?

You vibe-code across multiple AI tools. Claude Code, Claude Desktop, Codex, Copilot, Gemini, OpenCode, Cursor, Antigravity — each stores sessions in its own format and directory. Switching between them means losing track of where you left off.

**VibeCockpit** scans all of them automatically and gives you one place to search, filter, and resume any session — locally or on remote machines via SSH.

## Quick Start

```bash
# Install (Linux / macOS)
curl -fsSL https://raw.githubusercontent.com/NJannasch/vibecockpit/main/install.sh | bash

# Launch the web dashboard
vibecockpit --web

# Or use the terminal TUI
vibecockpit
```

That's it. VibeCockpit auto-detects which tools you have installed and shows all your sessions.

## Supported Tools

| Tool | Auto-detect | Resume | Remote SSH |
|------|:-----------:|:------:|:----------:|
| [Claude Code](https://docs.anthropic.com/en/docs/claude-code) | ✅ | ✅ | ✅ |
| [Claude Desktop](https://claude.ai/download) (Claude Code in the desktop app) | ✅ (macOS) | ✅ | — |
| [Codex CLI](https://github.com/openai/codex) | ✅ | ✅ | ✅ |
| [GitHub Copilot CLI](https://docs.github.com/en/copilot/github-copilot-cli) | ✅ | ✅ | ✅ |
| [OpenCode](https://opencode.ai) | ✅ | — | ✅ |
| [Gemini CLI](https://github.com/google-gemini/gemini-cli) | ✅ | — | ✅ |
| [Cursor Agent](https://www.cursor.com/) (CLI + IDE) | ✅ | ✅ | — |
| [Antigravity](https://idx.google.com/) (Google) | ✅ | ✅ | — |
| [Kimi Code](https://www.kimi.com/) | ✅ | ✅ | ✅ |
| Custom agents (Hermes, etc.) | via SSH | — | ✅ |

> **Zero config required.** If the tool's data directory exists (`~/.claude`, `~/.codex`, etc.), VibeCockpit finds it.

## Features

- **Dashboard** — overview of all tools with session counts, active indicators, and recent activity
- **Cross-tool memory** — full-text search across the *content* of every transcript across every tool (FTS5-backed), exposed via the web UI, the `vibecockpit memory search` CLI, and the `search_memory` MCP tool. Any agent connected via MCP can recall what you (or a past agent) said in any prior conversation — Claude Code → Cursor → Codex all share the same memory substrate. Index file (`~/.config/vibecockpit/cache/memory.db`) can be `export`ed and `import`ed to ship your memory to another machine.
- **Cost tracking** — see what your AI coding tools cost you across all providers. Heatmap, trend charts, per-project breakdown, and plan recommendations that tell you which subscription tier actually fits your usage
- **Fuzzy search** — type `hermes` or `model:opus branch:main active` to find anything
- **Filter chips** — click to filter by tool, model, or active status
- **Group by** tool, project, or date — collapsible sections
- **File tree view** — see all projects as a filesystem tree, tool-agnostic
- **Model picker** — resume with a different model (including 1M context variants)
- **Remote SSH scanning** — scan sessions on remote machines, resume via SSH terminal
- **Dark / light theme** — persisted to config
- **Plugin architecture** — extensible for custom tools and agents
- **Terminal TUI** — keyboard-driven alternative with the same search and filtering

## Harness — your local Devin

VibeCockpit can run a fully local development harness: GitHub issues land on a kanban board, agents pick them up in isolated git worktrees, rules move them through review, and webhooks keep everything in sync. No new dependencies — GitHub access goes through the `gh` CLI, everything else is stdlib.

The loop: **sync → claim → dispatch → run → review → done**.

```yaml
# ~/.config/vibecockpit/config.yaml
github_sync:                    # poll issues/PRs onto a board
  - repo: owner/repo
    board: my-project
    label: agent-ready          # optional filter
    auto_dispatch: true         # new issues land in "claimed"
    playbook: bug-triage        # optional: playbook applied to every new task from this repo

webhooks:                       # or push instead of poll (instant)
  - name: github
    source: github
    secret_env: VIBECOCKPIT_WEBHOOK_SECRET   # HMAC secret lives in this env var
    board: my-project

harness:
  max_concurrent: 2             # agents running at once (0 = dispatcher off)
  cost_cap: 25.0                # monthly USD cap across dispatched runs

roles:                          # agent specializations
  implement:
    tool: claude
    model: claude-sonnet-4-6
    max_iterations: 3           # ralph loop: retry until acceptance passes
  critic:
    readonly: true

mcp_servers:                    # named MCP servers roles/tasks can inject
  github:
    command: npx
    args: ["-y", "@modelcontextprotocol/server-github"]
```

Boards drive behavior too:

```yaml
# board YAML (~/.config/vibecockpit/boards/my-project.yaml)
setup: .vibecockpit/setup.sh    # default; runs in each fresh worktree (10 min cap)
env: [GH_TOKEN, NPM_TOKEN]      # pass-through env var names for runs
status_comments: true           # comment on the linked GitHub issue/PR when a run starts/finishes
rules:                          # transition automation
  - on: task.review
    if: task.role == "implement"
    then: { set_role: critic, move: claimed }
  - on: task.done
    then: { webhook_out: "https://ntfy.sh/my-topic" }
```

Secrets stay out of config: `.vibecockpit/env` (chmod 600) holds `KEY=VALUE` pairs injected into every run. Webhook events handled: issues/PRs (mirrored), `check_suite` failures (→ claimed fixer task, deduped per commit), `@vibecockpit` mentions in issue/PR comments and review comments (→ task from comment, done tasks get reclaimed). See `examples/vibecockpit-setup.sh` for a worktree bootstrap recipe.

### Triggering a specific playbook from GitHub

Playbooks (templates) decide *how* an agent works a task — role, priority, prompt prefix, acceptance criteria. Two ways to pick one from GitHub:

- **Per repo**: set `playbook: <name>` on a `github_sync` entry (or pick one in the Harness page when adding the repo). Every new issue/PR from that repo gets the playbook — works with plain polling, no webhook needed.
- **Per issue/PR**: comment `@vibecockpit /<name> <what to do>` (requires a webhook). Example: `@vibecockpit /ci-fixer the build is red`. Works on issue comments and PR review comments; mentioning a done task re-claims it. Unknown names still create the task, just without a playbook (noted in the task history).

### Seeing agent progress

**On GitHub**: enable `status_comments: true` on the board (or tick the checkbox in the board's automation modal). Every run then posts a start comment and a finish comment (with the agent's one-line summary) on the issue/PR the task came from, via `gh issue comment`. Best-effort — a missing `gh` or network failure never fails the run.

**In VibeCockpit**: the task moves across the board columns (claimed → in-progress → review → done) with a summary on the card; the **Agents page** shows every live run (status, elapsed time, tool/model, cost, log tail, diff) with stop/merge controls; and finished runs fire a browser notification.

## Install

### One-line install (Linux / macOS)

```bash
curl -fsSL https://raw.githubusercontent.com/NJannasch/vibecockpit/main/install.sh | bash
```

To **update**, run the same command — the installer detects your existing version and upgrades in place.

> **macOS note:** If you download a binary manually (not via the install script), macOS may show a Gatekeeper warning. Fix with: `xattr -d com.apple.quarantine ~/.local/bin/vibecockpit`  
> The install script handles this automatically.

<details>
<summary>More install options</summary>

```bash
# With wget
wget -qO- https://raw.githubusercontent.com/NJannasch/vibecockpit/main/install.sh | bash

# Specific version
VERSION=v0.1.0 curl -fsSL https://raw.githubusercontent.com/NJannasch/vibecockpit/main/install.sh | bash

# Custom directory
PREFIX=/opt curl -fsSL https://raw.githubusercontent.com/NJannasch/vibecockpit/main/install.sh | bash

# From source (Docker — recommended; produces a host-platform binary)
git clone https://github.com/NJannasch/vibecockpit && cd vibecockpit
./build.sh                   # Docker handles Node + Go inside the container

# Or build with your own toolchain (Node 22+ and Go 1.24+ required)
./build.sh local

# Download binary directly
# → https://github.com/NJannasch/vibecockpit/releases
```

</details>

### Start on login (optional)

```bash
vibecockpit --autostart       # systemd (Linux) or launchd (macOS)
vibecockpit --remove-autostart
```

## Configuration

Config is at `~/.config/vibecockpit/config.yaml`. Most settings can also be changed from the web UI settings page.

```yaml
terminal: default                 # auto-detected, or: kitty, alacritty, wezterm, ghostty, ...
theme: light                      # light | dark
sort_by: modified                 # modified | created | name | messages
group_by: none                    # none | provider | project | date

# Override binary paths (e.g. tools installed via nvm)
provider_paths:
  gemini: ~/.nvm/versions/node/v22.21.1/bin/gemini
  opencode: ~/.nvm/versions/node/v22.21.1/bin/opencode

# Scan remote machines via SSH
remote_sources:
  - name: my-server
    host: dev.example.com
    user: deploy
    method: ssh     # or http (for remote VibeCockpit instances)
```

> **Tip:** When a tool can't be found in PATH, VibeCockpit shows the exact config to add — including an "Open Settings" button in the web UI.

## TUI Keyboard Shortcuts

| Key | Action |
|-----|--------|
| `↑` `↓` `j` `k` | Navigate |
| `Enter` | Resume session |
| `m` | Pick model, then resume |
| `/` | Fuzzy search + filters |
| `s` | Cycle sort |
| `Tab` | Cycle grouping |
| `n` | New project |
| `d` | Delete session |
| `q` | Quit |

## How It Works

VibeCockpit reads session data directly from each tool's local storage. It **never modifies** your session files (except when you explicitly delete a session).

| Tool | Data Location |
|------|---------------|
| Claude Code | `~/.claude/projects/*/sessions-index.json` + `*.jsonl` |
| Claude Desktop | `~/Library/Application Support/Claude/claude-code-sessions/*/*/local_*.json` (macOS) |
| Codex CLI | `~/.codex/state_5.sqlite` + `history.jsonl` |
| Copilot CLI | `~/.copilot/session-state/*/workspace.yaml` + `events.jsonl` |
| OpenCode | `~/.local/share/opencode/opencode.db` |
| Gemini CLI | `~/.gemini/tmp/*/chats/*.json` |
| Cursor Agent (CLI) | `~/.cursor/chats/<hash>/<uuid>/store.db` |
| Cursor Agent (IDE) | `~/.config/Cursor/User/globalStorage/state.vscdb` |
| Antigravity | `~/.gemini/antigravity/brain/*/task.md.metadata.json` |
| Kimi Code | `~/.kimi-code/session_index.jsonl` + `sessions/*/*/agents/main/wire.jsonl` |

> Resuming a Claude Desktop session uses the `claude://resume?session=…` deep link, opening the conversation back in the Claude Desktop app. Sessions deduped across the standalone CLI and the desktop wrapper so each appears once.

For remote machines, it runs scan commands over SSH — no agent installation required on the remote.

## Cost Tracking

VibeCockpit extracts token usage from your session files and estimates costs using current API pricing. No API keys or billing access needed — it's all computed locally from the data already on your machine.

**What you get:**
- Per-session cost estimates on every session card (`$12.40` or `~$3.50` for estimates)
- GitHub-style activity heatmap — switch between cost, tokens, messages, or session count
- Stacked trend chart — daily, weekly, or monthly, grouped by tool or project
- **Plan recommendations** — compares your actual usage against Claude Max 5x/20x, ChatGPT Pro, Gemini Ultra, and tells you which tier fits. Includes estimated API-equivalent value per plan so you can right-size.
- Model mix analysis — flags if you're spending 90% on Opus when Sonnet would work for routine tasks
- Week-over-week trends, top projects by cost, unused tool alerts

**Supported token sources:**

| Provider | Token data | Cost accuracy |
|----------|-----------|---------------|
| Claude Code | Input, output, cache read/write per message | Exact |
| OpenCode | Input, output, reasoning, cache per message | Exact |
| Gemini CLI | Input, output, cached, thoughts per message | Exact |
| Kimi Code | Input, output, cache read/write per turn | Exact |
| Codex CLI | Total tokens per session | Estimated (70/30 split) |
| Copilot CLI | No token data (flat subscription) | N/A |
| Cursor Agent (CLI) | Estimated from message blob sizes | Estimated |
| Cursor Agent (IDE) | Estimated from message count | Estimated |
| Antigravity | Conversations encrypted, no token data | N/A |
| Remote (SSH) | Not yet supported | — |

## Remote / Headless Mode

VibeCockpit can run headless on a server (e.g. a home lab or VPS) and act as a central memory hub for multiple laptops.

```bash
# On the server — bind to LAN, require a token
export VIBECOCKPIT_TOKEN=$(openssl rand -hex 32)
vibecockpit --web --bind 0.0.0.0 --port 3456 --autostart

# On each laptop — pull memory periodically and ship it to the server
vibecockpit memory export ~/.cache/vc.db
curl -X POST -H "Authorization: Bearer $VIBECOCKPIT_TOKEN" \
  -F "file=@$HOME/.cache/vc.db" \
  http://server.local:3456/api/memory/import
```

By default the web UI binds to `127.0.0.1` only. `--bind 0.0.0.0` (or any non-loopback address) requires `--token` (or `VIBECOCKPIT_TOKEN`); VibeCockpit refuses to start without one — there's no other auth on the API.

For sensitive networks, terminate TLS in front of VibeCockpit (Caddy, nginx, Traefik, Tailscale Funnel) rather than exposing plain HTTP. Loopback requests (including SSH-tunneled ones) still bypass the token, so `ssh -L 3456:localhost:3456 server` keeps working without any client config.

### MCP over HTTP

When `enable_mcp: true` is set in `config.yaml`, the same MCP toolset that `vibecockpit --mcp` exposes over stdio is also served at `POST /mcp` (the [Streamable HTTP](https://modelcontextprotocol.io/specification/2025-03-26/basic/transports#streamable-http) transport). Agents on remote machines can hit this endpoint to query the server's memory index without each laptop having to maintain its own copy.

Claude Desktop config (`~/Library/Application Support/Claude/claude_desktop_config.json`):

```json
{
  "mcpServers": {
    "vibecockpit-remote": {
      "url": "http://server.local:3456/mcp",
      "headers": { "Authorization": "Bearer YOUR_TOKEN" }
    }
  }
}
```

Cursor's `~/.cursor/mcp.json`:

```json
{
  "mcpServers": {
    "vibecockpit-remote": {
      "url": "http://server.local:3456/mcp",
      "headers": { "Authorization": "Bearer YOUR_TOKEN" }
    }
  }
}
```

Once configured, `search_memory` and `get_session_context` queries from any client hit the central index — every machine sees the same cross-tool memory.

## Contributing

VibeCockpit is built with **Go** (backend + TUI) and **Svelte 5** (web UI).

```bash
git clone https://github.com/NJannasch/vibecockpit
cd vibecockpit

# Development: start Go API and Svelte dev server separately
vibecockpit --web --port 3456 &   # API backend
cd frontend && npm run dev         # Svelte with hot-reload (proxies API)

# Full build (Docker — recommended)
./build.sh                         # cross-builds inside Docker
./build.sh local                   # if you'd rather use the host toolchain

# Run tests
go test ./...
```

### Adding a new provider

1. Create `internal/provider/yourprovider/yourprovider.go`
2. Implement the [`provider.Provider`](internal/provider/provider.go) interface
3. Add an `Available() bool` check
4. Register in [`main.go`](main.go) → `buildRegistry()`

### Architecture

```
frontend/             Svelte 5 + Vite (web UI)
internal/
  plugin/             Plugin system + registry
    remote/           SSH + HTTP remote scanning
  provider/           Session scanning per tool
    claude/           Claude Code (JSONL)
    claudedesktop/    Claude Desktop's bundled Claude Code (macOS, deep link)
    codex/            Codex CLI (SQLite)
    copilot/          Copilot CLI (YAML + events)
    opencode/         OpenCode (SQLite)
    gemini/           Gemini CLI (JSON)
    kimi/             Kimi Code (JSONL event log)
  search/             Fuzzy matching + filter parsing
  tui/                Terminal UI (bubbletea)
  web/                HTTP server, embeds Svelte build
  config/             YAML config management
  launcher/           Terminal-aware process launching
  install/            Binary install, desktop entry, autostart
```

## CLI Reference

```
vibecockpit [flags]

  --web                Start the web UI (opens in browser)
  --port int           Port for the web UI (default: 3456)
  --bind string        Address to bind the web UI to (default: 127.0.0.1; use 0.0.0.0 for LAN)
  --token string       Bearer token required for non-loopback requests (or set VIBECOCKPIT_TOKEN)
  --list               List all sessions (table format)
  --list --json        List all sessions (JSON format)
  --version            Print version
  --install            Install to ~/.local/bin (+ Linux .desktop or macOS .app)
  --uninstall          Remove the installed binary, app launcher, and autostart
  --autostart          Start on login (systemd/launchd)
  --remove-autostart   Remove autostart service
  --yes                Skip confirmation prompts

vibecockpit memory <subcommand>
  reindex              Walk every provider, write transcript content into the FTS5 index
  search <query>       FTS5 search (porter stemmer; supports prefix, phrase, AND/OR/NOT)
  stats                Document count + index size on disk
  export <path>        Snapshot the index to <path> (e.g. for moving to another machine)
  import <path>        Merge another machine's memory.db; local entries win on conflict
```

## License

[MIT](LICENSE) — Nils Jannasch
