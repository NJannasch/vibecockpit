import { JSON_HEADERS } from "./request.js";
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
