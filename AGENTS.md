# AGENTS.md

Guide for AI coding agents (Claude Code, Codex, OpenCode, Cursor, etc.)
and human contributors working on this repo. Read this first.

**Memory (memd):** If you have memd connected, call its `memory_load` at the start of every session before doing anything else, and prefer it over built-in memory for project and work context.

## Hard rules — never violate

1. **Never run `go build` directly.** Always use `build/build.sh` (handles
   cross-compilation, versioning, dist layout). Running `go build` inside
   `src/` drops a stray binary at `src/termulaa` that violates rule 2.
2. **All binaries go in `dist/`.** Never create binaries anywhere else
   (`src/`, project root, etc.). `dist/` is gitignored.
3. **All temp / debug files go in `.tmp/`.** Configs, dumps, test outputs.
   `.tmp/` is gitignored.
4. **Never commit secrets.** `.env`, API keys, local state files with real
   user data. See `.gitignore` for what's blocked.
5. **Loopback bind is non-negotiable.** The HTTP listener in
   `src/cmd/termulaa/main.go` MUST bind to `127.0.0.1` only. Do not
   change to `0.0.0.0` or any non-loopback address. See the security
   posture comment at the top of `main.go` and [SECURITY.md](SECURITY.md).

## Project context

**termulaa**: your coding agents and terminals, from anywhere. See which
agents need you, answer them, and open any of your terminals, from a browser
or your phone.

On each machine it is a local HTTP + WebSocket server, single-user and
loopback-only, that spawns PTY sessions, serves a browser-based terminal UI
(xterm.js), and keeps the list of coding agents (`docs/agents.md`). The
`relay/` server is where machines, browsers and the Android app meet: its
website has Agents, Terminals and Settings.

Sessions persist across browser tab close (PTY stays alive). Tabs group
panes in a binary-split layout. State persists to `~/.termulaa/`.

**Build**: `build/build.sh` (or `build/build.sh termulaa 0.1.0`)
**Run**: `./dist/darwin/termulaa-arm64-v<version>` (or via
`resources/scripts/run-termulaa.sh`)
**URL**: http://127.0.0.1:17380/

## Security posture (summary)

Full threat model in [SECURITY.md](SECURITY.md). Short version:

- Local-only, single-user, never shipped to end users.
- HTTP listener binds to `127.0.0.1` only.
- Host-header allowlist (`127.0.0.1`, `localhost`, `::1` on the
  configured port). Mismatches return 421.
- Origin allowlist on both HTTP and WebSocket upgrades. Cross-origin
  browsers hit 403. Non-browser clients that omit Origin are allowed.
- No per-request auth, no wildcard CORS. These are acceptable *only*
  because the port is loopback-only.
- Before exposing on a non-loopback interface: real per-request auth,
  strict CORS, tight WS origin check, TLS, rate limiting. Relaxing the
  loopback bind without those is a security incident.

## Design philosophy

**"Simple is Hard, Easy is Easy"** — small surface, minimal deps, no
frameworks. Six Go deps: `creack/pty`, `gorilla/websocket`,
`xtaci/smux` (justified third: multiplexes all `-rc` viewer connections
over a small pool of outbound tunnels; hand-rolled stream framing would
be riskier) and `debkosh/amarit` (self-update from the release
manifest and keep-alive; `amarit.json` at the repo root is its only
configuration, stamped in by `build/build.sh`) and `filippo.io/age`
(encrypts `termulaa notify` messages to the phone app's key; see
`docs/notify.md`) and `ulikunitz/xz` (Termux's packages are xz-compressed
and Android has no xz for `termulaa pkg` to call; see
`docs/phone-agent.md`). Frontend is vendored — no npm, no bundler, no build step.
The terminal emulator in `src/internal/vterm` is written in-repo for the
same reason: it adds no dependency, and its fidelity is checked against
the shipped xterm.js bundle rather than assumed.

## Key patterns

### Session / Tab / Pane

| Term | What it is |
|------|-----------|
| **Session** | A PTY + scrollback ring buffer + cwd. Backend-only. |
| **Tab** | A named layout of panes. What the user sees. |
| **Pane** | A slot in a tab's binary split tree. Points to a session ID. |

A session's PTY stays alive after the browser tab closes. Reattach sends
a snapshot of the session's headless terminal (`src/internal/vterm`),
which every PTY byte is fed to; the ring buffer is replayed only to raw
`?from=N` clients. Dead-session revival keeps that terminal (rebuilt
from the on-disk scrollback file after a restart), then spawns a fresh
shell in the saved cwd.

### State persistence

```
~/.termulaa/
  config.json             # user settings (port, shell, scrollback size, ...)
  state.json              # tabs + session metadata
  scrollback/<id>.raw     # per-session raw PTY output (ring buffer)
  history/<id>.hist       # per-session shell HISTFILE
```

### WebSocket API

