<script>
  let { mode, trace = null, transitions = [] } = $props();

  let transitionView = $state("matrix");
  let selectedNode = $state("");
  let selectedEdge = $state(null);

  function timestamp(value, fallback) {
    const parsed = value ? new Date(value).getTime() : NaN;
    return Number.isFinite(parsed) ? parsed : fallback;
  }

  function buildLanes(value) {
    const events = value?.events || [];
    const results = new Map();
    for (const event of events) {
      if (event.kind === "tool_result" && event.parentCallId) results.set(event.parentCallId, event);
    }
    const calls = events.filter((event) => event.kind === "tool_call");
    if (!calls.length) return [];
    const starts = calls.map((event) => timestamp(event.timestamp, event.sequence * 1000));
    const ends = calls.map((event, index) => {
      const result = results.get(event.callId);
      return result ? timestamp(result.timestamp, starts[index] + (result.durationMs || 1)) : starts[index] + 1;
    });
    const minimum = Math.min(...starts);
    const maximum = Math.max(...ends, minimum + 1);
    const span = Math.max(1, maximum - minimum);
    const grouped = new Map();
    for (let index = 0; index < calls.length; index += 1) {
      const call = calls[index];
      const agent = call.agentId || "main";
      const result = results.get(call.callId);
      if (!grouped.has(agent)) grouped.set(agent, []);
      grouped.get(agent).push({
        id: call.id,
        name: call.toolName || "tool",
        category: call.toolCategory || "other",
        status: result?.status || call.status || "pending",
        duration: result?.durationMs || 0,
        left: ((starts[index] - minimum) / span) * 100,
        width: Math.max(1.4, ((ends[index] - starts[index]) / span) * 100),
      });
    }
    return [...grouped.entries()]
      .sort(([left], [right]) => left === "main" ? -1 : right === "main" ? 1 : left.localeCompare(right))
      .map(([agent, blocks]) => ({ agent, parent: agent === "main" ? "" : "main", blocks }));
  }

  function buildMatrix(items) {
    const weights = new Map();
    for (const item of items) {
      weights.set(item.from, (weights.get(item.from) || 0) + item.count);
      weights.set(item.to, (weights.get(item.to) || 0) + item.count);
    }
    const states = [...weights.entries()]
      .sort((left, right) => right[1] - left[1])
      .slice(0, 12)
      .map(([state]) => state);
    const cells = new Map(items.map((item) => [item.from + "\u0000" + item.to, item]));
    return { states, cells };
  }

  function buildGraph(items) {
    const matrix = buildMatrix(items);
    const states = matrix.states.slice(0, 14);
    const width = 760;
    const height = 390;
    const radius = Math.min(150, 44 + states.length * 9);
    const nodes = states.map((id, index) => {
      const angle = -Math.PI / 2 + (index * Math.PI * 2) / Math.max(states.length, 1);
      return {
        id,
        x: width / 2 + Math.cos(angle) * radius * 1.45,
        y: height / 2 + Math.sin(angle) * radius,
      };
    });
    const positions = new Map(nodes.map((node) => [node.id, node]));
    const edges = items
      .filter((item) => positions.has(item.from) && positions.has(item.to))
      .sort((left, right) => right.count - left.count)
      .slice(0, 36)
      .map((item) => ({ ...item, source: positions.get(item.from), target: positions.get(item.to) }));
    return { width, height, nodes, edges };
  }

  function cellColor(item) {
    if (!item) return "transparent";
    const alpha = Math.min(0.88, 0.12 + item.probability * 1.5);
    return "rgba(36, 157, 107, " + alpha + ")";
  }

  function edgeVisible(edge) {
    return !selectedNode || edge.from === selectedNode || edge.to === selectedNode;
  }

  function nodeKeydown(event, node) {
    if (event.key === "Enter" || event.key === " ") {
      event.preventDefault();
      selectedNode = selectedNode === node ? "" : node;
    }
  }

  let lanes = $derived(buildLanes(trace));
  let matrix = $derived(buildMatrix(transitions));
  let graph = $derived(buildGraph(transitions));
