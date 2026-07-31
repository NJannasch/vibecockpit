export async function requestJSON(url, options = {}, failMessage = "Request failed") {
  const response = await fetch(url, options);
  let body = null;
  try { body = await response.json(); } catch { /* empty response */ }
  if (!response.ok) throw new Error(body?.error || failMessage + ": " + response.statusText);
  return body;
}

const JSON_HEADERS = { "Content-Type": "application/json" };

/**
 * GET /api/sessions — Fetch all sessions.
 * @returns {Promise<Array>} Array of session objects.
 */
export async function fetchSessions(forceRefresh = false) {
  const url = forceRefresh ? "/api/sessions?refresh=true" : "/api/sessions";
  return requestJSON(url, {}, "Failed to fetch sessions");
}

/**
 * GET /api/config — Fetch configuration.
 * @returns {Promise<Object>} Config object.
 */
export async function fetchConfig() {
  return requestJSON("/api/config", {}, "Failed to fetch config");
}

/**
 * PUT /api/config — Save configuration.
 * @param {Object} config — Full config object to persist.
 * @returns {Promise<Object>} Response body.
 */
export async function saveConfig(config) {
  const res = await fetch("/api/config", {
    method: "PUT",
    headers: JSON_HEADERS,
    body: JSON.stringify(config),
  });
  if (!res.ok) throw new Error(`Failed to save config: ${res.statusText}`);
  return res.json();
}

/**
 * POST /api/launch — Launch / resume a session.
 * @param {string} sessionId
 * @param {string} provider
 * @param {string} [model] — Optional model override.
 * @returns {Promise<Object>} Response body (may contain { error }).
 */
export async function launchSession(sessionId, provider, model) {
  const body = { sessionId, provider };
  if (model) body.model = model;
  const res = await fetch("/api/launch", {
    method: "POST",
    headers: JSON_HEADERS,
    body: JSON.stringify(body),
  });
  return res.json();
}

/**
 * DELETE /api/sessions — Delete a session.
 * @param {string} sessionId
 * @param {string} provider
 * @returns {Promise<Object>} Response body (may contain { error }).
 */
export async function deleteSession(sessionId, provider) {
  const res = await fetch("/api/sessions", {
    method: "DELETE",
    headers: JSON_HEADERS,
    body: JSON.stringify({ sessionId, provider }),
  });
  return res.json();
}

/**
 * POST /api/new — Create a new project and launch Claude Code.
 * @param {string} dir — Absolute path for the new project directory.
 * @returns {Promise<Object>} Response body (may contain { error }).
 */
export async function createProject(dir, tool, model) {
  const body = { dir };
  if (tool) body.tool = tool;
  if (model) body.model = model;
  const res = await fetch("/api/new", {
    method: "POST",
    headers: JSON_HEADERS,
    body: JSON.stringify(body),
  });
  return res.json();
}

export async function testSSH(host, user, port) {
  const res = await fetch("/api/test-ssh", {
    method: "POST",
    headers: JSON_HEADERS,
    body: JSON.stringify({ host, user, port: port || 22 }),
  });
  return res.json();
}

export async function startSecretScan() {
  const res = await fetch("/api/scan-secrets", { method: "POST" });
  return res.json();
}

export async function getScanStatus() {
  const res = await fetch("/api/scan-secrets");
  return res.json();
}

export async function fetchInventory(forceRefresh = false) {
  const url = forceRefresh ? "/api/inventory?refresh=true" : "/api/inventory";
  const res = await fetch(url);
  if (!res.ok) throw new Error(`Failed to fetch inventory: ${res.statusText}`);
  return res.json();
}

export async function fetchStats() {
  const res = await fetch("/api/stats");
  if (!res.ok) throw new Error(`Failed to fetch stats: ${res.statusText}`);
  return res.json();
}

export async function fetchInventoryFile(path) {
  const res = await fetch(`/api/inventory/file?path=${encodeURIComponent(path)}`);
  if (!res.ok) throw new Error(`Failed to read file: ${res.statusText}`);
  return res.json();
}

