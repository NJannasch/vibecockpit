<script>
  /**
   * HarnessView — the automation control center: monitored GitHub
   * repos, dispatcher state, roles, playbooks and webhooks.
   * Everything the harness does is visible and controllable here.
   */
  import { onMount, onDestroy } from "svelte";
  import {
    fetchHarnessStatus, fetchGitHubSync, syncGitHubNow, addGitHubRepo, removeGitHubRepo,
    fetchBoards, fetchWebhookConfigs, fetchWebhookDeliveries,
  } from "../lib/api.js";
  import { relativeTime } from "../lib/utils.js";

  let status = $state(null);
  let repos = $state([]);
  let boards = $state([]);
  let webhookConfigs = $state([]);
  let deliveries = $state([]);
  let error = $state("");
  let poll;

  // add-repo form
  let newRepo = $state("");
  let newBoard = $state("");
  let newLabel = $state("");
  let newInterval = $state(15);
  let newAutoDispatch = $state(true);
  let addBusy = $state(false);
  let addError = $state("");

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
    } catch (e) {
      error = e.message || "Failed to load harness state";
    }
  }

  onMount(() => {
    load();
    poll = setInterval(load, 10000);
  });
  onDestroy(() => clearInterval(poll));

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

  const roleNames = $derived(status ? Object.keys(status.roles || {}).sort() : []);
  const templateNames = $derived(status ? Object.keys(status.templates || {}).sort() : []);
</script>

