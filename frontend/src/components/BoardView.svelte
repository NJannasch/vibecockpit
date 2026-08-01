<script>
  import { onMount } from "svelte";
  import { requestJSON, fetchBoards, fetchBoard, createBoard, addBoardTask, updateBoardTask, deleteBoardTask, deleteBoard, moveTaskToBoard, runBoardTask, fetchConfig, fetchSessions, seedDemoBoard, fetchWebhookConfigs, fetchWebhookDeliveries, fetchTemplates, bulkAddTasks, saveBoardSettings } from "../lib/api.js";
  import { relativeTime, providerColors } from "../lib/utils.js";
  import { createPoller } from "../lib/polling.js";
  import { modelsForTool as pickModels } from "../lib/models.js";

  let { sessions = [], initialBoard = "", onchat } = $props();

  let boards = $state([]);
  let activeBoard = $state(null);
  let loading = $state(true);
  let showCreateBoard = $state(false);
  let showAddTask = $state(false);
  let selectedTask = $state(null);
  let availableProviders = $state([]);
  let modelsByProvider = $state({});
  let allModels = $state([]);
  let knownProjects = $state([]);
  let customProject = $state(false);

  function modelsForTool(tool) {
    return pickModels(modelsByProvider, allModels, tool);
  }

  let newBoardName = $state("");
  let newBoardProject = $state("");
  let newTaskTitle = $state("");
  let newTaskPriority = $state("medium");
  let newTaskDescription = $state("");
  let newTaskTool = $state("");
  let newTaskModel = $state("");
  let newTaskRole = $state("");
  let newTaskTemplate = $state("");

  let templates = $state({});
  let roleNames = $state([]);

  let showBulkAdd = $state(false);
  let bulkTitles = $state("");
  let bulkTemplate = $state("");
  let bulkRole = $state("");
  let bulkPriority = $state("medium");
  let bulkClaim = $state(true);
  let bulkBusy = $state(false);

  // Playbook selection pre-fills the add-task form; the user can still
  // edit everything before creating. Explicit form values win.
  function applyTemplateToForm() {
    const t = templates[newTaskTemplate];
    if (!t) return;
    if (t.role) newTaskRole = t.role;
    if (t.tool) newTaskTool = t.tool;
    if (t.model) newTaskModel = t.model;
    if (t.priority) newTaskPriority = t.priority;
    if (t.description && !newTaskDescription.trim()) newTaskDescription = t.description;
  }

  async function doBulkAdd() {
    const titles = bulkTitles.split("\n").map(l => l.trim()).filter(Boolean);
    if (titles.length === 0) return;
    bulkBusy = true;
    try {
      await bulkAddTasks(activeBoard.name, {
        titles,
        template: bulkTemplate,
        role: bulkRole,
        priority: bulkPriority,
        claim: bulkClaim,
      });
      showBulkAdd = false;
      bulkTitles = "";
      await load();
      await selectBoard(activeBoard.name);
    } catch (e) {
      alert(e.message || "Bulk add failed");
    } finally {
      bulkBusy = false;
    }
  }

  let agentRuns = $state({});
  let dragTask = $state(null);
  let dragOverCol = $state(null);
  let showArchived = $state(false);
  let filterPriority = $state("");
  let searchQuery = $state("");

  let showWebhooks = $state(false);
  let webhookConfigs = $state([]);
  let webhookDeliveries = $state([]);
  let demoSeeding = $state(false);
  let demoError = $state("");

  async function doSeedDemo() {
    demoSeeding = true;
    demoError = "";
    try {
      await seedDemoBoard();
      await load();
      await selectBoard("demo");
    } catch (e) {
      demoError = e.message || "Could not seed demo board (exists already?)";
    } finally {
      demoSeeding = false;
    }
  }

  async function loadWebhooks() {
    try {
      [webhookConfigs, webhookDeliveries] = await Promise.all([
        fetchWebhookConfigs(),
        fetchWebhookDeliveries(),
      ]);
    } catch { webhookConfigs = []; webhookDeliveries = []; }
  }

  // ── Board automation (rules + setup/env) ──
  let rulesDraft = $state([]);
  let setupDraft = $state("");
  let envDraft = $state("");
  let defToolDraft = $state("");
  let defModelDraft = $state("");
  let autoReviewDraft = $state(false);
  let statusCommentsDraft = $state(false);
  let settingsBusy = $state(false);
  let settingsMsg = $state("");

  function openAutomation() {
    showWebhooks = true;
    loadWebhooks();
    rulesDraft = (activeBoard?.rules || []).map((r) => ({
      on: r.on || "",
      if: r.if || "",
      move: r.then?.move || "",
      setRole: r.then?.setRole || "",
      comment: r.then?.comment || "",
      createTask: r.then?.createTask || "",
      webhookOut: r.then?.webhookOut || "",
    }));
    setupDraft = activeBoard?.setup || "";
    envDraft = (activeBoard?.env || []).join(", ");
    defToolDraft = activeBoard?.defaults?.tool || "";
    defModelDraft = activeBoard?.defaults?.model || "";
    autoReviewDraft = !!activeBoard?.autoReview;
    statusCommentsDraft = !!activeBoard?.statusComments;
    settingsMsg = "";
  }

  function addRuleRow() {
    rulesDraft = [...rulesDraft, { on: "", if: "", move: "", setRole: "", comment: "", createTask: "", webhookOut: "" }];
  }

  function removeRuleRow(i) {
    rulesDraft = rulesDraft.filter((_, j) => j !== i);
  }

  async function saveAutomation() {
    settingsBusy = true;
    settingsMsg = "";
    try {
      const rules = rulesDraft
        .filter((r) => r.on.trim())
        .map((r) => ({
          on: r.on.trim(),
          if: r.if.trim() || undefined,
          then: {
            move: r.move || undefined,
            setRole: r.setRole || undefined,
            comment: r.comment.trim() || undefined,
            createTask: r.createTask.trim() || undefined,
            webhookOut: r.webhookOut.trim() || undefined,
          },
        }));
      await saveBoardSettings(activeBoard.name, {
        setup: setupDraft.trim(),
        env: envDraft.split(",").map((x) => x.trim()).filter(Boolean),
        rules,
        defaults: { tool: defToolDraft, model: defModelDraft.trim() },
        autoReview: autoReviewDraft,
        statusComments: statusCommentsDraft,
      });
      settingsMsg = "saved";
      await load();
    } catch (e) {
      settingsMsg = e.message;
    } finally {
      settingsBusy = false;
    }
  }

  async function loadTemplates() {
    try {
      const data = await fetchTemplates();
      templates = data.templates || {};
      roleNames = data.roles || [];
    } catch { templates = {}; roleNames = []; }
  }

  const defaultColumns = ["backlog", "claimed", "in-progress", "review", "done"];

  const columnLabels = {
    "backlog": "Backlog",
    "claimed": "Claimed",
    "in-progress": "Working",
    "review": "Review",
    "done": "Done",
  };

  const priorityColors = {
    "high": "var(--danger)",
    "medium": "var(--warning, #f59e0b)",
    "low": "var(--text-muted)",
  };

  function columns() {
    return activeBoard?.columns?.length ? activeBoard.columns : defaultColumns;
  }

  function matchesSearch(t) {
    if (!searchQuery) return true;
    const q = searchQuery.toLowerCase();
    return [t.id, t.title, t.description, t.tool, t.model, t.priority, t.claimedBy, t.summary, t.createdBy]
      .some(v => v && v.toLowerCase().includes(q));
  }

  function tasksByColumn(col) {
    return (activeBoard?.tasks || []).filter(t => {
      if (t.status !== col || t.status === "archived") return false;
      if (filterPriority && t.priority !== filterPriority) return false;
      if (!matchesSearch(t)) return false;
      return true;
    });
  }

  function totalCost() {
    return (activeBoard?.tasks || [])
      .filter(t => t.cost > 0)
      .reduce((sum, t) => sum + t.cost, 0);
  }

  async function load() {
    try {
      boards = await fetchBoards();
      const requested = initialBoard ? boards.find((board) => board.name === initialBoard) : null;
      if (requested && !activeBoard) {
        activeBoard = requested;
      } else if (boards.length > 0 && !activeBoard) {
        activeBoard = boards[0];
      } else if (activeBoard) {
        const fresh = boards.find(b => b.name === activeBoard.name);
        if (fresh) activeBoard = fresh;
      }
    } catch { /* ignore */ }
    loading = false;
  }

  async function loadConfig() {
    try {
      const cfg = await fetchConfig();
      availableProviders = (cfg.allProviders || []).map(p => p.id);
    } catch { /* ignore */ }
    try {
      const sessions = await fetchSessions();
      const seen = new Map();
      const provModels = {};
      const allM = new Set();
      for (const s of sessions) {
        if (s.projectPath && !seen.has(s.projectPath)) {
          seen.set(s.projectPath, s.projectName || s.projectPath.split("/").pop());
        }
        if (s.model && s.provider) {
          if (!provModels[s.provider]) provModels[s.provider] = new Set();
          provModels[s.provider].add(s.model);
          allM.add(s.model);
        }
      }
      knownProjects = [...seen.entries()]
        .map(([path, name]) => ({ path, name }))
        .sort((a, b) => a.name.localeCompare(b.name));
      modelsByProvider = Object.fromEntries(
        Object.entries(provModels).map(([k, v]) => [k, [...v].sort()])
      );
      allModels = [...allM].sort();
    } catch { /* ignore */ }
  }

  async function selectBoard(name) {
    try {
      activeBoard = await fetchBoard(name);
    } catch { /* ignore */ }
  }

  async function doCreateBoard() {
    if (!newBoardName.trim()) return;
    try {
      await createBoard(newBoardName.trim(), newBoardProject.trim() || ".");
      showCreateBoard = false;
      customProject = false;
      newBoardName = "";
      newBoardProject = "";
      await load();
      await selectBoard(newBoardName.trim() || boards[boards.length - 1]?.name);
    } catch { /* ignore */ }
  }

  async function doAddTask() {
    if (!newTaskTitle.trim() || !activeBoard) return;
    try {
      await addBoardTask(activeBoard.name, newTaskTitle.trim(), newTaskPriority, newTaskDescription.trim(), newTaskTool, newTaskModel, newTaskRole, newTaskTemplate);
      showAddTask = false;
      newTaskTitle = "";
      newTaskPriority = "medium";
      newTaskDescription = "";
      newTaskTool = "";
      newTaskModel = "";
      newTaskRole = "";
      newTaskTemplate = "";
      await selectBoard(activeBoard.name);
    } catch { /* ignore */ }
  }

  async function moveTask(taskId, newStatus) {
    if (!activeBoard) return;
    try {
      await updateBoardTask(activeBoard.name, taskId, { status: newStatus });
      await selectBoard(activeBoard.name);
    } catch { /* ignore */ }
  }

  async function removeBoard(name) {
    if (!confirm(`Delete board "${name}"? This removes the YAML file permanently.`)) return;
    try {
      await deleteBoard(name);
      if (activeBoard?.name === name) activeBoard = null;
      await load();
    } catch { /* ignore */ }
  }

  let runToast = $state("");

  async function runTask(taskId) {
    if (!activeBoard) return;
    try {
      await runBoardTask(activeBoard.name, taskId);
      runToast = `Agent spawned for "${taskId}"`;
      selectedTask = null;
      setTimeout(() => { runToast = ""; }, 4000);
      setTimeout(() => { selectBoard(activeBoard.name); loadAgentRuns(); }, 2000);
    } catch { runToast = "Failed to spawn agent"; setTimeout(() => { runToast = ""; }, 4000); }
  }

  async function archiveTask(taskId) {
    if (!activeBoard) return;
    try {
      await updateBoardTask(activeBoard.name, taskId, { status: "archived" });
      selectedTask = null;
      await selectBoard(activeBoard.name);
    } catch { /* ignore */ }
  }

  async function deleteTask(taskId) {
    if (!activeBoard) return;
    try {
      await deleteBoardTask(activeBoard.name, taskId);
      selectedTask = null;
      await selectBoard(activeBoard.name);
    } catch { /* ignore */ }
  }

  async function moveToBoard(taskId, toBoard) {
    if (!activeBoard || !toBoard) return;
    try {
      await moveTaskToBoard(activeBoard.name, taskId, toBoard);
      selectedTask = null;
      await selectBoard(activeBoard.name);
    } catch { /* ignore */ }
  }

  async function restoreTask(taskId) {
    if (!activeBoard) return;
    try {
      await updateBoardTask(activeBoard.name, taskId, { status: "backlog" });
      await selectBoard(activeBoard.name);
    } catch { /* ignore */ }
  }

  function archivedTasks() {
    return (activeBoard?.tasks || []).filter(t => t.status === "archived");
  }

  async function updateField(taskId, field, value) {
    if (!activeBoard) return;
    try {
      await updateBoardTask(activeBoard.name, taskId, { [field]: value });
      await selectBoard(activeBoard.name);
      if (selectedTask?.id === taskId) {
        const updated = activeBoard.tasks.find(t => t.id === taskId);
        if (updated) selectedTask = updated;
      }
    } catch { /* ignore */ }
  }

  function handleDragStart(task) {
    dragTask = task;
  }

  function handleDragOver(e, col) {
    e.preventDefault();
    dragOverCol = col;
  }

  function handleDragLeave() {
    dragOverCol = null;
  }

  async function handleDrop(e, col) {
    e.preventDefault();
    dragOverCol = null;
    if (dragTask && dragTask.status !== col) {
      await moveTask(dragTask.id, col);
    }
    dragTask = null;
  }

  function handleDragEnd() {
    dragTask = null;
    dragOverCol = null;
  }

  let activeSessions = $derived(sessions.filter(s => s.isActive).length);
  let totalCostAll = $derived(sessions.reduce((sum, s) => sum + (s.estCostUsd || 0), 0));
  let providerCount = $derived([...new Set(sessions.map(s => s.provider))].length);

  async function loadAgentRuns() {
    try {
      const runs = await requestJSON("/api/agents", {}, "Agent data is unavailable");
      {
        const map = {};
        for (const run of runs) {
          if (run.status === "running") map[run.taskId] = run;
        }
        agentRuns = map;
      }
    } catch { /* ignore */ }
  }

  let agentPoller;
  onMount(() => {
    load();
    loadConfig();
    loadTemplates();
    agentPoller = createPoller(loadAgentRuns, 5000);
  });

  import { onDestroy } from "svelte";
  onDestroy(() => { agentPoller?.stop(); });
