export const validPages = ["dashboard", "planner", "agents", "behavior", "harness", "scheduler", "chat", "sessions", "memory", "costs", "inventory", "settings", "terminal"];

const redirects = { stats: "dashboard", security: "inventory", mcp: "settings", boards: "planner" };

export function parseRoute(locationLike) {
  const pathname = typeof locationLike === "string" ? locationLike : locationLike?.pathname || "/";
  const parts = pathname.replace(/^\/+/, "").split("/").filter(Boolean);
  const rawPage = parts[0] || "dashboard";
  const page = redirects[rawPage] || (validPages.includes(rawPage) ? rawPage : "dashboard");
  const behaviorTab = page === "behavior" && ["overview", "activity", "traces", "findings", "transitions"].includes(parts[1]) ? parts[1] : "overview";
  return { page, behaviorTab };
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