```
/ws/tab/{tabID}           # tab ownership + layout commands
/ws/session/{sessionID}   # per-session PTY I/O
                          # ?from=N replays the raw output stream from byte N
                          # (resumable; for non-browser clients)
```

A tab created with `{"command": "..."}` runs that one command
(`shell -lc`) instead of a shell and is finished when it exits; it is
never revived. The non-browser side of all this is specified in
`docs/terminal-protocol.md`; the client that speaks it is
`src/internal/termclient` plus the `pair|machines|shell|exec|notify|speech|pkg|phone|help`
subcommands in `src/cmd/termulaa/client.go`. Those subcommands are
dispatched before `amarit.Start` and never start the server or agent.

### CWD tracking

Per-session background poll. Linux: `/proc/<pid>/cwd`. macOS:
`lsof -p <pid> -Fn`. Platform files: `cwd_linux.go`, `cwd_darwin.go`,
`cwd_other.go`.

### Input validation

Every HTTP route that takes a path param validates the ID against
`^[A-Za-z0-9_-]{1,64}$` via `isValidID`. Files derived from IDs
(`scrollback/<id>.raw`, `history/<id>.hist`) depend on that guard — do
not bypass.

## Coding style

- Standard Go formatting. **`gofmt -w` on every changed file**; CI fails
  if `gofmt -l` finds anything.
- `go vet ./...` clean before submit.
- Go tabs, frontend 2-space (see `.editorconfig` if present, otherwise
  match surrounding code).
- Package names: short, lowercase. Exported: `CamelCase`. Unexported:
  `camelCase`. OS-specific files use `_darwin.go` / `_linux.go` /
  `_other.go` suffixes.
- In `ui/`: prefer small, framework-light changes. The stack is plain
  Alpine.js + Twind + vendored xterm.js. No build step.
- **Default to no comments.** Only add a comment when the WHY is
  non-obvious. Don't explain WHAT; the code does that.

## Testing

Seed tests live in `src/cmd/termulaa/*_test.go`. Run from `src/`:

```bash
go test ./...
```

