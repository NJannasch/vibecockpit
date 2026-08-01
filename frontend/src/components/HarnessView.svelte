<script>
  /**
   * HarnessView — the automation control center: monitored GitHub
   * repos, dispatcher state, roles, playbooks and webhooks.
   * Everything the harness does is visible and editable here; changes
   * are persisted to config.yaml by the backend.
   */
  import { onMount, onDestroy } from "svelte";
  import { createPoller } from "../lib/polling.js";
  import {
    fetchHarnessStatus, fetchGitHubSync, syncGitHubNow, addGitHubRepo, removeGitHubRepo, updateGitHubRepo,
    fetchBoards, fetchWebhookConfigs, fetchWebhookDeliveries, fetchConfig,
    updateDispatcher, addWebhookConfig, removeWebhookConfig, saveTemplate, deleteTemplate,
    saveRole, deleteRole, saveMCPServer, deleteMCPServer,
  } from "../lib/api.js";
  import { relativeTime } from "../lib/utils.js";
  let { onchat } = $props();

  let status = $state(null);
  let repos = $state([]);
  let boards = $state([]);
  let webhookConfigs = $state([]);
  let deliveries = $state([]);
  let error = $state("");
  let poller;

  // dispatcher form (initialized once from the first status load)
  let dispMax = $state(null);
  let dispCap = $state(null);
  let dispBusy = $state(false);
  let dispMsg = $state("");

  // add-repo form (doubles as edit form when editingRepo is set)
  let newRepo = $state("");
  let newBoard = $state("");
  let newLabel = $state("");
  let newInterval = $state(15);
  let newAutoDispatch = $state(true);
  let newPlaybook = $state("");
  let editingRepo = $state(null);
  let addBusy = $state(false);
  let addError = $state("");

  // tool/model choices for playbooks
  let availableProviders = $state([]);
  let availableModels = $state([]);

  // add-webhook form
  let whName = $state("github");
  let whBoard = $state("");
  let whSecret = $state("VIBECOCKPIT_WEBHOOK_SECRET");
  let whBusy = $state(false);
  let whError = $state("");

  // add-playbook form (doubles as edit form when pbEditing is set)
  let pbName = $state("");
  let pbRole = $state("");
  let pbPriority = $state("medium");
  let pbDesc = $state("");
  let pbAccept = $state("");
  let pbTool = $state("");
  let pbModel = $state("");
  let pbMcp = $state("");
  let pbEditing = $state(null);
  let pbBusy = $state(false);
  let pbError = $state("");

  // role form (doubles as edit form when rlEditing is set)
  let rlName = $state("");
  let rlTool = $state("");
  let rlModel = $state("");
  let rlPrompt = $state("");
  let rlMcp = $state("");
  let rlEnv = $state("");
  let rlReadonly = $state(false);
  let rlMaxIter = $state(1);
  let rlEditing = $state(null);
  let rlBusy = $state(false);
  let rlError = $state("");

  // MCP server form (doubles as edit form when mcEditing is set)
  let mcName = $state("");
  let mcCommand = $state("");
  let mcArgs = $state("");
  let mcUrl = $state("");
  let mcEditing = $state(null);
  let mcBusy = $state(false);
  let mcError = $state("");

  async function load() {
    try {
      const [st, rp, bd, wc, dv, cfg] = await Promise.all([
        fetchHarnessStatus(),
        fetchGitHubSync(),
        fetchBoards(),
        fetchWebhookConfigs(),
        fetchWebhookDeliveries(),
        fetchConfig(),
      ]);
      [status, repos, boards, webhookConfigs, deliveries] = [st, rp, bd, wc, dv];
      availableProviders = (cfg.allProviders || []).map((p) => p.id);
      availableModels = cfg.models || [];
      if (!newBoard && boards.length > 0) newBoard = boards[0].name;
      if (!whBoard && boards.length > 0) whBoard = boards[0].name;
      if (dispMax === null && status) {
        dispMax = status.dispatcher.maxConcurrent;
        dispCap = status.dispatcher.costCap;
      }
    } catch (e) {
      error = e.message || "Failed to load harness state";
    }
  }

  onMount(() => {
    load();
    poller = createPoller(load, 10000);
  });
  onDestroy(() => poller?.stop());

  async function doSaveDispatcher() {
    dispMsg = "";
    dispBusy = true;
    try {
      await updateDispatcher({ maxConcurrent: parseInt(dispMax) || 0, costCap: parseFloat(dispCap) || 0 });
      dispMsg = "saved";
      await load();
    } catch (e) {
      dispMsg = e.message;
    } finally {
      dispBusy = false;
    }
  }

  async function doSyncNow() {
    try {
      await syncGitHubNow();
      setTimeout(load, 2500); // give the sync a moment, then refresh
    } catch (e) { error = e.message; }
  }

  function startEditRepo(r) {
    editingRepo = r.repo;
    newRepo = r.repo;
    newBoard = r.board;
    newLabel = r.label || "";
    newInterval = r.intervalMinutes || 15;
    newAutoDispatch = !!r.autoDispatch;
    newPlaybook = r.playbook || "";
    addError = "";
  }

  function cancelEditRepo() {
    editingRepo = null;
    newRepo = ""; newLabel = ""; newPlaybook = "";
  }

  async function doAddRepo() {
    addError = "";
    if (!newRepo.trim() || !newBoard) return;
    addBusy = true;
    try {
      const payload = {
        repo: newRepo.trim(),
        board: newBoard,
        label: newLabel.trim(),
        intervalMinutes: parseInt(newInterval) || 15,
        autoDispatch: newAutoDispatch,
        playbook: newPlaybook || undefined,
      };
      if (editingRepo) {
        await updateGitHubRepo(editingRepo, payload);
        editingRepo = null;
      } else {
        await addGitHubRepo(payload);
      }
      newRepo = ""; newLabel = ""; newPlaybook = "";
      await load();
    } catch (e) {
      addError = e.message;
    } finally {
      addBusy = false;
    }
  }

  async function doRemoveRepo(repo) {
    if (!confirm(`Stop monitoring ${repo}? Existing tasks stay on the board.`)) return;
    try {
      await removeGitHubRepo(repo);
      await load();
    } catch (e) { error = e.message; }
  }

  async function doAddWebhook() {
    whError = "";
    if (!whName.trim() || !whBoard) return;
    whBusy = true;
    try {
      await addWebhookConfig({ name: whName.trim(), board: whBoard, secretEnv: whSecret.trim() });
      whName = "";
      await load();
    } catch (e) {
      whError = e.message;
    } finally {
      whBusy = false;
    }
  }

  async function doRemoveWebhook(name) {
    if (!confirm(`Remove webhook "${name}"? Deliveries to it will be rejected.`)) return;
    try {
      await removeWebhookConfig(name);
      await load();
    } catch (e) { error = e.message; }
  }

  function startEditPlaybook(name) {
    const t = status?.templates?.[name];
    if (!t) return;
    pbEditing = name;
    pbName = name;
    pbRole = t.role || "";
    pbPriority = t.priority || "medium";
    pbDesc = t.description || "";
    pbAccept = (t.acceptance || []).join("\n");
    pbTool = t.tool || "";
    pbModel = t.model || "";
    pbMcp = (t.mcp || []).join(", ");
    pbError = "";
  }

  function cancelEditPlaybook() {
    pbEditing = null;
    pbName = ""; pbDesc = ""; pbAccept = ""; pbTool = ""; pbModel = ""; pbMcp = "";
  }

  async function doSavePlaybook() {
    pbError = "";
    const name = (pbEditing || pbName).trim().toLowerCase();
    if (!name) return;
    pbBusy = true;
    try {
      await saveTemplate(name, {
        role: pbRole || undefined,
        priority: pbPriority,
        description: pbDesc.trim(),
        acceptance: pbAccept.split("\n").map((l) => l.trim()).filter(Boolean),
        tool: pbTool || undefined,
        model: pbModel || undefined,
        mcp: pbMcp.split(",").map((s) => s.trim()).filter(Boolean),
      });
      cancelEditPlaybook();
      await load();
    } catch (e) {
      pbError = e.message;
    } finally {
      pbBusy = false;
    }
  }

  async function doDeletePlaybook(name) {
    if (!confirm(`Delete playbook "${name}"?`)) return;
    try {
      await deleteTemplate(name);
      await load();
    } catch (e) { error = e.message; }
  }

  function startEditRole(name) {
    const r = status?.roles?.[name];
    if (!r) return;
    rlEditing = name;
    rlName = name;
    rlTool = r.tool || "";
    rlModel = r.model || "";
    rlPrompt = r.prompt || "";
    rlMcp = (r.mcp || []).join(", ");
    rlEnv = (r.env || []).join(", ");
    rlReadonly = !!r.readonly;
    rlMaxIter = r.maxIterations || 1;
    rlError = "";
  }

  function cancelEditRole() {
    rlEditing = null;
    rlName = ""; rlTool = ""; rlModel = ""; rlPrompt = ""; rlMcp = ""; rlEnv = "";
    rlReadonly = false; rlMaxIter = 1;
  }

  async function doSaveRole() {
    rlError = "";
    const name = (rlEditing || rlName).trim().toLowerCase();
    if (!name) return;
    rlBusy = true;
    try {
      await saveRole(name, {
        tool: rlTool || undefined,
        model: rlModel || undefined,
        prompt: rlPrompt.trim(),
        readonly: rlReadonly || undefined,
        maxIterations: parseInt(rlMaxIter) > 1 ? parseInt(rlMaxIter) : undefined,
        mcp: rlMcp.split(",").map((s) => s.trim()).filter(Boolean),
        env: rlEnv.split(",").map((s) => s.trim()).filter(Boolean),
      });
      cancelEditRole();
      await load();
    } catch (e) {
      rlError = e.message;
    } finally {
      rlBusy = false;
    }
  }

  async function doDeleteRole(name) {
    if (!confirm(`Remove role "${name}"? If it overrode a built-in, the default becomes active again.`)) return;
    try {
      await deleteRole(name);
      await load();
    } catch (e) { error = e.message; }
  }

  function startEditMCP(name) {
    const d = status?.mcpServers?.[name];
    if (!d) return;
    mcEditing = name;
    mcName = name;
    mcCommand = d.command || "";
    mcArgs = (d.args || []).join(" ");
    mcUrl = d.url || "";
    mcError = "";
  }

  function cancelEditMCP() {
    mcEditing = null;
    mcName = ""; mcCommand = ""; mcArgs = ""; mcUrl = "";
  }

  async function doSaveMCP() {
    mcError = "";
    const name = (mcEditing || mcName).trim().toLowerCase();
    if (!name) return;
    if ((mcCommand.trim() === "") === (mcUrl.trim() === "")) {
      mcError = "set exactly one of command or URL";
      return;
    }
    mcBusy = true;
    try {
      await saveMCPServer(name, {
        command: mcCommand.trim() || undefined,
        args: mcArgs.trim() ? mcArgs.trim().split(/\s+/) : undefined,
        url: mcUrl.trim() || undefined,
      });
      cancelEditMCP();
      await load();
    } catch (e) {
      mcError = e.message;
    } finally {
      mcBusy = false;
    }
  }

  async function doDeleteMCP(name) {
    if (!confirm(`Remove MCP server "${name}"? Roles and playbooks referencing it keep the name but get nothing injected.`)) return;
    try {
      await deleteMCPServer(name);
      await load();
    } catch (e) { error = e.message; }
  }

  /** nextPollIn estimates the wait until the next poll of a repo. The
   * backend ticks once a minute and syncs a repo when its interval has
   * elapsed, so the estimate is accurate to ~1 minute. */
  function nextPollIn(r) {
    if (!r.lastRun) return "";
    const interval = (r.intervalMinutes || 15) * 60 * 1000;
    const due = new Date(r.lastRun).getTime() + interval - Date.now();
    if (due <= 60 * 1000) return "next poll within a minute";
    return `next poll in ~${Math.round(due / 60000)}m`;
  }

  const roleNames = $derived(status ? Object.keys(status.roles || {}).sort() : []);
  const templateNames = $derived(status ? Object.keys(status.templates || {}).sort() : []);
  const mcpNames = $derived(status ? Object.keys(status.mcpServers || {}).sort() : []);
  const customRoles = $derived(status?.customRoles || []);
  const minInterval = $derived(repos.length > 0 ? Math.min(...repos.map((r) => r.intervalMinutes || 15)) : 15);