</script>

{#if mode === "trace"}
  <div class="swimlane">
    <div class="visual-head">
      <strong>Agent swimlane</strong>
      <span>{lanes.length} {lanes.length === 1 ? "agent" : "agents"}</span>
    </div>
    {#if lanes.length}
      <div class="lane-scroll">
        <div class="lane-canvas">
          {#each lanes as lane (lane.agent)}
            <div class="lane-row">
              <div class="lane-label">
                <strong>{lane.agent}</strong>
                {#if lane.parent}<small>child of {lane.parent}</small>{/if}
              </div>
              <div class="lane-track">
                {#each lane.blocks as block (block.id)}
                  <button
                    class="lane-block category-{block.category}"
                    class:failed={block.status === "error"}
                    style:left={block.left + "%"}
                    style:width={block.width + "%"}
                    title={block.name + " · " + block.status + (block.duration ? " · " + block.duration + " ms" : "")}
                  >
                    <span>{block.name}</span>
                  </button>
                {/each}
              </div>
            </div>
          {/each}
        </div>
      </div>
      <div class="lane-legend">
        <span><i class="legend-read"></i>Read</span>
        <span><i class="legend-write"></i>Write</span>
        <span><i class="legend-command"></i>Command</span>
        <span><i class="legend-network"></i>Network</span>
        <span><i class="legend-error"></i>Error</span>
      </div>
    {:else}
      <div class="visual-empty">No timed tool calls in this trace.</div>
    {/if}
  </div>
{:else}
  <div class="transition-visual">
    <div class="visual-head">
      <strong>Transition model</strong>
      <div class="view-switch" aria-label="Transition visualization">
        <button class:active={transitionView === "matrix"} onclick={() => (transitionView = "matrix")}>Matrix</button>
        <button class:active={transitionView === "graph"} onclick={() => (transitionView = "graph")}>Graph</button>
      </div>
    </div>

    {#if transitionView === "matrix"}
      {#if matrix.states.length}
        <div class="matrix-scroll">
          <div class="matrix-grid" style:grid-template-columns={"minmax(110px, 1.4fr) repeat(" + matrix.states.length + ", minmax(54px, 1fr))"}>
            <div class="matrix-corner">FROM / TO</div>
            {#each matrix.states as state (state)}
              <div class="matrix-column" title={state}>{state}</div>
            {/each}
            {#each matrix.states as from (from)}
              <div class="matrix-row-label" title={from}>{from}</div>
              {#each matrix.states as to (to)}
                {@const item = matrix.cells.get(from + "\u0000" + to)}
                <button
                  class:has-value={item}
                  class="matrix-cell"
                  style:background={cellColor(item)}
                  title={item ? from + " -> " + to + " · " + (item.probability * 100).toFixed(1) + "% · " + item.count + " observations" : from + " -> " + to + " · no observations"}
                  onclick={() => (selectedEdge = item || null)}
                >
                  {item ? (item.probability * 100).toFixed(0) : ""}
                </button>
              {/each}
            {/each}
          </div>
        </div>
        {#if selectedEdge}
          <div class="selection-detail">
            <strong>{selectedEdge.from} -> {selectedEdge.to}</strong>
            <span>{(selectedEdge.probability * 100).toFixed(1)}% probability</span>
            <span>{selectedEdge.count} observations</span>
            <span>{selectedEdge.sourceTotal} source support</span>
          </div>
        {/if}
      {:else}
        <div class="visual-empty">No transition data.</div>
      {/if}
    {:else if graph.nodes.length}
      <div class="graph-wrap">
        <svg viewBox={"0 0 " + graph.width + " " + graph.height} role="img" aria-label="Tool transition graph">
          <defs>
            <marker id="behavior-arrow" viewBox="0 0 10 10" refX="22" refY="5" markerWidth="5" markerHeight="5" orient="auto-start-reverse">
              <path d="M 0 0 L 10 5 L 0 10 z"></path>
            </marker>
          </defs>
          {#each graph.edges as edge (edge.from + ":" + edge.to)}
            <line
              class:muted={!edgeVisible(edge)}
              class="graph-edge"
              x1={edge.source.x}
              y1={edge.source.y}
              x2={edge.target.x}
              y2={edge.target.y}
              stroke-width={Math.max(1, Math.min(7, 1 + edge.probability * 8))}
              marker-end="url(#behavior-arrow)"
            >
              <title>{edge.from} -> {edge.to}: {(edge.probability * 100).toFixed(1)}%</title>
            </line>
          {/each}
          {#each graph.nodes as node (node.id)}
            <g
              class:active={selectedNode === node.id}
              class:muted={selectedNode && selectedNode !== node.id && !graph.edges.some((edge) => edgeVisible(edge) && (edge.from === node.id || edge.to === node.id))}
              class="graph-node"
              role="button"
              tabindex="0"
              aria-label={"Filter graph by " + node.id}
              onclick={() => (selectedNode = selectedNode === node.id ? "" : node.id)}
              onkeydown={(event) => nodeKeydown(event, node.id)}
              transform={"translate(" + node.x + " " + node.y + ")"}
            >
              <circle r={node.id === "START" || node.id === "END" ? 22 : 18}></circle>
              <text y="34" text-anchor="middle">{node.id}</text>
            </g>
          {/each}
        </svg>
        <div class="graph-detail">
          <span>{selectedNode || "All tools"}</span>
          <strong>{graph.edges.filter(edgeVisible).length} visible transitions</strong>
          {#if selectedNode}<button onclick={() => (selectedNode = "")}>Clear filter</button>{/if}
        </div>
      </div>
    {:else}
      <div class="visual-empty">No transition data.</div>
    {/if}
  </div>
{/if}

<style>
  .visual-head{display:flex;align-items:center;justify-content:space-between;gap:.75rem;min-height:2.7rem;padding:.55rem .85rem;border-bottom:1px solid var(--border)}
  .visual-head strong{font-size:.76rem}.visual-head>span{font-size:.68rem;color:var(--text-secondary)}
  .swimlane{border-bottom:1px solid var(--border);background:var(--bg)}
  .lane-scroll,.matrix-scroll{overflow:auto}
  .lane-canvas{min-width:740px;padding:.45rem 0}
  .lane-row{display:grid;grid-template-columns:105px minmax(600px,1fr);min-height:46px;align-items:center}
  .lane-label{padding:.45rem .75rem;text-align:right;min-width:0}.lane-label strong{display:block;font-size:.7rem;overflow:hidden;text-overflow:ellipsis}.lane-label small{display:block;font-size:.6rem;color:var(--text-muted);margin-top:.1rem}
  .lane-track{position:relative;height:28px;margin-right:.85rem;border-left:1px solid var(--border);background:repeating-linear-gradient(90deg,transparent 0,transparent calc(10% - 1px),var(--border) 10%)}
  .lane-block{position:absolute;top:4px;height:20px;min-width:4px;border:0;border-radius:2px;background:#777;color:#fff;padding:0 4px;overflow:hidden;cursor:default;text-align:left}
  .lane-block span{display:block;font-size:9px;line-height:20px;white-space:nowrap;overflow:hidden;text-overflow:ellipsis}
  .category-read{background:#3478a8}.category-write{background:#268f68}.category-command{background:#7867a8}.category-network{background:#b9792d}.category-delegation{background:#6c7580}.lane-block.failed{background:#c84d4d;z-index:2}
  .lane-legend{display:flex;justify-content:flex-end;gap:.8rem;flex-wrap:wrap;padding:.45rem .85rem;border-top:1px solid var(--border);font-size:.62rem;color:var(--text-secondary)}
  .lane-legend span{display:flex;align-items:center;gap:.3rem}.lane-legend i{width:8px;height:8px;border-radius:2px}.legend-read{background:#3478a8}.legend-write{background:#268f68}.legend-command{background:#7867a8}.legend-network{background:#b9792d}.legend-error{background:#c84d4d}
  .transition-visual{min-width:0}.view-switch{display:flex;border:1px solid var(--border);border-radius:4px;overflow:hidden}.view-switch button{border:0;border-right:1px solid var(--border);background:transparent;color:var(--text-secondary);font-size:.66rem;padding:.32rem .58rem;cursor:pointer}.view-switch button:last-child{border-right:0}.view-switch button.active{background:var(--primary);color:#fff}
  .matrix-grid{display:grid;min-width:720px;padding:.7rem;gap:2px}.matrix-corner,.matrix-column,.matrix-row-label{font-size:.58rem;color:var(--text-secondary);overflow:hidden;text-overflow:ellipsis;white-space:nowrap}.matrix-corner,.matrix-column{height:42px;display:flex;align-items:flex-end;padding:0 .2rem .2rem}.matrix-column{writing-mode:vertical-rl;transform:rotate(180deg);align-items:center}.matrix-row-label{display:flex;align-items:center;padding-right:.45rem}
  .matrix-cell{aspect-ratio:1;min-height:32px;border:1px solid color-mix(in srgb,var(--border) 70%,transparent);border-radius:2px;color:transparent;font-size:.58rem;cursor:pointer}.matrix-cell.has-value{color:#fff;text-shadow:0 1px 1px rgba(0,0,0,.35)}.matrix-cell:hover,.matrix-cell:focus-visible{outline:2px solid var(--text);outline-offset:0;z-index:1}
  .selection-detail{display:flex;align-items:center;gap:1rem;flex-wrap:wrap;padding:.65rem .85rem;border-top:1px solid var(--border);font-size:.68rem}.selection-detail span{color:var(--text-secondary)}
  .graph-wrap{min-height:390px;position:relative;overflow:hidden}.graph-wrap svg{display:block;width:100%;height:auto;min-height:330px;max-height:480px;background:var(--bg)}
  .graph-edge{stroke:color-mix(in srgb,var(--primary) 65%,var(--text-secondary));opacity:.58;transition:opacity .15s}.graph-edge.muted{opacity:.06}.graph-node{cursor:pointer;transition:opacity .15s}.graph-node circle{fill:var(--surface);stroke:var(--primary);stroke-width:2}.graph-node text{fill:var(--text);font-size:10px;pointer-events:none}.graph-node.active circle{fill:var(--primary);stroke:var(--text)}.graph-node.muted{opacity:.18}.graph-node:focus-visible circle{stroke:var(--text);stroke-width:4}
  .graph-wrap marker path{fill:var(--primary)}.graph-detail{position:absolute;left:.75rem;bottom:.65rem;display:flex;align-items:center;gap:.65rem;background:color-mix(in srgb,var(--surface) 92%,transparent);border:1px solid var(--border);padding:.42rem .6rem;border-radius:4px;font-size:.65rem}.graph-detail span{color:var(--text-secondary)}.graph-detail button{border:0;background:none;color:var(--primary);font-size:.64rem;cursor:pointer}
  .visual-empty{min-height:9rem;display:flex;align-items:center;justify-content:center;color:var(--text-secondary);font-size:.75rem}
  @media(max-width:620px){.lane-row{grid-template-columns:82px minmax(600px,1fr)}.lane-label{padding-left:.35rem;padding-right:.5rem}.selection-detail{gap:.5rem}.graph-wrap svg{min-width:620px}.graph-wrap{overflow:auto}.graph-detail{position:sticky;width:max-content}}
</style>
