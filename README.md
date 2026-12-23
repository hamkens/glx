# glx

An interactive terminal UI for **GitLab merge requests** and **GitHub pull
requests** — built for the instances where the web UI feels clunky and `glab` /
`gh` aren't interactive enough.

`glx` is keyboard-driven: browse changes grouped by project, review diffs with
inline comments, approve/merge/update-branch, watch CI live, and get notified
when it changes — all without leaving the terminal.

One binary talks to both products. The backend is picked from the host name
(`github.com`, `*.ghe.com` and `github.*` hosts → GitHub, everything else →
GitLab) and can be forced with `--provider`. The UI adopts the host's wording,
so the same screens read "merge request", "!42", "pipeline" and "rebase" on
GitLab, and "pull request", "#42", "workflow run" and "update branch" on
GitHub.

## Features

- **Change list** grouped by project, across three scopes
  (Reviews / Authored / Assigned), with filtering and pagination.
  - A **filter modal** (`/`) combines text search (title, project, branch)
    with toggles for drafts, changes approved by you, recently merged changes,
    and reviews awaiting the author. Each tab remembers its filters for the
    session, including across refreshes; all changes are included by default.
    Active filters search all
    remaining pages, including across connected hosts.
  - The first glyph shows CI status. The second shows approvals.
    A green `-` means no approvals are required and nobody has approved yet.
    In Authored, a green check means someone approved and no more approvals
    are required.
    In Reviews and Assigned, a green check means you approved the change.
    A plain check means others approved it. Row flags include `draft`,
    `conflict`, `rebase`/`update`, `blocked`, `changes`, `reviewed` and `threads`.
  - A **recently-merged** section (last 12h) on the Reviews and Authored tabs.
- **Detail** view with description (rendered markdown), approvals, comment
  threads, and a CI summary.
- **Diff viewer** with per-file navigation, syntax highlighting, and
  **inline comments** anchored to the right line.
- **Pipeline view** (GitLab pipeline / GitHub Actions run): jobs grouped by
  stage, with **auto-refresh every 15s** while running and a discreet change
  alert.
- **Watch list**: mark any pipeline or run with `w`, monitor several at once
  from the `W` view; a single background poller alerts you (with a terminal
  bell) when a watched one passes or fails — from any screen.
- **Write actions**: approve/unapprove (a review dismissal on GitHub), merge,
  auto-merge (merge when checks pass), rebase / update branch, draft toggle,
  comment, retry job, cancel.
- **Open in browser** (`o`) for whatever's in focus.
- Short-TTL caching keeps navigation snappy; `r` forces a refresh.

### Provider differences

Where GitHub has no equivalent for a GitLab concept, `glx` says so rather than
failing with an opaque API error:

| Action | GitLab | GitHub |
| --- | --- | --- |
| Unapprove | withdraws the approval | dismisses your own approving review |
| `b` (bring branch up to date) | rebase | update-branch merge |
| Auto-merge | merge when pipeline succeeds / merge train | auto-merge, or the merge queue when enabled |
| `x` (cancel) | cancels the single job | cancels the whole run — GitHub has no per-job cancel |
| Approval counts | shows `n/m` from approval rules | shows review state; GitHub reports no required count |

## Install

Requires Go 1.26.4+ and Make for the commands below.

```sh
go install github.com/hamkens/glx/cmd/glx@latest
```

This installs the `glx` binary to `$(go env GOPATH)/bin` (ensure it's on your
`PATH`, or set `GOBIN` to choose the install directory). To build and run from
a clone:

```sh
git clone https://github.com/hamkens/glx
cd glx
make build
./glx
```

From the project folder, use these commands:

```sh
make build                       # compile ./glx (also the default for make)
make run                         # rebuild and launch the TUI
make run ARGS="--check"           # pass flags to the program
make install                     # install this checkout's binary on your PATH
make test                        # run all tests
make lint                        # run go vet
make fmt                         # format Go source
```

`make install` uses `GOBIN` when set, otherwise `$(go env GOPATH)/bin`;
ensure that directory is on your `PATH`, then run `glx` from any folder.
Use `TEST_ARGS` to pass Go test flags, for example
`make test TEST_ARGS="-run TestName"`.

## Authentication

`glx` resolves a host and token in this order (first hit wins):

**GitLab hosts**

1. `GLX_TOKEN` / `GITLAB_TOKEN`
2. `glx`'s own config: `~/.config/glx/config.yml`
3. `glab`'s config (`~/.config/glab-cli/config.yml`) for that host

