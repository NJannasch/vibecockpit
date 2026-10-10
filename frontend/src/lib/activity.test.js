import assert from "node:assert/strict";
import { test } from "node:test";
import { buildActivityHeatmap, buildUsageChart, localDateKey } from "./activity.js";

const dayFor = (heatmap, date) => heatmap.weeks.flat().find(day => day.date === date);

test("heatmap bins timestamps into local dates and reports each tool", () => {
  const now = new Date(2026, 9, 10, 12);
  const sessions = [
    { provider: "claude", modified: new Date(2026, 9, 10, 0, 15).toISOString() },
    { provider: "codex", modified: new Date(2026, 9, 10, 15).toISOString() },
    { provider: "claude", modified: new Date(2026, 9, 10, 16).toISOString() },
  ];
  const heatmap = buildActivityHeatmap(sessions, { now });
  assert.equal(localDateKey(sessions[0].modified), "2026-10-10");
  assert.deepEqual(dayFor(heatmap, "2026-10-10").tools, [
    { provider: "claude", sessions: 2 }, { provider: "codex", sessions: 1 },
  ]);
  assert.equal(heatmap.sessions, 3);
  assert.equal(heatmap.activeDays, 1);
  const filtered = buildActivityHeatmap(sessions.filter(session => session.provider === "codex"), { now });
  assert.equal(dayFor(filtered, "2026-10-10").value, 1);
  assert.deepEqual(dayFor(filtered, "2026-10-10").tools, [{ provider: "codex", sessions: 1 }]);
});

test("heatmap has exactly 365 visible days and ignores future, invalid, and old data", () => {
  const now = new Date(2026, 9, 7, 12);
  const heatmap = buildActivityHeatmap([
    { provider: "claude", modified: new Date(2026, 9, 8).toISOString(), cost: 1000 },
    { provider: "claude", modified: "invalid", cost: 1000 },
    { provider: "claude", modified: new Date(2025, 0, 1).toISOString(), cost: 1000 },
    { provider: "codex", modified: now.toISOString(), cost: 2 },
  ], { now, value: session => session.cost });
  const days = heatmap.weeks.flat();
  assert.equal(days.filter(day => !day.outside).length, 365);
  assert.equal(dayFor(heatmap, "2026-10-08").outside, true);
  assert.equal(dayFor(heatmap, "2026-10-08").sessions, 0);
  assert.equal(heatmap.max, 2);
  assert.equal(heatmap.sessions, 1);
  assert.equal(localDateKey("not a date"), null);
});

test("daily charts preserve calendar dates through daylight saving changes", () => {
  const now = new Date(2026, 10, 1, 12);
  const sessions = [24, 25, 26].map(day => ({
    modified: new Date(2026, 9, day, 0, 15).toISOString(), provider: "codex", projectName: "__proto__", messages: day,
  }));
  const chart = buildUsageChart(sessions, { now, timeView: "daily", groupBy: "project", value: session => session.messages });
  for (const day of [24, 25, 26]) assert.equal(chart.bucketMap[`2026-10-${day}`]["__proto__"], day);
  assert.equal(chart.dates.length, 30);
  assert.equal(chart.dates.at(-1), "2026-11-01");
});

test("weekly chart includes today's sessions and excludes tomorrow's", () => {
  const now = new Date(2026, 9, 7, 12);
  const chart = buildUsageChart([
    { modified: now.toISOString(), provider: "dsh" },
    { modified: new Date(2026, 9, 8).toISOString(), provider: "claude" },
  ], { now });
  assert.equal(chart.bucketMap[chart.dates.at(-1)].dsh, 1);
  assert.deepEqual(chart.groups, ["dsh"]);
});
