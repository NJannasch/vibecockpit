import assert from "node:assert/strict";
import test from "node:test";
import { parseRoute, routePath, sessionRouteState } from "./routes.js";

test("parseRoute handles redirects and nested behavior views", () => {
  assert.deepEqual(parseRoute({ pathname: "/behavior/activity" }), { page: "behavior", behaviorTab: "activity", behaviorTrace: null });
  assert.deepEqual(parseRoute({ pathname: "/behavior/traces/codex/session-1" }), { page: "behavior", behaviorTab: "traces", behaviorTrace: { provider: "codex", sessionId: "session-1" } });
  assert.deepEqual(parseRoute({ pathname: "/stats" }), { page: "dashboard", behaviorTab: "overview", behaviorTrace: null });
  assert.deepEqual(parseRoute({ pathname: "/unknown" }), { page: "dashboard", behaviorTab: "overview", behaviorTrace: null });
});

test("agent routes preserve task identity", () => {
  assert.deepEqual(parseRoute({ pathname: "/agents/task-42" }), { page: "agents", behaviorTab: "overview", behaviorTrace: null, agentTask: "task-42" });
});


test("session route state decodes query-backed filters", () => {
  assert.deepEqual(sessionRouteState("?provider=codex&project=demo&q=github.com"), {
    filters: { provider: "codex", project: "demo" },
    query: "github.com",
  });
});

test("routePath serializes query parameters", () => {
  assert.equal(routePath("sessions", { provider: "claude", q: "read key" }), "/sessions?provider=claude&q=read+key");
  assert.equal(routePath("dashboard"), "/");
});

test("planner and settings entity routes preserve identity", () => {
  assert.deepEqual(parseRoute({ pathname: "/planner/demo-board" }), { page: "planner", behaviorTab: "overview", behaviorTrace: null, plannerBoard: "demo-board" });
  assert.deepEqual(parseRoute({ pathname: "/settings/mcp" }), { page: "settings", behaviorTab: "overview", behaviorTrace: null, settingsTab: "mcp" });
});