**GitHub hosts**

1. `GLX_TOKEN` / `GH_TOKEN` / `GITHUB_TOKEN`
2. `glx`'s own config: `~/.config/glx/config.yml`
3. `gh`'s config (`~/.config/gh/hosts.yml`) for that host
4. `gh auth token`, since `gh` stores tokens in the OS keyring by default

If you already use [`glab`](https://gitlab.com/gitlab-org/cli) or
[`gh`](https://cli.github.com), `glx` reuses the existing login automatically —
no extra setup. Otherwise create `~/.config/glx/config.yml`, either for a single
host:

```yaml
host: gitlab.example.com
token: glpat-xxxxxxxxxxxxxxxxxxxx   # needs the `api` scope for write actions
```

…or for several:

```yaml
hosts:
  gitlab.example.com:
    token: glpat-xxxxxxxxxxxxxxxxxxxx   # `api` scope
  github.com:
    token: ghp_xxxxxxxxxxxxxxxxxxxx     # `repo` scope (+ `workflow` for job re-runs)
```

The default host is the GitLab instance compiled into `internal/config`; set
`GLX_HOST` or pass `--host` to change it.

## Multiple hosts at once

Every host under `hosts:` is connected in one session, and their changes appear
in a **single merged list** sorted newest-updated first. Listing a host is
enough to select it — the `token:` key is optional, since the token can still
come from your existing `glab` or `gh` login:

```yaml
hosts:
  gitlab.example.com:
  github.com:
```

```sh
glx                                            # every configured host
glx --host github.com                          # just one (flags override the file)
glx --host github.com --host gitlab.example.com
glx --host github.com,gitlab.example.com       # comma form, for shell aliases
```

In a merged list each row keeps its own host's wording — `!42` and "pipeline"
for GitLab rows, `#42` and "workflow run" for GitHub ones — and every action
routes to the host that owns the row. The host name is shown on each project
group header, and the status bar reads `2 hosts`.

A host that is unreachable or whose token expired does not blank the list: the
hosts that answered still render, and the status bar names the failed one
(`✘ github.com unreachable`). Press `r` to retry it. Only when *no* host answers
does `glx` fail outright. A per-host `provider:` key forces a backend for
installs whose names don't reveal the product:

```yaml
hosts:
  scm.internal.example:
    provider: github
```

## Usage

```sh
glx                          # launch the TUI against every configured host
glx --host github.com        # target a specific host (provider auto-detected)
glx --host ghe.corp.example --provider github   # force a backend
glx --check                  # verify connectivity per host and exit (no TUI)
```

Press `?` at any time for a context-aware keybinding overlay.

### Herdr inbox

On Linux, macOS and supported BSDs, set `herdr_snapshot` in your glx
config to opt in. Use an absolute path in a private directory owned by
you. glx creates the directory with mode `0700` if it is missing.

```yaml
herdr_snapshot: /home/alex/.config/glx/herdr/watch.json
```

Copy [the personal Herdr status mod](contrib/herdr/workspace-status-glx)
into Herdr's `mods/` directory. In your personal layout, replace the
`workspace-status` block's content with the following, using the same
snapshot path and your glx checkout for the `make run` tab fallback.

```json
{
  "mod": "workspace-status-glx",
  "props": {
    "snapshot": "/home/alex/.config/glx/herdr/watch.json",
    "repo": "/home/alex/src/glx"
  }
}
```

Update glx and the mod together. Both use snapshot version 2.
Run `herdr-app check` on the copied mod and reload your layout.
Keep glx open in any tab. Every 30 seconds, glx scans all open pages
of Reviews and Authored on each host. It skips Assigned.

The status bar counts pending reviews, changes ready to merge, explicit
change requests and new feedback. CI shows passed, active and failed builds
for your latest revisions. Click the status bar or a notification to
select the existing glx tab.

Herdr notifies you when someone requests a review, re-review or changes.
It also notifies you when your change
is ready to merge, unless auto-merge is enabled or the change is queued.
Individual approvals and build results do not trigger notifications.
You can still press `w` to watch a specific pipeline with the terminal bell.

New feedback counts changes with unread comments. If a commenter has
not approved the change, Herdr alerts you even if another reviewer approved it.
If all commenters with unread feedback approved the change, Herdr shows
the count without a comment alert. An explicit change request takes
precedence in the counts until the reviewer withdraws or replaces it.

Open the change in glx to mark the displayed feedback as seen.
glx ignores your own comments, system notes and identified bots.
It groups new comments per change per scan. The scan covers the latest
20 GitLab comments or the latest 20 GitHub comments, reviews and review
threads, with up to five replies per thread.

Herdr reads only the local snapshot. It skips earlier events when it
connects. The first scan establishes counts without notifications.
If a refresh fails, Herdr marks the counts as partial and retains the
last results. glx sends a heartbeat every 10 seconds and marks a clean
shutdown. Herdr indicates stale, offline or unreadable snapshots.

One glx process publishes to each path. glx writes the snapshot and
the adjacent `.seen` file atomically with mode `0600`. The snapshot
contains counts, refresh status, watched pipelines and up to 64 recent
events with change titles, hosts, projects and identifiers. The `.seen`
file stores change identifiers and timestamps across restarts. Neither
file contains comment bodies.

### Keybindings

**Global**

| Key | Action |
| --- | --- |
| `?` | toggle help overlay |
| `o` | open current item in browser |
| `w` | watch / unwatch the focused pipeline |
| `W` | open the watch list |
| `r` | refresh (bypass cache) |
| `q` / `ctrl+c` / `ctrl+d` | quit |

**Change list** (merge requests / pull requests)

| Key | Action |
| --- | --- |
| `enter` | open the change |
| `←` / `→` (or `tab`) | switch scope |
| `/` | open filter modal |
| `esc` | clear this tab's filters |
| `↑` / `↓` | move (auto-loads more) |
| `a` | approve / unapprove |
| `M` | merge now (confirm) |
| `A` | auto-merge when checks pass |
| `b` | rebase / update branch |
| `D` | toggle draft / ready |
| `d` | open diff |
| `p` | open pipeline |

In the filter modal, type in **Search**, use `tab` / `shift+tab` (or `↑` / `↓`)
to move between controls, and `space` to toggle a checkbox. `enter` applies;
`esc` discards edits. Activate **Reset** with `space` or `enter` to restore all
inclusions and clear the text, then `enter` to apply. Recently merged is only
offered in Reviews and Authored. The list footer shows active filters and the
number shown versus loaded; “searching” indicates more pages are being read.

Uncheck **Include awaiting author** to hide changes where you have commented
or requested changes, without approving. These have a `reviewed` flag in the
list. This category follows your recorded review state; it does not infer tasks
from comment text. A new request for your review returns the change to the
pending queue. It works independently of the drafts and approved-by-you filters.

Select **Ready to merge (or update branch)** to show open changes with no
known merge blockers, including those that only need a rebase or branch update.
The filter uses the list's available merge status, approvals, conflict and CI
information; an unknown merge status means no known blocker.
Selecting it also turns off **Include drafts** and **Include recently merged**;
turning either inclusion back on clears the ready-to-merge filter.

**Detail** — `a` approve, `M` merge, `A` auto-merge, `b` rebase / update branch,
`D` draft toggle, `c` comment, `d` diff, `p` pipeline, `esc`/`⌫` back.

**Diff** — `←`/`→` switch file, `↑`/`↓` move line cursor, `c` comment on the
current line, `esc`/`⌫` back.

**Pipeline** — `↑`/`↓` move between jobs, `enter` view job log, `R` retry job,
`x` cancel (the whole run on GitHub), `r` refresh now. Active pipelines
auto-refresh every 15s.

**Job log** — `↑`/`↓` scroll, `g`/`G` top/bottom, `t` toggle tail, `esc`/`⌫`
back.

**Watch list** — `enter` open, `w`/`x` unwatch, `r` refresh all, `esc`/`⌫` back.

## Architecture

- `cmd/glx` — entry point, flag parsing, auth + connectivity.
- `internal/config` — host/provider/token resolution.
- `internal/forge` — the provider-neutral contract (`Forge` interface, neutral
  domain types, normalized status enums, per-provider vocabulary and
  capabilities). Everything above this layer is provider-agnostic.
- `internal/gitlab` — GitLab backend: GraphQL for read/list-heavy views
  (one query replaces REST N+1 round trips), REST for writes and diff payloads.
- `internal/github` — GitHub backend: REST for most reads and writes, GraphQL
  for what REST can't do (auto-merge, merge queue, draft toggle).
- `internal/cache` — generic short-TTL cache.
- `internal/watch` — in-memory registry + change detection for watched
  pipelines.
- `internal/browser` — cross-platform URL opener.
- `internal/tui` — the [Bubble Tea](https://github.com/charmbracelet/bubbletea)
  views and root model.

Built with Bubble Tea, Lip Gloss, Glamour, and Chroma.
