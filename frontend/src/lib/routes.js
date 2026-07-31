export const validPages = ["dashboard", "planner", "agents", "behavior", "harness", "scheduler", "chat", "sessions", "memory", "costs", "inventory", "settings", "terminal"];

const redirects = { stats: "dashboard", security: "inventory", mcp: "settings", boards: "planner" };

export function parseRoute(locationLike) {
  const pathname = typeof locationLike === "string" ? locationLike : locationLike?.pathname || "/";
  const parts = pathname.replace(/^\/+/, "").split("/").filter(Boolean);
  const rawPage = parts[0] || "dashboard";
  const page = redirects[rawPage] || (validPages.includes(rawPage) ? rawPage : "dashboard");
  const behaviorTab = page === "behavior" && ["overview", "activity", "traces", "findings", "transitions"].includes(parts[1]) ? parts[1] : "overview";
  const behaviorTrace = page === "behavior" && parts[1] === "traces" && parts[2] && parts[3]
    ? { provider: decodeURIComponent(parts[2]), sessionId: decodeURIComponent(parts[3]) }
    : null;
  const agentTask = page === "agents" && parts[1] ? decodeURIComponent(parts[1]) : "";
  const plannerBoard = page === "planner" && parts[1] ? decodeURIComponent(parts[1]) : "";
  const settingsTab = page === "settings" && ["general", "agent", "mcp"].includes(parts[1]) ? parts[1] : "general";
  return { page, behaviorTab: behaviorTrace ? "traces" : behaviorTab, behaviorTrace, ...(agentTask ? { agentTask } : {}), ...(plannerBoard ? { plannerBoard } : {}), ...(page === "settings" ? { settingsTab } : {}) };
}

export function sessionRouteState(search = "") {
  const params = new URLSearchParams(search);
  const filters = {};
  for (const key of ["provider", "project", "model", "branch"]) {
    const value = params.get(key);
    if (value) filters[key] = value;
  }
  return { filters, query: params.get("q") || "" };
}

export function routePath(page, query = {}) {
  const params = new URLSearchParams(query);
  const suffix = params.toString() ? "?" + params.toString() : "";
  return (page === "dashboard" ? "/" : "/" + page) + suffix;
}
