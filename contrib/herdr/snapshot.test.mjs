import assert from "node:assert/strict";
import test from "node:test";
import { Feed } from "./workspace-status-glx/snapshot.js";

const now = Date.parse("2026-01-01T10:00:00Z");
const timestamp = new Date(now).toISOString();
const snapshot = {
  version: 2, session_id: "a".repeat(32), updated_at: timestamp, stopped: false,
  inbox: { reviews: 3, ready: 2, feedback: 1, passed: 4, running: 2, failed: 1, refresh_failed: false },
  watches: [], events: [],
};
const event = { host: "gitlab.test", project: "group/project", change: "!42", title: "Update", at: timestamp };

test("counts do not require watches and CI changes are silent", () => {
  const feed = new Feed();
  assert.deepEqual(feed.read(JSON.stringify(snapshot), now), []);
  assert.deepEqual(feed.parts.map(p => p.label), [
    "3 reviews", "2 ready to merge", "New feedback: 1", "CI: ✓ 4  ● 2  ✗ 1",
  ]);
  const inbox = { ...snapshot.inbox, failed: 2, refresh_failed: true };
  assert.deepEqual(feed.read(JSON.stringify({ ...snapshot, inbox }), now), []);
  assert.match(feed.parts[0].label, /partial/);
  assert.match(feed.parts.at(-1).label, /✗ 2/);
});

test("feedback with approval stays separate from other comments and change requests", () => {
  const feed = new Feed();
  const inbox = { ...snapshot.inbox, approved_feedback: 2, changes_requested: 1 };
  feed.read(JSON.stringify({ ...snapshot, inbox }), now);
  assert.deepEqual(feed.parts.slice(2, 4), [
    { label: "Changes requested: 1", tone: "blocked" },
    { label: "New feedback: 1 without approval · 2 with approval", tone: "working" },
  ]);
  inbox.feedback = 0;
  inbox.changes_requested = 0;
  feed.read(JSON.stringify({ ...snapshot, inbox }), now);
  assert.deepEqual(feed.parts[2], { label: "New feedback: 2 with approval", tone: "muted" });
});

test("first attachment and restarts skip history; each new action appears once", () => {
  const feed = new Feed();
  const events = [{ ...event, id: 1, kind: "ready" }];
  const read = () => feed.read(JSON.stringify({ ...snapshot, events }), now);
  assert.deepEqual(read(), []);
  for (const kind of ["review_requested", "changes_requested", "feedback", "ready"]) {
    events.push({ ...event, id: events.length + 1, kind });
    assert.deepEqual(read(), [events.at(-1)]);
    assert.deepEqual(read(), []);
  }
  assert.deepEqual(feed.read(JSON.stringify({ ...snapshot, events, session_id: "b".repeat(32) }), now), []);
});

test("invalid, stale and stopped feeds do not show live counts", () => {
  const feed = new Feed();
  for (const [s, label] of [
    [{ ...snapshot, inbox: { ...snapshot.inbox, feedback: -1 } }, "glx unknown"],
    [{ ...snapshot, inbox: { ...snapshot.inbox, approved_feedback: -1 } }, "glx unknown"],
    [{ ...snapshot, updated_at: new Date(now - 36000).toISOString() }, "glx stale"],
    [{ ...snapshot, stopped: true }, "glx offline"],
  ]) {
    assert.deepEqual(feed.read(JSON.stringify(s), now), []);
    assert.equal(feed.parts[0].label, label);
  }
});