</script>

<div class="harness-page">
  <div class="harness-actions">
    <button class="btn btn-sm" onclick={() => onchat?.()} title="Discuss harness activity in Chat">Discuss in Chat</button>
  </div>
  {#if error}
    <div class="banner-error">{error} <button class="link-btn" onclick={() => { error = ""; }}>dismiss</button></div>
  {/if}

  <!-- The loop -->
  <div class="loop-card">
    <div class="loop-track">
      <div class="loop-step">
        <span class="loop-num">1</span>
        <span class="loop-text">Issue or PR opened on GitHub</span>
      </div>
      <span class="loop-link"></span>
      <div class="loop-step">
        <span class="loop-num">2</span>
        <span class="loop-text">Poll or webhook picks it up</span>
      </div>
      <span class="loop-link"></span>
      <div class="loop-step">
        <span class="loop-num">3</span>
        <span class="loop-text">Task appears on a board</span>
      </div>
      <span class="loop-link"></span>
      <div class="loop-step">
        <span class="loop-num">4</span>
        <span class="loop-text">Dispatcher launches an agent</span>
      </div>
      <span class="loop-link"></span>
      <div class="loop-step">
        <span class="loop-num">5</span>
        <span class="loop-text">You review &amp; merge the result</span>
      </div>
    </div>
  </div>

  <!-- Three ways to trigger -->
  <div class="triggers">
    <div class="trigger-card">
      <div class="trigger-icon">
        <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><circle cx="12" cy="12" r="10"/><polyline points="12 6 12 12 16 14"/></svg>
      </div>
      <div class="trigger-body">
        <span class="trigger-title">Polling</span>
        <span class="trigger-desc">Open an issue or PR in a monitored repo — it becomes a board task on the next poll.</span>
        {#if repos.length > 0}
          <span class="chip chip-ok">{repos.length} repo{repos.length === 1 ? "" : "s"} · every {minInterval}m or less</span>
        {:else}
          <span class="chip">no repos yet — add one below</span>
        {/if}
      </div>
    </div>
    <div class="trigger-card">
      <div class="trigger-icon">
        <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><polygon points="13 2 3 14 12 14 11 22 21 10 12 10 13 2"/></svg>
      </div>
      <div class="trigger-body">
        <span class="trigger-title">Webhook — instant</span>
        <span class="trigger-desc">Same result without waiting: GitHub pushes issue/PR events the moment they happen.</span>
        {#if webhookConfigs.length > 0}
          <span class="chip chip-ok">{webhookConfigs.length} endpoint{webhookConfigs.length === 1 ? "" : "s"} live</span>
        {:else}
          <span class="chip">not set up — optional</span>
        {/if}
      </div>
    </div>
    <div class="trigger-card">
      <div class="trigger-icon">
        <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><circle cx="12" cy="12" r="4"/><path d="M16 8v5a3 3 0 0 0 6 0v-1a10 10 0 1 0-4 8"/></svg>
      </div>
      <div class="trigger-body">
        <span class="trigger-title">@vibecockpit mention</span>
        <span class="trigger-desc">Comment <code>@vibecockpit fix this</code> on any issue or PR. Add a playbook with <code>@vibecockpit /ci-fixer …</code>. CI failures also auto-create fixer tasks.</span>
        {#if webhookConfigs.length > 0}
          <span class="chip chip-ok">active</span>
        {:else}
          <span class="chip">needs a webhook</span>
        {/if}
      </div>
    </div>
  </div>

  <!-- quick nav -->
  <nav class="page-nav">
    <a href="#h-repos">Repos</a>
    <a href="#h-dispatcher">Dispatcher</a>
    <a href="#h-webhooks">Webhooks</a>
    <a href="#h-playbooks">Playbooks</a>
    <a href="#h-roles">Roles</a>
    <a href="#h-mcp">MCP servers</a>
  </nav>

  <!-- Monitored repos -->
  <section class="panel" id="h-repos">
    <div class="panel-head">
      <div>
        <h3>Monitored repos</h3>
        <p class="panel-sub">Each repo is polled for new issues and PRs, which become tasks on its board. Polling starts the moment you add a repo. Pick a playbook to shape how agents work on its tasks.</p>
      </div>
      <button class="btn btn-sm" onclick={doSyncNow} disabled={repos.length === 0}>Sync all now</button>
    </div>

    {#if repos.length === 0}
      <div class="empty-state">No repos monitored yet — add your first one below.</div>
    {:else}
      <div class="repo-cards">
        {#each repos as r (r.repo)}
          <div class="repo-card">
            <div class="repo-card-head">
              <a class="repo-link" href="https://github.com/{r.repo}" target="_blank" rel="noopener">{r.repo}</a>
              {#if r.autoDispatch}<span class="chip chip-ok">auto-claim</span>{/if}
              <button class="link-btn repo-edit" title="Edit settings" onclick={() => startEditRepo(r)}>edit</button>
              <button class="link-btn" title="Stop monitoring" onclick={() => doRemoveRepo(r.repo)}>remove</button>
            </div>
            <div class="repo-meta">
              <span class="repo-meta-item">every <strong>{r.intervalMinutes || 15}m</strong></span>
              {#if r.label}<span class="repo-meta-item">label <code>{r.label}</code></span>{/if}
              {#if r.playbook}<span class="repo-meta-item">playbook <code>{r.playbook}</code></span>{/if}
              <span class="repo-meta-item">→ board <code>{r.board}</code></span>
            </div>
            <div class="repo-status">
              {#if r.lastError}
                <span class="dot dot-err"></span>
                <span class="status-err" title={r.lastError}>sync failed — {r.lastError}</span>
              {:else if r.lastRun}
                <span class="dot dot-ok"></span>
                <span class="status-ok">synced {relativeTime(r.lastRun)}{r.lastCreated > 0 ? ` · ${r.lastCreated} new` : ""} · {nextPollIn(r)}</span>
              {:else}
                <span class="dot"></span>
                <span class="status-idle">first sync on its way</span>
              {/if}
            </div>
          </div>
        {/each}
      </div>
    {/if}

    <div class="inline-form">
      <input type="text" bind:value={newRepo} placeholder="Repository (owner/name)" style="flex:1.4" disabled={!!editingRepo} />
      <select bind:value={newBoard} style="flex:1" title="Board the tasks land on">
        {#each boards as b (b.name)}
          <option value={b.name}>{b.name}</option>
        {/each}
      </select>
      <input type="text" bind:value={newLabel} placeholder="Only this label (optional)" style="flex:1" />
      <select bind:value={newPlaybook} style="flex:1" title="Playbook applied to every new task from this repo">
        <option value="">no playbook</option>
        {#each templateNames as tn (tn)}
          <option value={tn}>{tn}</option>
        {/each}
      </select>
      <input type="number" bind:value={newInterval} min="1" max="1440" title="Poll every N minutes" style="width:5rem" />
      <label class="check" title="New issues/PRs are claimed immediately instead of waiting in the backlog">
        <input type="checkbox" bind:checked={newAutoDispatch} /> auto-claim
      </label>
      <button class="btn btn-primary btn-sm" onclick={doAddRepo} disabled={addBusy || !newRepo.trim() || boards.length === 0}>
        {addBusy ? "Saving…" : editingRepo ? "Save changes" : "Monitor repo"}
      </button>
      {#if editingRepo}
        <button class="btn btn-sm" onclick={cancelEditRepo}>Cancel</button>
      {/if}
    </div>
    {#if addError}<p class="form-err">{addError}</p>{/if}
    {#if boards.length === 0}<p class="panel-sub">Create a board first (Planner) — repos sync onto boards.</p>{/if}
  </section>

  <!-- Dispatcher -->
  <section class="panel" id="h-dispatcher">
    <div class="panel-head">
      <div>
        <h3>Dispatcher</h3>
        <p class="panel-sub">Picks up claimed tasks and runs agents for them. Set concurrency to 0 to pause — claimed tasks then wait for a manual run.</p>
      </div>
      {#if status}
        <span class="chip" class:chip-ok={status.dispatcher.enabled} class:chip-off={!status.dispatcher.enabled}>
          {status.dispatcher.enabled ? "running" : "paused"}
        </span>
      {/if}
    </div>
    {#if status}
      <div class="stat-row">
        <a class="stat" href="/agents" title="Open the Agents page for live run details">
          <span class="stat-value">{status.dispatcher.activeRuns} / {status.dispatcher.maxConcurrent || "—"}</span>
          <span class="stat-label">agents running →</span>
        </a>
        <div class="stat">
          <span class="stat-value">${status.dispatcher.monthlySpend.toFixed(2)}</span>
          <span class="stat-label">spent this month{status.dispatcher.costCap > 0 ? ` of $${status.dispatcher.costCap.toFixed(0)}` : ""}</span>
        </div>
      </div>
      <div class="inline-form">
        <label class="field">agents at once
          <input type="number" bind:value={dispMax} min="0" max="16" style="width:4.5rem" />
        </label>
        <label class="field">monthly cost cap ($)
          <input type="number" bind:value={dispCap} min="0" step="1" style="width:5.5rem" />
        </label>
        <button class="btn btn-primary btn-sm" onclick={doSaveDispatcher} disabled={dispBusy}>
          {dispBusy ? "Saving…" : "Save limits"}
        </button>
        {#if dispMsg}<span class="form-note" class:form-err-inline={dispMsg !== "saved"}>{dispMsg}</span>{/if}
      </div>
    {/if}
  </section>

  <!-- Webhooks -->
  <section class="panel" id="h-webhooks">
    <div class="panel-head">
      <div>
        <h3>Webhooks</h3>
        <p class="panel-sub">
          Optional but recommended: instant sync, <code>@vibecockpit</code> mentions and automatic CI-failure fixers.
          Register the shown URL in your GitHub repo under Settings → Webhooks (events: issues, pull_request, issue_comment, pull_request_review_comment, check_suite).
          The secret value itself must be set as an environment variable — the UI only stores its name.
        </p>
      </div>
    </div>
    {#if webhookConfigs.length > 0}
      <div class="repo-cards">
        {#each webhookConfigs as wc (wc.name)}
          <div class="repo-card">
            <div class="repo-card-head">
              <span class="repo-name">{wc.name}</span>
              <span class="chip">{wc.source}</span>
              <button class="link-btn repo-remove" title="Remove webhook" onclick={() => doRemoveWebhook(wc.name)}>remove</button>
            </div>
            <div class="repo-meta">
              <span class="repo-meta-item"><code>{location.origin}{wc.path}</code> → board <code>{wc.board}</code></span>
            </div>
            <div class="repo-status">
              {#if wc.secretEnv}
                {#if wc.secretSet}
                  <span class="dot dot-ok"></span>
                  <span class="status-ok">secret <code>{wc.secretEnv}</code> is set</span>
                {:else}
                  <span class="dot dot-warn"></span>
                  <span class="status-warn">env var <code>{wc.secretEnv}</code> is not set — signature checks will fail</span>
                {/if}
              {:else}
                <span class="dot dot-warn"></span>
                <span class="status-warn">no secret — deliveries are not verified</span>
              {/if}
            </div>
          </div>
        {/each}
      </div>
    {/if}
    <div class="inline-form">
      <input type="text" bind:value={whName} placeholder="Name (e.g. github)" style="flex:1" />
      <select bind:value={whBoard} style="flex:1" title="Board the tasks land on">
        {#each boards as b (b.name)}
          <option value={b.name}>{b.name}</option>
        {/each}
      </select>
      <input type="text" bind:value={whSecret} placeholder="Secret env var name" style="flex:1.4" />
      <button class="btn btn-primary btn-sm" onclick={doAddWebhook} disabled={whBusy || !whName.trim() || boards.length === 0}>
        {whBusy ? "Adding…" : "Add webhook"}
      </button>
    </div>
    {#if whError}<p class="form-err">{whError}</p>{/if}

    {#if deliveries.length > 0}
      <h4 class="subhead">Recent deliveries</h4>
      <div class="deliveries">
        {#each deliveries.slice(0, 10) as d (d.at + d.event)}
          <div class="delivery">
            <span class="delivery-status" class:delivery-ok={d.status === 200}>{d.status}</span>
            <span class="delivery-event">{d.event}</span>
            <span class="delivery-detail" title={d.detail}>{d.detail}</span>
            <span class="delivery-time">{relativeTime(d.at)}</span>
          </div>
        {/each}
      </div>
    {/if}
  </section>

  <!-- Playbooks -->
  <section class="panel" id="h-playbooks">
    <div class="panel-head">
      <div>
        <h3>Playbooks</h3>
        <p class="panel-sub">
          Reusable task presets (role, prompt, acceptance criteria) — pick them in the Planner's Add Task dialog.
          {#if mcpNames.length > 0}
            MCP servers available for injection: {mcpNames.join(", ")}.
          {/if}
        </p>
      </div>
    </div>
    {#if templateNames.length > 0}
      <div class="tile-grid">
        {#each templateNames as name (name)}
          {@const t = status.templates[name]}
          <div class="tile">
            <div class="tile-head">
              <span class="tile-title">{name}</span>
              <span>
                <button class="link-btn" title="Edit playbook" onclick={() => startEditPlaybook(name)}>edit</button>
                <button class="link-btn" title="Delete playbook" onclick={() => doDeletePlaybook(name)}>delete</button>
              </span>
            </div>
            <span class="tile-meta">
              {t.role || "no role"}{t.priority ? ` · ${t.priority}` : ""}{t.tool ? ` · ${t.tool}` : ""}{t.model ? ` · ${t.model}` : ""}
            </span>
            {#if t.mcp?.length}
              <span class="tile-meta">mcp: {t.mcp.join(", ")}</span>
            {/if}
            {#if t.description}<p class="tile-desc">{t.description.slice(0, 140)}{t.description.length > 140 ? "…" : ""}</p>{/if}
            {#if t.acceptance?.length}
              <p class="tile-accept">✓ {t.acceptance.join(" · ")}</p>
            {/if}
          </div>
        {/each}
      </div>
    {:else}
      <div class="empty-state">No playbooks yet — create one below, then pick it when adding tasks or monitoring repos.</div>
    {/if}
    <div class="stack-form">
      <div class="inline-form" style="margin-top:0">
        <input type="text" bind:value={pbName} placeholder="Name (lowercase-with-dashes)" style="flex:1" disabled={!!pbEditing} />
        <select bind:value={pbRole} title="Role the task carries">
          <option value="">no role</option>
          {#each roleNames as rn (rn)}
            <option value={rn}>{rn}</option>
          {/each}
        </select>
        <select bind:value={pbPriority} title="Default priority">
          <option value="high">high</option>
          <option value="medium">medium</option>
          <option value="low">low</option>
        </select>
      </div>
      <div class="inline-form">
        <select bind:value={pbTool} title="Tool the agent runs with" style="flex:1">
          <option value="">any tool</option>
          {#each availableProviders as p (p)}
            <option value={p}>{p}</option>
          {/each}
        </select>
        <input type="text" list="pb-models" bind:value={pbModel} placeholder="Model (optional)" style="flex:1.4" />
        <datalist id="pb-models">
          {#each availableModels as m (m)}
            <option value={m}></option>
          {/each}
        </datalist>
        <input type="text" bind:value={pbMcp} placeholder="MCP servers, comma-separated (optional)" style="flex:1.4" title={mcpNames.length > 0 ? `Configured: ${mcpNames.join(", ")}` : "No MCP servers configured"} />
      </div>
      <textarea bind:value={pbDesc} rows="2" placeholder="Prompt prefix — what an agent should do, e.g. Fix the failing CI on the PR:"></textarea>
      <textarea bind:value={pbAccept} rows="2" placeholder="Acceptance criteria, one per line (optional)"></textarea>
      <div>
        <button class="btn btn-primary btn-sm" onclick={doSavePlaybook} disabled={pbBusy || !pbName.trim()}>
          {pbBusy ? "Saving…" : pbEditing ? "Update playbook" : "Save playbook"}
        </button>
        {#if pbEditing}
          <button class="btn btn-sm" style="margin-left:.4rem" onclick={cancelEditPlaybook}>Cancel</button>
        {/if}
        {#if pbError}<span class="form-err-inline" style="margin-left:.5rem">{pbError}</span>{/if}
      </div>
    </div>
  </section>

  <!-- Roles -->
  <section class="panel" id="h-roles">
    <div class="panel-head">
      <div>
        <h3>Roles</h3>
        <p class="panel-sub">
          Specializations a task can carry — set on the task, by a playbook, or by a board rule.
          Built-ins can be overridden; deleting an override restores the default.
          Longer prompts can also live in <code>~/.config/vibecockpit/roles/</code>.
        </p>
      </div>
    </div>
    <div class="tile-grid">
      {#each roleNames as name (name)}
        {@const r = status.roles[name]}
        <div class="tile">
          <div class="tile-head">
            <span class="tile-title">{name}</span>
            <span>
              {#if customRoles.includes(name)}<span class="chip chip-ok">custom</span>{/if}
              <button class="link-btn" title="Edit role" onclick={() => startEditRole(name)}>edit</button>
              {#if customRoles.includes(name)}
                <button class="link-btn" title="Remove override" onclick={() => doDeleteRole(name)}>delete</button>
              {/if}
            </span>
          </div>
          <span class="tile-meta">
            {r.tool || "any tool"}{r.model ? ` · ${r.model}` : ""}{r.readonly ? " · readonly" : ""}{r.maxIterations > 1 ? ` · ≤${r.maxIterations} iters` : ""}
          </span>
          {#if r.mcp?.length}
            <span class="tile-meta">mcp: {r.mcp.join(", ")}</span>
          {/if}
          {#if r.env?.length}
            <span class="tile-meta">env: {r.env.join(", ")}</span>
          {/if}
          {#if r.prompt}<p class="tile-desc">{r.prompt.slice(0, 140)}{r.prompt.length > 140 ? "…" : ""}</p>{/if}
        </div>
      {/each}
    </div>
    <div class="stack-form">
      <div class="inline-form" style="margin-top:0">
        <input type="text" bind:value={rlName} placeholder="Role name (lowercase-with-dashes)" style="flex:1" disabled={!!rlEditing} />
        <select bind:value={rlTool} title="Tool the agent runs with">
          <option value="">any tool</option>
          {#each availableProviders as p (p)}
            <option value={p}>{p}</option>
          {/each}
        </select>
        <input type="text" list="pb-models" bind:value={rlModel} placeholder="Model (optional)" />
        <label class="check" title="The role may look but not modify code">
          <input type="checkbox" bind:checked={rlReadonly} /> readonly
        </label>
        <label class="field" title="Ralph loop: retry until acceptance passes">
          iters
          <input type="number" bind:value={rlMaxIter} min="1" max="10" style="width:3.5rem" />
        </label>
      </div>
      <input type="text" bind:value={rlMcp} placeholder="MCP servers, comma-separated (optional)" title={mcpNames.length > 0 ? `Configured: ${mcpNames.join(", ")}` : "No MCP servers configured"} />
      <input type="text" bind:value={rlEnv} placeholder="Env passthrough, comma-separated (optional)" title="Variable names forwarded into runs with this role" />
      <textarea bind:value={rlPrompt} rows="3" placeholder="System prompt — who the agent is and how it should work"></textarea>
      <div>
        <button class="btn btn-primary btn-sm" onclick={doSaveRole} disabled={rlBusy || !rlName.trim()}>
          {rlBusy ? "Saving…" : rlEditing ? "Update role" : "Save role"}
        </button>
        {#if rlEditing}
          <button class="btn btn-sm" style="margin-left:.4rem" onclick={cancelEditRole}>Cancel</button>
        {/if}
        {#if rlError}<span class="form-err-inline" style="margin-left:.5rem">{rlError}</span>{/if}
      </div>
    </div>
  </section>

  <!-- MCP servers -->
  <section class="panel" id="h-mcp">
    <div class="panel-head">
      <div>
        <h3>MCP servers</h3>
        <p class="panel-sub">
          Named tool servers that roles, playbooks, tasks and jobs can inject by name.
          Set exactly one of command (local process) or URL (remote server).
        </p>
      </div>
    </div>
    {#if mcpNames.length > 0}
      <div class="tile-grid">
        {#each mcpNames as name (name)}
          {@const d = status.mcpServers[name]}
          <div class="tile">
            <div class="tile-head">
              <span class="tile-title">{name}</span>
              <span>
                <button class="link-btn" title="Edit server" onclick={() => startEditMCP(name)}>edit</button>
                <button class="link-btn" title="Remove server" onclick={() => doDeleteMCP(name)}>delete</button>
              </span>
            </div>
            <span class="tile-meta">{d.command ? "command" : "url"}</span>
            <p class="tile-desc"><code>{d.command ? `${d.command} ${(d.args || []).join(" ")}` : d.url}</code></p>
          </div>
        {/each}
      </div>
    {:else}
      <div class="empty-state">No MCP servers configured — add one below, then reference it by name in roles, playbooks or jobs.</div>
    {/if}
    <div class="stack-form">
      <div class="inline-form" style="margin-top:0">
        <input type="text" bind:value={mcName} placeholder="Name (e.g. github)" style="flex:1" disabled={!!mcEditing} />
        <input type="text" bind:value={mcCommand} placeholder="Command (e.g. npx)" style="flex:1" />
        <input type="text" bind:value={mcArgs} placeholder="Args (e.g. -y @modelcontextprotocol/server-github)" style="flex:1.6" />
        <input type="text" bind:value={mcUrl} placeholder="or URL (e.g. https://mcp.example.com/sse)" style="flex:1.4" />
        <button class="btn btn-primary btn-sm" onclick={doSaveMCP} disabled={mcBusy || !mcName.trim()}>
          {mcBusy ? "Saving…" : mcEditing ? "Update" : "Add server"}
        </button>
        {#if mcEditing}
          <button class="btn btn-sm" onclick={cancelEditMCP}>Cancel</button>
        {/if}
      </div>
      {#if mcError}<span class="form-err">{mcError}</span>{/if}
    </div>
  </section>
</div>

<style>
  .harness-page { max-width: 1040px; margin: 0 auto; padding: 0 1rem 2.5rem; display: flex; flex-direction: column; gap: 1.1rem; }
  .harness-actions { display: flex; justify-content: flex-end; margin-bottom: -.55rem; }

  .banner-error { background: var(--danger); color: #fff; padding: .5rem .8rem; border-radius: var(--radius-sm); font-size: .85rem; }

  /* --- the loop stepper --- */
  .loop-card { background: var(--surface); border: 1px solid var(--border); border-radius: var(--radius); box-shadow: var(--shadow); padding: .9rem 1.1rem; }
  .loop-track { display: flex; align-items: center; gap: .6rem; flex-wrap: wrap; }
  .loop-step { display: flex; align-items: center; gap: .5rem; }
  .loop-num { width: 1.35rem; height: 1.35rem; border-radius: 50%; background: var(--primary-glow); color: var(--primary); font-size: .72rem; font-weight: 700; display: inline-flex; align-items: center; justify-content: center; flex: none; }
  .loop-text { font-size: .8rem; font-weight: 600; color: var(--text); white-space: nowrap; }
  .loop-link { flex: 1; min-width: .8rem; height: 1px; background: var(--border); }

  /* --- trigger cards --- */
  .triggers { display: grid; grid-template-columns: repeat(auto-fit, minmax(240px, 1fr)); gap: .8rem; }
  .trigger-card { display: flex; gap: .7rem; background: var(--surface); border: 1px solid var(--border); border-radius: var(--radius); box-shadow: var(--shadow); padding: .85rem 1rem; }
  .trigger-icon { flex: none; width: 2rem; height: 2rem; border-radius: var(--radius-sm); background: var(--primary-glow); color: var(--primary); display: flex; align-items: center; justify-content: center; }
  .trigger-icon svg { width: 1.05rem; height: 1.05rem; }
  .trigger-body { display: flex; flex-direction: column; gap: .25rem; align-items: flex-start; }
  .trigger-title { font-size: .85rem; font-weight: 700; }
  .trigger-desc { font-size: .76rem; color: var(--text-secondary); line-height: 1.45; }
  .trigger-desc code { font-size: .7rem; background: var(--bg); padding: .05rem .3rem; border-radius: 3px; }

  .chip { font-size: .66rem; font-weight: 700; padding: .12rem .5rem; border-radius: 999px; background: var(--bg); border: 1px solid var(--border); color: var(--text-secondary); white-space: nowrap; }
  .chip-ok { background: var(--success-dim); border-color: transparent; color: var(--success); }
  .chip-off { background: var(--danger-dim); border-color: transparent; color: var(--danger); }

  /* --- panels --- */
  .panel { background: var(--surface); border: 1px solid var(--border); border-radius: var(--radius); box-shadow: var(--shadow); padding: 1rem 1.1rem; scroll-margin-top: .8rem; }
  .page-nav { display: flex; gap: .4rem; flex-wrap: wrap; }
  .page-nav a { font-size: .74rem; font-weight: 600; color: var(--text-secondary); text-decoration: none; background: var(--surface); border: 1px solid var(--border); border-radius: 999px; padding: .25rem .7rem; transition: color var(--transition), border-color var(--transition); }
  .page-nav a:hover { color: var(--primary); border-color: var(--primary); }
  .panel-head { display: flex; justify-content: space-between; align-items: flex-start; gap: 1rem; margin-bottom: .7rem; }
  .panel-head h3 { font-size: .95rem; font-weight: 700; margin: 0 0 .2rem; }
  .panel-sub { font-size: .78rem; color: var(--text-secondary); line-height: 1.5; margin: 0; }
  .panel-sub code { font-size: .7rem; background: var(--bg); padding: .05rem .3rem; border-radius: 3px; }
  .subhead { font-size: .8rem; font-weight: 600; margin: .9rem 0 .35rem; color: var(--text-secondary); }
  .empty-state { font-size: .82rem; color: var(--text-secondary); background: var(--bg); border: 1px dashed var(--border); border-radius: var(--radius-sm); padding: .9rem 1rem; text-align: center; }

  /* --- repo / webhook cards --- */
  .repo-cards { display: flex; flex-direction: column; gap: .55rem; }
  .repo-card { border: 1px solid var(--border); border-radius: var(--radius-sm); padding: .6rem .8rem; display: flex; flex-direction: column; gap: .3rem; transition: border-color var(--transition); }
  .repo-card:hover { border-color: var(--primary); }
  .repo-card-head { display: flex; align-items: center; gap: .5rem; }
  .repo-name { font-weight: 700; font-size: .88rem; }
  .repo-link { color: var(--primary); text-decoration: none; font-weight: 700; font-size: .88rem; }
  .repo-link:hover { text-decoration: underline; }
  .repo-remove, .repo-edit { margin-left: auto; }
  .repo-edit + .link-btn { margin-left: 0; }
  .repo-meta { display: flex; gap: .9rem; flex-wrap: wrap; }
  .repo-meta-item { font-size: .76rem; color: var(--text-secondary); }
  .repo-meta-item code, .repo-status code { font-size: .7rem; background: var(--bg); padding: .05rem .3rem; border-radius: 3px; }
  .repo-status { display: flex; align-items: center; gap: .4rem; font-size: .76rem; }
  .dot { width: .45rem; height: .45rem; border-radius: 50%; background: var(--border); flex: none; }
  .dot-ok { background: var(--success); }
  .dot-err { background: var(--danger); }
  .dot-warn { background: var(--warning, #f59e0b); }
  .status-ok { color: var(--success); }
  .status-err { color: var(--danger); overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
  .status-warn { color: var(--warning, #f59e0b); }
  .status-idle { color: var(--text-secondary); }

  /* --- forms --- */
  .inline-form { display: flex; gap: .5rem; align-items: center; margin-top: .75rem; flex-wrap: wrap; }
  .check { display: flex; align-items: center; gap: .3rem; font-size: .78rem; color: var(--text-secondary); white-space: nowrap; }
  .field { display: flex; align-items: center; gap: .35rem; font-size: .78rem; color: var(--text-secondary); }
  .form-err { color: var(--danger); font-size: .8rem; margin: .45rem 0 0; }
  .form-err-inline { color: var(--danger); font-size: .8rem; }
  .form-note { font-size: .78rem; color: var(--success); }
  .stack-form { display: flex; flex-direction: column; gap: .45rem; margin-top: .75rem; max-width: 34rem; }
  .stack-form textarea { width: 100%; font-size: .8rem; padding: .4rem .55rem; border: 1px solid var(--border); border-radius: var(--radius-sm); background: var(--bg); color: var(--text); resize: vertical; font-family: inherit; }

  /* --- stats --- */
  .stat-row { display: flex; gap: .7rem; flex-wrap: wrap; }
  .stat { background: var(--bg); border: 1px solid var(--border); border-radius: var(--radius-sm); padding: .55rem .85rem; min-width: 8rem; display: flex; flex-direction: column; gap: .1rem; }
  a.stat { color: inherit; text-decoration: none; }
  a.stat:hover { border-color: var(--accent); }
  .stat-value { font-size: 1.05rem; font-weight: 700; }
  .stat-label { font-size: .68rem; color: var(--text-secondary); text-transform: uppercase; letter-spacing: .4px; }

  /* --- tiles (roles, playbooks) --- */
  .tile-grid { display: grid; grid-template-columns: repeat(auto-fill, minmax(230px, 1fr)); gap: .6rem; }
  .tile { border: 1px solid var(--border); border-radius: var(--radius-sm); padding: .6rem .75rem; display: flex; flex-direction: column; gap: .15rem; transition: border-color var(--transition); }
  .tile:hover { border-color: var(--primary); }
  .tile-head { display: flex; align-items: center; justify-content: space-between; }
  .tile-title { font-weight: 700; font-size: .86rem; }
  .tile-meta { font-size: .68rem; color: var(--text-secondary); text-transform: uppercase; letter-spacing: .4px; }
  .tile-desc { font-size: .75rem; color: var(--text-secondary); margin: .3rem 0 0; line-height: 1.45; }
  .tile-accept { font-size: .73rem; color: var(--success); margin: .25rem 0 0; }

  /* --- deliveries --- */
  .deliveries { border: 1px solid var(--border); border-radius: var(--radius-sm); overflow: hidden; }
  .delivery { display: flex; gap: .5rem; align-items: baseline; font-size: .76rem; padding: .35rem .6rem; border-bottom: 1px solid var(--border); }
  .delivery:last-child { border-bottom: none; }
  .delivery-status { font-weight: 700; color: var(--danger); }
  .delivery-ok { color: var(--success); }
  .delivery-event { font-weight: 600; white-space: nowrap; }
  .delivery-detail { color: var(--text-secondary); overflow: hidden; text-overflow: ellipsis; white-space: nowrap; flex: 1; }
  .delivery-time { color: var(--text-secondary); white-space: nowrap; }
</style>