</script>

{#if runToast}
  <div class="run-toast">{runToast}</div>
{/if}
<div class="board-page">
  {#if sessions.length > 0}
  <div class="status-bar">
    <div class="status-item"><span class="status-value">{sessions.length}</span><span class="status-label">sessions</span></div>
    <div class="status-item"><span class="status-value" class:status-active={activeSessions > 0}>{activeSessions}</span><span class="status-label">active</span></div>
    <div class="status-item"><span class="status-value">{providerCount}</span><span class="status-label">providers</span></div>
    <div class="status-item"><span class="status-value">${totalCostAll.toFixed(2)}</span><span class="status-label">est. session cost</span></div>
    {#if totalCost() > 0}
    <div class="status-item"><span class="status-value status-cost">${totalCost().toFixed(2)}</span><span class="status-label">est. board cost</span></div>
    {/if}
  </div>
  {/if}
  {#if !loading && boards.length === 0}
    <div class="board-empty">
      <p style="font-size:1.1rem;font-weight:600;margin-bottom:.5rem">Welcome to your board</p>
      <p style="font-size:.85rem;color:var(--text-secondary);margin-bottom:1.2rem">
        Boards track agentic work as kanban tasks — stored as plain YAML files, human-readable and git-trackable.
        Three steps to your first agent run:
      </p>
      <div class="onboard-steps">
        <div class="onboard-step">
          <span class="onboard-num">1</span>
          <div>
            <strong>Create a board</strong>
            <p>Point it at a project directory. Tasks on the board can be picked up by AI agents.</p>
            <button class="btn btn-primary btn-sm" onclick={() => { showCreateBoard = true; }}>Create your first board</button>
          </div>
        </div>
        <div class="onboard-step">
          <span class="onboard-num">2</span>
          <div>
            <strong>Feed it work</strong>
            <p>Add tasks manually, or mirror GitHub issues automatically via <code>github_sync:</code> in your config — or mention <code>@vibecockpit</code> in any issue comment once webhooks are set up.</p>
          </div>
        </div>
        <div class="onboard-step">
          <span class="onboard-num">3</span>
          <div>
            <strong>Let agents work</strong>
            <p>Claim a task (or let the dispatcher do it) — an agent runs it in an isolated worktree and reports back for review. Agents can also drive the board themselves via MCP:</p>
            <pre class="mcp-inline-snippet">{`{"mcpServers":{"vibecockpit":{"command":"vibecockpit","args":["--mcp"]}}}`}</pre>
          </div>
        </div>
      </div>
      <div class="onboard-demo">
        <p style="font-size:.85rem;color:var(--text-secondary)">Just looking around?</p>
        <button class="btn btn-sm" onclick={doSeedDemo} disabled={demoSeeding}>
          {demoSeeding ? "Seeding…" : "Load a demo board"}
        </button>
        {#if demoError}
          <p style="font-size:.78rem;color:var(--danger);margin-top:.4rem">{demoError}</p>
        {/if}
      </div>
    </div>
  {:else}
    <!-- Board list + kanban layout -->
    <div class="board-layout">
      <aside class="board-sidebar">
        <div class="board-sidebar-header">
          <span class="board-sidebar-title">Boards</span>
          <span>
            <button class="btn btn-sm" title="Board automation: rules, setup, webhooks" onclick={openAutomation}>&#9889;</button>
            <button class="btn btn-sm" onclick={() => { showCreateBoard = true; }}>+</button>
          </span>
        </div>
        {#each boards as b (b.name)}
          {@const isActive = activeBoard?.name === b.name}
          {@const activeTasks = (b.tasks || []).filter(t => t.status !== "archived")}
          {@const workingCount = (b.tasks || []).filter(t => t.status === "in-progress").length}
          {@const boardCost = activeTasks.reduce((sum, t) => sum + (t.cost || 0), 0)}
          <div class="board-card-wrap">
            <button class="board-card" class:board-card-active={isActive} onclick={() => selectBoard(b.name)}>
              <div class="board-card-name">{b.name}</div>
              <div class="board-card-project" title={b.project}>{b.project}</div>
              <div class="board-card-stats">
                <span>{activeTasks.length} tasks</span>
                {#if workingCount > 0}
                  <span class="board-card-active-dot">&#9679; {workingCount} active</span>
                {/if}
                {#if boardCost > 0}
                  <span class="board-card-cost">${boardCost.toFixed(2)}</span>
                {/if}
              </div>
            </button>
            <button class="board-card-delete" title="Delete board" onclick={() => removeBoard(b.name)}>&#10005;</button>
          </div>
        {/each}
      </aside>

      <div class="board-main">
        {#if activeBoard}
          <div class="board-header">
            <div class="board-header-left">
              <h2>{activeBoard.name}</h2>
              <span class="board-meta" title={activeBoard.filePath}>{activeBoard.project}</span>
              {#if totalCost() > 0}
                <span class="board-cost" title="Estimated API cost">~${totalCost().toFixed(2)}</span>
              {/if}
            </div>
            <div class="board-header-right">
              <input type="text" class="board-search" placeholder="Search tasks..." bind:value={searchQuery} />
              <div class="board-filters">
                <button class="filter-btn" class:filter-active={!filterPriority} onclick={() => { filterPriority = ""; }}>All</button>
                <button class="filter-btn filter-high" class:filter-active={filterPriority === "high"} onclick={() => { filterPriority = filterPriority === "high" ? "" : "high"; }}>High</button>
                <button class="filter-btn filter-medium" class:filter-active={filterPriority === "medium"} onclick={() => { filterPriority = filterPriority === "medium" ? "" : "medium"; }}>Medium</button>
                <button class="filter-btn filter-low" class:filter-active={filterPriority === "low"} onclick={() => { filterPriority = filterPriority === "low" ? "" : "low"; }}>Low</button>
              </div>
              <button class="btn btn-sm" onclick={() => { showAddTask = true; }}>+ Task</button>
              <button class="btn btn-sm" title="Add many tasks at once" onclick={() => { showBulkAdd = true; }}>++ Bulk</button>
              <button class="btn btn-sm" onclick={load}>Refresh</button>
            </div>
          </div>
    <div class="kanban">
      {#each columns() as col (col)}
        {@const tasks = tasksByColumn(col)}
        <div
          class="kanban-col"
          class:kanban-col-dragover={dragOverCol === col}
          ondragover={(e) => handleDragOver(e, col)}
          ondragleave={handleDragLeave}
          ondrop={(e) => handleDrop(e, col)}
          role="list"
        >
          <div class="kanban-col-header">
            <span class="kanban-col-title">{columnLabels[col] || col}</span>
            <span class="kanban-col-count">{tasks.length}</span>
          </div>
          <div class="kanban-col-body">
            {#each tasks as task (task.id)}
              <div
                class="kanban-card"
                class:kanban-card-dragging={dragTask?.id === task.id}
                draggable="true"
                ondragstart={() => handleDragStart(task)}
                ondragend={handleDragEnd}
                role="listitem"
              >
                <button class="kanban-card-inner" onclick={() => { selectedTask = selectedTask?.id === task.id ? null : task; }}>
                  <div class="kanban-card-top">
                    {#if task.priority}
                      <span class="kanban-priority" style="color:{priorityColors[task.priority] || 'var(--text-muted)'}">{task.priority}</span>
                    {/if}
                    {#if task.cost > 0}
                      <span class="kanban-cost" title="Estimated API cost">~${task.cost.toFixed(2)}</span>
                    {/if}
                  </div>
                  <div class="kanban-card-title">
                    {#if agentRuns[task.id]}<span class="kanban-agent-pulse" title="Agent running · {agentRuns[task.id].elapsed}"></span>{/if}
                    {task.title}
                  </div>
                  {#if task.role}
                    <span class="kanban-role">{task.role}</span>
                  {/if}
                  {#if task.createdBy}
                    <span class="kanban-origin" class:kanban-origin-agent={task.createdBy !== "human"}>{task.createdBy === "human" ? "manual" : task.createdBy}</span>
                  {/if}
                  {#if task.tool || task.claimedBy || task.model}
                    <div class="kanban-card-meta">
                      {#if task.claimedBy}
                        <span class="kanban-claimed">
                          <span class="kanban-dot" style="background:{providerColors[task.claimedBy] || '#888'}"></span>
                          {task.claimedBy}
                        </span>
                      {/if}
                      {#if task.tool}
                        <span class="kanban-tool">
                          <span class="kanban-dot" style="background:{providerColors[task.tool] || '#888'}"></span>
                          {task.tool}
                        </span>
                      {/if}
                      {#if task.model}
                        <span class="kanban-model">{task.model}</span>
                      {/if}
                    </div>
                  {/if}
                  {#if task.completed}
                    <div class="kanban-card-time">{relativeTime(task.completed)}</div>
                  {:else if task.started}
                    <div class="kanban-card-time">started {relativeTime(task.started)}</div>
                  {/if}
                </button>
              </div>
            {/each}
          </div>
        </div>
      {/each}
    </div>

    <div class="board-info-tip">
      <strong>MCP-connected</strong> — AI agents can pull tasks, report progress, and link sessions via MCP.
      Costs are tracked per task based on linked session token usage. Enable MCP in Settings and add <code>.mcp.json</code> to your project.
    </div>

    {#if archivedTasks().length > 0}
      <div class="archived-section">
        <button class="archived-toggle" onclick={() => { showArchived = !showArchived; }}>
          <span class="archived-chevron" class:archived-open={showArchived}>&#9660;</span>
          Archived ({archivedTasks().length})
        </button>
        {#if showArchived}
          <div class="archived-list">
            {#each archivedTasks() as task (task.id)}
              <div class="archived-row">
                <span class="archived-title">{task.title}</span>
                <span class="archived-id">{task.id}</span>
                <button class="btn btn-sm" onclick={() => restoreTask(task.id)}>Restore</button>
                <button class="btn btn-sm btn-danger" onclick={() => deleteTask(task.id)}>Delete</button>
              </div>
            {/each}
          </div>
        {/if}
      </div>
    {/if}

        {/if}
      </div>
    </div>
  {/if}
</div>

<!-- Task Detail Modal -->
{#if selectedTask}
<div class="board-overlay" onclick={() => { selectedTask = null; }} role="dialog" aria-modal="true" tabindex="-1" onkeydown={(e) => { if (e.key === 'Escape') { selectedTask = null; } }}>
  <div class="board-modal task-modal" onclick={(e) => e.stopPropagation()} role="presentation">
    <div class="task-modal-header">
      <div style="display:flex;align-items:center;gap:.5rem">
        <code class="task-modal-id">{selectedTask.id}</code>
        {#if selectedTask.createdBy}
          <span class="kanban-origin" class:kanban-origin-agent={selectedTask.createdBy !== "human"}>{selectedTask.createdBy === "human" ? "manual" : selectedTask.createdBy}</span>
        {/if}
      </div>
      <button class="btn btn-sm" onclick={() => { selectedTask = null; }}>&#10005;</button>
    </div>
    <div class="field">
      <label for="edit-title">Title</label>
      <input id="edit-title" type="text" value={selectedTask.title}
        onchange={(e) => updateField(selectedTask.id, "title", e.target.value)} />
    </div>
    <div style="display:flex;gap:.6rem">
      <div class="field" style="flex:1">
        <label for="edit-status">Status</label>
        <select id="edit-status" value={selectedTask.status} onchange={(e) => updateField(selectedTask.id, "status", e.target.value)}>
          {#each columns() as col (col)}
            <option value={col}>{columnLabels[col] || col}</option>
          {/each}
        </select>
      </div>
      <div class="field" style="flex:1">
        <label for="edit-priority">Priority</label>
        <select id="edit-priority" value={selectedTask.priority || ""} onchange={(e) => updateField(selectedTask.id, "priority", e.target.value)}>
          <option value="">None</option>
          <option value="high">High</option>
          <option value="medium">Medium</option>
          <option value="low">Low</option>
        </select>
      </div>
    </div>
    <div style="display:flex;gap:.6rem">
      <div class="field" style="flex:1">
        <label for="edit-role">Role</label>
        <select id="edit-role" value={selectedTask.role || ""} onchange={(e) => updateField(selectedTask.id, "role", e.target.value)}>
          <option value="">None</option>
          {#each roleNames as r (r)}
            <option value={r}>{r}</option>
          {/each}
        </select>
      </div>
      <div class="field" style="flex:1">
        <label for="edit-tool">Tool</label>
        <select id="edit-tool" value={selectedTask.tool || ""} onchange={(e) => updateField(selectedTask.id, "tool", e.target.value)}>
          <option value="">Board default</option>
          {#each availableProviders as p (p)}
            <option value={p}>{p}</option>
          {/each}
        </select>
      </div>
      <div class="field" style="flex:1">
        <label for="edit-model">Model</label>
        <select id="edit-model" value={selectedTask.model || ""} onchange={(e) => updateField(selectedTask.id, "model", e.target.value)} title="Suggestions come from your session history — not every model works with every tool/account. When in doubt use the default.">
          <option value="">Board default</option>
          {#each modelsForTool(selectedTask.tool || activeBoard?.defaults?.tool) as m (m)}
            <option value={m}>{m}</option>
          {/each}
        </select>
      </div>
    </div>
    {#if selectedTask.externalUrl}
      <div class="task-external">
        <a href={selectedTask.externalUrl} target="_blank" rel="noopener">{selectedTask.externalRef || selectedTask.externalUrl} &#8599;</a>
      </div>
    {/if}
    {#if selectedTask.summary}
      <div class="field">
        <label for="edit-summary">Last agent status</label>
        <textarea id="edit-summary" rows="2" value={selectedTask.summary || ""}
          onchange={(e) => updateField(selectedTask.id, "summary", e.target.value)}></textarea>
      </div>
    {/if}
    <div class="field">
      <label for="edit-desc">Description</label>
      <textarea id="edit-desc" rows="4" value={selectedTask.description || ""}
        onchange={(e) => updateField(selectedTask.id, "description", e.target.value)}
        placeholder="Task details..."></textarea>
    </div>
    <div class="field">
      <label for="edit-acceptance">Acceptance criteria <span style="font-weight:400;color:var(--text-muted)">(one per line, prefix with run: for automated checks)</span></label>
      <textarea id="edit-acceptance" rows="3" value={(selectedTask.acceptance || []).join("\n")}
        onchange={(e) => updateField(selectedTask.id, "acceptance", e.target.value.split("\n").filter(l => l.trim()))}
        placeholder="run: make check&#10;run: go test -race ./...&#10;Login form works correctly"></textarea>
    </div>
    <div style="display:flex;gap:.6rem">
      <div class="field" style="flex:1">
        <label for="edit-maxiter">Max iterations (ralph loop)</label>
        <input id="edit-maxiter" type="number" min="1" max="10" value={selectedTask.maxIterations || 1}
          onchange={(e) => updateField(selectedTask.id, "maxIterations", parseInt(e.target.value) || 1)} />
      </div>
      <div class="field" style="flex:1.4">
        <label for="edit-mcp">MCP servers <span style="font-weight:400;color:var(--text-muted)">(comma-separated, injected into the run)</span></label>
        <input id="edit-mcp" type="text" value={(selectedTask.mcp || []).join(", ")}
          onchange={(e) => updateField(selectedTask.id, "mcp", e.target.value.split(",").map(s => s.trim()).filter(Boolean))}
          placeholder="github, postgres" />
      </div>
      {#if selectedTask.iterations > 0}
        <div class="field" style="flex:1">
          <span style="font-size:.78rem;font-weight:500;color:var(--text-secondary)">Current iteration</span>
          <span style="font-size:.9rem;font-weight:600;padding:.4rem 0;display:block">{selectedTask.iterations} / {selectedTask.maxIterations || 1}</span>
        </div>
      {/if}
    </div>
    <div class="task-modal-meta">
      <div class="task-meta-timestamps">
        {#if selectedTask.createdAt}
          <span title={selectedTask.createdAt}>created {relativeTime(selectedTask.createdAt)}</span>
        {/if}
        {#if selectedTask.updatedAt && selectedTask.updatedAt !== selectedTask.createdAt}
          <span title={selectedTask.updatedAt}>updated {relativeTime(selectedTask.updatedAt)}</span>
        {/if}
        {#if selectedTask.started}
          <span title={selectedTask.started}>started {relativeTime(selectedTask.started)}</span>
        {/if}
        {#if selectedTask.completed}
          <span title={selectedTask.completed}>completed {relativeTime(selectedTask.completed)}</span>
        {/if}
      </div>
      {#if selectedTask.session}
        <div class="task-meta-row"><span class="task-meta-label">Session</span> <code>{selectedTask.session}</code></div>
      {/if}
      {#if selectedTask.sessions?.length}
        <div class="task-meta-row">
          <span class="task-meta-label">Sessions</span>
          <span class="task-sessions">{#each selectedTask.sessions as sid (sid)}<code class="task-session-id">{sid}</code>{/each}</span>
        </div>
      {/if}
      {#if selectedTask.cost > 0}
        <div class="task-meta-row"><span class="task-meta-label">Est. cost</span> <span class="task-cost-value">${selectedTask.cost.toFixed(2)}</span></div>
      {/if}
      {#if selectedTask.summary}
        <div class="task-meta-row" style="flex-direction:column;align-items:stretch">
          <span class="task-meta-label">Agent summary</span>
          <p class="task-detail-desc">{selectedTask.summary}</p>
        </div>
      {/if}
    </div>
    {#if selectedTask.history?.length}
    <div class="task-history">
      <span class="task-history-title">History</span>
      <div class="task-history-list">
        {#each selectedTask.history as h, i (i)}
          <div class="task-history-row">
            <span class="task-history-time" title={h.timestamp}>{relativeTime(h.timestamp)}</span>
            <span class="task-history-action">{h.action}</span>
            <span class="task-history-detail">{h.detail}</span>
            {#if h.by}
              <span class="kanban-origin" class:kanban-origin-agent={h.by !== "human"}>{h.by === "human" ? "manual" : h.by}</span>
            {/if}
          </div>
        {/each}
      </div>
    </div>
    {/if}
    <div class="task-modal-actions">
      {#if boards.length > 1}
        <select class="task-move-select" onchange={(e) => { if (e.target.value) moveToBoard(selectedTask.id, e.target.value); e.target.value = ""; }}>
          <option value="">Move to board...</option>
          {#each boards.filter(b => b.name !== activeBoard?.name) as b (b.name)}
            <option value={b.name}>{b.name}</option>
          {/each}
        </select>
      {/if}
      <button class="btn btn-sm" onclick={() => onchat?.(activeBoard, selectedTask)} title="Discuss this task in Chat">Chat</button>
      {#if selectedTask.status === "backlog" && selectedTask.tool}
        <button class="btn btn-sm btn-primary" onclick={() => runTask(selectedTask.id)} title="Spawn agent on this task">&#9654; Run</button>
      {/if}
      <span style="flex:1"></span>
      {#if selectedTask.status === "archived"}
        <button class="btn btn-sm" onclick={() => restoreTask(selectedTask.id)}>Restore to backlog</button>
        <button class="btn btn-sm btn-danger" onclick={() => deleteTask(selectedTask.id)}>Delete permanently</button>
      {:else}
        <button class="btn btn-sm" onclick={() => archiveTask(selectedTask.id)}>Archive</button>
      {/if}
    </div>
  </div>
</div>
{/if}

<!-- Webhooks & Automation Modal -->
{#if showWebhooks}
<div class="board-overlay" onclick={() => { showWebhooks = false; }} role="dialog" aria-modal="true" tabindex="-1" onkeydown={(e) => { if (e.key === 'Escape') { showWebhooks = false; } }}>
  <div class="board-modal" onclick={(e) => e.stopPropagation()} role="presentation">
    <h3>&#9889; Board automation — {activeBoard?.name}</h3>

    <!-- Transition rules -->
    <div class="field">
      <div class="field-label">Rules — fire on task events</div>
        <p class="field-hint">
          Move tasks through review automatically. Events: <code>task.&lt;column&gt;</code> (e.g. <code>task.review</code>) and <code>webhook.received</code>.
          Conditions are <code>&amp;&amp;</code>-joined terms like <code>task.role == "implement"</code>.
        </p>
        {#each rulesDraft as rule, i (i)}
          <div class="rule-card">
            <div class="rule-line">
              <input type="text" list="rule-events" bind:value={rule.on} placeholder="on: task.review" style="flex:1" />
              <input type="text" bind:value={rule.if} placeholder='if (optional): task.role == "implement"' style="flex:1.4" />
              <button class="link-btn" title="Remove rule" onclick={() => removeRuleRow(i)}>✕</button>
            </div>
            <div class="rule-line">
              <select bind:value={rule.move} title="Move the task">
                <option value="">no move</option>
                {#each columns() as col (col)}
                  <option value={col}>move → {col}</option>
                {/each}
              </select>
              <select bind:value={rule.setRole} title="Set the task's role">
                <option value="">no role change</option>
                {#each roleNames as rn (rn)}
                  <option value={rn}>role → {rn}</option>
                {/each}
              </select>
            </div>
            <div class="rule-line">
              <input type="text" bind:value={rule.comment} placeholder="comment on linked issue/PR (optional)" style="flex:1" />
              <input type="text" bind:value={rule.createTask} placeholder="create follow-up task (optional)" style="flex:1" />
              <input type="text" bind:value={rule.webhookOut} placeholder="POST to URL (optional)" style="flex:1" />
            </div>
          </div>
        {/each}
        <datalist id="rule-events">
          <option value="task.backlog"></option>
          <option value="task.claimed"></option>
          <option value="task.in-progress"></option>
          <option value="task.review"></option>
          <option value="task.done"></option>
          <option value="webhook.received"></option>
        </datalist>
        <button class="btn btn-sm" onclick={addRuleRow}>+ Add rule</button>
    </div>

    <!-- Setup & env -->
    <div class="field" style="margin-top:.8rem">
      <label for="setup-script">Worktree setup script</label>
      <input id="setup-script" type="text" bind:value={setupDraft} placeholder=".vibecockpit/setup.sh (runs in each fresh worktree)" />
      <label for="env-passthrough" style="margin-top:.5rem">Env passthrough</label>
      <input id="env-passthrough" type="text" bind:value={envDraft} placeholder="GH_TOKEN, NPM_TOKEN — variable names forwarded to agent runs" />
      <div class="field-label" style="margin-top:.5rem">Task defaults</div>
      <div style="display:flex;gap:.5rem;align-items:center">
        <select bind:value={defToolDraft} title="Default tool for new tasks" style="flex:1">
          <option value="">no default tool</option>
          {#each availableProviders as p (p)}
            <option value={p}>{p}</option>
          {/each}
        </select>
        <input type="text" bind:value={defModelDraft} placeholder="Default model (optional)" style="flex:1.4" />
        <label style="display:flex;align-items:center;gap:.3rem;font-size:.78rem;color:var(--text-secondary);white-space:nowrap" title="Exposed to rule conditions as board.auto_review">
          <input type="checkbox" bind:checked={autoReviewDraft} /> auto-review flag
        </label>
      </div>
      <label style="display:flex;align-items:center;gap:.4rem;margin-top:.6rem;font-size:.78rem;color:var(--text-secondary)" title="Posts a comment via the gh CLI on the linked GitHub issue/PR when an agent run starts and finishes">
        <input type="checkbox" bind:checked={statusCommentsDraft} />
        comment on the linked GitHub issue/PR when an agent starts and finishes
      </label>
    </div>

    <div class="board-modal-actions" style="justify-content:flex-start">
      <button class="btn btn-primary btn-sm" onclick={saveAutomation} disabled={settingsBusy}>
        {settingsBusy ? "Saving…" : "Save automation"}
      </button>
      {#if settingsMsg}
        <span class="settings-msg" class:settings-err={settingsMsg !== "saved"}>{settingsMsg}</span>
      {/if}
    </div>

    <hr class="automation-sep" />

    {#if webhookConfigs.length === 0}
      <p style="font-size:.85rem;color:var(--text-secondary)">
        No webhooks configured yet. Add one on the <a href="/harness">Harness page</a> to let GitHub push work onto a board
        (new issues, failing CI, <code>@vibecockpit</code> mentions).
      </p>
    {:else}
      <div class="field">
        <div class="field-label">Configured endpoints</div>
        {#each webhookConfigs as wc (wc.name)}
          <div class="webhook-row">
            <div>
              <strong>{wc.name}</strong> <span class="webhook-src">({wc.source})</span> → board <code>{wc.board}</code>
              <div class="webhook-path"><code>{location.origin}{wc.path}</code></div>
            </div>
            <span class="webhook-secret" class:webhook-secret-ok={wc.secretSet}>
              {wc.secretEnv ? (wc.secretSet ? "secret set" : "secret env " + wc.secretEnv + " missing") : "no secret"}
            </span>
          </div>
        {/each}
        <div class="field-hint" style="margin-top:.4rem">
          In your GitHub repo → Settings → Webhooks: payload URL above, content type <code>application/json</code>,
          secret from <code>{webhookConfigs[0].secretEnv || "your secret env var"}</code>,
          events: issues, issue comments, pull requests, review comments, check suites.
        </div>
      </div>
    {/if}

    <div class="field">
      <div class="field-label">Recent deliveries</div>
      {#if webhookDeliveries.length === 0}
        <p style="font-size:.8rem;color:var(--text-muted)">None yet — send a test ping from GitHub to verify.</p>
      {:else}
        <div class="webhook-deliveries">
          {#each webhookDeliveries.slice(0, 10) as d (d.at + d.event)}
            <div class="webhook-delivery">
              <span class="webhook-delivery-status" class:webhook-delivery-ok={d.status === 200}>{d.status}</span>
              <span class="webhook-delivery-event">{d.event}</span>
              <span class="webhook-delivery-detail" title={d.detail}>{d.detail}</span>
              <span class="webhook-delivery-at">{relativeTime(d.at)}</span>
            </div>
          {/each}
        </div>
      {/if}
    </div>

    <div class="board-modal-actions">
      <button class="btn" onclick={loadWebhooks}>Refresh</button>
      <button class="btn btn-primary" onclick={() => { showWebhooks = false; }}>Close</button>
    </div>
  </div>
</div>
{/if}

<!-- Create Board Modal -->
{#if showCreateBoard}
<div class="board-overlay" onclick={() => { showCreateBoard = false; }} role="dialog" aria-modal="true" tabindex="-1" onkeydown={(e) => { if (e.key === 'Escape') { showCreateBoard = false; } }}>
  <div class="board-modal" onclick={(e) => e.stopPropagation()} role="presentation">
    <h3>Create Board</h3>
    <div class="field">
      <label for="board-name">Board name</label>
      <input id="board-name" type="text" bind:value={newBoardName} placeholder="my-project" />
    </div>
    <div class="field">
      <label for="board-project">Project</label>
      {#if customProject || knownProjects.length === 0}
        <input id="board-project" type="text" bind:value={newBoardProject} placeholder="~/Projects/my-project" />
        {#if knownProjects.length > 0}
          <button class="link-btn" style="margin-top:.3rem;font-size:.75rem" onclick={() => { customProject = false; }}>Pick from existing projects</button>
        {/if}
      {:else}
        <select id="board-project" value={newBoardProject} onchange={(e) => {
          if (e.target.value === "__custom__") { customProject = true; newBoardProject = ""; }
          else {
            newBoardProject = e.target.value;
            if (!newBoardName.trim()) newBoardName = knownProjects.find(p => p.path === e.target.value)?.name || "";
          }
        }}>
          <option value="">Select a project...</option>
          {#each knownProjects as p (p.path)}
            <option value={p.path}>{p.name} — {p.path}</option>
          {/each}
          <option value="__custom__">Enter custom path...</option>
        </select>
      {/if}
    </div>
    <div class="board-modal-actions">
      <button class="btn" onclick={() => { showCreateBoard = false; customProject = false; }}>Cancel</button>
      <button class="btn btn-primary" onclick={doCreateBoard} disabled={!newBoardName.trim()}>Create</button>
    </div>
  </div>
</div>
{/if}

<!-- Add Task Modal -->
{#if showAddTask}
<div class="board-overlay" onclick={() => { showAddTask = false; }} role="dialog" aria-modal="true" tabindex="-1" onkeydown={(e) => { if (e.key === 'Escape') { showAddTask = false; } }}>
  <div class="board-modal" onclick={(e) => e.stopPropagation()} role="presentation">
    <h3>Add Task to {activeBoard?.name}</h3>
    {#if Object.keys(templates).length > 0}
      <div class="field">
        <label for="task-template">Playbook (optional)</label>
        <select id="task-template" bind:value={newTaskTemplate} onchange={applyTemplateToForm}>
          <option value="">None — blank task</option>
          {#each Object.keys(templates).sort() as name (name)}
            <option value={name}>{name}</option>
          {/each}
        </select>
        {#if newTaskTemplate && templates[newTaskTemplate]?.acceptance?.length}
          <div class="template-acceptance">
            Acceptance: {#each templates[newTaskTemplate].acceptance as ac, i (i)}<code>{ac}</code>{/each}
          </div>
        {/if}
      </div>
    {/if}
    <div class="field">
      <label for="task-title">Title</label>
      <input id="task-title" type="text" bind:value={newTaskTitle} placeholder="What needs to be done?" />
    </div>
    <div class="field">
      <label for="task-priority">Priority</label>
      <select id="task-priority" bind:value={newTaskPriority}>
        <option value="high">High</option>
        <option value="medium">Medium</option>
        <option value="low">Low</option>
      </select>
    </div>
    <div style="display:flex;gap:.6rem">
      <div class="field" style="flex:1">
        <label for="task-role">Role</label>
        <select id="task-role" bind:value={newTaskRole}>
          <option value="">None</option>
          {#each roleNames as r (r)}
            <option value={r}>{r}</option>
          {/each}
        </select>
      </div>
      <div class="field" style="flex:1">
        <label for="task-tool">Tool</label>
        <select id="task-tool" bind:value={newTaskTool}>
          <option value="">Board default</option>
          {#each availableProviders as p (p)}
            <option value={p}>{p}</option>
          {/each}
        </select>
      </div>
      <div class="field" style="flex:1">
        <label for="task-model">Model</label>
        <select id="task-model" bind:value={newTaskModel} title="Suggestions come from your session history — not every model works with every tool/account. When in doubt use the default.">
          <option value="">Board default</option>
          {#each modelsForTool(newTaskTool || activeBoard?.defaults?.tool) as m (m)}
            <option value={m}>{m}</option>
          {/each}
        </select>
      </div>
    </div>
    <div class="field">
      <label for="task-desc">Description (optional)</label>
      <textarea id="task-desc" bind:value={newTaskDescription} placeholder="Details, context, constraints..." rows="3"></textarea>
    </div>
    <div class="board-modal-actions">
      <button class="btn" onclick={() => { showAddTask = false; }}>Cancel</button>
      <button class="btn btn-primary" onclick={doAddTask} disabled={!newTaskTitle.trim()}>Add Task</button>
    </div>
  </div>
</div>
{/if}

<!-- Bulk Add Modal -->
{#if showBulkAdd}
<div class="board-overlay" onclick={() => { showBulkAdd = false; }} role="dialog" aria-modal="true" tabindex="-1" onkeydown={(e) => { if (e.key === 'Escape') { showBulkAdd = false; } }}>
  <div class="board-modal" onclick={(e) => e.stopPropagation()} role="presentation">
    <h3>Bulk Add to {activeBoard?.name}</h3>
    <div class="field">
      <label for="bulk-titles">One task title per line</label>
      <textarea id="bulk-titles" bind:value={bulkTitles} rows="8" placeholder="Write tests for auth module&#10;Write tests for payments module&#10;Migrate logger to slog"></textarea>
      <div class="field-hint">{bulkTitles.split("\n").filter(l => l.trim()).length} task(s)</div>
    </div>
    <div style="display:flex;gap:.6rem">
      {#if Object.keys(templates).length > 0}
        <div class="field" style="flex:1">
          <label for="bulk-template">Playbook</label>
          <select id="bulk-template" bind:value={bulkTemplate}>
            <option value="">None</option>
            {#each Object.keys(templates).sort() as name (name)}
              <option value={name}>{name}</option>
            {/each}
          </select>
        </div>
      {/if}
      <div class="field" style="flex:1">
        <label for="bulk-role">Role</label>
        <select id="bulk-role" bind:value={bulkRole}>
          <option value="">None</option>
          {#each roleNames as r (r)}
            <option value={r}>{r}</option>
          {/each}
        </select>
      </div>
      <div class="field" style="flex:1">
        <label for="bulk-priority">Priority</label>
        <select id="bulk-priority" bind:value={bulkPriority}>
          <option value="high">High</option>
          <option value="medium">Medium</option>
          <option value="low">Low</option>
        </select>
      </div>
    </div>
    <label style="display:flex;align-items:center;gap:.4rem;font-size:.85rem;margin-bottom:.8rem">
      <input type="checkbox" bind:checked={bulkClaim} />
      Claim immediately (dispatcher picks them up)
    </label>
    <div class="board-modal-actions">
      <button class="btn" onclick={() => { showBulkAdd = false; }}>Cancel</button>
      <button class="btn btn-primary" onclick={doBulkAdd} disabled={bulkBusy || !bulkTitles.trim()}>
        {bulkBusy ? "Adding…" : "Add Tasks"}
      </button>
    </div>
  </div>
</div>
{/if}

<style>
  .board-page { max-width: 1400px; margin: 1.5rem auto; padding: 0 1rem; }

  /* Status bar */
  .status-bar { display: flex; gap: 1.5rem; margin-bottom: 1rem; padding: .5rem 1rem; background: var(--surface); border: 1px solid var(--border); border-radius: var(--radius-sm); }
  .status-item { display: flex; align-items: baseline; gap: .3rem; }
  .status-value { font-size: .95rem; font-weight: 700; color: var(--text); }
  .status-value.status-active { color: var(--success); }
  .status-value.status-cost { color: var(--warning, #f59e0b); }
  .status-label { font-size: .68rem; color: var(--text-muted); text-transform: uppercase; letter-spacing: .5px; }

  .board-empty { text-align: center; padding: 3rem 1rem; background: var(--surface); border: 1px solid var(--border); border-radius: var(--radius); }
  .board-info-tip { font-size: .78rem; color: var(--text-muted); padding: .6rem .8rem; margin-top: .8rem;
    background: var(--surface); border: 1px solid var(--border); border-radius: var(--radius-sm); line-height: 1.5; }
  .board-info-tip strong { color: var(--text-secondary); }
  .board-info-tip code { font-size: .72rem; background: var(--bg); padding: .1rem .3rem; border-radius: 3px; }
  .mcp-inline-snippet { font-size: .7rem; background: var(--bg); border: 1px solid var(--border);
    border-radius: 3px; padding: .3rem .5rem; margin: .3rem 0 0; overflow-x: auto; white-space: pre; }

  /* First-run onboarding */
  .onboard-steps { display: flex; flex-direction: column; gap: .8rem; text-align: left; max-width: 34rem; margin: 0 auto 1.2rem; }
  .onboard-step { display: flex; gap: .7rem; align-items: flex-start; }
  .onboard-step p { font-size: .8rem; color: var(--text-secondary); margin: .2rem 0 .5rem; line-height: 1.45; }
  .onboard-step code { font-size: .72rem; background: var(--bg); padding: .1rem .3rem; border-radius: 3px; }
  .onboard-num { display: inline-flex; align-items: center; justify-content: center; width: 1.4rem; height: 1.4rem;
    border-radius: 50%; background: var(--primary); color: #fff; font-size: .75rem; font-weight: 700; flex-shrink: 0; margin-top: .1rem; }
  .onboard-demo { border-top: 1px solid var(--border); padding-top: 1rem; }

  /* Webhooks modal */
  .webhook-row { display: flex; justify-content: space-between; align-items: flex-start; gap: .6rem;
    padding: .5rem .6rem; background: var(--bg); border: 1px solid var(--border); border-radius: var(--radius-sm); margin-bottom: .4rem; font-size: .82rem; }
  .webhook-src { color: var(--text-muted); font-size: .75rem; }
  .webhook-path { font-size: .72rem; color: var(--text-secondary); margin-top: .15rem; }
  .webhook-secret { font-size: .72rem; color: var(--warning, #f59e0b); white-space: nowrap; }
  .webhook-secret-ok { color: var(--success, #22c55e); }
  .webhook-deliveries { max-height: 12rem; overflow-y: auto; }
  .rule-card { background: var(--bg); border: 1px solid var(--border); border-radius: var(--radius-sm); padding: .5rem .6rem; margin: .4rem 0; display: flex; flex-direction: column; gap: .35rem; }
  .rule-line { display: flex; gap: .4rem; align-items: center; }
  .rule-line input, .rule-line select { font-size: .78rem; }
  .settings-msg { font-size: .78rem; color: var(--success, #22c55e); }
  .settings-err { color: var(--danger); }
  .automation-sep { border: none; border-top: 1px solid var(--border); margin: 1rem 0; }
  .webhook-delivery { display: flex; gap: .5rem; align-items: baseline; font-size: .75rem; padding: .25rem 0; border-bottom: 1px solid var(--border); }
  .webhook-delivery-status { font-weight: 700; color: var(--danger); }
  .webhook-delivery-ok { color: var(--success, #22c55e); }
  .webhook-delivery-event { font-weight: 600; white-space: nowrap; }
  .webhook-delivery-detail { color: var(--text-secondary); overflow: hidden; text-overflow: ellipsis; white-space: nowrap; flex: 1; }
  .webhook-delivery-at { color: var(--text-muted); white-space: nowrap; }

  /* Roles & playbooks */
  .kanban-role { display: inline-block; font-size: .65rem; font-weight: 600; text-transform: uppercase; letter-spacing: .4px;
    color: var(--primary); background: var(--primary-glow, rgba(99,102,241,.08)); border: 1px solid var(--primary);
    border-radius: 3px; padding: .05rem .35rem; margin-top: .2rem; }
  .template-acceptance { font-size: .75rem; color: var(--text-secondary); margin-top: .3rem; display: flex; flex-wrap: wrap; gap: .3rem; align-items: center; }
  .template-acceptance code { font-size: .7rem; background: var(--bg); border: 1px solid var(--border); border-radius: 3px; padding: .1rem .35rem; }
  .task-external { margin-bottom: .8rem; font-size: .82rem; }
  .task-external a { color: var(--primary); text-decoration: none; }
  .task-external a:hover { text-decoration: underline; }

  /* Layout: sidebar + main */
  .board-layout { display: flex; gap: 1rem; min-height: 500px; }
  .board-sidebar { width: 200px; flex-shrink: 0; }
  .board-sidebar-header { display: flex; align-items: center; justify-content: space-between; margin-bottom: .5rem; }
  .board-sidebar-title { font-size: .78rem; font-weight: 600; color: var(--text-secondary); text-transform: uppercase; letter-spacing: .5px; }
  .board-card-wrap { position: relative; margin-bottom: .3rem; }
  .board-card { display: block; width: 100%; text-align: left; padding: .5rem .6rem; background: var(--surface); border: 1px solid var(--border); border-radius: var(--radius-sm); cursor: pointer; font-family: inherit; color: var(--text); transition: border-color .15s, background .15s; }
  .board-card:hover { border-color: var(--primary); }
  .board-card-active { border-color: var(--primary); background: var(--primary-glow, rgba(99,102,241,.06)); }
  .board-card-name { font-size: .85rem; font-weight: 600; margin-bottom: .15rem; }
  .board-card-project { font-size: .7rem; color: var(--text-muted); white-space: nowrap; overflow: hidden; text-overflow: ellipsis; margin-bottom: .2rem; }
  .board-card-stats { font-size: .7rem; color: var(--text-secondary); display: flex; gap: .5rem; }
  .board-card-active-dot { color: var(--success); }
  .board-card-cost { color: var(--warning, #f59e0b); font-weight: 600; }
  .board-card-delete { position: absolute; top: .3rem; right: .3rem; background: none; border: none; cursor: pointer; color: var(--text-muted); font-size: .7rem; padding: .1rem .3rem; border-radius: 3px; opacity: 0; transition: opacity .15s, color .15s; }
  .board-card-wrap:hover .board-card-delete { opacity: 1; }
  .board-card-delete:hover { color: var(--danger); background: var(--danger-dim, rgba(239,68,68,.1)); }
  .board-main { flex: 1; min-width: 0; }

  /* Header within board main */
  .board-header { display: flex; align-items: center; justify-content: space-between; margin-bottom: 1rem; flex-wrap: wrap; gap: .5rem; }
  .board-header-left { display: flex; align-items: center; gap: .8rem; flex-wrap: wrap; }
  .board-header-left h2 { font-size: 1.2rem; margin: 0; }
  .board-header-right { display: flex; gap: .4rem; align-items: center; flex-wrap: wrap; }
  .board-search { font-size: .8rem; padding: .3rem .5rem; border: 1px solid var(--border); border-radius: var(--radius-sm); background: var(--bg); color: var(--text); font-family: inherit; width: 10rem; }
  .board-filters { display: flex; border: 1px solid var(--border); border-radius: var(--radius-sm); overflow: hidden; }
  .filter-btn { padding: .25rem .5rem; font-size: .72rem; font-weight: 500; background: none; border: none; border-right: 1px solid var(--border); cursor: pointer; font-family: inherit; color: var(--text-secondary); transition: background .15s, color .15s; }
  .filter-btn:last-child { border-right: none; }
  .filter-btn:hover { background: var(--surface-hover, var(--surface)); }
  .filter-active { background: var(--surface); color: var(--text); font-weight: 600; }
  .filter-high.filter-active { color: var(--danger); }
  .filter-medium.filter-active { color: var(--warning, #f59e0b); }
  .filter-low.filter-active { color: var(--text-muted); }
  .board-meta { font-size: .78rem; color: var(--text-secondary); }
  .board-cost { font-size: .78rem; font-weight: 600; color: var(--warning, #f59e0b); }

  /* Kanban */
  .kanban { display: flex; gap: .5rem; min-height: 300px; }
  .kanban-col { flex: 1; min-width: 0; background: var(--bg); border: 1px solid var(--border); border-radius: var(--radius); display: flex; flex-direction: column; transition: border-color .15s; }
  .kanban-col-dragover { border-color: var(--primary); background: var(--primary-glow, rgba(99,102,241,.05)); }
  .kanban-col-header { display: flex; align-items: center; justify-content: space-between; padding: .6rem .7rem; border-bottom: 1px solid var(--border); }
  .kanban-col-title { font-size: .78rem; font-weight: 600; text-transform: uppercase; letter-spacing: .5px; color: var(--text-secondary); }
  .kanban-col-count { font-size: .7rem; font-weight: 600; color: var(--text-muted); background: var(--surface); border: 1px solid var(--border); border-radius: 8px; padding: .05rem .35rem; }
  .kanban-col-body { flex: 1; padding: .4rem; display: flex; flex-direction: column; gap: .4rem; min-height: 60px; }

  /* Cards */
  .kanban-card { cursor: grab; transition: opacity .15s, transform .15s; }
  .kanban-card:active { cursor: grabbing; }
  .kanban-card-dragging { opacity: .4; transform: scale(.95); }
  .kanban-card-inner { display: block; width: 100%; text-align: left; padding: .5rem .6rem; background: var(--surface); border: 1px solid var(--border); border-radius: var(--radius-sm); cursor: pointer; font-family: inherit; color: var(--text); transition: border-color .15s, box-shadow .15s; }
  .kanban-card-inner:hover { border-color: var(--primary); box-shadow: 0 2px 8px rgba(0,0,0,.06); }
  .kanban-card-top { display: flex; justify-content: space-between; align-items: center; margin-bottom: .2rem; }
  .kanban-card-title { font-size: .82rem; font-weight: 500; line-height: 1.3; display: flex; align-items: center; gap: .3rem; }
  .kanban-agent-pulse { width: 7px; height: 7px; border-radius: 50%; background: var(--success); animation: agent-pulse 2s infinite; flex-shrink: 0; }
  @keyframes agent-pulse { 0%, 100% { opacity: 1; } 50% { opacity: .3; } }
  .run-toast { position: fixed; top: 1rem; right: 1rem; background: var(--success); color: #fff; padding: .5rem 1rem;
    border-radius: var(--radius-sm); font-size: .82rem; font-weight: 500; z-index: 200; animation: toast-in .3s ease; }
  @keyframes toast-in { from { opacity: 0; transform: translateY(-10px); } to { opacity: 1; transform: translateY(0); } }
  .kanban-priority { font-size: .65rem; font-weight: 600; text-transform: uppercase; letter-spacing: .5px; }
  .kanban-cost { font-size: .7rem; font-weight: 600; color: var(--warning, #f59e0b); }
  .kanban-card-meta { display: flex; gap: .4rem; align-items: center; margin-top: .3rem; font-size: .7rem; color: var(--text-secondary); }
  .kanban-claimed { display: flex; align-items: center; gap: .25rem; }
  .kanban-dot { width: 6px; height: 6px; border-radius: 50%; }
  .kanban-tool { display: flex; align-items: center; gap: .25rem; }
  .kanban-model { font-size: .65rem; color: var(--text-muted); background: var(--bg); padding: .05rem .3rem; border-radius: 3px; border: 1px solid var(--border); }
  .kanban-origin { font-size: .6rem; font-weight: 500; color: var(--text-muted); background: var(--bg); border: 1px solid var(--border); border-radius: 6px; padding: .05rem .3rem; text-transform: uppercase; letter-spacing: .3px; }
  .kanban-origin-agent { color: var(--primary); border-color: var(--primary); background: var(--primary-glow, rgba(99,102,241,.08)); }
  .kanban-card-time { font-size: .68rem; color: var(--text-muted); margin-top: .2rem; }

  /* Task detail modal */
  .task-modal { max-width: 520px; }
  .task-modal-header { display: flex; align-items: center; justify-content: space-between; margin-bottom: .8rem; }
  .task-modal-id { font-size: .75rem; color: var(--text-muted); }
  .task-detail-desc { font-size: .82rem; color: var(--text-secondary); line-height: 1.5; margin: .3rem 0 0; white-space: pre-wrap; }
  .task-modal-meta { margin-top: .6rem; padding-top: .6rem; border-top: 1px solid var(--border); }
  .task-meta-row { display: flex; gap: .6rem; align-items: center; margin-bottom: .3rem; font-size: .8rem; }
  .task-meta-label { font-size: .7rem; font-weight: 600; color: var(--text-muted); text-transform: uppercase; letter-spacing: .5px; min-width: 5.5rem; flex-shrink: 0; }
  .task-sessions { display: flex; flex-wrap: wrap; gap: .3rem; }
  .task-session-id { font-size: .72rem; background: var(--surface); border: 1px solid var(--border); padding: .1rem .35rem; border-radius: 3px; }
  .task-cost-value { font-weight: 600; color: var(--warning, #f59e0b); }
  .task-meta-timestamps { display: flex; flex-wrap: wrap; gap: .3rem .8rem; font-size: .72rem; color: var(--text-muted); margin-bottom: .4rem; }
  .task-history { margin-top: .6rem; padding-top: .6rem; border-top: 1px solid var(--border); }
  .task-history-title { font-size: .72rem; font-weight: 600; color: var(--text-secondary); text-transform: uppercase; letter-spacing: .5px; }
  .task-history-list { margin-top: .3rem; }
  .task-history-row { display: flex; align-items: center; gap: .5rem; font-size: .75rem; padding: .2rem 0; border-bottom: 1px solid var(--border); }
  .task-history-row:last-child { border-bottom: none; }
  .task-history-time { color: var(--text-muted); font-size: .68rem; min-width: 5rem; flex-shrink: 0; }
  .task-history-action { font-weight: 500; min-width: 3.5rem; flex-shrink: 0; }
  .task-history-detail { color: var(--text-secondary); flex: 1; min-width: 0; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }

  /* Modals */
  .board-overlay { position: fixed; inset: 0; z-index: 100; background: rgba(0,0,0,.4); display: flex; align-items: flex-start; justify-content: center; overflow-y: auto; padding: 2rem 1rem; }
  .board-modal { background: var(--surface); border: 1px solid var(--border); border-radius: var(--radius); padding: 1.5rem; width: 90%; max-width: 420px; margin: auto 0; }
  .board-modal h3 { font-size: 1rem; margin: 0 0 1rem; }
  .board-modal .field { margin-bottom: .8rem; }
  .board-modal .field label, .board-modal .field-label { display: block; font-size: .78rem; font-weight: 500; margin-bottom: .3rem; color: var(--text-secondary); }
  .board-modal .field input,
  .board-modal .field select,
  .board-modal .field textarea { width: 100%; font-size: .85rem; padding: .45rem .6rem; border: 1px solid var(--border); border-radius: var(--radius-sm); background: var(--bg); color: var(--text); font-family: inherit; box-sizing: border-box; }
  .board-modal .field textarea { resize: vertical; }
  .board-modal-actions { display: flex; gap: .5rem; justify-content: flex-end; margin-top: 1rem; }

  /* Task modal actions */
  .task-modal-actions { display: flex; gap: .4rem; align-items: center; margin-top: .8rem; padding-top: .6rem; border-top: 1px solid var(--border); }
  .task-move-select { font-size: .78rem; padding: .2rem .4rem; border: 1px solid var(--border); border-radius: var(--radius-sm); background: var(--bg); color: var(--text); font-family: inherit; }
  .btn-danger { color: var(--danger) !important; }
  .btn-danger:hover { background: var(--danger-dim, rgba(239,68,68,.1)); }

  /* Archived section */
  .archived-section { margin-top: 1rem; }
  .archived-toggle { display: flex; align-items: center; gap: .4rem; background: none; border: none; cursor: pointer; font-family: inherit; font-size: .8rem; font-weight: 500; color: var(--text-secondary); padding: .3rem 0; }
  .archived-toggle:hover { color: var(--text); }
  .archived-chevron { font-size: .6rem; transition: transform .15s; transform: rotate(-90deg); }
  .archived-chevron.archived-open { transform: rotate(0deg); }
  .archived-list { margin-top: .4rem; border: 1px solid var(--border); border-radius: var(--radius-sm); overflow: hidden; }
  .archived-row { display: flex; align-items: center; gap: .6rem; padding: .4rem .6rem; border-bottom: 1px solid var(--border); font-size: .8rem; }
  .archived-row:last-child { border-bottom: none; }
  .archived-title { flex: 1; font-weight: 500; }
  .archived-id { font-size: .72rem; color: var(--text-muted); }

  .link-btn { background: none; border: none; color: var(--primary); cursor: pointer; font-family: inherit; font-size: inherit; padding: 0; text-decoration: underline; }
  .link-btn:hover { color: var(--primary-hover, var(--primary)); }

  @media (max-width: 900px) {
    .board-layout { flex-direction: column; }
    .board-sidebar { width: 100%; display: flex; gap: .3rem; flex-wrap: wrap; }
    .board-sidebar-header { width: 100%; }
    .board-card-wrap { flex: 1; min-width: 140px; }
    .board-card-delete { opacity: 1; }
  }
  @media (max-width: 700px) {
    .kanban { flex-direction: column; }
    .kanban-col { min-width: 0; }
    .kanban-col-header { padding: .4rem .5rem; }
  }
</style>
