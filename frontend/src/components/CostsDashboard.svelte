<script>
  import AdoptionTimeline from "./AdoptionTimeline.svelte";
  import { providerColors, providerLabels } from "../lib/utils.js";
  import { buildActivityHeatmap, buildUsageChart } from "../lib/activity.js";

  let { sessions } = $props();

  let tooltip = $state(null); // { x, y, title, lines }
  let view = $state("activity");

  let metric = $state("activity");
  let timeView = $state("weekly"); // daily, weekly, monthly
  let groupBy = $state("provider");
  let filterProvider = $state("all");
  let showPricing = $state(false);

  const metrics = [
    { id: "cost", label: "Est. Cost ($)", fmt: v => "~$" + v.toFixed(2) },
    { id: "activity", label: "Sessions", fmt: v => v.toFixed(0) },
    { id: "messages", label: "Messages", fmt: v => fmtNum(v) },
    { id: "tokensIn", label: "Tokens In", fmt: v => fmtNum(v) },
    { id: "tokensOut", label: "Tokens Out", fmt: v => fmtNum(v) },
    { id: "tokensTotal", label: "Total Tokens", fmt: v => fmtNum(v) },
  ];

  function fmtNum(v) {
    if (v >= 1_000_000) return (v / 1_000_000).toFixed(1) + "M";
    if (v >= 1_000) return (v / 1_000).toFixed(1) + "K";
    return v.toFixed(0);
  }

  function fmtMetric(v) {
    return metrics.find(m => m.id === metric)?.fmt(v) || v.toFixed(0);
  }

  function getValue(s) {
    switch (metric) {
      case "cost": return s.estCostUsd || 0;
      case "activity": return 1;
      case "messages": return s.messageCount || 0;
      case "tokensIn": return s.tokens?.inputTokens || 0;
      case "tokensOut": return s.tokens?.outputTokens || 0;
      case "tokensTotal": return s.tokens?.totalTokens || 0;
      default: return 0;
    }
  }

  let filtered = $derived(
    filterProvider === "all" ? sessions : sessions.filter(s => s.provider === filterProvider)
  );

  let providers = $derived([...new Set(sessions.map(s => s.provider).filter(Boolean))].sort());
  let hasRemote = $derived(sessions.some(s => s.provider?.startsWith("remote-")));

  // Native scanners provide each session's latest activity timestamp, not a daily event log.
  let heatmap = $derived(buildActivityHeatmap(filtered, { value: getValue }));
  let chart = $derived(buildUsageChart(filtered, { value: getValue, timeView, groupBy }));

  function heatColor(val, max) {
    if (val === 0) return "var(--surface-active)";
    const t = Math.min(val / max, 1);
    return `color-mix(in srgb, ${filterProvider === "all" ? "#16a34a" : groupColor(filterProvider)} ${Math.round(25 + t * 75)}%, var(--surface))`;
  }

  // ─── Summary ───
  let summary = $derived.by(() => {
    let cost = 0, tokIn = 0, tokOut = 0, msgs = 0;
    for (const s of filtered) {
      cost += s.estCostUsd || 0;
      tokIn += s.tokens?.inputTokens || 0;
      tokOut += s.tokens?.outputTokens || 0;
      msgs += s.messageCount || 0;
    }
    return { cost, tokIn, tokOut, msgs, sessions: filtered.length };
  });

  const dayLabels = ["S", "M", "T", "W", "T", "F", "S"];

  // Stable colors for projects (hashed from name)
  const projectColorPalette = [
    "#7c3aed", "#0284c7", "#d97706", "#db2777", "#059669",
    "#6366f1", "#dc2626", "#0891b2", "#65a30d", "#c026d3",
    "#ea580c", "#2563eb", "#4f46e5", "#0d9488", "#b91c1c",
  ];
  const projectColorCache = {};
  function projectColor(name) {
    if (projectColorCache[name]) return projectColorCache[name];
    let hash = 0;
    for (let i = 0; i < name.length; i++) hash = ((hash << 5) - hash + name.charCodeAt(i)) | 0;
    const color = projectColorPalette[Math.abs(hash) % projectColorPalette.length];
    projectColorCache[name] = color;
    return color;
  }

  function groupColor(group) {
    return providerColors[group] || projectColor(group);
  }

  function showTooltip(e, title, lines) {
    const bounds = e.currentTarget.getBoundingClientRect();
    const x = e.clientX ?? bounds.right;
    const y = e.clientY ?? bounds.top;
    tooltip = { x: Math.max(8, Math.min(x + 12, window.innerWidth - 330)), y: Math.max(8, Math.min(y, window.innerHeight - 180)), title, lines };
  }
  function hideTooltip() { tooltip = null; }

  function dayDescription(day) {
    return `${day.date}: ${day.sessions} sessions last active. ${day.tools.map(tool => `${providerLabels[tool.provider] || tool.provider}: ${tool.sessions}`).join(", ")}`;
  }

  function heatmapTooltip(e, day) {
    const lines = day.tools.map(tool => `${providerLabels[tool.provider] || tool.provider}: ${tool.sessions} session${tool.sessions === 1 ? "" : "s"}`);
    if (!lines.length) lines.push("No sessions last active on this date");
    if (metric !== "activity") lines.push(`${metrics.find(m => m.id === metric)?.label}: ${fmtMetric(day.value)}`);
    showTooltip(e, day.date, lines);
  }

  function barTooltip(e, date, bucket) {
    const entries = Object.entries(bucket);
    const total = entries.reduce((a, [,v]) => a + v, 0);
    const lines = entries.sort((a, b) => b[1] - a[1]).map(([group, val]) => `${providerLabels[group] || group}: ${fmtMetric(val)}`);
    lines.push(`Total: ${fmtMetric(total)}`);
    showTooltip(e, date, lines);
  }
