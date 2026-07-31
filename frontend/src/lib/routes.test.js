import assert from "node:assert/strict";
import test from "node:test";
import { parseRoute, routePath, sessionRouteState } from "./routes.js";

test("parseRoute handles redirects and nested behavior views", () => {
  assert.deepEqual(parseRoute({ pathname: "/behavior/activity" }), { page: "behavior", behaviorTab: "activity" });
  assert.deepEqual(parseRoute({ pathname: "/stats" }), { page: "dashboard", behaviorTab: "overview" });
  assert.deepEqual(parseRoute({ pathname: "/unknown" }), { page: "dashboard", behaviorTab: "overview" });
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