export async function fetchBoards() {
  return requestJSON("/api/boards", {}, "Failed to fetch boards");
}

export async function fetchBoard(name) {
  const res = await fetch(`/api/boards/${encodeURIComponent(name)}`);
  if (!res.ok) throw new Error(`Failed to fetch board: ${res.statusText}`);
  return res.json();
}

export async function createBoard(name, project) {
  const res = await fetch("/api/boards", {
    method: "POST",
    headers: JSON_HEADERS,
    body: JSON.stringify({ name, project }),
  });
  if (!res.ok) throw new Error(`Failed to create board: ${res.statusText}`);
  return res.json();
}

export async function addBoardTask(boardName, title, priority, description, tool, model, role, template) {
  const body = { title, priority, description };
  if (tool) body.tool = tool;
  if (model) body.model = model;
  if (role) body.role = role;
  if (template) body.template = template;
  const res = await fetch(`/api/boards/${encodeURIComponent(boardName)}/tasks`, {
    method: "POST",
    headers: JSON_HEADERS,
    body: JSON.stringify(body),
  });
  if (!res.ok) throw new Error(`Failed to add task: ${res.statusText}`);
  return res.json();
}

export async function deleteBoard(boardName) {
  const res = await fetch(`/api/boards/${encodeURIComponent(boardName)}`, {
    method: "DELETE",
  });
  if (!res.ok) throw new Error(`Failed to delete board: ${res.statusText}`);
  return res.json();
}

export async function deleteBoardTask(boardName, taskId) {
  const res = await fetch(`/api/boards/${encodeURIComponent(boardName)}/tasks/${encodeURIComponent(taskId)}`, {
    method: "DELETE",
  });
  if (!res.ok) throw new Error(`Failed to delete task: ${res.statusText}`);
  return res.json();
}

export async function moveTaskToBoard(fromBoard, taskId, toBoard) {
  const res = await fetch(`/api/boards/${encodeURIComponent(fromBoard)}/tasks/${encodeURIComponent(taskId)}/move`, {
    method: "POST",
    headers: JSON_HEADERS,
    body: JSON.stringify({ toBoard }),
  });
  if (!res.ok) throw new Error(`Failed to move task: ${res.statusText}`);
  return res.json();
}

export async function runBoardTask(boardName, taskId) {
  const res = await fetch(`/api/boards/${encodeURIComponent(boardName)}/tasks/${encodeURIComponent(taskId)}/run`, {
    method: "POST",
  });
  if (!res.ok) throw new Error(`Failed to run task: ${res.statusText}`);
  return res.json();
}

export async function updateBoardTask(boardName, taskId, updates) {
  const res = await fetch(`/api/boards/${encodeURIComponent(boardName)}/tasks/${encodeURIComponent(taskId)}`, {
    method: "PUT",
    headers: JSON_HEADERS,
    body: JSON.stringify(updates),
  });
  if (!res.ok) throw new Error(`Failed to update task: ${res.statusText}`);
  return res.json();
}

export async function fetchJobs() {
  const res = await fetch("/api/jobs");
  if (!res.ok) throw new Error(`Failed to fetch jobs: ${res.statusText}`);
  return res.json();
}

export async function seedDemoBoard() {
  const res = await fetch("/api/demo/board", { method: "POST" });
  if (!res.ok) throw new Error(`Failed to seed demo board: ${res.statusText}`);
  return res.json();
}

export async function fetchWebhookConfigs() {
  const res = await fetch("/api/webhooks/config");
  if (!res.ok) throw new Error(`Failed to fetch webhook configs: ${res.statusText}`);
  return res.json();
}

export async function fetchWebhookDeliveries() {
  const res = await fetch("/api/webhooks");
  if (!res.ok) throw new Error(`Failed to fetch webhook deliveries: ${res.statusText}`);
  return res.json();
}

export async function fetchTemplates() {
  const res = await fetch("/api/templates");
  if (!res.ok) throw new Error(`Failed to fetch templates: ${res.statusText}`);
  return res.json();
}

