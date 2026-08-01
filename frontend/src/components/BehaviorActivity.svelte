<script>
  import { requestJSON } from "../lib/api.js";
  let { providers = [], ontrace, onfacet, onfinding, initialQuery = "", initialProvider = "", initialCategory = "", initialRange = "30d" } = $props();

  let query = $state("");
  let provider = $state("");
  let category = $state("");
  let bucket = $state("day");
  let range = $state("30d");

  $effect(() => {
    query = initialQuery || "";
    provider = initialProvider || "";
    category = initialCategory || "";
    range = initialRange || "30d";
  });
  let loading = $state(true);
  let error = $state("");
  let activity = $state({ buckets: [], paths: [], domains: [], matched: 0 });
  let selectedBucket = $state(null);
  let selectedFacet = $state(null);
  let facetFindings = $state([]);
  let facetLoading = $state(false);
  let facetError = $state("");

  function sinceFor(value) {
    const now = Date.now();
    const durations = { "24h": 24 * 3600e3, "7d": 7 * 24 * 3600e3, "30d": 30 * 24 * 3600e3 };
    return durations[value] ? new Date(now - durations[value]).toISOString() : "";
  }

  async function loadActivity(next) {
    const params = new URLSearchParams();
    if (next.query) params.set("q", next.query);
    if (next.provider) params.set("provider", next.provider);
    if (next.category) params.set("category", next.category);
    params.set("bucket", next.bucket);
    const since = sinceFor(next.range);
    if (since) params.set("since", since);
    try {
      activity = await requestJSON("/api/behavior/activity?" + params.toString(), {}, "Activity data is unavailable");
      error = "";
    } catch (err) {
      error = err?.message || "Activity data is unavailable";
    } finally {
      loading = false;
    }
  }

  function buildHeatmap(value) {
    const times = [...new Set((value.buckets || []).map((item) => item.start))].sort();
    const visibleTimes = times.slice(Math.max(0, times.length - (bucket === "hour" ? 48 : 60)));
    const categories = [...new Set((value.buckets || []).map((item) => item.category))].sort();
    const cells = new Map((value.buckets || []).map((item) => [item.category + "\u0000" + item.start, item]));
    let maximum = 1;
    for (const item of value.buckets || []) maximum = Math.max(maximum, item.count);
    return { times: visibleTimes, categories, cells, maximum };
  }

  function cellBackground(item, maximum) {
    if (!item) return "transparent";
    const colors = {
      read: "52,120,168",
      write: "38,143,104",
      command: "120,103,168",
      network: "185,121,45",
      delegation: "92,112,128",
      mcp: "42,143,150",
      other: "105,112,120",
    };
    const rgb = colors[item.category] || colors.other;
    const alpha = 0.16 + Math.sqrt(item.count / maximum) * 0.78;
    return "rgba(" + rgb + "," + alpha.toFixed(2) + ")";
  }

  function formatBucket(value) {
    const date = new Date(value);
    if (bucket === "hour") return date.toLocaleString([], { month: "short", day: "numeric", hour: "2-digit" });
    return date.toLocaleDateString([], { month: "short", day: "numeric" });
  }

  function uniqueProviders(items) {
    return [...new Set(items.map((item) => item.provider))].sort();
  }

  function chooseFacet(value, kind) {
    query = value;
    selectedBucket = null;
    void loadFacet(value, kind);
  }

  async function loadFacet(value, kind) {
    selectedFacet = { value, kind };
    facetFindings = [];
    facetError = "";
    facetLoading = true;
    try {
      const params = new URLSearchParams({ kind, value });
      if (provider) params.set("provider", provider);
      const result = await requestJSON("/api/behavior/facet?" + params.toString(), {}, "Related behavior evidence is unavailable");
      facetFindings = result.findings || [];
    } catch (err) {
      facetError = err?.message || "Related behavior evidence is unavailable";
    } finally {
      facetLoading = false;
    }
  }

  function chooseBucket(item) {
    selectedBucket = item || null;
  }

  let heatmap = $derived(buildHeatmap(activity));
  let providerNames = $derived(uniqueProviders(providers));

  $effect(() => {
    const next = { query, provider, category, bucket, range };
    const timer = setTimeout(() => loadActivity(next), 220);
    return () => clearTimeout(timer);
  });