</script>

<div class="costs">
  <nav class="usage-tabs" aria-label="Usage views">
    <button class:active={view === "activity"} onclick={() => { view = "activity"; hideTooltip(); }}>Activity &amp; usage</button>
    <button class:active={view === "adoption"} onclick={() => { view = "adoption"; hideTooltip(); }}>Adoption timeline</button>
  </nav>
  {#if view === "adoption"}
    <AdoptionTimeline />
  {:else}
  <!-- Click a stat to change what the heatmap and chart show -->
  <div class="costs-summary">
    <button class="costs-stat" class:active={metric === "cost"} onclick={() => metric = "cost"}>
      <span class="costs-stat-value">~${summary.cost.toFixed(2)}</span>
      <span class="costs-stat-label">Est. Cost</span>
    </button>
    <button class="costs-stat" class:active={metric === "tokensIn"} onclick={() => metric = "tokensIn"}>
      <span class="costs-stat-value">{fmtNum(summary.tokIn)}</span>
      <span class="costs-stat-label">Tokens In</span>
    </button>
    <button class="costs-stat" class:active={metric === "tokensOut"} onclick={() => metric = "tokensOut"}>
      <span class="costs-stat-value">{fmtNum(summary.tokOut)}</span>
      <span class="costs-stat-label">Tokens Out</span>
    </button>
    <button class="costs-stat" class:active={metric === "messages"} onclick={() => metric = "messages"}>
      <span class="costs-stat-value">{summary.msgs.toLocaleString()}</span>
      <span class="costs-stat-label">Messages</span>
    </button>
    <button class="costs-stat" class:active={metric === "activity"} onclick={() => metric = "activity"}>
      <span class="costs-stat-value">{summary.sessions}</span>
      <span class="costs-stat-label">Sessions</span>
    </button>
  </div>

  <div class="costs-info">
    Estimated API-equivalent costs, not subscription charges. Token metadata varies by tool:
    <b>Claude Code</b>, <b>OpenCode</b>, <b>Gemini</b> have exact per-message token counts.
    <b>Codex</b> has total tokens per session (estimated 70/30 input/output split).
    <b>Cursor</b> has no token metadata — estimated from message content sizes.
    <b>Copilot</b> is flat-rate with no token data.
    {#if hasRemote}<b>Remote</b> sessions have no cost data yet.{/if}
  </div>

  <!-- Controls -->
  <div class="costs-toolbar">
    <div class="costs-toggle">
      <button class:active={timeView === "daily"} onclick={() => timeView = "daily"}>Daily</button>
      <button class:active={timeView === "weekly"} onclick={() => timeView = "weekly"}>Weekly</button>
      <button class:active={timeView === "monthly"} onclick={() => timeView = "monthly"}>Monthly</button>
    </div>
    <div class="costs-toggle">
      <button class:active={groupBy === "provider"} onclick={() => groupBy = "provider"}>By tool</button>
      <button class:active={groupBy === "project"} onclick={() => groupBy = "project"}>By project</button>
    </div>
    <select class="costs-select" aria-label="Filter usage by tool" bind:value={filterProvider}>
      <option value="all">All tools</option>
      {#each providers as p (p)}
        <option value={p}>{providerLabels[p] || p}</option>
      {/each}
    </select>
  </div>

  <!-- Heatmap -->
  <div class="costs-card">
    <div class="costs-card-header">
      <h3>Tool activity</h3>
      <span class="costs-card-sub">{heatmap.sessions} sessions last active across {heatmap.activeDays} days — past year</span>
    </div>
    <p class="activity-basis">Each session appears on its latest activity date, in your local timezone. This is a snapshot, not a complete history of every day you used a tool. Token and cost totals belong to the whole session.</p>
    <div class="heatmap-scroll">
      <div class="heatmap-grid">
        <!-- Day labels -->
        <div class="heatmap-day-labels">
          {#each dayLabels as label, i (i)}
            <span class="heatmap-day-label" style="grid-row:{i + 1}">{i % 2 === 1 ? label : ""}</span>
          {/each}
        </div>
        <!-- Cells -->
        <svg viewBox="0 0 {heatmap.weeks.length * 15} 105" class="heatmap-svg" aria-label="Sessions last active per day over the past year">
          <!-- Month labels -->
          {#each heatmap.months as m, i (i)}
            <text x={m.week * 15} y="-2" font-size="9" fill="var(--text-secondary)" font-family="system-ui,sans-serif">{m.label}</text>
          {/each}
          {#each heatmap.weeks as week, wi (wi)}
            {#each week as day, di (di)}
              {#if !day.outside}
              <rect
                x={wi * 15}
                y={di * 15}
                width="12"
                height="12"
                rx="2"
                fill={heatColor(day.value, heatmap.max)}
                style="cursor:pointer"
                role="button"
                aria-label={dayDescription(day)}
                tabindex={day.sessions > 0 ? 0 : undefined}
                onmouseenter={(e) => heatmapTooltip(e, day)}
                onmouseleave={hideTooltip}
                onfocus={(e) => heatmapTooltip(e, day)}
                onblur={hideTooltip}
                onclick={(e) => heatmapTooltip(e, day)}
                onkeydown={(e) => { if (e.key === "Enter" || e.key === " ") { e.preventDefault(); heatmapTooltip(e, day); } }}
              ><title>{dayDescription(day)}</title></rect>
              {/if}
            {/each}
          {/each}
        </svg>
      </div>
      <div class="heatmap-legend">
        <span>Less</span>
        {#each [0, 0.25, 0.5, 0.75, 1] as t (t)}
          <span class="heatmap-legend-box" style="background:{heatColor(t, 1)}"></span>
        {/each}
        <span>More</span>
      </div>
    </div>
  </div>

  <!-- Chart -->
  <div class="costs-card">
    <div class="costs-card-header">
      <h3>Trend</h3>
      <span class="costs-card-sub">{metrics.find(m => m.id === metric)?.label} — {timeView}, grouped by session's latest activity</span>
    </div>
    <div class="chart-container">
      <!-- Y axis labels -->
      <div class="chart-y-axis">
        <span>{fmtMetric(chart.max)}</span>
        <span>{fmtMetric(chart.max / 2)}</span>
        <span>0</span>
      </div>
      <div class="chart-area">
      {#if true}
      {@const barSpacing = 24}
      {@const chartW = chart.dates.length * barSpacing + 4}
      {@const chartH = 150}
      {@const labelH = 40}
        <svg viewBox="0 0 {chartW} {chartH + labelH}" class="chart-svg" style="height:{chartH + labelH}px;min-width:{chartW}px">
          <!-- Grid lines -->
          <line x1="0" y1="5" x2={chartW} y2="5" stroke="var(--border)" stroke-width=".3" stroke-dasharray="2 4"/>
          <line x1="0" y1={chartH / 2} x2={chartW} y2={chartH / 2} stroke="var(--border)" stroke-width=".3" stroke-dasharray="2 4"/>
          <line x1="0" y1={chartH - 2} x2={chartW} y2={chartH - 2} stroke="var(--border)" stroke-width=".5"/>
          {#each chart.dates as date, i (i)}
            {@const bucket = chart.bucketMap[date] || {}}
            {@const entries = Object.entries(bucket)}
            {@const total = entries.reduce((a, [,v]) => a + v, 0)}
            {@const barW = barSpacing * 0.7}
            {@const x = i * barSpacing + 4}

            <!-- Stacked segments -->
            {#each entries as [group, val], gi (gi)}
              {@const segH = (val / chart.max) * (chartH - 10)}
              {@const prevH = entries.slice(0, gi).reduce((a, [,v]) => a + (v / chart.max) * (chartH - 10), 0)}
              <rect
                x={x}
                y={chartH - 2 - prevH - segH}
                width={barW}
                height={Math.max(segH, 1)}
                rx="2"
                fill={groupColor(group)}
                opacity="0.85"
                style="cursor:pointer"
                role="img"
                onmouseenter={(e) => barTooltip(e, date, bucket)}
                onmouseleave={hideTooltip}
              />
            {/each}

            <!-- Total label on top -->
            {#if total > 0 && chart.dates.length <= 14}
              <text
                x={x + barW / 2}
                y={Math.max(chartH - 2 - (total / chart.max) * (chartH - 10) - 4, 10)}
                text-anchor="middle"
                font-size="7"
                fill="var(--text-secondary)"
                font-family="system-ui,sans-serif"
              >{fmtMetric(total)}</text>
            {/if}

            <!-- X axis label (angled, below bar) -->
            {#if i % Math.max(1, Math.ceil(chart.dates.length / 15)) === 0}
              <text
                x={x + barW / 2}
                y={chartH + 6}
                font-size="8"
                fill="var(--text-secondary)"
                font-family="system-ui,sans-serif"
                text-anchor="end"
                transform="rotate(-45, {x + barW / 2}, {chartH + 6})"
              >{date.slice(5)}</text>
            {/if}
          {/each}
        </svg>
      {/if}
      </div>
    </div>
    <!-- Legend -->
    {#if chart.groups.length > 0}
      <div class="chart-legend">
        {#each chart.groups.slice(0, 10) as group (group)}
          <span class="chart-legend-item">
            <span class="chart-legend-dot" style="background:{groupColor(group)}"></span>
            {providerLabels[group] || group}
          </span>
        {/each}
      </div>
    {/if}
  </div>
  <!-- Pricing Reference (collapsible) -->
  <button class="pricing-toggle" onclick={() => showPricing = !showPricing}>
    {showPricing ? "▼" : "▶"} Pricing assumptions
    <span class="costs-card-sub" style="margin-left:.4rem">per million tokens — estimates, may vary</span>
  </button>
  {#if showPricing}
  <div class="costs-card" style="margin-top:0;border-top-left-radius:0;border-top-right-radius:0">
    <div class="pricing-tables">
      <div class="pricing-group">
        <h4>Anthropic</h4>
        <table class="pricing-table">
          <thead><tr><th>Model</th><th>Input</th><th>Output</th><th>Cache Read</th></tr></thead>
          <tbody>
            <tr><td>Opus 4.6 / 4.7</td><td>$15.00</td><td>$75.00</td><td>$1.50</td></tr>
            <tr><td>Sonnet 4.6</td><td>$3.00</td><td>$15.00</td><td>$0.30</td></tr>
            <tr><td>Haiku 4.5</td><td>$0.80</td><td>$4.00</td><td>$0.08</td></tr>
          </tbody>
        </table>
      </div>
      <div class="pricing-group">
        <h4>OpenAI</h4>
        <table class="pricing-table">
          <thead><tr><th>Model</th><th>Input</th><th>Output</th><th></th></tr></thead>
          <tbody>
            <tr><td>GPT-5.4</td><td>$2.50</td><td>$10.00</td><td></td></tr>
            <tr><td>GPT-5-mini</td><td>$0.15</td><td>$0.60</td><td></td></tr>
            <tr><td>o3-pro</td><td>$20.00</td><td>$80.00</td><td></td></tr>
          </tbody>
        </table>
      </div>
      <div class="pricing-group">
        <h4>Google</h4>
        <table class="pricing-table">
          <thead><tr><th>Model</th><th>Input</th><th>Output</th><th></th></tr></thead>
          <tbody>
            <tr><td>Gemini 3 Pro</td><td>$1.25</td><td>$5.00</td><td></td></tr>
            <tr><td>Gemini 3 Flash</td><td>$0.075</td><td>$0.30</td><td></td></tr>
          </tbody>
        </table>
      </div>
    </div>
  </div>
  {/if}
  {/if}

  <!-- Tooltip -->
  {#if tooltip}
    <div class="costs-tooltip" role="tooltip" style="left:{tooltip.x}px;top:{tooltip.y}px">
      <strong>{tooltip.title}</strong>
      {#each tooltip.lines as line, i (i)}<div>{line}</div>{/each}
    </div>
  {/if}
</div>

<style>
  .costs { max-width: 920px; margin: 0 auto; padding: 0 1rem 2rem; position: relative; }

  .usage-tabs { display: flex; gap: .4rem; margin-bottom: 1rem; }
  .usage-tabs button { padding: .5rem .8rem; font: inherit; font-size: .8rem; color: var(--text-secondary); background: var(--surface); border: 1px solid var(--border); border-radius: var(--radius-sm); cursor: pointer; }
  .usage-tabs button.active { color: var(--primary); border-color: var(--primary); background: var(--primary-glow); }

  .costs-tooltip {
    position: fixed; z-index: 1000;
    background: var(--surface); border: 1px solid var(--border);
    border-radius: var(--radius-sm); padding: .5rem .7rem;
    font-size: .75rem; line-height: 1.5; color: var(--text);
    box-shadow: var(--shadow); pointer-events: none;
    max-width: 320px; white-space: normal; overflow-wrap: anywhere;
  }

  /* Summary — clickable stat cards that select the metric */
  .costs-summary { display: flex; gap: .6rem; margin-bottom: 1rem; flex-wrap: wrap; }
  .costs-stat {
    flex: 1; min-width: 90px; padding: .7rem .5rem; text-align: center;
    background: var(--surface); border: 1px solid var(--border); border-radius: var(--radius);
    cursor: pointer; font-family: inherit; color: var(--text); transition: all 150ms ease;
  }
  .costs-stat:hover { border-color: var(--primary-dim); }
  .costs-stat.active { border-color: var(--primary); background: var(--primary-glow); }
  .costs-stat-value { display: block; font-size: 1.2rem; font-weight: 700; line-height: 1.2; }
  .costs-stat.active .costs-stat-value { color: var(--primary); }
  .costs-stat-label { font-size: .65rem; color: var(--text-secondary); text-transform: uppercase; letter-spacing: .5px; }

  .costs-info {
    font-size: .78rem; color: var(--text-secondary); padding: .5rem .8rem;
    background: var(--surface); border: 1px solid var(--border); border-radius: var(--radius-sm);
    margin-bottom: .8rem;
  }

  /* Toolbar */
  .costs-toolbar { display: flex; gap: .6rem; margin-bottom: 1rem; flex-wrap: wrap; align-items: center; }
  .costs-toggle {
    display: flex; border: 1px solid var(--border); border-radius: var(--radius-sm); overflow: hidden;
  }
  .costs-toggle button {
    padding: .35rem .65rem; font-size: .78rem; font-weight: 500; cursor: pointer;
    border: none; background: var(--surface); color: var(--text-secondary);
    font-family: inherit; transition: all 150ms ease;
  }
  .costs-toggle button:hover { background: var(--surface-hover); }
  .costs-toggle button.active { background: var(--primary-glow); color: var(--primary); }
  .costs-toggle button:not(:last-child) { border-right: 1px solid var(--border); }
  .costs-select {
    padding: .35rem .5rem; border-radius: var(--radius-sm);
    border: 1px solid var(--border); background: var(--surface); color: var(--text);
    font-size: .78rem; cursor: pointer;
  }

  /* Cards */
  .costs-card {
    background: var(--surface); border: 1px solid var(--border); border-radius: var(--radius);
    padding: 1rem 1.2rem; margin-bottom: 1rem;
  }
  .costs-card-header { display: flex; align-items: baseline; gap: .6rem; margin-bottom: .8rem; }
  .costs-card-header h3 { font-size: .88rem; font-weight: 600; }
  .costs-card-sub { font-size: .75rem; color: var(--text-secondary); }

  .activity-basis { margin: 0 0 .8rem; font-size: .75rem; line-height: 1.5; color: var(--text-secondary); }

  /* Heatmap */
  .heatmap-scroll { overflow-x: auto; }
  .heatmap-grid { display: flex; gap: .3rem; min-width: 700px; padding-top: 14px; }
  .heatmap-day-labels { display: grid; grid-template-rows: repeat(7, 15px); align-items: center; }
  .heatmap-day-label { font-size: .6rem; color: var(--text-secondary); width: 14px; text-align: right; }
  .heatmap-svg { flex: 1; overflow: visible; }
  .heatmap-legend {
    display: flex; align-items: center; gap: .25rem; margin-top: .5rem;
    justify-content: flex-end; font-size: .65rem; color: var(--text-secondary);
  }
  .heatmap-legend-box { width: 12px; height: 12px; border-radius: 2px; }

  /* Chart */
  .chart-container { display: flex; gap: .3rem; }
  .chart-y-axis {
    display: flex; flex-direction: column; justify-content: space-between;
    font-size: .6rem; color: var(--text-secondary); text-align: right;
    padding-bottom: 18px; min-width: 36px;
  }
  .chart-area { flex: 1; overflow-x: auto; }
  .chart-svg { display: block; }
  .chart-legend { display: flex; gap: .7rem; margin-top: .6rem; flex-wrap: wrap; }
  .chart-legend-item { display: flex; align-items: center; gap: .25rem; font-size: .7rem; color: var(--text-secondary); }
  .chart-legend-dot { width: 8px; height: 8px; border-radius: 50%; }

  .pricing-toggle {
    display: flex; align-items: center; width: 100%;
    padding: .6rem 1rem; margin-bottom: 0;
    background: var(--surface); border: 1px solid var(--border);
    border-radius: var(--radius); cursor: pointer;
    font-size: .82rem; font-weight: 500; color: var(--text);
    font-family: inherit; transition: background 150ms ease;
  }
  .pricing-toggle:hover { background: var(--surface-hover); }

  /* Pricing */
  .pricing-tables { display: flex; gap: 1rem; flex-wrap: wrap; }
  .pricing-group { flex: 1; min-width: 200px; }
  .pricing-group h4 { font-size: .78rem; font-weight: 600; margin-bottom: .4rem; color: var(--text); }
  .pricing-table { width: 100%; border-collapse: collapse; font-size: .72rem; }
  .pricing-table th { text-align: left; padding: .25rem .4rem; color: var(--text-secondary); font-weight: 500; border-bottom: 1px solid var(--border); }
  .pricing-table td { padding: .25rem .4rem; color: var(--text-secondary); }
  .pricing-table td:first-child { color: var(--text); font-weight: 500; }
  @media (max-width: 600px) {
    .costs { padding-left: 0; padding-right: 0; }
    .usage-tabs { flex-wrap: wrap; }
    .costs-card-header { flex-wrap: wrap; gap: .4rem; }
    .costs-toolbar { flex-wrap: wrap; }
    .costs-stat { min-width: 70px; padding: .5rem .3rem; }
    .costs-stat-value { font-size: 1rem; }
  }

</style>
