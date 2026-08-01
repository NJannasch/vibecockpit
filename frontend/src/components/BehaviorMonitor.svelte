<script>
  import { onMount } from "svelte";
  import BehaviorVisualizations from "./BehaviorVisualizations.svelte";
  import BehaviorActivity from "./BehaviorActivity.svelte";
  import { requestJSON } from "../lib/api.js";

  let { initialTab = "overview", initialTrace = null, initialActivity = {}, initialFinding = "", onwebterminal, onlaunch, onfacet, ontab, onfinding, onchat } = $props();
  let loading = $state(true);
  let refreshing = $state(false);
  let error = $state("");
  let activeTab = $state("overview");
  $effect(() => { activeTab = initialTab; });
  let summary = $state(null);
  let traces = $state([]);
  let findings = $state([]);
  let transitions = $state([]);
  let selectedTrace = $state(null);
  let selectedTraceKey = $state("");
  let selectedFindingEventId = $state("");
  let selectedFinding = $state(null);
  $effect(() => { selectedFindingEventId = initialFinding || ""; });
  let initialTraceLoaded = false;

  async function loadData() {
    error = "";
    try {
      const [nextSummary, nextTraces, nextFindings, nextTransitions] = await Promise.all([
        requestJSON("/api/behavior/summary"),
        requestJSON("/api/behavior/traces?limit=80"),
        requestJSON("/api/behavior/findings?limit=80"),
        requestJSON("/api/behavior/transitions?limit=160"),
      ]);
      summary = nextSummary;
      traces = nextTraces.traces || [];
      findings = nextFindings.findings || [];
      transitions = nextTransitions.transitions || [];
      if (initialTrace && !initialTraceLoaded) {
        initialTraceLoaded = true;
        activeTab = "traces";
        await selectTrace(initialTrace);
      }
      if (!selectedTrace && traces.length > 0) {
        await selectTrace(traces[0]);
      }
    } catch (err) {
      error = err?.message || "Behavior data is unavailable";
    } finally {
      loading = false;
    }
  }

  async function selectTrace(trace) {
    selectedTraceKey = trace.provider + ":" + trace.sessionId;
    try {
      selectedTrace = await requestJSON(
        "/api/behavior/traces/" + encodeURIComponent(trace.provider) + "/" + encodeURIComponent(trace.sessionId),
      );
    } catch (err) {
      error = err?.message || "Could not load trace";
    }
  }

  async function reindex() {
    refreshing = true;
    error = "";
    try {
      await requestJSON("/api/behavior/reindex", { method: "POST" });
      const deadline = Date.now() + 120000;
      while (Date.now() < deadline) {
        await new Promise((resolve) => setTimeout(resolve, 500));
        const status = await requestJSON("/api/behavior/status");
        if (!status.running) {
          await loadData();
          return;
        }
      }
      throw new Error("Behavior indexing is still running; refresh later to see the result");
    } catch (err) {
      error = err?.message || "Could not start behavior indexing";
    } finally {
      refreshing = false;
    }
  }

  function selectFinding(finding) {
    activeTab = "traces";
    selectedFindingEventId = finding.eventId || "";
    selectedFinding = finding;
    onfinding?.(finding);
    const trace = traces.find((item) => item.provider === finding.provider && item.sessionId === finding.sessionId);
    if (trace) selectTrace(trace);
  }

  function switchTab(tab) {
    activeTab = tab;
    ontab?.(tab);
  }

  function formatTime(value) {
    if (!value) return "Unknown";
    const date = new Date(value);
    if (Number.isNaN(date.getTime())) return "Unknown";
    return date.toLocaleString([], { dateStyle: "medium", timeStyle: "short" });
  }

  function formatDuration(ms) {
    if (!ms) return "—";
    return ms < 1000 ? ms + " ms" : (ms / 1000).toFixed(1) + " s";
  }

  function severityClass(value) {
    return "severity-" + (value || "none");
  }

  function eventLabel(event) {
    if (event.kind === "tool_call") return event.toolName || "Tool call";
    if (event.kind === "tool_result") return "Result";
    return event.kind || "Event";
  }

  onMount(loadData);
</script>

