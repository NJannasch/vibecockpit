<script>
  import { relativeTime, providerColors } from "../lib/utils.js";
  const agentToolDefaults = {
    claude: { files: ".mcp.json", globalDir: "~/.claude/" }, codex: { files: "codex.json, .codex/config.toml", globalDir: "~/.codex/" }, gemini: { files: ".gemini/settings.json", globalDir: "~/.gemini/" }, opencode: { files: "opencode.json", globalDir: "~/.config/opencode/" }, cursor: { files: ".cursor/mcp.json", globalDir: "~/.cursor/" },
  };

  let {
    activeTab = "general", configData = {}, sessions = [], lastScanned = null, scanDurationMs = 0, versionInfo = null,
    highlightProvider = "", mcpAuditLog = [], onTestSSH, onAddRemoteSource, onRemoveRemoteSource, onUpdateRemoteSource,
    onNavigateMcp, onSaveConfig
  } = $props();
  let settingsSaved = $state(false);
  let settingsSavedTimer = $state(null);
  let mcpAuditSearch = $state("");
  let mcpAuditPage = $state(0);
  let mcpAuditExpanded = $state(new Set());
  const mcpAuditPageSize = 20;
  let mcpAuditFiltered = $derived(mcpAuditLog.filter((e) => {
    if (!mcpAuditSearch) return true;
    const q = mcpAuditSearch.toLowerCase();
    return e.tool.toLowerCase().includes(q) || JSON.stringify(e.params).toLowerCase().includes(q) || (e.resultHash || "").includes(q);
  }));
  let mcpAuditTotalPages = $derived(Math.ceil(mcpAuditFiltered.length / mcpAuditPageSize));
  let mcpAuditPaged = $derived(mcpAuditFiltered.slice(mcpAuditPage * mcpAuditPageSize, (mcpAuditPage + 1) * mcpAuditPageSize));
  function save(updater) {
    const next = updater(configData);
    onSaveConfig?.(next);
    settingsSaved = true;
    clearTimeout(settingsSavedTimer);
    settingsSavedTimer = setTimeout(() => settingsSaved = false, 2000);
  }
  function toggleAuditRow(i) {
    const next = new Set(mcpAuditExpanded);
    if (next.has(i)) next.delete(i); else next.add(i);
    mcpAuditExpanded = next;
  }
  function formatAuditParams(params) {
    if (!params || typeof params !== "object") return "—";
    const entries = Object.entries(params).filter(([, v]) => v !== undefined && v !== null && v !== "");
    return entries.length ? entries.map(([k, v]) => `${k}=${v}`).join(", ") : "—";
  }