export async function bulkAddTasks(boardName, payload) {
  const res = await fetch(`/api/boards/${encodeURIComponent(boardName)}/tasks/bulk`, {
    method: "POST",
    headers: JSON_HEADERS,
    body: JSON.stringify(payload),
  });
  if (!res.ok) throw new Error(`Failed to bulk-add tasks: ${res.statusText}`);
  return res.json();
}

export async function fetchHarnessStatus() {
  const res = await fetch("/api/harness/status");
  if (!res.ok) throw new Error(`Failed to fetch harness status: ${res.statusText}`);
  return res.json();
}

export async function fetchGitHubSync() {
  const res = await fetch("/api/github-sync");
  if (!res.ok) throw new Error(`Failed to fetch sync status: ${res.statusText}`);
  return res.json();
}

export async function syncGitHubNow() {
  const res = await fetch("/api/github-sync", { method: "POST" });
  if (!res.ok) throw new Error(`Failed to trigger sync: ${res.statusText}`);
  return res.json();
}

export async function addGitHubRepo(payload) {
  const res = await fetch("/api/github-sync/repos", {
    method: "POST",
    headers: JSON_HEADERS,
    body: JSON.stringify(payload),
  });
  if (!res.ok) {
    const body = await res.json().catch(() => ({}));
    throw new Error(body.error || `Failed to add repo: ${res.statusText}`);
  }
  return res.json();
}

export async function removeGitHubRepo(repo) {
  const res = await fetch(`/api/github-sync/repos/${repo}`, { method: "DELETE" });
  if (!res.ok) throw new Error(`Failed to remove repo: ${res.statusText}`);
  return res.json();
}

async function mutateJSON(url, method, payload, failMsg) {
  const res = await fetch(url, {
    method,
    headers: JSON_HEADERS,
    body: payload === undefined ? undefined : JSON.stringify(payload),
  });
  if (!res.ok) {
    const body = await res.json().catch(() => ({}));
    throw new Error(body.error || `${failMsg}: ${res.statusText}`);
  }
  return res.json();
}

export function updateGitHubRepo(repo, payload) {
  return mutateJSON(`/api/github-sync/repos/${repo}`, "PUT", payload, "Failed to update repo");
}

export function updateDispatcher(payload) {
  return mutateJSON("/api/harness/dispatcher", "PUT", payload, "Failed to update dispatcher");
}

export function addWebhookConfig(payload) {
  return mutateJSON("/api/webhooks/configs", "POST", payload, "Failed to add webhook");
}

export function removeWebhookConfig(name) {
  return mutateJSON(`/api/webhooks/configs/${encodeURIComponent(name)}`, "DELETE", undefined, "Failed to remove webhook");
}

export function saveTemplate(name, payload) {
  return mutateJSON(`/api/templates/${encodeURIComponent(name)}`, "PUT", payload, "Failed to save playbook");
}

export function saveBoardSettings(name, payload) {
  return mutateJSON(`/api/boards/${encodeURIComponent(name)}/settings`, "PUT", payload, "Failed to save board settings");
}

export function deleteTemplate(name) {
  return mutateJSON(`/api/templates/${encodeURIComponent(name)}`, "DELETE", undefined, "Failed to delete playbook");
}

export function saveRole(name, payload) {
  return mutateJSON(`/api/roles/${encodeURIComponent(name)}`, "PUT", payload, "Failed to save role");
}

export function deleteRole(name) {
  return mutateJSON(`/api/roles/${encodeURIComponent(name)}`, "DELETE", undefined, "Failed to delete role");
}

export function saveMCPServer(name, payload) {
  return mutateJSON(`/api/mcp-servers/${encodeURIComponent(name)}`, "PUT", payload, "Failed to save MCP server");
}

export function deleteMCPServer(name) {
  return mutateJSON(`/api/mcp-servers/${encodeURIComponent(name)}`, "DELETE", undefined, "Failed to delete MCP server");
}

