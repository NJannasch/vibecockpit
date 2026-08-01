<script>
  import { onMount, onDestroy, tick } from "svelte";
  import { Terminal } from "@xterm/xterm";
  import "@xterm/xterm/css/xterm.css";
  import { createTerminal, fetchTerminals, closeTerminal, updateTerminal } from "../lib/api.js";

  let { sessions = [], target = null, onchat } = $props();
  let consumedTarget = "";
  let terminals = $state([]);
  let activeId = $state("");
  let activeNode = $state(null);
  let loading = $state(true);
  let error = $state("");
  let showPicker = $state(false);
  let sessionFilter = $state("");
  let closingId = $state("");
  let terminalInstance = null;
  let socket = null;

  let visibleSessions = $derived.by(() => {
    const q = sessionFilter.trim().toLowerCase();
    if (!q) return sessions.slice(0, 24);
    return sessions.filter((session) => [session.projectName, session.provider, session.projectPath, session.id].some((value) => String(value || "").toLowerCase().includes(q))).slice(0, 24);
  });

  const theme = {
    background: "#111827",
    foreground: "#d7dee8",
    cursor: "#62d8a5",
    selectionBackground: "#334155",
  };

  async function load() {
    loading = true;
    try {
      const result = await fetchTerminals();
      terminals = result.terminals || [];
      if (!activeId && terminals.length) activeId = terminals[0].id;
      if (activeId && !terminals.some((item) => item.id === activeId)) {
        activeId = terminals[0]?.id || "";
      }
      error = "";
    } catch (err) {
      error = err?.message || "Terminal workspace unavailable";
    } finally {
      loading = false;
    }
  }

  async function openSession(session) {
    try {
      const info = await createTerminal(session.id, session.provider, session.model);
      terminals = [...terminals.filter((item) => item.id !== info.id), info];
      activeId = info.id;
      await tick();
      connectActive();
    } catch (err) {
      error = err?.message || "Could not open terminal";
    }
  }
  function discussTerminal(item) { onchat?.({ id: item.sessionId || item.id, provider: item.provider, summary: item.name || item.projectName || item.sessionId, projectName: item.projectName, projectPath: item.projectPath }); }

  $effect(() => {
    const next = target;
    if (next?.id && next.id !== consumedTarget) {
      const session = sessions.find((item) => item.id === next.id && (!next.provider || item.provider === next.provider));
      if (session) {
        consumedTarget = next.id;
        openSession(session);
      }
    }
  });

  function disposeActive() {
    if (socket) {
      socket.close();
      socket = null;
    }
    if (terminalInstance) {
      terminalInstance.dispose();
      terminalInstance = null;
    }
  }

  function connectActive() {
    disposeActive();
    const info = terminals.find((item) => item.id === activeId);
    if (!info || !activeNode) return;
    const term = new Terminal({ convertEol: true, cursorBlink: true, fontSize: 13, theme });
    term.open(activeNode);
    terminalInstance = term;
    const scheme = location.protocol === "https:" ? "wss:" : "ws:";
    const ws = new WebSocket(scheme + "//" + location.host + "/api/terminals/" + encodeURIComponent(info.id) + "/ws");
    ws.binaryType = "arraybuffer";
    socket = ws;
    ws.onopen = () => {
      ws.send(JSON.stringify({ type: "resize", rows: term.rows, cols: term.cols }));
      term.focus();
    };
    ws.onmessage = async (event) => {
      if (typeof event.data === "string") {
        term.write(event.data);
      } else {
        if (event.data instanceof ArrayBuffer) {
          term.write(new Uint8Array(event.data));
        } else if (event.data instanceof Blob) {
          term.write(new Uint8Array(await event.data.arrayBuffer()));
        }
      }
    };
    ws.onerror = () => {
      error = "Terminal connection failed";
    };
    ws.onclose = () => {
      if (socket === ws) socket = null;
      load();
    };
    term.onData((data) => {
      if (ws.readyState === WebSocket.OPEN) {
        ws.send(JSON.stringify({ type: "input", data }));
      }
    });
    term.onResize(({ rows, cols }) => {
      if (ws.readyState === WebSocket.OPEN) {
        ws.send(JSON.stringify({ type: "resize", rows, cols }));
      }
    });
  }

  async function selectTerminal(id) {
    activeId = id;
    await tick();
    connectActive();
  }

  async function close(id, terminate = true) {
    try {
      await closeTerminal(id, terminate);
      if (id === activeId) {
        disposeActive();
        activeId = "";
      }
      await load();
      await tick();
      if (activeId) connectActive();
    } catch (err) {
      error = err?.message || "Could not close terminal";
    }
  }

  async function rename(id, current) {
    const name = window.prompt("Terminal tab name", current || "");
    if (name === null) return;
    try {
      await updateTerminal(id, { name });
      await load();
    } catch (err) { error = err?.message || "Could not rename terminal"; }
  }

  async function move(id, delta) {
    try {
      await updateTerminal(id, { move: delta });
      await load();
    } catch (err) { error = err?.message || "Could not reorder terminals"; }
  }

  onMount(async () => {
    await load();
    await tick();
    if (activeId) connectActive();
  });

  onDestroy(disposeActive);
