import { View, div, svg } from "gpui-kit";
import { h_flex } from "gpui-base";
import {
  spaces, agents, theme, run, window, keys, checking, readTextFile, watchFolder, panes,
  terminals, nextCommand, notify, props,
} from "herdr";
import { Feed, outcomes } from "./snapshot.js";

function formatShortcut(keys, mac) {
  const labels = mac
    ? { control: "⌃", alt: "⌥", shift: "⇧", platform: "⌘", function: "Fn" }
    : { control: "Ctrl", alt: "Alt", shift: "⇧", platform: "Super", function: "Fn" };
  const modifier = new Map([
    ["ctrl", "control"], ["alt", "alt"], ["shift", "shift"], ["fn", "function"],
    ["cmd", "platform"], ["super", "platform"], ["win", "platform"],
    ["secondary", mac ? "platform" : "control"],
  ]);
  const keyLabels = new Map([...Object.entries(labels), ["escape", "Esc"], ["pageup", "Page Up"], ["pagedown", "Page Down"]]);
  const lowerAscii = text => text.replace(/[A-Z]/g, letter => letter.toLowerCase());

  return (keys ?? "").split(/\p{White_Space}+/u).filter(Boolean).map(stroke => {
    const parts = stroke.split("-");
    const held = new Set();
    let key;
    for (let i = 0; i < parts.length; i++) {
      const part = parts[i];
      const lower = lowerAscii(part);
      const mod = modifier.get(lower);
      if (mod) {
        held.add(mod);
      } else if (i === parts.length - 1) {
        if (/^[A-Z]$/.test(part)) held.add("shift");
        key = lower;
      } else if (parts[i + 1] === "" && stroke.endsWith("-")) {
        key = "-";
        break;
      } else if (parts[i + 1].length > 1 && parts[i + 1].startsWith(">")) {
        key = part;
        i++;
      } else {
        return stroke;
      }
    }
    // A modifier-only stroke presses the first held key in GPUI's priority order.
    if (key === undefined) {
      key = ["shift", "control", "alt", "platform", "function"].find(mod => held.has(mod));
      if (key === undefined) return stroke;
      held.delete(key);
    }
    const first = [...key][0] ?? "";
    const label = keyLabels.get(key) ?? first.toUpperCase() + key.slice(first.length);
    return [...Object.keys(labels).filter(mod => held.has(mod)).map(mod => labels[mod]), label].join(mac ? "" : " ");
  }).join(", ");
}

export default class WorkspaceStatus extends View {
  init(initialProps, cx) {
    const config = props() ?? initialProps;
    this.snapshot = config?.snapshot;
    this.repo = config?.repo;
    if (!this.snapshot?.startsWith("/")) return;
    this.feed = new Feed();
    if (checking()) return;

    this.watch(cx);
    this.refresh(cx);
    // This also checks liveness during silent periods and recovers if a
    // directory watch fails or misses an atomic replacement.
    cx.timer.every(5_000, cx => {
      this.watch(cx);
      this.refresh(cx);
    });
    cx.spawn(async () => {
      for (;;) {
        if (await nextCommand() === "open-glx") this.openGlx();
      }
    });
  }

  watch(cx) {
    if (this.watching) return;
    this.watching = true;
    const directory = this.snapshot.slice(0, this.snapshot.lastIndexOf("/")) || "/";
    cx.spawn(async cx => {
      try {
        for (;;) {
          const paths = await watchFolder(directory);
          if (!paths.length) break;
          this.refresh(cx);
        }
      } catch {
        // The timer keeps reading the file and retries the directory watch.
      } finally {
        this.watching = false;
      }
    });
  }

  refresh(cx) {
    this.readPending = true;
    if (this.reading) return;
    this.reading = true;
    cx.spawn(async cx => {
      try {
        while (this.readPending) {
          this.readPending = false;
          const previous = JSON.stringify(this.feed.parts);
          let events;
          try {
            events = this.feed.read(await readTextFile(this.snapshot));
          } catch {
            events = this.feed.disconnected("glx unknown", "working");
          }
          if (previous !== JSON.stringify(this.feed.parts)) cx.notify();
          for (const event of events) {
            const outcome = outcomes[event.kind];
            notify({
              title: `${outcome.label} · ${event.project} ${event.change}`,
              body: `${event.title} · ${event.host}`,
              level: outcome.level,
              action: { name: "workspace-status-glx.open-glx" },
            });
          }
        }
      } finally {
        this.reading = false;
      }
    });
  }

  openGlx() {
    const localTabs = spaces().filter(s => s.machine === null).flatMap(s => s.tabs);
    const localIDs = new Set(localTabs.map(t => t.id));
    const localPanes = panes().filter(p => p.terminal && localIDs.has(p.tab));
    const foreground = new Map(terminals().map(t => [t.address, t.foreground]));
    const pane = localPanes.find(p => p.program?.key === "glx" ||
      (this.repo && foreground.get(p.terminal)?.name === "make" &&
        foreground.get(p.terminal)?.cwd === this.repo && foreground.get(p.terminal)?.argv?.slice(1).includes("run"))) ??
      localPanes.find(p => this.repo && p.cwd === this.repo &&
        localTabs.some(t => t.id === p.tab && t.name.toLowerCase() === "glx"));
    if (pane) run("tab.select", { id: pane.tab });
  }

  // The palette key as actually bound, not a hardcoded one; without a
  // binding the hint stays useful ("commands") instead of lying.
  hint(t) {
    const b = keys().find((k) => k.section === "global" && k.action === "app.palette");
    const key = formatShortcut(b?.keys, window()?.platform === "macos");
    return key ? `${key}  commands` : "commands";
  }

  render() {
    const t = theme();
    const space = spaces().find(s => s.active);
    const list = agents();
    const needs = list.filter(a => a.status === "blocked").length;
    const label = (icon, text) => h_flex().gap(6).items_center().child(svg(`mods/workspace-chrome/${icon}.svg`).size(13)).child(text);
    return h_flex().size_full().px(14).gap(16).items_center().bg(t.chrome).border_t(1).border_color(t.border).text_size(11.8).text_color(t.muted)
      .child(label(space?.machine ? "server" : "monitor", space?.machine ?? "This computer"))
      .when(Boolean(space?.branch), el => el.child(label("branch", space.branch)))
      .child(h_flex().gap(6).items_center().child(div().size(6).rounded(3).bg(t.dim)).child(`${list.length} ${list.length === 1 ? "agent" : "agents"}`)
        .when(needs > 0, el => el.child(div().text_color(t.blocked).child(`· ${needs} ${needs === 1 ? "needs" : "need"} you`))))
      .when(Boolean(this.feed), el => {
        let inbox = h_flex().id("glx-inbox").gap(12)
          .cursor_pointer().hover(s => s.bg(t.hover)).tooltip("Open glx · CI: passed, running, failed")
          .on_click(() => this.openGlx());
        for (const part of this.feed.parts) inbox = inbox.child(div().text_color(t[part.tone]).child(part.label));
        return el.child(inbox);
      })
      .child(div().flex_1())
      .child(div().id("palette").text_color(t.dim).on_click(() => run("app.palette")).child(this.hint(t)));
  }
}
