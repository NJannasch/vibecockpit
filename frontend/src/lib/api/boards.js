import { requestJSON, JSON_HEADERS } from "./request.js";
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