</script>

<div class="terminal-workspace">
  <div class="terminal-toolbar">
    <div>
      <div class="terminal-kicker">PTY WORKSPACE</div>
      <h2>Web terminals</h2>
      <p>Resume local and SSH sessions in persistent browser tabs.</p>
    </div>
    <div class="terminal-toolbar-actions"><button class="btn btn-sm btn-primary" onclick={() => { showPicker = !showPicker; }}>＋ New tab</button><button class="btn btn-sm" onclick={load} disabled={loading} title="Refresh terminal list">↻ Refresh</button></div>
  </div>

  {#if error}<div class="terminal-error">{error}</div>{/if}

  <div class="terminal-tabs" role="tablist" aria-label="Open terminals">
    {#each terminals as item (item.id)}
      <div class:active={item.id === activeId} class="terminal-tab">
        <button role="tab" aria-selected={item.id === activeId} onclick={() => selectTerminal(item.id)}>
          <span class="terminal-status" class:exited={item.state !== "running"}></span>
          <span>{item.name || item.projectName || item.sessionId}</span>
          <small>{item.host || "local"}</small>
          {#if item.unread}<b title="Unread output">●</b>{/if}
        </button>
        <button class="terminal-tab-close" onclick={(event) => { event.stopPropagation(); closingId = closingId === item.id ? "" : item.id; }} aria-label="Terminal actions" title="Detach or terminate">⋯</button>
      </div>
      {#if closingId === item.id}
        <div class="terminal-actions" role="menu">
          <button onclick={() => { rename(item.id, item.name || item.projectName || item.sessionId); closingId = ""; }}>Rename</button>
          <button onclick={() => { discussTerminal(item); closingId = ""; }}>Chat</button>
          <button onclick={() => { move(item.id, -1); closingId = ""; }} title="Move tab left">←</button>
          <button onclick={() => { move(item.id, 1); closingId = ""; }} title="Move tab right">→</button>
          <button onclick={() => { close(item.id, false); closingId = ""; }}>Detach</button>
          <button class="danger" onclick={() => { close(item.id, true); closingId = ""; }}>Terminate</button>
        </div>
      {/if}
    {/each}
    {#if terminals.length === 0}<span class="terminal-no-tabs">No open terminals</span>{/if}
  </div>

  {#if showPicker || !activeId}
    <div class="terminal-picker-bar">
      <div class="terminal-picker-title"><strong>Open another session</strong><span>Choose a session to add as a tab.</span></div>
      <input aria-label="Filter sessions" placeholder="Filter sessions by provider, project, path, or id" bind:value={sessionFilter} />
      {#if activeId}<button class="btn btn-sm" onclick={() => { showPicker = false; }}>Close</button>{/if}
    </div>
    {#if showPicker}
      <div class="terminal-session-picker terminal-picker-list">
        {#each visibleSessions as session (session.provider + ":" + session.id)}
          <button class="terminal-session" onclick={() => { openSession(session); showPicker = false; }}>
            <span>{session.projectName || session.id}</span>
            <small>{session.provider} · {session.projectPath || "project unavailable"}</small>
          </button>
        {:else}<span>No matching indexed sessions.</span>{/each}
      </div>
    {/if}
  {/if}

  <div class="terminal-pane">
    {#if activeId}
      <div class="terminal-canvas" bind:this={activeNode}></div>
    {:else}
      <div class="terminal-empty">
        <strong>Open a session in the web terminal</strong>
        <span>Choose a local or SSH session below.</span>
        <div class="terminal-session-picker">
          {#each visibleSessions as session (session.provider + ":" + session.id)}
            <button class="terminal-session" onclick={() => { openSession(session); showPicker = false; }}>
              <span>{session.projectName || session.id}</span>
              <small>{session.provider} · {session.projectPath || "project unavailable"}</small>
            </button>
          {:else}
            <span>No matching indexed sessions.</span>
          {/each}
        </div>
      </div>
    {/if}
  </div>
</div>

<style>
  .terminal-workspace{min-height:calc(100vh - 8rem);display:flex;flex-direction:column;gap:.8rem}
  .terminal-toolbar-actions{display:flex;gap:.4rem;align-items:center}
  .terminal-picker-bar{display:flex;gap:.7rem;align-items:center;padding:.6rem .7rem;background:var(--surface);border:1px solid var(--border);border-bottom:0}
  .terminal-picker-title{display:flex;flex-direction:column;gap:.12rem;min-width:13rem;font-size:.76rem}.terminal-picker-title span{color:var(--text-muted);font-size:.68rem}
  .terminal-picker-bar input{flex:1;min-width:12rem;padding:.45rem .6rem;background:var(--surface-active);border:1px solid var(--border);color:var(--text);font-size:.78rem}
  .terminal-toolbar{display:flex;justify-content:space-between;align-items:flex-start;gap:1rem}
  .terminal-kicker{font-size:.65rem;letter-spacing:.12em;color:var(--primary);font-weight:700}
  .terminal-toolbar h2{margin:.15rem 0;font-size:1.2rem}
  .terminal-toolbar p{margin:0;color:var(--text-secondary);font-size:.78rem}
  .terminal-error{padding:.6rem .8rem;border:1px solid color-mix(in srgb,var(--danger) 40%,transparent);color:var(--danger);font-size:.78rem}
  .terminal-tabs{display:flex;gap:.25rem;align-items:stretch;overflow:auto;border-bottom:1px solid var(--border)}
  .terminal-tab{display:flex;align-items:center;background:var(--surface);border:1px solid var(--border);border-bottom:0;min-width:11rem}
  .terminal-tab.active{background:#111827;color:#d7dee8;border-color:#334155}
  .terminal-tab button:first-child{display:flex;align-items:center;gap:.38rem;min-width:0;flex:1;padding:.55rem .65rem;border:0;background:none;color:inherit;text-align:left;cursor:pointer;font-size:.75rem}
  .terminal-tab small{color:#94a3b8;white-space:nowrap;font-size:.63rem}
  .terminal-tab b{color:var(--warning);font-size:.6rem}
  .terminal-tab-close{border:0;background:none;color:inherit;opacity:.65;padding:.4rem .55rem;cursor:pointer;font-size:1rem}
  .terminal-actions{display:flex;align-items:center;gap:.2rem;padding:.25rem;background:var(--surface);border:1px solid var(--border);border-bottom:0}
  .terminal-actions button{border:0;background:transparent;color:var(--text-secondary);font-size:.68rem;padding:.3rem .4rem;cursor:pointer}
  .terminal-actions button:hover{color:var(--text);background:var(--surface-hover)}
  .terminal-actions .danger{color:var(--danger)}
  .terminal-status{width:.42rem;height:.42rem;border-radius:50%;background:var(--success);flex:none}
  .terminal-status.exited{background:var(--text-muted)}
  .terminal-no-tabs{padding:.6rem;color:var(--text-muted);font-size:.75rem}
  .terminal-pane{min-height:32rem;flex:1;background:#111827;border:1px solid #334155;overflow:hidden}
  .terminal-canvas{height:100%;min-height:32rem;padding:.65rem}
  .terminal-empty{min-height:32rem;display:flex;flex-direction:column;align-items:center;justify-content:center;gap:.4rem;color:#94a3b8;font-size:.8rem}
  .terminal-empty strong{color:#d7dee8;font-size:1rem}
  .terminal-picker-list{width:auto;max-height:15rem;overflow:auto;margin:0;padding:.7rem;background:var(--surface);border:1px solid var(--border);border-top:0}
  .terminal-session-picker{width:min(48rem,90%);display:grid;grid-template-columns:repeat(auto-fit,minmax(14rem,1fr));gap:.4rem;margin-top:.8rem}
  .terminal-session{display:flex;flex-direction:column;gap:.18rem;text-align:left;padding:.65rem;background:#1e293b;border:1px solid #334155;color:#d7dee8;cursor:pointer}
  .terminal-session:hover{border-color:#62d8a5}
  .terminal-session small{color:#94a3b8;white-space:nowrap;overflow:hidden;text-overflow:ellipsis}
  @media(max-width:700px){.terminal-toolbar{flex-direction:column}.terminal-toolbar-actions{width:100%}.terminal-picker-bar{align-items:stretch;flex-direction:column}.terminal-picker-title{min-width:0}.terminal-picker-bar input{min-width:0}.terminal-pane,.terminal-canvas,.terminal-empty{min-height:24rem}}
</style>
