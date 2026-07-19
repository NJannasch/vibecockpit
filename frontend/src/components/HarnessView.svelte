<script>
  /**
   * HarnessView — the automation control center: monitored GitHub
   * repos, dispatcher state, roles, playbooks and webhooks.
   * Everything the harness does is visible and editable here; changes
   * are persisted to config.yaml by the backend.
   */
  import { onMount, onDestroy } from "svelte";
  import {
    fetchHarnessStatus, fetchGitHubSync, syncGitHubNow, addGitHubRepo, removeGitHubRepo,
    fetchBoards, fetchWebhookConfigs, fetchWebhookDeliveries,
    updateDispatcher, addWebhookConfig, removeWebhookConfig, saveTemplate, deleteTemplate,
  } from "../lib/api.js";
  import { relativeTime } from "../lib/utils.js";

  let status = $state(null);
  let repos = $state([]);
  let boards = $state([]);
  let webhookConfigs = $state([]);
  let deliveries = $state([]);
  let error = $state("");
  let poll;

  // dispatcher form (initialized once from the first status load)
  let dispMax = $state(null);
  let dispCap = $state(null);
  let dispBusy = $state(false);
  let dispMsg = $state("");

  // add-repo form
  let newRepo = $state("");
  let newBoard = $state("");
  let newLabel = $state("");
  let newInterval = $state(15);
  let newAutoDispatch = $state(true);
  let addBusy = $state(false);
  let addError = $state("");

  // add-webhook form
  let whName = $state("github");
  let whBoard = $state("");
  let whSecret = $state("VIBECOCKPIT_WEBHOOK_SECRET");
  let whBusy = $state(false);
  let whError = $state("");

  // add-playbook form
  let pbName = $state("");
  let pbRole = $state("");
  let pbPriority = $state("medium");
  let pbDesc = $state("");
  let pbAccept = $state("");
  let pbBusy = $state(false);
  let pbError = $state("");

  async function load() {
    try {
      [status, repos, boards, webhookConfigs, deliveries] = await Promise.all([
        fetchHarnessStatus(),
        fetchGitHubSync(),
        fetchBoards(),
        fetchWebhookConfigs(),
        fetchWebhookDeliveries(),
      ]);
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
    poll = setInterval(load, 10000);
  });
  onDestroy(() => clearInterval(poll));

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

  async function doAddRepo() {
    addError = "";
    if (!newRepo.trim() || !newBoard) return;
    addBusy = true;
    try {
      await addGitHubRepo({
        repo: newRepo.trim(),
        board: newBoard,
        label: newLabel.trim(),
        intervalMinutes: parseInt(newInterval) || 15,
        autoDispatch: newAutoDispatch,
      });
      newRepo = ""; newLabel = "";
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

  async function doSavePlaybook() {
    pbError = "";
    const name = pbName.trim().toLowerCase();
    if (!name) return;
    pbBusy = true;
    try {
      await saveTemplate(name, {
        role: pbRole || undefined,
        priority: pbPriority,
        description: pbDesc.trim(),
        acceptance: pbAccept.split("\n").map((l) => l.trim()).filter(Boolean),
      });
      pbName = ""; pbDesc = ""; pbAccept = "";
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

  const roleNames = $derived(status ? Object.keys(status.roles || {}).sort() : []);
  const templateNames = $derived(status ? Object.keys(status.templates || {}).sort() : []);
</script>

<div class="harness-page">
  {#if error}
    <div class="harness-error">{error} <button class="link-btn" onclick={() => { error = ""; }}>dismiss</button></div>
  {/if}

  <!-- How it works -->
  <section class="harness-section">
    <div class="flow-strip" title="The automation loop">
      <span class="flow-step">GitHub issue / PR</span>
      <span class="flow-arrow">→</span>
      <span class="flow-step">sync poll or webhook</span>
      <span class="flow-arrow">→</span>
      <span class="flow-step">task on a board</span>
      <span class="flow-arrow">→</span>
      <span class="flow-step">dispatcher claims it</span>
      <span class="flow-arrow">→</span>
      <span class="flow-step">agent runs in a worktree</span>
      <span class="flow-arrow">→</span>
      <span class="flow-step">you review &amp; merge</span>
    </div>
  </section>

  <!-- Dispatcher -->
  <section class="harness-section">
    <h3>Dispatcher</h3>
    <p class="harness-hint">
      The dispatcher picks up claimed tasks and launches agents for them, limited by how many
      may run at once and how much they may cost per month. Set concurrency to 0 to pause it.
    </p>
    {#if status}
      <div class="harness-cards">
        <div class="harness-card">
          <span class="harness-card-value">{status.dispatcher.enabled ? "on" : "off"}</span>
          <span class="harness-card-label">auto-dispatch</span>
        </div>
        <div class="harness-card">
          <span class="harness-card-value">{status.dispatcher.activeRuns} / {status.dispatcher.maxConcurrent || "—"}</span>
          <span class="harness-card-label">agents running</span>
        </div>
        <div class="harness-card">
          <span class="harness-card-value">${status.dispatcher.monthlySpend.toFixed(2)}</span>
          <span class="harness-card-label">spent this month{status.dispatcher.costCap > 0 ? ` of $${status.dispatcher.costCap.toFixed(0)} cap` : ""}</span>
        </div>
      </div>
      <div class="harness-addform">
        <label class="harness-field">agents at once
          <input type="number" bind:value={dispMax} min="0" max="16" style="width:4.5rem" />
        </label>
        <label class="harness-field">monthly cost cap ($)
          <input type="number" bind:value={dispCap} min="0" step="1" style="width:5.5rem" />
        </label>
        <button class="btn btn-primary btn-sm" onclick={doSaveDispatcher} disabled={dispBusy}>
          {dispBusy ? "Saving…" : "Save limits"}
        </button>
        {#if dispMsg}<span class="harness-muted" class:harness-err={dispMsg !== "saved"}>{dispMsg}</span>{/if}
      </div>
      {#if !status.dispatcher.enabled}
        <p class="harness-hint">Auto-dispatch is off — claimed tasks wait for a manual run. Set "agents at once" above 0 to enable it.</p>
      {/if}
    {/if}
  </section>

  <!-- Monitored repos -->
  <section class="harness-section">
    <div class="harness-section-head">
      <h3>Monitored repos</h3>
      <button class="btn btn-sm" onclick={doSyncNow} disabled={repos.length === 0}>Sync now</button>
    </div>
    <p class="harness-hint">
      Each repo below is polled for new issues and PRs, which become tasks on its board.
    </p>
    {#if repos.length === 0}
      <p class="harness-hint">No repos monitored yet. Add one below — its issues and PRs will appear as board tasks.</p>
    {:else}
      <div class="repo-cards">
        {#each repos as r (r.repo)}
          <div class="repo-card">
            <div class="repo-card-head">
              <a class="repo-link" href="https://github.com/{r.repo}" target="_blank" rel="noopener">{r.repo}</a>
              {#if r.autoDispatch}<span class="harness-tag" title="New items are claimed immediately">auto-claim</span>{/if}
              <button class="link-btn repo-remove" title="Stop monitoring" onclick={() => doRemoveRepo(r.repo)}>remove</button>
            </div>
            <div class="repo-card-line">
              polls every {r.intervalMinutes || 15}m
              {#if r.label} · only label <code>{r.label}</code>{/if}
              · → board <code>{r.board}</code>
            </div>
            <div class="repo-card-line">
              {#if r.lastError}
                <span class="harness-err" title={r.lastError}>last sync failed: {r.lastError}</span>
              {:else if r.lastRun}
                <span class="harness-muted">last sync {relativeTime(r.lastRun)}{r.lastCreated > 0 ? ` · ${r.lastCreated} new task${r.lastCreated === 1 ? "" : "s"}` : ""}</span>
              {:else}
                <span class="harness-muted">not synced yet</span>
              {/if}
            </div>
          </div>
        {/each}
      </div>
    {/if}

    <div class="harness-addform">
      <input type="text" bind:value={newRepo} placeholder="Repository (owner/name)" style="flex:1.4" />
      <select bind:value={newBoard} style="flex:1" title="Board the tasks land on">
        {#each boards as b (b.name)}
          <option value={b.name}>{b.name}</option>
        {/each}
      </select>
      <input type="text" bind:value={newLabel} placeholder="Only this label (optional)" style="flex:1" />
      <input type="number" bind:value={newInterval} min="1" max="1440" title="Poll every N minutes" style="width:5rem" />
      <label class="harness-check" title="New issues/PRs are claimed immediately instead of waiting in the backlog">
        <input type="checkbox" bind:checked={newAutoDispatch} /> auto-claim
      </label>
      <button class="btn btn-primary btn-sm" onclick={doAddRepo} disabled={addBusy || !newRepo.trim() || boards.length === 0}>
        {addBusy ? "Adding…" : "Monitor"}
      </button>
    </div>
    {#if addError}<p class="harness-err" style="margin-top:.4rem">{addError}</p>{/if}
    {#if boards.length === 0}<p class="harness-hint">Create a board first (Planner) — repos sync onto boards.</p>{/if}
  </section>

  <!-- Webhooks -->
  <section class="harness-section">
    <h3>Webhooks</h3>
    <p class="harness-hint">
      Polling works on its own; webhooks make it instant and enable <code>@vibecockpit</code> mentions
      and CI-failure fixers. Register the shown URL in your GitHub repo under Settings → Webhooks.
      The secret value itself must be set as an environment variable — the UI only stores its name.
    </p>
    {#if webhookConfigs.length > 0}
      <div class="repo-cards">
        {#each webhookConfigs as wc (wc.name)}
          <div class="repo-card">
            <div class="repo-card-head">
              <span class="repo-name">{wc.name}</span>
              <span class="harness-muted">({wc.source})</span>
              <button class="link-btn repo-remove" title="Remove webhook" onclick={() => doRemoveWebhook(wc.name)}>remove</button>
            </div>
            <div class="repo-card-line"><code>{location.origin}{wc.path}</code> → board <code>{wc.board}</code></div>
            <div class="repo-card-line">
              {#if wc.secretEnv}
                {#if wc.secretSet}
                  <span class="secret-ok">secret <code>{wc.secretEnv}</code> is set</span>
                {:else}
                  <span class="secret-state">secret env var <code>{wc.secretEnv}</code> is not set — signature checks will fail</span>
                {/if}
              {:else}
                <span class="harness-muted">no secret configured — deliveries are not verified</span>
              {/if}
            </div>
          </div>
        {/each}
      </div>
    {/if}
    <div class="harness-addform">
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
    {#if whError}<p class="harness-err" style="margin-top:.4rem">{whError}</p>{/if}

    {#if deliveries.length > 0}
      <h4 class="harness-subhead">Recent deliveries</h4>
      <div class="harness-deliveries">
        {#each deliveries.slice(0, 10) as d (d.at + d.event)}
          <div class="harness-delivery">
            <span class="delivery-status" class:delivery-ok={d.status === 200}>{d.status}</span>
            <span class="delivery-event">{d.event}</span>
            <span class="delivery-detail" title={d.detail}>{d.detail}</span>
            <span class="harness-muted">{relativeTime(d.at)}</span>
          </div>
        {/each}
      </div>
    {/if}
  </section>

  <!-- Roles -->
  <section class="harness-section">
    <h3>Roles</h3>
    <p class="harness-hint">
      Specializations a task can carry — set on the task, by a playbook, or by a board rule.
      Customize via <code>roles:</code> in <code>config.yaml</code> or the prompt files in <code>~/.config/vibecockpit/roles/</code>.
    </p>
    <div class="harness-cards">
      {#each roleNames as name (name)}
        {@const r = status.roles[name]}
        <div class="harness-card harness-card-wide">
          <span class="harness-card-value">{name}</span>
          <span class="harness-card-label">
            {r.tool || "any tool"}{r.model ? ` · ${r.model}` : ""}{r.readonly ? " · readonly" : ""}{r.maxIterations > 1 ? ` · ≤${r.maxIterations} iters` : ""}
          </span>
          {#if r.prompt}<p class="harness-prompt">{r.prompt.slice(0, 140)}{r.prompt.length > 140 ? "…" : ""}</p>{/if}
        </div>
      {/each}
    </div>
  </section>

  <!-- Playbooks -->
  <section class="harness-section">
    <h3>Playbooks</h3>
    <p class="harness-hint">
      Playbooks pre-fill new tasks (role, prompt, acceptance criteria) — pick them in the Planner's Add Task dialog.
      {#if status?.mcpServers?.length}
        MCP servers available for injection: {status.mcpServers.join(", ")} (reference by name in <code>config.yaml</code>).
      {/if}
    </p>
    {#if templateNames.length > 0}
      <div class="harness-cards">
        {#each templateNames as name (name)}
          {@const t = status.templates[name]}
          <div class="harness-card harness-card-wide">
            <div class="repo-card-head">
              <span class="harness-card-value">{name}</span>
              <button class="link-btn repo-remove" title="Delete playbook" onclick={() => doDeletePlaybook(name)}>delete</button>
            </div>
            <span class="harness-card-label">
              {t.role || "no role"}{t.priority ? ` · ${t.priority}` : ""}{t.tool ? ` · ${t.tool}` : ""}
            </span>
            {#if t.description}<p class="harness-prompt">{t.description.slice(0, 140)}{t.description.length > 140 ? "…" : ""}</p>{/if}
            {#if t.acceptance?.length}
              <p class="harness-prompt">✓ {t.acceptance.join(" · ")}</p>
            {/if}
          </div>
        {/each}
      </div>
    {/if}
    <div class="playbook-form">
      <div class="harness-addform" style="margin-top:0">
        <input type="text" bind:value={pbName} placeholder="Name (lowercase-with-dashes)" style="flex:1" />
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
      <textarea bind:value={pbDesc} rows="2" placeholder="Prompt prefix — what an agent should do, e.g. Fix the failing CI on the PR:"></textarea>
      <textarea bind:value={pbAccept} rows="2" placeholder="Acceptance criteria, one per line (optional)"></textarea>
      <div>
        <button class="btn btn-primary btn-sm" onclick={doSavePlaybook} disabled={pbBusy || !pbName.trim()}>
          {pbBusy ? "Saving…" : "Save playbook"}
        </button>
        {#if pbError}<span class="harness-err" style="margin-left:.5rem">{pbError}</span>{/if}
      </div>
    </div>
  </section>
</div>

<style>
  .harness-page { max-width: 1000px; margin: 0 auto; padding: 0 1rem 2rem; }
  .harness-section { margin-bottom: 1.8rem; }
  .harness-section h3 { font-size: .95rem; font-weight: 700; margin-bottom: .6rem; }
  .harness-section-head { display: flex; justify-content: space-between; align-items: center; margin-bottom: .6rem; }
  .harness-section-head h3 { margin: 0; }
  .harness-subhead { font-size: .82rem; font-weight: 600; margin: .8rem 0 .3rem; color: var(--text-secondary); }
  .harness-hint { font-size: .8rem; color: var(--text-muted); line-height: 1.5; }
  .harness-hint code, .repo-card-line code { font-size: .72rem; background: var(--surface); padding: .1rem .3rem; border-radius: 3px; }
  .harness-error { background: var(--danger); color: #fff; padding: .5rem .8rem; border-radius: var(--radius-sm); margin-bottom: 1rem; font-size: .85rem; }
  .harness-err { color: var(--danger); font-size: .8rem; }
  .harness-muted { color: var(--text-muted); font-size: .8rem; }

  .flow-strip { display: flex; align-items: center; gap: .45rem; flex-wrap: wrap; background: var(--surface); border: 1px solid var(--border); border-radius: var(--radius-sm); padding: .55rem .8rem; }
  .flow-step { font-size: .76rem; font-weight: 600; color: var(--text-secondary); white-space: nowrap; }
  .flow-arrow { color: var(--text-muted); font-size: .8rem; }

  .harness-cards { display: flex; gap: .7rem; flex-wrap: wrap; }
  .harness-card { background: var(--surface); border: 1px solid var(--border); border-radius: var(--radius-sm); padding: .7rem .9rem; min-width: 8rem; display: flex; flex-direction: column; gap: .15rem; }
  .harness-card-wide { min-width: 15rem; max-width: 22rem; }
  .harness-card-value { font-size: 1rem; font-weight: 700; }
  .harness-card-label { font-size: .7rem; color: var(--text-muted); text-transform: uppercase; letter-spacing: .4px; }
  .harness-prompt { font-size: .75rem; color: var(--text-secondary); margin-top: .35rem; line-height: 1.4; }

  .repo-cards { display: flex; flex-direction: column; gap: .5rem; margin-top: .5rem; }
  .repo-card { background: var(--surface); border: 1px solid var(--border); border-radius: var(--radius-sm); padding: .55rem .8rem; display: flex; flex-direction: column; gap: .2rem; }
  .repo-card-head { display: flex; align-items: center; gap: .5rem; }
  .repo-name { font-weight: 700; font-size: .88rem; }
  .repo-link { color: var(--primary); text-decoration: none; font-weight: 700; font-size: .88rem; }
  .repo-link:hover { text-decoration: underline; }
  .repo-remove { margin-left: auto; }
  .repo-card-line { font-size: .78rem; color: var(--text-secondary); }

  .harness-tag { font-size: .62rem; font-weight: 700; color: var(--success, #22c55e); border: 1px solid var(--success, #22c55e); border-radius: 3px; padding: 0 .3rem; vertical-align: middle; }
  .harness-check { display: flex; align-items: center; gap: .3rem; font-size: .78rem; color: var(--text-secondary); white-space: nowrap; }
  .harness-addform { display: flex; gap: .5rem; align-items: center; margin-top: .7rem; flex-wrap: wrap; }
  .harness-field { display: flex; align-items: center; gap: .35rem; font-size: .78rem; color: var(--text-secondary); }
  .secret-state { font-size: .78rem; color: var(--warning, #f59e0b); }
  .secret-ok { font-size: .78rem; color: var(--success, #22c55e); }

  .playbook-form { display: flex; flex-direction: column; gap: .45rem; margin-top: .7rem; max-width: 34rem; }
  .playbook-form textarea { width: 100%; font-size: .8rem; padding: .4rem .55rem; border: 1px solid var(--border); border-radius: var(--radius-sm); background: var(--surface); color: var(--text); resize: vertical; }

  .harness-deliveries { border: 1px solid var(--border); border-radius: var(--radius-sm); background: var(--surface); }
  .harness-delivery { display: flex; gap: .5rem; align-items: baseline; font-size: .76rem; padding: .3rem .6rem; border-bottom: 1px solid var(--border); }
  .harness-delivery:last-child { border-bottom: none; }
  .delivery-status { font-weight: 700; color: var(--danger); }
  .delivery-ok { color: var(--success, #22c55e); }
  .delivery-event { font-weight: 600; white-space: nowrap; }
  .delivery-detail { color: var(--text-secondary); overflow: hidden; text-overflow: ellipsis; white-space: nowrap; flex: 1; }
</style>
