<script>
  import PageHeader from "./PageHeader.svelte";
  import SessionFilters from "./SessionFilters.svelte";
  import { shortModel, relativeTime, providerColors, providerLabels, dateGroup } from "../lib/utils.js";

  let {
    sessions = [], searchVal = "", currentViewVal = "list", groupByVal = "none", sortByVal = "modified",
    filterData = { filtered: [], fuzzyTerms: [] }, chipData = {}, activeFiltersVal = {}, isAllActive = true,
    onSearchInput, setView, onGroupChange, onSortChange, toggleChip, onNewProject, onLaunch,
    onWebTerminal, onBehaviorTrace, onMemorySearch, onSessionCosts, onModelPicker, onDelete, onChat
  } = $props();
  let collapsedGroups = $state(new Set());
  let collapsedTreeNodes = $state(new Set());

  function launch(id, provider, event) { onLaunch?.(id, provider, event); }
  function openWebTerminal(id, provider, model) { onWebTerminal?.(id, provider, model); }
  function openBehaviorTrace(id, provider) { onBehaviorTrace?.(id, provider); }
  function openMemorySearch(session) { onMemorySearch?.(session); }
  function openSessionCosts(session) { onSessionCosts?.(session); }
  function openChat(session) { onChat?.(session); }
  function showModelPicker(id, provider) { onModelPicker?.(id, provider); }
  function confirmDelete(id, provider, projectName) { onDelete?.(id, provider, projectName); }
  function getGroupKey(session) {
    if (groupByVal === "provider") return session.provider || "unknown";
    if (groupByVal === "project") return session.projectName || "unknown";
    if (groupByVal === "date") return dateGroup(session.modified);
    return "all";
  }
  let groupedSessions = $derived.by(() => {
    if (groupByVal === "none") return null;
    const groups = []; const seen = {};
    for (const session of filterData.filtered || []) {
      const key = getGroupKey(session);
      if (!seen[key]) { seen[key] = []; groups.push(key); }
      seen[key].push(session);
    }
    return groups.map((key) => ({ key, items: seen[key] }));
  });
  function toggleGroup(key) {
    const next = new Set(collapsedGroups);
    if (next.has(key)) next.delete(key); else next.add(key);
    collapsedGroups = next;
  }
  function buildPathTree(items) {
    const root = { children: {}, sessions: [] };
    for (const session of items) {
      let path = session.projectPath || "";
      if (!path) { (root.children.unlinked ||= { children: {}, sessions: [] }).sessions.push(session); continue; }
      path = path.replace(/^\/home\/[^/]+/, "~");
      let node = root;
      for (const part of path.split("/").filter(Boolean)) node = node.children[part] ||= { children: {}, sessions: [] };
      node.sessions.push(session);
    }
    return collapseTree(root);
  }
  function collapseTree(node) {
    for (const [key, child] of Object.entries(node.children)) node.children[key] = collapseTree(child);
    const keys = Object.keys(node.children);
    if (keys.length === 1 && node.sessions.length === 0) {
      const key = keys[0], child = node.children[key];
      delete node.children[key];
      for (const [childKey, value] of Object.entries(child.children)) node.children[key + "/" + childKey] = value;
      node.sessions = child.sessions;
      return collapseTree(node);
    }
    return node;
  }
  function collectSessions(node) {
    return [...node.sessions, ...Object.values(node.children).flatMap(collectSessions)];
  }
  function toggleTreeNode(name) {
    const next = new Set(collapsedTreeNodes);
    if (next.has(name)) next.delete(name); else next.add(name);
    collapsedTreeNodes = next;
  }
  let treeData = $derived(currentViewVal === "tree" ? buildPathTree(filterData.filtered || []) : null);
  function homePath(path) {
    if (!path) return "";
    return path.replace(/^\/home\/[^/]+/, "~");
  }
  function highlight(text, terms) {
    if (!terms?.length || !text) return text;
    for (const term of terms) {
      const lower = text.toLowerCase(), idx = lower.indexOf(term);
      if (idx >= 0) return text.slice(0, idx) + "\\x00HL_START\\x00" + text.slice(idx, idx + term.length) + "\\x00HL_END\\x00" + text.slice(idx + term.length);
    }
    return text;
  }
  function highlightHtml(text, terms) {
    return highlight(text, terms).replace(/\\x00HL_START\\x00/g, "<span class=\"match-hl\">").replace(/\\x00HL_END\\x00/g, "</span>");
  }
