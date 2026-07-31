import { requestJSON, JSON_HEADERS } from "./request.js";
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