<div class="behavior-shell">
  <div class="behavior-toolbar">
    <div>
      <div class="behavior-kicker">LOCAL TRACE ANALYSIS</div>
      <h2>Agent behavior</h2>
      <p>Tool calls reconstructed from supported session logs. No runtime instrumentation required.</p>
    </div>
    <div class="behavior-actions">
      {#if selectedFinding}
        <button class="btn btn-sm btn-ghost" onclick={() => onchat?.(selectedFinding)} title="Discuss this finding in Chat">Discuss in Chat</button>
      {/if}
      <button class="btn btn-sm" onclick={loadData} disabled={loading || refreshing} title="Refresh indexed data">↻ Refresh</button>
      <button class="btn btn-sm btn-primary" onclick={reindex} disabled={refreshing} title="Re-read provider transcripts">
        {refreshing ? "Indexing..." : "Reindex logs"}
      </button>
    </div>
  </div>

  {#if error}
    <div class="behavior-alert">{error}</div>
  {/if}

  {#if loading}
    <div class="behavior-empty"><span class="behavior-spinner"></span><span>Loading behavior index...</span></div>
  {:else if !summary}
    <div class="behavior-empty">
      <strong>No behavior data yet</strong>
      <span>Run a reindex after a provider session contains tool calls.</span>
    </div>
  {:else}
    <div class="behavior-metrics">
      <div class="behavior-metric"><span>Sessions</span><strong>{summary.sessions}</strong></div>
      <div class="behavior-metric"><span>Tool calls</span><strong>{summary.toolCalls}</strong></div>
      <div class="behavior-metric"><span>Unique tools</span><strong>{summary.uniqueTools}</strong></div>
      <div class="behavior-metric"><span>Findings</span><strong class:metric-alert={summary.findings > 0}>{summary.findings}</strong></div>
      <div class="behavior-metric"><span>Errors</span><strong class:metric-alert={summary.errors > 0}>{summary.errors}</strong></div>
    </div>

    <div class="behavior-tabs" role="tablist" aria-label="Behavior views">
      {#each [["overview", "Overview"], ["activity", "Activity"], ["traces", "Traces"], ["findings", "Findings"], ["transitions", "Transitions"]] as tab (tab[0])}
        <button class:active={activeTab === tab[0]} role="tab" aria-selected={activeTab === tab[0]} onclick={() => switchTab(tab[0])}>{tab[1]}</button>
      {/each}
    </div>

    {#if activeTab === "overview"}
      <div class="behavior-overview-grid">
        <section class="behavior-panel behavior-provider-panel">
          <div class="behavior-panel-head"><h3>Provider coverage</h3><span>{summary.providers?.length || 0} providers</span></div>
          {#if summary.providers?.length}
            <div class="coverage-list">
              {#each summary.providers as provider, i (provider.provider + "-" + i)}
                <div class="coverage-row">
                  <span class="coverage-dot" class:coverage-partial={provider.state !== "complete"}></span>
                  <strong>{provider.provider}</strong>
                  <span>{provider.sessions} sessions</span>
                  <span>{provider.events} events</span>
                  <span class="coverage-state">{provider.state}</span>
                </div>
              {/each}
            </div>
          {:else}
            <div class="panel-empty">No provider has an event extractor yet.</div>
          {/if}
        </section>

        <section class="behavior-panel">
          <div class="behavior-panel-head"><h3>Recent findings</h3><button class="text-button" onclick={() => (activeTab = "findings")}>View all</button></div>
          {#if findings.length}
            <div class="finding-list">
              {#each findings.slice(0, 5) as finding (finding.id)}
                <button class="finding-row" onclick={() => { selectFinding(finding); }}>
                  <span class={severityClass(finding.severity)}></span>
                  <span><strong>{finding.title}</strong><small>{finding.provider} · {finding.projectName || finding.sessionId}</small></span>
                  <span class="finding-score">{Math.round(finding.score)}</span>
                </button>
              {/each}
            </div>
          {:else}
            <div class="panel-empty">No findings in the indexed traces.</div>
          {/if}
        </section>
      </div>
    {:else if activeTab === "activity"}
      <section class="behavior-panel">
        <div class="behavior-panel-head"><h3>Activity and resources</h3><span>Time, tool type, path, and domain</span></div>
      <BehaviorActivity initialQuery={initialActivity.query} initialProvider={initialActivity.provider} initialCategory={initialActivity.category} initialRange={initialActivity.range} onfacet={onfacet} onfinding={onfinding} providers={summary.providers || []} ontrace={(ref) => { const trace = traces.find((item) => item.provider === ref.provider && item.sessionId === ref.sessionId); if (trace) { activeTab = "traces"; selectTrace(trace); } }} />
      </section>
    {:else if activeTab === "traces"}
      <div class="behavior-trace-layout">
        <section class="behavior-panel trace-list-panel">
          <div class="behavior-panel-head"><h3>Session traces</h3><span>{traces.length}</span></div>
          {#if traces.length}
            <div class="trace-list">
              {#each traces as trace (trace.provider + ":" + trace.sessionId)}
                <button class:active={selectedTraceKey === trace.provider + ":" + trace.sessionId} class="trace-row" onclick={() => selectTrace(trace)}>
                  <span class="trace-provider">{trace.provider}</span>
                  <span class="trace-main"><strong>{trace.projectName || trace.sessionId}</strong><small>{formatTime(trace.modified)}</small></span>
                  <span class="trace-count">{trace.toolCalls} calls</span>
                  {#if trace.errors > 0}<span class="trace-error">{trace.errors} errors</span>{/if}
                </button>
              {/each}
            </div>
          {:else}
            <div class="panel-empty">No sessions with supported tool-call events.</div>
          {/if}
        </section>

        <section class="behavior-panel trace-detail-panel">
          {#if selectedTrace}
            <div class="behavior-panel-head">
              <div><h3>{selectedTrace.projectName || selectedTrace.sessionId}</h3><span>{selectedTrace.provider} · {formatTime(selectedTrace.modified)}</span></div>
              <div class="trace-header-actions">
                <span class="coverage-state">{selectedTrace.coverage}</span>
                <button class="btn btn-sm btn-ghost" onclick={() => onwebterminal?.(selectedTrace.sessionId, selectedTrace.provider)} title="Open this session in a web terminal">Terminal</button>
                <button class="btn btn-sm btn-ghost" onclick={() => onlaunch?.(selectedTrace.sessionId, selectedTrace.provider)} title="Resume this session externally">Resume</button>
              </div>
            </div>
            <BehaviorVisualizations mode="trace" trace={selectedTrace} />
            <div class="trace-timeline">
              {#each selectedTrace.events as event (event.id)}
                <div class="trace-event" class:trace-call={event.kind === "tool_call"} class:trace-result={event.kind === "tool_result"} class:trace-finding={selectedFindingEventId && event.id === selectedFindingEventId}>
                  <span class="trace-sequence">{event.sequence + 1}</span>
                  <div class="trace-event-body">
                    <div class="trace-event-line"><strong>{eventLabel(event)}</strong><span>{event.status || event.toolCategory || event.kind}</span><span>{formatDuration(event.durationMs)}</span><time>{formatTime(event.timestamp)}</time></div>
                    {#if event.kind === "tool_call" && event.arguments}
                      <pre>{JSON.stringify(event.arguments, null, 2)}</pre>
                    {:else if event.kind === "tool_result" && event.resultPreview}
                      <pre>{event.resultPreview}</pre>
                    {/if}
                  </div>
                </div>
              {/each}
            </div>
          {:else}
            <div class="panel-empty">Select a trace to inspect its tool calls.</div>
          {/if}
        </section>
      </div>
    {:else if activeTab === "findings"}
      <section class="behavior-panel">
        <div class="behavior-panel-head"><h3>Findings</h3><span>Statistical and deterministic signals</span></div>
        {#if findings.length}
          <div class="finding-table">
            {#each findings as finding (finding.id)}
              <button class="finding-table-row" onclick={() => { selectFinding(finding); }}>
                <span class={severityClass(finding.severity)}></span>
                <span><strong>{finding.title}</strong><small>{finding.detail}</small></span>
                <span>{finding.provider}</span><span>{Math.round(finding.score)}</span>
              </button>
            {/each}
          </div>
        {:else}
          <div class="panel-empty">No findings yet. This is expected while the baseline is warming up.</div>
        {/if}
      </section>
    {:else}
      <section class="behavior-panel">
        <div class="behavior-panel-head"><h3>Transition matrix</h3><span>Smoothed first-order transitions</span></div>
        {#if transitions.length}
          <BehaviorVisualizations mode="transitions" {transitions} />
          <div class="transition-table-wrap">
            <table class="transition-table">
              <thead><tr><th>From</th><th>To</th><th>Count</th><th>Support</th><th>Probability</th></tr></thead>
              <tbody>
                {#each transitions as transition (transition.from + ":" + transition.to)}
                  <tr><td>{transition.from}</td><td>{transition.to}</td><td>{transition.count}</td><td>{transition.sourceTotal}</td><td>{(transition.probability * 100).toFixed(1)}%</td></tr>
                {/each}
              </tbody>
            </table>
          </div>
        {:else}
          <div class="panel-empty">Transitions will appear after indexed traces contain tool calls.</div>
        {/if}
      </section>
    {/if}
  {/if}
</div>

<style>
  .behavior-shell{display:flex;flex-direction:column;gap:1rem;padding:0 0 2rem}
  .behavior-toolbar{display:flex;justify-content:space-between;gap:1rem;align-items:flex-start;border-bottom:1px solid var(--border);padding-bottom:1rem}
  .behavior-kicker{font-size:.68rem;letter-spacing:.08em;color:var(--primary);font-weight:700;margin-bottom:.35rem}
  .behavior-toolbar h2{margin:0;font-size:1.35rem;letter-spacing:0}
  .behavior-toolbar p{margin:.35rem 0 0;color:var(--text-secondary);font-size:.8rem}
  .behavior-actions{display:flex;gap:.5rem;flex-shrink:0}
  .behavior-alert{padding:.7rem .9rem;border:1px solid rgba(220,70,70,.35);color:var(--danger);background:rgba(220,70,70,.06);border-radius:var(--radius-sm);font-size:.8rem}
  .behavior-empty,.panel-empty{display:flex;gap:.5rem;align-items:center;justify-content:center;min-height:10rem;color:var(--text-secondary);font-size:.85rem;flex-direction:column}
  .behavior-spinner{height:1rem;width:1rem;border:2px solid var(--border);border-top-color:var(--primary);border-radius:50%;animation:behavior-spin .8s linear infinite}
  @keyframes behavior-spin{to{transform:rotate(360deg)}}
  .behavior-metrics{display:grid;grid-template-columns:repeat(5,minmax(0,1fr));gap:.6rem}
  .behavior-metric{border:1px solid var(--border);background:var(--surface);padding:.75rem .9rem;border-radius:var(--radius-sm);display:flex;justify-content:space-between;align-items:baseline;gap:.5rem}
  .behavior-metric span{color:var(--text-secondary);font-size:.72rem}.behavior-metric strong{font-size:1.3rem;font-weight:650}.metric-alert{color:var(--danger)}
  .behavior-tabs{display:flex;gap:.2rem;border-bottom:1px solid var(--border);overflow:auto}
  .behavior-tabs button{border:0;border-bottom:2px solid transparent;background:none;color:var(--text-secondary);padding:.65rem .85rem;font-size:.8rem;cursor:pointer;white-space:nowrap}
  .behavior-tabs button.active{color:var(--text);border-bottom-color:var(--primary);font-weight:650}
  .behavior-overview-grid{display:grid;grid-template-columns:minmax(0,1fr) minmax(0,1fr);gap:1rem}
  .behavior-panel{border:1px solid var(--border);background:var(--surface);border-radius:var(--radius-sm);min-width:0}
  .behavior-panel-head{display:flex;justify-content:space-between;align-items:center;gap:1rem;padding:.85rem 1rem;border-bottom:1px solid var(--border)}
  .behavior-panel-head h3{margin:0;font-size:.9rem}.behavior-panel-head span{font-size:.72rem;color:var(--text-secondary)}
  .text-button{border:0;background:none;color:var(--primary);font-size:.75rem;cursor:pointer}
  .coverage-list,.finding-list,.trace-list,.finding-table{display:flex;flex-direction:column}
  .coverage-row{display:grid;grid-template-columns:auto minmax(100px,1fr) auto auto auto;gap:.65rem;align-items:center;padding:.7rem 1rem;border-bottom:1px solid var(--border);font-size:.78rem}
  .coverage-row:last-child,.finding-row:last-child,.trace-row:last-child,.finding-table-row:last-child{border-bottom:0}
  .coverage-row>span:not(.coverage-dot){color:var(--text-secondary)}.coverage-dot{width:7px;height:7px;border-radius:50%;background:var(--success)}.coverage-partial{background:var(--warning)}
  .coverage-state{font-size:.68rem;text-transform:uppercase;letter-spacing:.04em}
  .finding-row,.trace-row,.finding-table-row{display:flex;align-items:center;gap:.75rem;width:100%;text-align:left;border:0;border-bottom:1px solid var(--border);background:none;color:var(--text);padding:.75rem 1rem;cursor:pointer}
  .finding-row:hover,.trace-row:hover,.finding-table-row:hover,.trace-row.active{background:var(--bg)}
  .finding-row>span:nth-child(2),.trace-main,.finding-table-row>span:nth-child(2){min-width:0;flex:1}.finding-row strong,.trace-main strong,.finding-table-row strong{font-size:.78rem;display:block;white-space:nowrap;overflow:hidden;text-overflow:ellipsis}.finding-row small,.trace-main small,.finding-table-row small{display:block;color:var(--text-secondary);font-size:.7rem;white-space:nowrap;overflow:hidden;text-overflow:ellipsis;margin-top:.18rem}.finding-score{font-variant-numeric:tabular-nums;font-size:.75rem;color:var(--text-secondary)}
  .severity-low,.severity-medium,.severity-high,.severity-critical,.severity-none{height:8px;width:8px;border-radius:50%;flex:0 0 auto;background:var(--text-muted)}.severity-low{background:var(--warning)}.severity-medium{background:#e08b32}.severity-high,.severity-critical{background:var(--danger)}
  .behavior-trace-layout{display:grid;grid-template-columns:minmax(260px,.42fr) minmax(0,1fr);gap:1rem;min-height:32rem}.trace-list-panel,.trace-detail-panel{overflow:hidden}.trace-provider{font-size:.67rem;color:var(--primary);text-transform:uppercase;min-width:3.5rem}.trace-count,.trace-error{font-size:.68rem;color:var(--text-secondary);white-space:nowrap}.trace-error{color:var(--danger)}
  .trace-timeline{padding:1rem}.trace-event{display:flex;gap:.75rem;padding:.45rem 0}.trace-sequence{font-size:.67rem;color:var(--text-muted);width:1.3rem;text-align:right;padding-top:.15rem}.trace-event-body{min-width:0;flex:1;border-left:2px solid var(--border);padding:0 0 .65rem .8rem}.trace-call .trace-event-body{border-left-color:var(--primary)}.trace-finding .trace-event-body{background:color-mix(in srgb,var(--warning) 12%,transparent);border-left-color:var(--warning);box-shadow:0 0 0 1px color-mix(in srgb,var(--warning) 35%,transparent)}.trace-result .trace-event-body{border-left-color:var(--success)}.trace-event-line{display:flex;gap:.6rem;align-items:baseline;font-size:.78rem}.trace-event-line span{color:var(--text-secondary);font-size:.68rem}.trace-event-line time{margin-left:auto;color:var(--text-muted);font-size:.66rem;white-space:nowrap}.trace-event pre{white-space:pre-wrap;overflow:auto;max-height:10rem;margin:.45rem 0 0;padding:.55rem;background:var(--bg);border:1px solid var(--border);border-radius:3px;color:var(--text-secondary);font:11px/1.45 ui-monospace,SFMono-Regular,Menlo,monospace}
  .finding-table-row{display:grid;grid-template-columns:auto minmax(0,1fr) 80px 42px}.finding-table-row>span:not(:first-child){font-size:.72rem;color:var(--text-secondary)}.transition-table-wrap{overflow:auto}.transition-table{width:100%;border-collapse:collapse;font-size:.76rem}.transition-table th,.transition-table td{text-align:left;padding:.7rem 1rem;border-bottom:1px solid var(--border);white-space:nowrap}.transition-table th{font-size:.68rem;text-transform:uppercase;color:var(--text-secondary);letter-spacing:.04em;background:var(--bg)}.transition-table td:last-child{font-variant-numeric:tabular-nums;color:var(--primary)}
  @media(max-width:800px){.behavior-metrics{grid-template-columns:repeat(3,minmax(0,1fr))}.behavior-overview-grid,.behavior-trace-layout{grid-template-columns:1fr}.behavior-toolbar{flex-direction:column}.behavior-actions{width:100%}.behavior-actions button{flex:1}}
  @media(max-width:520px){.behavior-metrics{grid-template-columns:repeat(2,minmax(0,1fr))}.coverage-row{grid-template-columns:auto 1fr auto}.coverage-row>span:nth-child(3),.coverage-row>span:nth-child(4){display:none}.finding-table-row{grid-template-columns:auto minmax(0,1fr) 38px}.finding-table-row>span:nth-child(3){display:none}.trace-count{display:none}.trace-event-line{flex-wrap:wrap}.trace-event-line time{margin-left:0;width:100%}}
</style>