</script>
<PageHeader title="Sessions" subtitle={sessions.length + " sessions across all tools"} />
<SessionFilters
  {searchVal}
  {currentViewVal}
  {groupByVal}
  {sortByVal}
  {filterData}
  {chipData}
  {activeFiltersVal}
  sessions
  {isAllActive}
  {onSearchInput}
  {setView}
  {onGroupChange}
  {onSortChange}
  {toggleChip}
/>

<!-- Main Content -->
<main>
  {#if sessions.length === 0}
    <!-- Onboarding -->
    <div class="onboarding">
      <div class="onboarding-icon">&#9670;</div>
      <h2>Welcome to VibeCockpit</h2>
      <p>Your AI coding control plane. VibeCockpit auto-detects sessions from Claude Code, Codex, Copilot, Gemini, OpenCode, and more.</p>
      <div class="steps">
        <div class="step">
          <span class="step-num">1</span>
          <div>
            <h4>Use any AI coding tool</h4>
            <p>Claude Code, Codex CLI, Copilot, Gemini CLI, OpenCode, Cursor</p>
          </div>
        </div>
        <div class="step">
          <span class="step-num">2</span>
          <div>
            <h4>Sessions appear here</h4>
            <p>VibeCockpit scans your tool directories automatically</p>
          </div>
        </div>
        <div class="step">
          <span class="step-num">3</span>
          <div>
            <h4>Connect agents via MCP</h4>
            <p>Add <code>.mcp.json</code> to your project and agents can track tasks and costs</p>
          </div>
        </div>
      </div>
      <button class="btn btn-primary" onclick={onNewProject}>+ Create Your First Project</button>
    </div>
  {:else if filterData.filtered.length === 0}
    <div class="empty">
      <h3>No matching sessions</h3>
      <p>Try a different search or clear filters</p>
    </div>
  {:else if currentViewVal === "tree" && treeData}
    <!-- Tree View -->
    <div class="tree">
      {#snippet treeNodes(node, prefix)}
        {#each Object.keys(node.children).sort() as name (name)}
          {@const child = node.children[name]}
          {@const allSessions = collectSessions(child)}
          {@const providers = [...new Set(allSessions.map((s) => s.provider))]}
          {@const nodeId = prefix + "/" + name}
          {@const isCollapsed = collapsedTreeNodes.has(nodeId)}
          {@const isUnlinked = name === "unlinked"}
          <div class="tree-node" class:collapsed={isCollapsed}>
            <button class="tree-dir" onclick={() => toggleTreeNode(nodeId)}>
              <span class="tree-chevron">&#9660;</span>
              <span class="tree-dir-icon">{isUnlinked ? "◇" : "▷"}</span>
              <span class="tree-dir-name">{isUnlinked ? "Unlinked sessions" : name}</span>
              <span class="tree-dir-count">{allSessions.length}</span>
              <span class="tree-dir-providers">
                {#each providers as p (p)}
                  <span
                    class="badge"
                    style="background:{providerColors[p] || 'var(--primary)'}18;color:{providerColors[p] ||
                      'var(--primary)'};border-color:{providerColors[p] || 'var(--primary)'}30"
                  >
                    {p}
                  </span>
                {/each}
              </span>
            </button>
            <div class="tree-children">
              {@render treeNodes(child, nodeId)}
              {#each child.sessions.sort((a, b) => new Date(b.modified) - new Date(a.modified)) as s, si (s.id + '-' + si)}
                {@const summary = s.summary || s.firstPrompt || "untitled"}
                {@const color = providerColors[s.provider] || "var(--text-secondary)"}
                <button class="tree-session" onclick={() => launch(s.id, s.provider)}>
                  <span class="tree-session-provider" style="background:{color}" title={s.provider}></span>
                  <span class="tree-session-summary">{summary.slice(0, 70)}</span>
                  <span class="tree-session-time">{relativeTime(s.modified)}</span>
                </button>
              {/each}
            </div>
          </div>
        {/each}
      {/snippet}
      {@render treeNodes(treeData, "")}
    </div>
  {:else if groupedSessions}
    <!-- Grouped List View -->
    {#each groupedSessions as { key, items } (key)}
      <div class="group" class:collapsed={collapsedGroups.has(key)}>
        <button class="group-header" onclick={() => toggleGroup(key)}>
          <span class="group-chevron">&#9660;</span>
          <span class="group-name">
            {#if groupByVal === "provider"}{providerLabels[key] || key}{:else}{key}{/if}
          </span>
          <span class="group-count">{items.length}</span>
        </button>
        <div class="group-sessions sessions">
          {#each items as s, si (s.id + '-' + si)}
            {@const summary = s.summary || s.firstPrompt || ""}
            {@const displaySummary = summary.length > 120 ? summary.slice(0, 117) + "..." : summary}
            {@const model = shortModel(s.model)}
            {@const hp = homePath(s.projectPath)}
            <div class={s.isActive ? "card active" : "card"} role="button" tabindex="0" onclick={(e) => launch(s.id, s.provider, e)} onkeydown={(e) => { if (e.key === 'Enter' || e.key === ' ') { e.preventDefault(); launch(s.id, s.provider, e); } }}>
              <div class="card-status"></div>
              <div class="card-main">
                <div class="card-project">
                  {#if filterData.fuzzyTerms?.length}
                    {@html highlightHtml(s.projectName, filterData.fuzzyTerms)}<!-- eslint-disable-line svelte/no-at-html-tags -->
                  {:else}
                    {s.projectName}
                  {/if}
                </div>
                {#if hp}<div class="card-path">{hp}</div>{/if}
                <div class="card-summary">{displaySummary}</div>
              </div>
              <div class="card-meta">
                {#if model !== "-"}<span class="badge badge-model">{model}</span>{/if}
                {#if s.gitBranch}<span>{s.gitBranch}</span>{/if}
                {#if s.messageCount}<span>{s.messageCount} msgs</span>{/if}
                {#if s.isActive}<span class="badge badge-active">active</span>{/if}
                {#if s.estCostUsd > 0.01}
                  <span class="cost-badge {s.tokens?.inputTokens ? 'cost-badge-value' : 'cost-badge-estimate'}">
                    {s.tokens?.inputTokens ? "$" : "~$"}{s.estCostUsd.toFixed(2)}
                  </span>
                {:else if s.provider?.startsWith("remote-")}
                  <span class="cost-badge cost-badge-remote">remote</span>
                {/if}
              </div>
              <div class="card-time">{relativeTime(s.modified)}</div>
              <div class="card-actions">
                <button class="btn btn-sm btn-ghost" onclick={(e) => { e.stopPropagation(); openChat(s); }} title="Discuss this session in Chat">Chat</button>
                <button class="btn btn-sm btn-primary" onclick={(e) => { e.stopPropagation(); launch(s.id, s.provider); }}>Resume</button> <button class="btn btn-sm btn-ghost" onclick={(e) => { e.stopPropagation(); openWebTerminal(s.id, s.provider, s.model); }} title="Open this session in a web terminal">Terminal</button> <button class="btn btn-sm btn-ghost" onclick={(e) => { e.stopPropagation(); openBehaviorTrace(s.id, s.provider); }} title="Open behavior trace">Behavior</button> <button class="btn btn-sm btn-ghost" onclick={(e) => { e.stopPropagation(); openMemorySearch(s); }} title="Search this project in memory">Memory</button> <button class="btn btn-sm btn-ghost" onclick={(e) => { e.stopPropagation(); openSessionCosts(s); }} title="Show costs for this session">Costs</button>
                <button class="btn btn-sm btn-ghost" onclick={(e) => { e.stopPropagation(); showModelPicker(s.id, s.provider); }} title="Resume with different model">&#9881; Model</button>
                {#if !s.isActive}
                  <button
                    class="card-del"
                    onclick={(e) => { e.stopPropagation(); confirmDelete(s.id, s.provider, s.projectName); }}
                    title="Delete session"
                  >&#10005;</button>
                {/if}
              </div>
            </div>
          {/each}
        </div>
      </div>
    {/each}
  {:else}
    <!-- Flat List View -->
    <div class="sessions">
      {#each filterData.filtered as s, si (s.id + '-' + si)}
        {@const summary = s.summary || s.firstPrompt || ""}
        {@const displaySummary = summary.length > 120 ? summary.slice(0, 117) + "..." : summary}
        {@const model = shortModel(s.model)}
        {@const hp = homePath(s.projectPath)}
        <div class={s.isActive ? "card active" : "card"} role="button" tabindex="0" onclick={(e) => launch(s.id, s.provider, e)} onkeydown={(e) => { if (e.key === 'Enter' || e.key === ' ') { e.preventDefault(); launch(s.id, s.provider, e); } }}>
          <div class="card-status"></div>
          <div class="card-main">
            <div class="card-project">
              {#if filterData.fuzzyTerms?.length}
                {@html highlightHtml(s.projectName, filterData.fuzzyTerms)}<!-- eslint-disable-line svelte/no-at-html-tags -->
              {:else}
                {s.projectName}
              {/if}
            </div>
            {#if hp}<div class="card-path">{hp}</div>{/if}
            <div class="card-summary">{displaySummary}</div>
          </div>
          <div class="card-meta">
            {#if model !== "-"}<span class="badge badge-model">{model}</span>{/if}
            {#if s.gitBranch}<span>{s.gitBranch}</span>{/if}
            {#if s.messageCount}<span>{s.messageCount} msgs</span>{/if}
            {#if s.isActive}<span class="badge badge-active">active</span>{/if}
            {#if s.estCostUsd > 0.01}
              <span class="cost-badge {s.tokens?.inputTokens ? 'cost-badge-value' : 'cost-badge-estimate'}">
                {s.tokens?.inputTokens ? "$" : "~$"}{s.estCostUsd.toFixed(2)}
              </span>
            {:else if s.provider?.startsWith("remote-")}
              <span class="cost-badge cost-badge-remote">remote</span>
            {/if}
          </div>
          <div class="card-time">{relativeTime(s.modified)}</div>
          <div class="card-actions">
            <button class="btn btn-sm btn-ghost" onclick={(e) => { e.stopPropagation(); openChat(s); }} title="Discuss this session in Chat">Chat</button>
            <button class="btn btn-sm btn-primary" onclick={(e) => { e.stopPropagation(); launch(s.id, s.provider); }}>Resume</button> <button class="btn btn-sm btn-ghost" onclick={(e) => { e.stopPropagation(); openWebTerminal(s.id, s.provider, s.model); }} title="Open this session in a web terminal">Terminal</button> <button class="btn btn-sm btn-ghost" onclick={(e) => { e.stopPropagation(); openBehaviorTrace(s.id, s.provider); }} title="Open behavior trace">Behavior</button> <button class="btn btn-sm btn-ghost" onclick={(e) => { e.stopPropagation(); openMemorySearch(s); }} title="Search this project in memory">Memory</button> <button class="btn btn-sm btn-ghost" onclick={(e) => { e.stopPropagation(); openSessionCosts(s); }} title="Show costs for this session">Costs</button>
            <button class="btn btn-sm btn-ghost" onclick={(e) => { e.stopPropagation(); showModelPicker(s.id, s.provider); }} title="Resume with different model">&#9881; Model</button>
            {#if !s.isActive}
              <button
                class="card-del"
                onclick={(e) => { e.stopPropagation(); confirmDelete(s.id, s.provider, s.projectName); }}
                title="Delete session"
              >&#10005;</button>
            {/if}
          </div>
        </div>
      {/each}
    </div>
  {/if}
  <div class="privacy-notice">
    <span class="privacy-icon">&#128274;</span>
    VibeCockpit scans your local AI tool directories (e.g. <code>~/.claude</code>, <code>~/.codex</code>) to discover sessions, configs, and extensions. All analysis happens entirely on your machine — no data is sent anywhere.
  </div>
</main>