export async function createJob(job) {
  const res = await fetch("/api/jobs", {
    method: "POST",
    headers: JSON_HEADERS,
    body: JSON.stringify(job),
  });
  if (!res.ok) {
    const err = await res.json();
    throw new Error(err.error || res.statusText);
  }
  return res.json();
}

export async function updateJob(id, updates) {
  const res = await fetch(`/api/jobs/${encodeURIComponent(id)}`, {
    method: "PUT",
    headers: JSON_HEADERS,
    body: JSON.stringify(updates),
  });
  if (!res.ok) {
    const err = await res.json();
    throw new Error(err.error || res.statusText);
  }
  return res.json();
}

export async function deleteJob(id) {
  const res = await fetch(`/api/jobs/${encodeURIComponent(id)}`, { method: "DELETE" });
  if (!res.ok) {
    const err = await res.json();
    throw new Error(err.error || res.statusText);
  }
  return res.json();
}

export async function triggerJob(id) {
  const res = await fetch(`/api/jobs/${encodeURIComponent(id)}/trigger`, { method: "POST" });
  if (!res.ok) {
    const err = await res.json();
    throw new Error(err.error || res.statusText);
  }
  return res.json();
}

export async function pauseJob(id) {
  const res = await fetch(`/api/jobs/${encodeURIComponent(id)}/pause`, { method: "POST" });
  if (!res.ok) throw new Error(`Failed to pause job: ${res.statusText}`);
  return res.json();
}

export async function resumeJob(id) {
  const res = await fetch(`/api/jobs/${encodeURIComponent(id)}/resume`, { method: "POST" });
  if (!res.ok) throw new Error(`Failed to resume job: ${res.statusText}`);
  return res.json();
}

export async function quickRun(prompt, project, tool, model) {
  const body = { prompt };
  if (project) body.project = project;
  if (tool) body.tool = tool;
  if (model) body.model = model;
  const res = await fetch("/api/agents/run", {
    method: "POST",
    headers: JSON_HEADERS,
    body: JSON.stringify(body),
  });
  if (!res.ok) {
    const err = await res.json();
    throw new Error(err.error || res.statusText);
  }
  return res.json();
}

export async function cancelJob(id) {
  const res = await fetch(`/api/jobs/${encodeURIComponent(id)}/cancel`, { method: "POST" });
  if (!res.ok) {
    const err = await res.json();
    throw new Error(err.error || res.statusText);
  }
  return res.json();
}


export async function fetchTerminals() {
  return requestJSON("/api/terminals", {}, "Failed to fetch terminals");
}

export async function createTerminal(sessionId, provider, model) {
  const body = { sessionId, provider };
  if (model) body.model = model;
  const res = await fetch("/api/terminals", {
    method: "POST",
    headers: JSON_HEADERS,
    body: JSON.stringify(body),
  });
  if (!res.ok) {
    const err = await res.json().catch(() => ({}));
    throw new Error(err.error || `Failed to create terminal: ${res.statusText}`);
  }
  return res.json();
}

export async function fetchTerminal(id) {
  const res = await fetch(`/api/terminals/${encodeURIComponent(id)}`);
  if (!res.ok) throw new Error(`Failed to fetch terminal: ${res.statusText}`);
  return res.json();
}

export async function closeTerminal(id, terminate = true) {
  const res = await fetch(`/api/terminals/${encodeURIComponent(id)}?terminate=${terminate}`, { method: "DELETE" });
  if (!res.ok) throw new Error(`Failed to close terminal: ${res.statusText}`);
  return res.json();
}

export async function updateTerminal(id, changes) {
  const res = await fetch("/api/terminals/" + encodeURIComponent(id), {
    method: "PATCH",
    headers: JSON_HEADERS,
    body: JSON.stringify(changes),
  });
  if (!res.ok) {
    const err = await res.json().catch(() => ({}));
    throw new Error(err.error || "Failed to update terminal: " + res.statusText);
  }
  return res.json();
}