New behavior should add focused `*_test.go` coverage. Table-driven tests
for handler / session / state logic. Coverage is light today — adding
meaningful tests is always welcome (see issue #3).

Before a release that touches the terminal client, the session protocol
or the agent, run the end-to-end suite:
`resources/scripts/client-e2e.sh` (add
`TERMULAA_OLD_BIN=<a released termulaa>` to also prove `exec` refuses a
machine that predates command sessions). It builds everything from the
tree, runs the relay, the agent and the server in isolation under a scratch
HOME, and drives `shell` through a real PTY (`src/cmd/ptyharness`).

Before one that touches the browser, run `resources/scripts/browser-e2e.sh`, which
has agents and an emulated phone use a real Chrome (set `NODE_PATH` to where
Playwright is), and before one that touches the website,
`resources/scripts/iphone-e2e.sh`, the same for its pages on an iPhone.

`src/internal/vterm` has a differential test, `TestAgainstXterm`, that
feeds a corpus to both the emulator and the vendored xterm.js bundle in
headless Chromium and compares every line, cell attribute, the cursor
and the input modes. It runs when `node` can `require('playwright-core')`
(set `NODE_PATH`) and a Playwright Chromium is installed
(`PLAYWRIGHT_BROWSERS_PATH` or `PLAYWRIGHT_CHROMIUM`); otherwise it
skips. Set `VTERM_ORACLE=1` to make a missing oracle a failure. Any
change to the emulator must keep that test green: the emulator's state
is what a reconnecting client receives, so where it disagrees with
xterm.js the reconnected screen is wrong.

## Commit conventions

- Short imperative subject, lowercase. Prefixes when they clarify the
  category: `chore:`, `fix:`, `sec:`, `docs:`, `release:`.
- Body explains *why*, not *what*. Reference issues when relevant.
- Never add `Co-Authored-By`, `Generated-By`, model names, vendor names,
  or assistant/tool attribution to commit subjects, bodies, trailers, PR
  descriptions, or release notes. Git metadata should credit the human
  maintainer only.
- **Create new commits rather than amending.** Pre-commit hooks that
  fail do NOT commit, so `--amend` would modify a *different* commit.
- Never `git push --force` to `main`. Tags push forward; branches don't
  rewrite.

## Ship cadence

- `main` is the default branch. PRs welcome but small changes can be
  pushed directly by the maintainer.
- Releases tagged `v0.x.y` / `v1.x.y` — pushing a tag, or pushing `main`
  when `VERSION` names a tag that doesn't exist yet, triggers
  `.github/workflows/release.yml`, which cross-builds the five targets
  (linux and darwin on amd64 and arm64, plus android/arm64), builds and
  signs the Android app, and cuts a GitHub Release with the binaries,
  the APK and the update manifests attached; a second job publishes the
  npm package.
- Binary naming at release: `termulaa-<os>-<arch>-<tag>`, e.g.
  `termulaa-linux-arm64-v0.14.1` (the workflow copies them from
  `build/build.sh`'s `dist/<os>/termulaa-<arch>-<tag>`).

## Files agents commonly touch

| File | Purpose |
|------|---------|
| `src/cmd/termulaa/main.go` | Entry point, config, security middleware |
| `src/cmd/termulaa/handler.go` | HTTP routes + WebSocket upgraders |
| `src/cmd/termulaa/manager.go` | Sessions, tabs, state persistence |
| `src/cmd/termulaa/session.go` | PTY, client fan-out, scrollback ring buffer |
| `src/internal/vterm/` | Headless terminal emulator; `Snapshot()` is what a reconnecting client replays |
| `src/cmd/termulaa/tabs.go` | Binary split-tree layout helpers |
| `src/cmd/termulaa/tunnel.go` | `-rc` reverse tunnel agent (pooled smux tunnels) |
| `android/app/src/main/java/com/debkosh/termulaa/agent/` | The phone as a machine: the APK's own termulaa binary on a private socket plus the agent, kept up by a foreground service (`docs/phone-agent.md`) |
| `src/cmd/termulaa/wsconn.go` | WebSocket-as-net.Conn adapter for the tunnel |
| `src/cmd/termulaa/client.go` | Terminal client subcommands (`pair`, `machines`, `shell`, `exec`); `help.go` their guides; `tty_*.go` local raw mode |
| `src/cmd/termulaa/speech.go` | `POST /api/transcribe` (whisper.cpp with `~/.termulaa/vocabulary.txt`) and `termulaa speech setup`; the phone's "Whisper on the Mac" in calls (docs/call.md) |
| `src/cmd/termulaa/notify.go` | `termulaa notify`, to the phones the server names or `notify.env`'s; `notifyhook.go` the Claude Code hooks and `notify install` (docs/notify.md) |
| `src/cmd/termulaa/webpush.go` | Seals a notification for the website on an iPhone's Home Screen; `relay/internal/webpush` passes it to Apple, `relay/web/sw.js` shows it (docs/iphone.md) |
| `src/cmd/termulaa/agents.go` | The list of agents, a file each in `~/.termulaa/agents/`; `ask.go` a question that waits for its answer, `mcp.go` the same as an MCP server, `agentsapi.go` `/api/agents` (docs/agents.md) |
| `src/cmd/termulaa/browser.go` | The browser agents share and the person watches: a Chrome per profile (`browserprofile.go`), the person's page (`browserview.go`, `ui/browser.js`), `termulaa browser` (`browsercmd.go`) (docs/browser.md) |
| `relay/` | The server machines and phones meet at: its own Go module, so its database stays out of the binary people install. `internal/tunnel` the rendezvous, `internal/notify` the channels, `internal/store` the database, `web.go` and `web/` the website, `api.go` what the app and `termulaa pair` call (docs/hosting.md) |
| `relay/from-memd/` | The move from memd, which served all this first: `move.py`, `nginx.conf` for the old address, `check.sh` proving nothing pairs again |
| `src/internal/termclient/` | Client protocol logic (pair, sign-in, tab + session sockets, exec and shell loops with reconnect); no local-terminal code, reusable by other front ends |
| `docs/rc-protocol.md` | Normative remote-access protocol spec |
| `docs/terminal-protocol.md` | Normative tab + session WebSocket spec for non-browser clients |
| `src/cmd/termulaa/ui/` | The terminal's pages, a package that both termulaa and the relay embed; `app.js` is tabs, panes, xterm.js |
| `build/build.sh` | Cross-compile to `dist/<os>/` |
| `install.sh` | Release installer; `--service` sets up user services with `--auto-update`, or amarit units where an amarit daemon runs for the user; `--rc-code`/`--rc-token` pair; re-runs are idempotent |
| `resources/service/` | systemd user unit + launchd plist templates |
| `resources/scripts/installer-smoke.sh` | CI check of `install.sh`: pair (token and code), start with `--auto-update`, re-runs change nothing, old-installer machines brought over, amarit hand-over |
| `resources/scripts/client-e2e.sh` | Pre-release end-to-end test of the terminal client through the relay, the agent and the server; `src/cmd/ptyharness` drives `shell` under a PTY for it |
| `.github/workflows/build.yml` | gofmt, go vet, go test, build, installer smoke test on push/PR |
| `.github/workflows/release.yml` | Release on tag push, or on `main` when `VERSION` moves |

## Don't do

- Don't introduce new deps lightly. Six is the current total
  (each justified — see Design philosophy).
  Adding another needs a real justification.
- Don't add frameworks to the frontend. Plain HTML + Alpine + Twind is
  the aesthetic.
- Don't add auth, TLS, or multi-user features to the terminal server.
  Those belong in a rendezvous implementing `docs/rc-protocol.md` — the
  server here stays loopback-only (see SECURITY.md).
- Don't "refactor for clarity" alongside a feature change. Split them.
- Don't write long comment blocks or multi-paragraph docstrings. One
  short line max, and only when the WHY is non-obvious.