</script>
{#if activeTab === "agent"}
  <div class="settings-page">
    <div class="settings-card">
      <h3 class="settings-section">Agent Prompt</h3>
      <p style="color:var(--text-muted);font-size:.82rem;margin:0 0 .5rem">
        This prompt is prepended to every task when spawning an agent via <code>vibecockpit run</code> or the Run button.
      </p>
      <textarea
        style="width:100%;min-height:100px;font-size:.82rem;padding:.5rem;border:1px solid var(--border);border-radius:var(--radius-sm);background:var(--bg);color:var(--text);font-family:inherit;resize:vertical;box-sizing:border-box"
        value={configData.agentPrompt || "IMPORTANT: Commit your changes with descriptive commit messages before finishing. Write your progress to .vibecockpit/STATUS.md including what you did, what's left, and any blockers. Update both before exiting."}
        onchange={(e) => save(c => ({...c, agentPrompt: e.target.value}))}
        placeholder="Instructions prepended to every agent task prompt..."
      ></textarea>
    </div>

    <div class="settings-card">
      <h3 class="settings-section">Ralph Loop Defaults</h3>
      <div class="settings-row">
        <div class="settings-label">
          <span>Default max iterations</span>
          <span class="field-hint">How many times to auto-retry when acceptance criteria fail. Applied to new tasks.</span>
        </div>
        <input type="number" min="1" max="10" style="width:4rem" value={configData.defaultMaxIterations || 1}
          onchange={(e) => save(c => ({...c, defaultMaxIterations: parseInt(e.target.value) || 1}))} />
      </div>
    </div>

    <div class="settings-card">
      <h3 class="settings-section">Allowed Tools (Claude Code dontAsk mode)</h3>
      <p style="color:var(--text-muted);font-size:.82rem;margin:0 0 .5rem">
        Tools the agent is allowed to use in headless mode. One per line. Default includes Read, Edit, Write, git, and common build tools.
      </p>
      <textarea
        style="width:100%;min-height:80px;font-size:.78rem;padding:.5rem;border:1px solid var(--border);border-radius:var(--radius-sm);background:var(--bg);color:var(--text);font-family:monospace;resize:vertical;box-sizing:border-box"
        value={configData.agentAllowedTools || "Read\nEdit\nWrite\nBash(git *)\nBash(go *)\nBash(npm *)\nBash(npx *)\nBash(make *)\nBash(python *)\nBash(cargo *)\nBash(node *)\nmcp__vibecockpit"}
        onchange={(e) => save(c => ({...c, agentAllowedTools: e.target.value}))}
        placeholder="One tool pattern per line..."
      ></textarea>
    </div>

    <div class="settings-card">
      <h3 class="settings-section">Tool Config Files</h3>
      <p style="color:var(--text-muted);font-size:.82rem;margin:0 0 .5rem">
        When spawning an agent, VibeCockpit copies config files into the worktree so the tool has its settings.
      </p>
      {#each Object.entries(agentToolDefaults) as [tool, info] (tool)}
        {@const tcfg = configData.toolConfigFiles?.[tool] || ""}
        {@const useCustom = tcfg.startsWith("custom:")}
        {@const noGlobal = tcfg === "no-global" || tcfg.startsWith("no-global,")}
        {@const noProject = tcfg === "no-project" || tcfg.includes("no-project")}
        <div class="tool-config-row">
          <div class="tool-config-header">
            <span style="font-weight:600;font-size:.85rem">{tool}</span>
            <span class="tool-config-files">{info.files}</span>
          </div>
          <div class="tool-config-options">
            <label class="tool-config-option">
              <input type="checkbox" checked={!useCustom && !noProject}
                onchange={(e) => {
                  if (!e.target.checked) {
                    save(c => ({...c, toolConfigFiles: {...(c.toolConfigFiles || {}), [tool]: noGlobal ? "no-project,no-global" : "no-project"}}));
                  } else {
                    save(c => ({...c, toolConfigFiles: {...(c.toolConfigFiles || {}), [tool]: noGlobal ? "no-global" : ""}}));
                  }
                }} />
              <span>Copy project config if available</span>
            </label>
            <label class="tool-config-option">
              <input type="checkbox" checked={!useCustom && !noGlobal}
                onchange={(e) => {
                  if (!e.target.checked) {
                    save(c => ({...c, toolConfigFiles: {...(c.toolConfigFiles || {}), [tool]: noProject ? "no-project,no-global" : "no-global"}}));
                  } else {
                    save(c => ({...c, toolConfigFiles: {...(c.toolConfigFiles || {}), [tool]: noProject ? "no-project" : ""}}));
                  }
                }} />
              <span>Fall back to global config <code>{info.globalDir}</code></span>
            </label>
            <label class="tool-config-option">
              <input type="checkbox" checked={useCustom}
                onchange={(e) => {
                  if (e.target.checked) {
                    save(c => ({...c, toolConfigFiles: {...(c.toolConfigFiles || {}), [tool]: "custom:"}}));
                  } else {
                    save(c => ({...c, toolConfigFiles: {...(c.toolConfigFiles || {}), [tool]: ""}}));
                  }
                }} />
              <span>Use custom path instead:</span>
            </label>
            {#if useCustom}
              <input type="text" class="tool-config-custom"
                value={tcfg.replace("custom:", "")}
                onchange={(e) => save(c => ({...c, toolConfigFiles: {...(c.toolConfigFiles || {}), [tool]: "custom:" + e.target.value}}))}
                placeholder="/absolute/path/to/config.json" />
            {/if}
          </div>
        </div>
      {/each}
    </div>
  </div>
{:else if activeTab === "mcp"}
  {@const toolColors = {
    list_sessions: "#6366f1",
    search_sessions: "#8b5cf6",
    get_session_detail: "#a78bfa",
    scan_secrets: "#ef4444",
    get_costs: "#f59e0b",
    get_stats: "#10b981",
    get_inventory: "#3b82f6",
    rescan: "#06b6d4",
    list_boards: "#8b5cf6",
    list_tasks: "#6366f1",
    get_task: "#a78bfa",
    update_task: "#f59e0b",
    create_task: "#10b981"
  }}
  {@const toolCounts = mcpAuditLog.reduce((acc, e) => { acc[e.tool] = (acc[e.tool] || 0) + 1; return acc; }, {})}
  <div class="mcp-page">
    <div class="mcp-page-header">
      <div>
        <h2>MCP Server</h2>
        <p style="font-size:.82rem;color:var(--text-secondary)">Tool call history from AI assistants connected via Model Context Protocol.</p>
      </div>
      <button class="btn btn-sm" onclick={onNavigateMcp}>Refresh</button>
    </div>

    <!-- Stats bar -->
    <div class="mcp-stats">
      <div class="mcp-stat">
        <span class="mcp-stat-value">{mcpAuditLog.length}</span>
        <span class="mcp-stat-label">total calls</span>
      </div>
      <div class="mcp-stat">
        <span class="mcp-stat-value">{Object.keys(toolCounts).length}</span>
        <span class="mcp-stat-label">tools used</span>
      </div>
      <div class="mcp-stat">
        <span class="mcp-stat-value">{mcpAuditLog.length > 0 ? relativeTime(mcpAuditLog[0].timestamp) : "—"}</span>
        <span class="mcp-stat-label">last call</span>
      </div>
    </div>

    <!-- Tool breakdown -->
    {#if Object.keys(toolCounts).length > 0}
    <div class="mcp-tool-bar">
      {#each Object.entries(toolCounts).sort((a, b) => b[1] - a[1]) as [tool, count] (tool)}
        <div class="mcp-tool-chip" style="--chip-color:{toolColors[tool] || '#888'}">
          <span class="mcp-tool-chip-dot"></span>
          <span>{tool}</span>
          <span class="mcp-tool-chip-count">{count}</span>
        </div>
      {/each}
    </div>
    {/if}

    <!-- Audit log table -->
    {#if mcpAuditLog.length === 0}
      <div class="mcp-empty">
        <p>No MCP tool calls recorded yet.</p>
        <p style="font-size:.82rem;color:var(--text-secondary)">Tool calls will appear here once an AI assistant uses VibeCockpit via MCP.</p>
      </div>
    {:else}
      <div style="display:flex;gap:.5rem;margin-bottom:.5rem;align-items:center">
        <input type="text" class="mcp-audit-search" placeholder="Search tools, params..." bind:value={mcpAuditSearch} oninput={() => { mcpAuditPage = 0; }} />
        <span style="font-size:.72rem;color:var(--text-muted)">{mcpAuditFiltered.length} of {mcpAuditLog.length}</span>
      </div>
      <div class="mcp-audit-table mcp-audit-full">
        <div class="mcp-audit-row mcp-audit-header">
          <span class="mcp-col-time">Time</span>
          <span class="mcp-col-tool">Tool</span>
          <span class="mcp-col-params">Parameters</span>
          <span class="mcp-col-results">Results</span>
          <span class="mcp-col-hash">Hash</span>
        </div>
        {#each mcpAuditPaged as entry, i (mcpAuditPage * mcpAuditPageSize + i)}
          <button class="mcp-audit-row mcp-audit-data" class:mcp-row-expanded={mcpAuditExpanded.has(i)} onclick={() => toggleAuditRow(i)}>
            <span class="mcp-col-time" title={entry.timestamp}>{relativeTime(entry.timestamp)}</span>
            <span class="mcp-col-tool">
              <span class="mcp-tool-dot" style="background:{toolColors[entry.tool] || '#888'}"></span>
              <code>{entry.tool}</code>
            </span>
            <span class="mcp-col-params">{formatAuditParams(entry.params)}</span>
            <span class="mcp-col-results">{entry.resultCount}</span>
            <span class="mcp-col-hash"><code>{entry.resultHash}</code></span>
          </button>
          {#if mcpAuditExpanded.has(i)}
            <div class="mcp-audit-detail">
              <div class="mcp-detail-section">
                <span class="mcp-detail-label">Timestamp</span>
                <span>{entry.timestamp}</span>
              </div>
              <div class="mcp-detail-section">
                <span class="mcp-detail-label">Tool</span>
                <code>{entry.tool}</code>
              </div>
              <div class="mcp-detail-section">
                <span class="mcp-detail-label">Parameters</span>
                <pre class="mcp-detail-json">{JSON.stringify(entry.params, null, 2)}</pre>
              </div>
              <div class="mcp-detail-section">
                <span class="mcp-detail-label">Result count</span>
                <span>{entry.resultCount}</span>
              </div>
              <div class="mcp-detail-section">
                <span class="mcp-detail-label">Result hash</span>
                <code>{entry.resultHash}</code>
              </div>
            </div>
          {/if}
        {/each}
      </div>
      {#if mcpAuditTotalPages > 1}
        <div class="mcp-pagination">
          <button class="btn btn-sm" disabled={mcpAuditPage === 0} onclick={() => { mcpAuditPage--; }}>&larr; Prev</button>
          <span style="font-size:.78rem;color:var(--text-secondary)">Page {mcpAuditPage + 1} of {mcpAuditTotalPages}</span>
          <button class="btn btn-sm" disabled={mcpAuditPage >= mcpAuditTotalPages - 1} onclick={() => { mcpAuditPage++; }}>Next &rarr;</button>
        </div>
      {/if}
    {/if}
  </div>
{:else}
    <div class="settings-header">
  <div class="settings-page">
      <h2>Settings</h2>
      {#if settingsSaved}
        <span class="settings-saved">Saved</span>
      {/if}
    </div>

    <!-- Status -->
    <div class="settings-card" style="background:var(--bg)">
      <h3 class="settings-section">Status</h3>
      <div style="display:flex;gap:1.5rem;font-size:.82rem;flex-wrap:wrap">
        <div><span style="color:var(--text-secondary)">Sessions:</span> <b>{sessions.length}</b></div>
        <div><span style="color:var(--text-secondary)">Providers:</span> <b>{[...new Set(sessions.map(s => s.provider))].length}</b></div>
        <div><span style="color:var(--text-secondary)">Last scan:</span> <b>{lastScanned ? relativeTime(lastScanned.toISOString()) : "never"}</b></div>
        <div><span style="color:var(--text-secondary)">Scan time:</span> <b>{scanDurationMs > 1000 ? (scanDurationMs / 1000).toFixed(1) + "s" : scanDurationMs + "ms"}</b></div>
        <div><span style="color:var(--text-secondary)">Version:</span> <b>{versionInfo?.current || "?"}</b></div>
      </div>
    </div>

    <!-- General -->
    <div class="settings-card">
      <h3 class="settings-section">General</h3>
      <div class="settings-row">
        <div class="settings-label">
          <span>Terminal emulator</span>
          <span class="field-hint">Used when launching sessions from the web UI</span>
        </div>
        <select value={configData.terminal || "default"} onchange={(e) => save(c => ({...c, terminal: e.target.value}))}>
          {#each configData.availableTerminals || ["default"] as t (t)}
            <option value={t}>{t}{t === "default" ? " (auto-detect)" : t === "custom" ? " (custom command)" : ""}</option>
          {/each}
        </select>
      </div>
      <div class="settings-row">
        <div class="settings-label">
          <span>Default project directory</span>
          <small style="color:var(--text-muted);font-weight:normal">Used for new projects and to fuzzy-match sessions to local folders</small>
        </div>
        <input type="text" value={configData.newProjectDir || ""} onchange={(e) => save(c => ({...c, newProjectDir: e.target.value}))} />
      </div>
    </div>

    <!-- Providers -->
    <div class="settings-card">
      <h3 class="settings-section">Providers</h3>
      <p style="color:var(--text-muted);font-size:.85rem;margin:0 0 .5rem">Choose which coding tools to scan for sessions. Disabled providers won't appear in the session list.</p>
      <div class="provider-toggles">
        {#each configData.allProviders || [] as p (p.id)}
          {@const disabled = (configData.disabledProviders || []).includes(p.id)}
          <label class="provider-toggle" class:disabled>
            <input type="checkbox" checked={!disabled} onchange={() => {
              const current = configData.disabledProviders || [];
              const next = disabled ? current.filter(id => id !== p.id) : [...current, p.id];
              save(c => ({...c, disabledProviders: next}));
            }} />
            <span class="provider-dot" style="background:{providerColors[p.id] || '#888'}"></span>
            {p.name}
          </label>
        {/each}
      </div>
    </div>

    <!-- Paths -->
    <div class="settings-card">
      <h3 class="settings-section">Paths</h3>
      <div class="settings-row" style="flex-direction:column;align-items:stretch">
        <div class="settings-label" style="margin-bottom:.4rem">
          <span>Extra PATH directories</span>
          <span class="field-hint">Prepended to PATH when launching tools (comma-separated)</span>
        </div>
        <input type="text" value={(configData.extraPath || []).join(", ")} placeholder="~/.nvm/versions/node/v23.11.1/bin"
          onchange={(e) => save(c => ({...c, extraPath: e.target.value.split(",").map(s => s.trim()).filter(Boolean)}))} />
      </div>
      <div class="settings-divider"></div>
      <div style="padding:.2rem 0">
        <div class="settings-label" style="margin-bottom:.5rem">
          <span>Provider binary paths</span>
          <span class="field-hint">Override if a tool isn't in your system PATH</span>
        </div>
        {#each [...new Set(sessions.map(s => s.provider))] as p (p)}
          <div class="settings-path-row">
            <label class="settings-path-label" for="provider-path-{p}">{p}</label>
            <input id="provider-path-{p}" type="text" value={configData.providerPaths?.[p] || ""}
              placeholder="/path/to/{p}"
              class:settings-path-highlight={highlightProvider === p}
              onfocus={() => { if (highlightProvider === p) highlightProvider = ""; }}
              onchange={(e) => save(c => {
                const paths = {...(c.providerPaths || {}), [p]: e.target.value};
                if (!e.target.value) delete paths[p];
                return {...c, providerPaths: paths};
              })} />
          </div>
        {/each}
      </div>
    </div>

    <!-- Remote -->
    <div class="settings-card">
      <h3 class="settings-section">Remote Sources</h3>
      <p class="field-hint" style="margin-bottom:.8rem">Scan AI coding sessions on remote machines via SSH. Requires restart after changes.</p>
      {#each configData.remoteSources || [] as src, i (i)}
        <div class="settings-remote-row">
          <input type="text" value={src.name || ""} placeholder="name" style="width:6rem"
            onchange={(e) => onUpdateRemoteSource?.(i, "name", e.target.value)} />
          <input type="text" value={src.user || ""} placeholder="user" style="width:5rem"
            onchange={(e) => onUpdateRemoteSource?.(i, "user", e.target.value)} />
          <span style="color:var(--text-secondary);font-size:.85rem">@</span>
          <input type="text" value={src.host || ""} placeholder="hostname" style="flex:1;min-width:7rem"
            onchange={(e) => onUpdateRemoteSource?.(i, "host", e.target.value)} />
          <select value={src.method || "ssh"} style="width:5rem"
            onchange={(e) => onUpdateRemoteSource?.(i, "method", e.target.value)}>
            <option value="ssh">SSH</option>
            <option value="http">HTTP</option>
          </select>
          <button class="btn btn-sm" onclick={() => onTestSSH?.(src)}>Test</button>
          <button class="btn btn-sm" style="color:var(--danger)" onclick={() => onRemoveRemoteSource?.(i)}>&#10005;</button>
        </div>
      {/each}
      <button class="btn btn-sm" onclick={onAddRemoteSource} style="margin-top:.3rem">+ Add remote source</button>
    </div>

    <!-- MCP Server -->
    <div class="settings-card">
      <h3 class="settings-section">MCP Server</h3>
      <div class="settings-row">
        <div class="settings-label">
          <span>Enable MCP server</span>
          <span class="field-hint">Expose VibeCockpit as an MCP tool server (JSON-RPC over stdio)</span>
        </div>
        <label class="toggle">
          <input type="checkbox" checked={configData.enableMcp || false}
            onchange={(e) => save(c => ({...c, enableMcp: e.target.checked}))} />
          <span class="toggle-slider"></span>
        </label>
      </div>
      {#if configData.enableMcp}
      <div class="mcp-info">
        <p style="font-size:.82rem;color:var(--text-secondary);margin:0 0 .6rem">
          When enabled, run <code>vibecockpit --mcp</code> to start the server. Add it to your AI tool's MCP config:
        </p>
        <pre class="mcp-snippet">{`{
  "mcpServers": {
    "vibecockpit": {
      "command": "vibecockpit",
      "args": ["--mcp"]
    }
  }
}`}</pre>
        <p style="font-size:.78rem;color:var(--text-muted);margin:.6rem 0 0">
          Tools: <code>list_sessions</code>, <code>search_sessions</code>, <code>get_session_detail</code>, <code>scan_secrets</code>, <code>get_costs</code>, <code>get_stats</code>, <code>get_inventory</code>, <code>rescan</code>
        </p>
        <p style="font-size:.78rem;color:var(--text-muted);margin:.4rem 0 0">
          View tool call history in the <button class="link-btn" onclick={() => { onNavigateMcp?.(); }}>MCP tab</button>.
        </p>
      </div>
      {/if}
    </div>

    <!-- Scanner (feature-flagged) -->
    {#if configData.enableScanner}
    <div class="settings-card">
      <h3 class="settings-section">Secret Scanner</h3>
      <div class="settings-row" style="flex-direction:column;align-items:stretch">
        <div class="settings-label" style="margin-bottom:.4rem">
          <span>Skip rules</span>
          <span class="field-hint">Rule IDs to exclude (comma-separated). <code>generic-api-key</code> is always skipped.</span>
        </div>
        <input type="text" value={(configData.scanSkipRules || []).join(", ")} placeholder="rule-id-1, rule-id-2"
          onchange={(e) => save(c => ({...c, scanSkipRules: e.target.value.split(",").map(s => s.trim()).filter(Boolean)}))} />
      </div>
      <div class="settings-row" style="flex-direction:column;align-items:stretch">
        <div class="settings-label" style="margin-bottom:.4rem">
          <span>Extra keywords</span>
          <span class="field-hint">Additional trigger keywords for the scanner (comma-separated)</span>
        </div>
        <input type="text" value={(configData.scanExtraHints || []).join(", ")} placeholder="my-service, custom-prefix"
          onchange={(e) => save(c => ({...c, scanExtraHints: e.target.value.split(",").map(s => s.trim()).filter(Boolean)}))} />
      </div>
    </div>
    {/if}
  </div>
{/if}
