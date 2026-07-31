/**
 * Run an async refresh without overlapping requests. The timer pauses while
 * the document is hidden and resumes with an immediate refresh when visible.
 */
export function createPoller(task, intervalMs) {
  let timer = null;
  let running = false;
  let stopped = false;

  async function run() {
    if (stopped || running || (typeof document !== "undefined" && document.hidden)) return;
    running = true;
    try {
      await task();
    } finally {
      running = false;
    }
  }

  function schedule() {
    if (stopped) return;
    if (timer) clearTimeout(timer);
    timer = setTimeout(async () => {
      await run();
      schedule();
    }, intervalMs);
  }

  function onVisibility() {
    if (!document.hidden) {
      run();
      schedule();
    }
  }

  if (typeof document !== "undefined") document.addEventListener("visibilitychange", onVisibility);
  run().finally(schedule);

  return {
    refresh: run,
    stop() {
      stopped = true;
      if (timer) clearTimeout(timer);
      if (typeof document !== "undefined") document.removeEventListener("visibilitychange", onVisibility);
    },
  };
}
