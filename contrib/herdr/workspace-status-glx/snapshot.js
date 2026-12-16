const STALE_AFTER_MS = 35_000;
const WATCH_STATUSES = new Set(["pending", "running", "success", "failed", "canceled", "skipped", "manual", "unknown"]);

export const outcomes = {
  pipeline_success: { label: "passed", level: "success" },
  pipeline_failed: { label: "failed", level: "error" },
  pipeline_canceled: { label: "canceled", level: "warning" },
};

function timestamp(value) {
  return typeof value === "string" ? Date.parse(value) : NaN;
}

function validTarget(target) {
  return target && typeof target.host === "string" && target.host.length > 0 &&
    typeof target.project === "string" && target.project.length > 0 &&
    typeof target.pipeline_id === "string" && /^[1-9][0-9]{0,18}$/.test(target.pipeline_id);
}

export function parseSnapshot(text) {
  const s = JSON.parse(text);
  if (!s || s.version !== 1 || typeof s.session_id !== "string" || !/^[a-f0-9]{32}$/.test(s.session_id) ||
      !Number.isFinite(timestamp(s.updated_at)) || typeof s.stopped !== "boolean" ||
      !Array.isArray(s.watches) || !Array.isArray(s.events) || s.events.length > 64) {
    throw new Error("Unsupported glx watch snapshot");
  }
  for (const w of s.watches) {
    if (!validTarget(w) || !WATCH_STATUSES.has(w.status) || typeof w.refresh_failed !== "boolean" ||
        (w.last_success_at !== undefined && !Number.isFinite(timestamp(w.last_success_at)))) {
      throw new Error("Invalid watch in glx snapshot");
    }
  }
  let lastID = 0;
  for (const e of s.events) {
    if (!validTarget(e) || !Object.hasOwn(outcomes, e.kind) || !Number.isSafeInteger(e.id) || e.id <= lastID ||
        !Number.isFinite(timestamp(e.at))) {
      throw new Error("Invalid event in glx snapshot");
    }
    lastID = e.id;
  }
  return s;
}

function summarize(watches) {
  const running = watches.filter(w => w.status === "running").length;
  const queued = watches.filter(w => w.status === "pending").length;
  const failed = watches.filter(w => w.status === "failed").length;
  const waiting = watches.filter(w => w.status === "manual").length;
  const counts = [
    running && `${running} running`, queued && `${queued} queued`,
    failed && `${failed} failed`, waiting && `${waiting} manual`,
  ].filter(Boolean).join(" · ");
  if (watches.some(w => w.refresh_failed || w.status === "unknown")) {
    return { label: counts ? `CI unknown · last seen ${counts}` : "CI unknown", tone: "working" };
  }
  if (!watches.length) return { label: "CI: no watches", tone: "dim" };
  return { label: counts ? `CI: ${counts}` : "CI idle", tone: failed ? "blocked" : "muted" };
}

export class Feed {
  label = "CI offline";
  tone = "dim";
  session = null;
  lastID = 0;

  disconnected(label, tone) {
    this.label = label;
    this.tone = tone;
    this.session = null;
    return [];
  }

  read(text, now = Date.now()) {
    if (text === null) return this.disconnected("CI offline", "dim");

    let s;
    try {
      s = parseSnapshot(text);
    } catch {
      return this.disconnected("CI unknown", "working");
    }
    if (s.stopped) return this.disconnected("CI offline", "dim");
    if (Math.abs(now - timestamp(s.updated_at)) > STALE_AFTER_MS) {
      return this.disconnected("CI stale", "working");
    }

    const newSession = s.session_id !== this.session;
    const events = newSession ? [] : s.events.filter(e => e.id > this.lastID);
    const maxID = s.events.at(-1)?.id ?? 0;
    this.session = s.session_id;
    this.lastID = newSession ? maxID : Math.max(this.lastID, maxID);
    ({ label: this.label, tone: this.tone } = summarize(s.watches));
    return events;
  }
}
