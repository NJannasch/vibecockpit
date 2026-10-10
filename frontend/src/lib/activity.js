// Scanners provide session snapshots. A session belongs to its most recent
// activity date; its tokens and cost are lifetime totals, not daily usage.
export function localDateKey(value) {
  const date = value instanceof Date ? value : new Date(value);
  if (!value || Number.isNaN(date.getTime())) return null;
  return `${date.getFullYear()}-${String(date.getMonth() + 1).padStart(2, "0")}-${String(date.getDate()).padStart(2, "0")}`;
}

function startOfDay(date) {
  const result = new Date(date);
  result.setHours(0, 0, 0, 0);
  return result;
}

function shiftDay(date, amount) {
  const result = new Date(date);
  result.setDate(result.getDate() + amount);
  return result;
}

function dayNumber(date) {
  return Date.UTC(date.getFullYear(), date.getMonth(), date.getDate()) / 86400000;
}

function numericValue(session, value) {
  const result = value(session);
  return Number.isFinite(result) ? Math.max(result, 0) : 0;
}

export function buildActivityHeatmap(sessions, { now = new Date(), value = () => 1 } = {}) {
  const today = startOfDay(now);
  const since = shiftDay(today, -364);
  const firstSunday = shiftDay(since, -since.getDay());
  const lastSaturday = shiftDay(today, 6 - today.getDay());
  const startKey = localDateKey(since);
  const endKey = localDateKey(today);
  const byDay = new Map();

  for (const session of sessions) {
    const key = localDateKey(session.modified);
    if (!key || key < startKey || key > endKey) continue;
    if (!byDay.has(key)) byDay.set(key, { value: 0, sessions: 0, tools: new Map() });
    const day = byDay.get(key);
    day.value += numericValue(session, value);
    day.sessions++;
    const tool = session.provider || "unknown";
    day.tools.set(tool, (day.tools.get(tool) || 0) + 1);
  }

  const weeks = [];
  const months = [];
  let lastMonth = "";
  for (let date = new Date(firstSunday); date <= lastSaturday; date = shiftDay(date, 7)) {
    const week = [];
    for (let offset = 0; offset < 7; offset++) {
      const dayDate = shiftDay(date, offset);
      const key = localDateKey(dayDate);
      const outside = key < startKey || key > endKey;
      const month = `${dayDate.getFullYear()}-${dayDate.getMonth()}`;
      if (!outside && month !== lastMonth) {
        months.push({ week: weeks.length, label: dayDate.toLocaleString("en", { month: "short" }) });
        lastMonth = month;
      }
      const day = byDay.get(key);
      week.push({ date: key, outside, value: day?.value || 0, sessions: day?.sessions || 0,
        tools: [...(day?.tools || [])].map(([provider, count]) => ({ provider, sessions: count })).sort((a, b) => b.sessions - a.sessions || a.provider.localeCompare(b.provider)) });
    }
    weeks.push(week);
  }
  return { weeks, months, max: Math.max(1, ...[...byDay.values()].map(day => day.value)),
    sessions: [...byDay.values()].reduce((total, day) => total + day.sessions, 0), activeDays: byDay.size };
}

export function buildUsageChart(sessions, { now = new Date(), value = () => 1, timeView = "weekly", groupBy = "provider" } = {}) {
  const bucketDays = timeView === "daily" ? 1 : timeView === "weekly" ? 7 : 30;
  const rangeDays = timeView === "daily" ? 30 : timeView === "weekly" ? 90 : 365;
  const today = startOfDay(now);
  const since = shiftDay(today, -(rangeDays - 1));
  const dates = [];
  const bucketMap = Object.create(null);
  const groupSet = new Set();

  for (let offset = 0; offset < rangeDays; offset += bucketDays) {
    const key = localDateKey(shiftDay(since, offset));
    dates.push(key);
    bucketMap[key] = Object.create(null);
  }
  const startKey = localDateKey(since);
  const endKey = localDateKey(today);
  for (const session of sessions) {
    const key = localDateKey(session.modified);
    if (!key || key < startKey || key > endKey) continue;
    const offset = dayNumber(new Date(session.modified)) - dayNumber(since);
    const bucketKey = dates[Math.floor(offset / bucketDays)];
    const group = (groupBy === "provider" ? session.provider : session.projectName) || "unknown";
    groupSet.add(group);
    bucketMap[bucketKey][group] = (bucketMap[bucketKey][group] || 0) + numericValue(session, value);
  }
  const max = Math.max(1, ...dates.map(key => Object.values(bucketMap[key]).reduce((total, val) => total + val, 0)));
  return { dates, bucketMap, groups: [...groupSet], max, bucketDays };
}
