const STALE_AFTER_MS = 35_000;
const WATCH_STATUSES = new Set(["pending", "running", "success", "failed", "canceled", "skipped", "manual", "unknown"]);

export const outcomes = {
  ready: { label: "Ready to merge", level: "success" },
  feedback: { label: "New feedback", level: "info" },
  changes_requested: { label: "Changes requested", level: "warning" },
  review_requested: { label: "Review requested", level: "info" },
};

function timestamp(value) {
  return typeof value === "string" ? Date.parse(value) : NaN;
}

function validTarget(target) {
  return target && typeof target.host === "string" && target.host.length > 0 &&
    typeof target.project === "string" && target.project.length > 0;
}

export function parseSnapshot(text) {
  const s = JSON.parse(text);
  if (!s || s.version !== 2 || typeof s.session_id !== "string" || !/^[a-f0-9]{32}$/.test(s.session_id) ||
      !Number.isFinite(timestamp(s.updated_at)) || typeof s.stopped !== "boolean" ||
      !Array.isArray(s.watches) || !Array.isArray(s.events) || s.events.length > 64) {
    throw new Error("Unsupported glx snapshot");
  }
  const validCount = n => Number.isSafeInteger(n) && n >= 0;
  if (s.inbox !== null && (!s.inbox || typeof s.inbox.refresh_failed !== "boolean" ||
      !["reviews", "ready", "feedback", "passed", "running", "failed"].every(key => validCount(s.inbox[key])) ||
      !["approved_feedback", "changes_requested"].every(key => s.inbox[key] === undefined || validCount(s.inbox[key])))) {
    throw new Error("Invalid glx inbox");
  }
  for (const w of s.watches) {
    if (!validTarget(w) || typeof w.pipeline_id !== "string" || !/^[1-9][0-9]{0,18}$/.test(w.pipeline_id) ||
        !WATCH_STATUSES.has(w.status) || typeof w.refresh_failed !== "boolean" ||
        (w.last_success_at !== undefined && !Number.isFinite(timestamp(w.last_success_at)))) {
      throw new Error("Invalid watch in glx snapshot");
    }
  }
  let lastID = 0;
  for (const e of s.events) {
    if (!validTarget(e) || typeof e.change !== "string" || !/^[!#][1-9][0-9]*$/.test(e.change) ||
        typeof e.title !== "string" || !Object.hasOwn(outcomes, e.kind) || !Number.isSafeInteger(e.id) || e.id <= lastID ||
        !Number.isFinite(timestamp(e.at))) {
      throw new Error("Invalid event in glx snapshot");
    }
    lastID = e.id;
  }
  return s;
}

function summarize(inbox) {
  if (!inbox) return [{ label: "glx syncing", tone: "dim" }];
  const { reviews, ready, feedback, passed, running, failed } = inbox;
  const counts = [];
  if (feedback && inbox.approved_feedback !== undefined) counts.push(`${feedback} without approval`);
  if (inbox.approved_feedback) counts.push(`${inbox.approved_feedback} with approval`);
  const parts = [
    { label: `${reviews} review${reviews === 1 ? "" : "s"}`, tone: reviews ? "working" : "dim" },
    { label: `${ready} ready to merge`, tone: ready ? "muted" : "dim" },
    ...(inbox.changes_requested ? [{ label: `Changes requested: ${inbox.changes_requested}`, tone: "blocked" }] : []),
    { label: `New feedback: ${counts.join(" · ") || feedback}`, tone: feedback ? "working" : inbox.approved_feedback ? "muted" : "dim" },
    { label: `CI: ✓ ${passed}  ● ${running}  ✗ ${failed}`, tone: failed ? "blocked" : "muted" },
  ];
  if (inbox.refresh_failed) parts.unshift({ label: "glx partial · last seen", tone: "working" });
  return parts;
}

export class Feed {
  parts = [{ label: "glx offline", tone: "dim" }];
  session = null;
  lastID = 0;

  disconnected(label, tone) {
    this.parts = [{ label, tone }];
    this.session = null;
    return [];
  }

  read(text, now = Date.now()) {
    if (text === null) return this.disconnected("glx offline", "dim");

    let s;
    try {
      s = parseSnapshot(text);
    } catch {
      return this.disconnected("glx unknown", "working");
    }
    if (s.stopped) return this.disconnected("glx offline", "dim");
    if (Math.abs(now - timestamp(s.updated_at)) > STALE_AFTER_MS) {
      return this.disconnected("glx stale", "working");
    }

    const newSession = s.session_id !== this.session;
    const events = newSession ? [] : s.events.filter(e => e.id > this.lastID);
    const maxID = s.events.at(-1)?.id ?? 0;
    this.session = s.session_id;
    this.lastID = newSession ? maxID : Math.max(this.lastID, maxID);
    this.parts = summarize(s.inbox);
    return events;
  }
}