</script>

<div class="activity-shell">
  <div class="activity-filters">
    <label class="activity-search">
      <span>Search</span>
      <input bind:value={query} placeholder="Tool, path, or domain" />
    </label>
    <label>
      <span>Provider</span>
      <select bind:value={provider}>
        <option value="">All</option>
        {#each providerNames as name (name)}<option value={name}>{name}</option>{/each}
      </select>
    </label>
    <label>
      <span>Category</span>
      <select bind:value={category}>
        <option value="">All</option>
        <option value="read">Read</option>
        <option value="write">Write</option>
        <option value="command">Command</option>
        <option value="network">Network</option>
        <option value="delegation">Delegation</option>
        <option value="mcp">MCP</option>
        <option value="other">Other</option>
      </select>
    </label>
    <label>
      <span>Range</span>
      <select bind:value={range}>
        <option value="24h">24 hours</option>
        <option value="7d">7 days</option>
        <option value="30d">30 days</option>
        <option value="all">All time</option>
      </select>
    </label>
    <label>
      <span>Bucket</span>
      <select bind:value={bucket}>
        <option value="hour">Hour</option>
        <option value="day">Day</option>
        <option value="week">Week</option>
      </select>
    </label>
  </div>

  {#if error}<div class="activity-error">{error}</div>{/if}

  <div class="activity-heading">
    <div><strong>Tool activity</strong><span>{activity.matched || 0} matching calls</span></div>
    {#if query}<button onclick={() => (query = "")}>Clear search</button>{/if}
  </div>

  {#if loading}
    <div class="activity-empty">Loading activity...</div>
  {:else if heatmap.times.length && heatmap.categories.length}
    <div class="heatmap-scroll">
      <div class="heatmap" style:grid-template-columns={"88px repeat(" + heatmap.times.length + ", minmax(18px, 1fr))"}>
        <div></div>
        {#each heatmap.times as time, index (time)}
          <div class="time-label" title={formatBucket(time)} class:show-label={index === 0 || index === heatmap.times.length - 1 || index % Math.ceil(heatmap.times.length / 6) === 0}>
            {formatBucket(time)}
          </div>
        {/each}
        {#each heatmap.categories as row (row)}
          <div class="category-label">{row}</div>
          {#each heatmap.times as time (time)}
            {@const item = heatmap.cells.get(row + "\u0000" + time)}
            <button
              class="heat-cell"
              style:background={cellBackground(item, heatmap.maximum)}
              title={item ? formatBucket(time) + " · " + row + " · " + item.count + " calls" + (item.errors ? " · " + item.errors + " errors" : "") : formatBucket(time) + " · " + row + " · no calls"}
              onclick={() => chooseBucket(item)}
              disabled={!item}
            ></button>
          {/each}
        {/each}
      </div>
    </div>
  {:else}
    <div class="activity-empty">No tool activity matches these filters.</div>
  {/if}

  {#if selectedBucket}
    <section class="bucket-traces">
      <div class="resource-head"><strong>{formatBucket(selectedBucket.start)} · {selectedBucket.category}</strong><span>{selectedBucket.sessions?.length || 0} sessions</span></div>
      {#if selectedBucket.sessions?.length}
        <div class="facet-list">
          {#each selectedBucket.sessions as session (session.provider + ":" + session.sessionId)}
            <button onclick={() => ontrace?.(session)} title="Open matching trace">
              <span>{session.provider}</span><strong>{session.sessionId}</strong>
            </button>
          {/each}
        </div>
      {:else}
        <div class="facet-empty">No trace session references are available for this bucket.</div>
      {/if}
    </section>
  {/if}

  <div class="resource-columns">
    <section>
      <div class="resource-head"><strong>Filesystem paths</strong><span>{activity.paths?.length || 0}</span></div>
      {#if activity.paths?.length}
        <div class="facet-list">
          {#each activity.paths.slice(0, 30) as item (item.value)}
            <button onclick={() => chooseFacet(item.value, "path")} title={"Filter by " + item.value}>
              <span class:sensitive={item.sensitive}>{item.value}</span>
              {#if item.sensitive}<em>Sensitive</em>{/if}
              <strong>{item.count}</strong>
            </button>
          {/each}
        </div>
      {:else}<div class="facet-empty">No paths</div>{/if}
    </section>
    <section>
      <div class="resource-head"><strong>External domains</strong><span>{activity.domains?.length || 0}</span></div>
      {#if activity.domains?.length}
        <div class="facet-list">
          {#each activity.domains.slice(0, 30) as item (item.value)}
            <button onclick={() => chooseFacet(item.value, "domain")} title={"Filter by " + item.value}>
              <span>{item.value}</span><strong>{item.count}</strong>
            </button>
          {/each}
        </div>
      {:else}<div class="facet-empty">No domains</div>{/if}
    </section>
  </div>


  {#if selectedFacet}
    <section class="facet-related">
      <div class="resource-head">
        <strong>Related evidence</strong>
        <span>{selectedFacet.kind} · {selectedFacet.value}</span>
      </div>
      {#if facetLoading}
        <div class="facet-empty">Loading related findings...</div>
      {:else if facetError}
        <div class="activity-error">{facetError}</div>
      {:else if facetFindings.length}
        <div class="facet-list">
          {#each facetFindings as finding (finding.id)}
            <button onclick={() => onfinding?.(finding)} title="Open finding trace">
              <span class="finding-severity" class:high={finding.severity === "high"}>{finding.severity}</span>
              <span><strong>{finding.title}</strong><small>{finding.detail}</small></span>
              <strong>{Math.round(finding.score)}</strong>
            </button>
          {/each}
        </div>
      {:else}
        <div class="facet-empty">No findings reference this facet.</div>
      {/if}
      <div class="facet-related-actions">
        <button onclick={() => onfacet?.(selectedFacet.value, provider)} title="Open all matching sessions">Open matching sessions</button>
        <button onclick={() => { selectedFacet = null; facetFindings = []; }} title="Close related evidence">Close</button>
      </div>
    </section>
  {/if}
  {#if activity.sessions?.length}
    <section class="matching-traces">
      <div class="resource-head"><strong>Matching traces</strong><span>{activity.sessions.length}</span></div>
      <div class="facet-list">
        {#each activity.sessions as session (session.provider + ":" + session.sessionId)}
          <button onclick={() => ontrace?.(session)} title="Open matching trace">
            <span>{session.provider}</span><strong>{session.sessionId}</strong>
          </button>
        {/each}
      </div>
    </section>
  {/if}
</div>

<style>
  .activity-shell{min-width:0}.activity-filters{display:grid;grid-template-columns:minmax(180px,1fr) repeat(4,minmax(105px,.45fr));gap:.6rem;padding:.8rem;border-bottom:1px solid var(--border);background:var(--bg)}
  .activity-filters label{display:flex;flex-direction:column;gap:.25rem;min-width:0}.activity-filters label>span{font-size:.61rem;color:var(--text-secondary);text-transform:uppercase}.activity-filters input,.activity-filters select{height:32px;width:100%;border:1px solid var(--border);border-radius:4px;background:var(--surface);color:var(--text);font-size:.72rem;padding:0 .55rem}
  .activity-heading{display:flex;align-items:center;justify-content:space-between;padding:.7rem .85rem;border-bottom:1px solid var(--border)}.activity-heading>div{display:flex;align-items:baseline;gap:.55rem}.activity-heading strong{font-size:.76rem}.activity-heading span{font-size:.65rem;color:var(--text-secondary)}.activity-heading button{border:0;background:none;color:var(--primary);font-size:.68rem;cursor:pointer}
  .activity-error{padding:.6rem .8rem;color:var(--danger);font-size:.72rem;border-bottom:1px solid var(--border)}.activity-empty{min-height:10rem;display:flex;align-items:center;justify-content:center;color:var(--text-secondary);font-size:.75rem}
  .heatmap-scroll{overflow:auto;padding:.75rem}.heatmap{display:grid;gap:3px;min-width:680px;align-items:center}.time-label{height:34px;font-size:0;color:var(--text-muted);writing-mode:vertical-rl;transform:rotate(180deg);overflow:visible}.time-label.show-label{font-size:.55rem}.category-label{text-transform:capitalize;text-align:right;padding-right:.35rem;font-size:.63rem;color:var(--text-secondary)}.heat-cell{aspect-ratio:1;min-height:17px;border:1px solid color-mix(in srgb,var(--border) 50%,transparent);border-radius:2px;background:transparent;cursor:pointer}.heat-cell:disabled{cursor:default}.heat-cell:not(:disabled):hover{outline:2px solid var(--primary);outline-offset:1px}
  .bucket-traces{border-top:1px solid var(--border)}
  .matching-traces{border-top:1px solid var(--border)}.facet-related{border-top:1px solid var(--border)}.facet-related-actions{display:flex;gap:.35rem;padding:.55rem .8rem}.facet-related-actions button{border:1px solid var(--border);border-radius:4px;background:var(--surface);color:var(--text-secondary);padding:.25rem .45rem;font:inherit;font-size:.65rem;cursor:pointer}.facet-related-actions button:hover{border-color:var(--primary);color:var(--primary)}.facet-list button span:nth-child(2){display:flex;flex-direction:column;gap:.12rem;min-width:0;flex:1}.facet-list button span:nth-child(2) small{color:var(--text-secondary);font-size:.62rem;white-space:nowrap;overflow:hidden;text-overflow:ellipsis}.finding-severity{flex:0 0 auto;color:var(--text-secondary);font-size:.58rem;text-transform:uppercase}.finding-severity.high{color:var(--danger)}
  .resource-columns{display:grid;grid-template-columns:1fr 1fr;border-top:1px solid var(--border)}.resource-columns>section+section{border-left:1px solid var(--border)}.resource-head{display:flex;justify-content:space-between;padding:.65rem .8rem;border-bottom:1px solid var(--border)}.resource-head strong{font-size:.72rem}.resource-head span{font-size:.65rem;color:var(--text-secondary)}
  .facet-list{max-height:18rem;overflow:auto}.facet-list button{display:flex;width:100%;align-items:center;gap:.5rem;border:0;border-bottom:1px solid var(--border);background:transparent;color:var(--text);padding:.52rem .8rem;text-align:left;cursor:pointer}.facet-list button:hover{background:var(--bg)}.facet-list span{min-width:0;flex:1;white-space:nowrap;overflow:hidden;text-overflow:ellipsis;font:10px/1.4 ui-monospace,SFMono-Regular,Menlo,monospace}.facet-list span.sensitive{color:var(--danger)}.facet-list em{font-style:normal;color:var(--danger);font-size:.58rem;text-transform:uppercase}.facet-list strong{font-size:.64rem;color:var(--text-secondary)}.facet-empty{min-height:6rem;display:flex;align-items:center;justify-content:center;color:var(--text-secondary);font-size:.7rem}
  @media(max-width:850px){.activity-filters{grid-template-columns:repeat(2,minmax(0,1fr))}.activity-search{grid-column:1/-1}.resource-columns{grid-template-columns:1fr}.resource-columns>section+section{border-left:0;border-top:1px solid var(--border)}}
  @media(max-width:480px){.activity-filters{grid-template-columns:1fr 1fr}.activity-heading>div{flex-direction:column;gap:.15rem}.facet-list{max-height:13rem}}
</style>
