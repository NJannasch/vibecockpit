import { JSON_HEADERS } from "./request.js";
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