<div class="harness-page">
  {#if error}
    <div class="harness-error">{error} <button class="link-btn" onclick={() => { error = ""; }}>dismiss</button></div>
  {/if}

  <!-- Dispatcher -->
  <section class="harness-section">
    <h3>Dispatcher</h3>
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
      {#if !status.dispatcher.enabled}
        <p class="harness-hint">
          Auto-dispatch is off — claimed tasks wait for a manual run. Enable it in <code>config.yaml</code>:
          <code>harness: &#123;max_concurrent: 2, cost_cap: 25&#125;</code>
        </p>
      {/if}
    {/if}
  </section>

  <!-- Monitored repos -->
  <section class="harness-section">
    <div class="harness-section-head">
      <h3>Monitored repos</h3>
      <button class="btn btn-sm" onclick={doSyncNow} disabled={repos.length === 0}>Sync now</button>
    </div>
    {#if repos.length === 0}
      <p class="harness-hint">No repos monitored yet. Add one below — its issues and PRs will appear as board tasks.</p>
    {:else}
      <div class="harness-table">
        <div class="harness-row harness-row-head">
          <span>Repo</span><span>Board</span><span>Filter</span><span>Interval</span><span>Last sync</span><span></span>
        </div>
        {#each repos as r (r.repo)}
          <div class="harness-row">
            <span class="harness-repo">
              <a href="https://github.com/{r.repo}" target="_blank" rel="noopener">{r.repo}</a>
              {#if r.autoDispatch}<span class="harness-tag" title="New items are claimed immediately">auto</span>{/if}
            </span>
            <span><code>{r.board}</code></span>
            <span class="harness-muted">{r.label || "—"}</span>
            <span class="harness-muted">{r.intervalMinutes || 15}m</span>
            <span class="harness-muted">
              {#if r.lastError}
                <span class="harness-err" title={r.lastError}>failed</span>
              {:else if r.lastRun}
                {relativeTime(r.lastRun)}{r.lastCreated > 0 ? ` · +${r.lastCreated}` : ""}
              {:else}
                never
              {/if}
            </span>
            <span class="harness-row-actions">
              <button class="link-btn" title="Stop monitoring" onclick={() => doRemoveRepo(r.repo)}>remove</button>
            </span>
          </div>
        {/each}
      </div>
    {/if}

    <div class="harness-addform">
      <input type="text" bind:value={newRepo} placeholder="owner/repo" style="flex:1.4" />
      <select bind:value={newBoard} style="flex:1">
        {#each boards as b (b.name)}
          <option value={b.name}>{b.name}</option>
        {/each}
      </select>
      <input type="text" bind:value={newLabel} placeholder="label (opt.)" style="flex:1" />
      <input type="number" bind:value={newInterval} min="1" max="1440" title="poll interval (minutes)" style="width:5rem" />
      <label class="harness-check" title="New issues/PRs land in claimed">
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
    {#if webhookConfigs.length === 0}
      <p class="harness-hint">
        No inbound webhooks. Polling works without them; webhooks make it instant and enable
        <code>@vibecockpit</code> mentions and CI-failure fixers. Add to <code>config.yaml</code>:
      </p>
      <pre class="harness-snippet">{`webhooks:
  - name: github
    source: github
    secret_env: VIBECOCKPIT_WEBHOOK_SECRET
    board: my-board`}</pre>
    {:else}
      <div class="harness-table">
        <div class="harness-row harness-row-head">
          <span>Endpoint</span><span>Board</span><span>Secret</span><span></span><span></span><span></span>
        </div>
        {#each webhookConfigs as wc (wc.name)}
          <div class="harness-row">
            <span class="harness-repo">{wc.name} <span class="harness-muted">({wc.source})</span>
              <div class="harness-muted" style="font-size:.72rem"><code>{location.origin}{wc.path}</code></div>
            </span>
            <span><code>{wc.board}</code></span>
            <span class:secret-ok={wc.secretSet} class="secret-state">
              {wc.secretEnv ? (wc.secretSet ? "set" : wc.secretEnv + " missing") : "none"}
            </span>
            <span></span><span></span><span></span>
          </div>
        {/each}
      </div>
    {/if}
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
    {#if templateNames.length === 0}
      <p class="harness-hint">
        Playbooks pre-fill new tasks (role, prompt, acceptance criteria) — pick them in the Planner's Add Task dialog.
        Define them via <code>templates:</code> in <code>config.yaml</code>.
      </p>
    {:else}
      <div class="harness-cards">
        {#each templateNames as name (name)}
          {@const t = status.templates[name]}
          <div class="harness-card harness-card-wide">
            <span class="harness-card-value">{name}</span>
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
  .harness-hint code { font-size: .72rem; background: var(--surface); padding: .1rem .3rem; border-radius: 3px; }
  .harness-error { background: var(--danger); color: #fff; padding: .5rem .8rem; border-radius: var(--radius-sm); margin-bottom: 1rem; font-size: .85rem; }
  .harness-err { color: var(--danger); font-size: .8rem; }
  .harness-muted { color: var(--text-muted); font-size: .8rem; }
  .harness-snippet { font-size: .72rem; background: var(--surface); border: 1px solid var(--border); border-radius: var(--radius-sm); padding: .5rem .7rem; overflow-x: auto; white-space: pre; }

  .harness-cards { display: flex; gap: .7rem; flex-wrap: wrap; }
  .harness-card { background: var(--surface); border: 1px solid var(--border); border-radius: var(--radius-sm); padding: .7rem .9rem; min-width: 8rem; display: flex; flex-direction: column; gap: .15rem; }
  .harness-card-wide { min-width: 15rem; max-width: 22rem; }
  .harness-card-value { font-size: 1rem; font-weight: 700; }
  .harness-card-label { font-size: .7rem; color: var(--text-muted); text-transform: uppercase; letter-spacing: .4px; }
  .harness-prompt { font-size: .75rem; color: var(--text-secondary); margin-top: .35rem; line-height: 1.4; }

  .harness-table { border: 1px solid var(--border); border-radius: var(--radius-sm); overflow: hidden; }
  .harness-row { display: grid; grid-template-columns: 1.6fr 1fr .8fr .6fr 1fr .6fr; gap: .5rem; align-items: center; padding: .45rem .7rem; font-size: .82rem; border-bottom: 1px solid var(--border); background: var(--surface); }
  .harness-row:last-child { border-bottom: none; }
  .harness-row-head { font-size: .7rem; font-weight: 700; text-transform: uppercase; letter-spacing: .4px; color: var(--text-muted); background: var(--bg); }
  .harness-repo a { color: var(--primary); text-decoration: none; font-weight: 600; }
  .harness-repo a:hover { text-decoration: underline; }
  .harness-tag { font-size: .62rem; font-weight: 700; color: var(--success, #22c55e); border: 1px solid var(--success, #22c55e); border-radius: 3px; padding: 0 .3rem; margin-left: .35rem; vertical-align: middle; }
  .harness-row-actions { text-align: right; }
  .harness-check { display: flex; align-items: center; gap: .3rem; font-size: .78rem; color: var(--text-secondary); white-space: nowrap; }
  .harness-addform { display: flex; gap: .5rem; align-items: center; margin-top: .7rem; }
  .secret-state { font-size: .78rem; color: var(--warning, #f59e0b); }
  .secret-ok { color: var(--success, #22c55e); }

  .harness-deliveries { border: 1px solid var(--border); border-radius: var(--radius-sm); background: var(--surface); }
  .harness-delivery { display: flex; gap: .5rem; align-items: baseline; font-size: .76rem; padding: .3rem .6rem; border-bottom: 1px solid var(--border); }
  .harness-delivery:last-child { border-bottom: none; }
  .delivery-status { font-weight: 700; color: var(--danger); }
  .delivery-ok { color: var(--success, #22c55e); }
  .delivery-event { font-weight: 600; white-space: nowrap; }
  .delivery-detail { color: var(--text-secondary); overflow: hidden; text-overflow: ellipsis; white-space: nowrap; flex: 1; }
</style>
