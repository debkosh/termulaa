<h1>
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/brand/lockup-dark.svg">
    <img src="docs/brand/lockup.svg" alt="termulaa" height="56">
  </picture>
</h1>

[![build](https://github.com/debkosh/termulaa/actions/workflows/build.yml/badge.svg)](https://github.com/debkosh/termulaa/actions/workflows/build.yml)
[![release](https://img.shields.io/github/v/release/debkosh/termulaa?sort=semver)](https://github.com/debkosh/termulaa/releases/latest)
[![license](https://img.shields.io/badge/license-MIT-blue.svg)](LICENSE)
[![go.mod](https://img.shields.io/github/go-mod/go-version/debkosh/termulaa?filename=src/go.mod)](src/go.mod)

**Your coding agents and terminals, from anywhere.** See which agents need
you, answer them, and open any of your terminals, from a browser or your
phone.

- **Agents** are whoever has something to tell you: a coding agent, or any
  script, says it with `termulaa notify` and can wait for your answer. Those
  waiting for you come first.
- **Terminals** are real shells on your machines, in browser tabs you can
  split. They keep running when you close the tab, and come back exactly as
  they were, full-screen programs included.

On one computer, termulaa is a small program that serves your terminals at a
local address, and nothing else is needed. To reach them, and your agents,
from elsewhere, connect the computer to a server: ours or
[your own](docs/hosting.md). Nothing on it is opened to the network; see
[SECURITY.md](SECURITY.md).

![termulaa — a coding agent and a streaming log in a single split terminal](resources/images/hero-real.png)

## Install

### `go install` (recommended if you have Go)

```bash
go install github.com/debkosh/termulaa/src/cmd/termulaa@latest
termulaa
```

### One-liner (downloads the latest release binary)

```bash
curl -fsSL https://raw.githubusercontent.com/debkosh/termulaa/main/install.sh | bash
```

Or with npm: `npx termulaa`, which installs the binary to the same place and runs it.

Detects OS (linux/darwin) and arch (amd64/arm64), installs to
`~/.local/bin/termulaa`.

Install, pair and keep the tunnel agent running in one command (see
[Remote access](#remote-access) and
[Run it as a service](#run-it-as-a-service)):

```bash
curl -fsSL https://raw.githubusercontent.com/debkosh/termulaa/main/install.sh \
  | bash -s -- --service --rc-server https://your.server --rc-code <code>
```

`<code>` is a one-time pairing code minted on the rendezvous (it lives
for minutes); `--rc-token <token>` takes a tunnel token instead.

### Updating

Anything `install.sh --service` set up keeps itself current: both
processes run with `--auto-update` (or under amarit, below) and move to
each new release within five minutes of it appearing, the server handing
its terminals over so none close. A `termulaa` you run by hand updates
only when you ask. Two ways to ask:

**Re-run the install command.** This is the full update. It compares
`termulaa -version` against the latest release and replaces the binary
only when they differ. With `--service` it restarts the tunnel agent
onto the new binary and leaves a terminal server that is already on the
installed version untouched, so open terminals survive; with
`--rc-code` or `--rc-token` it also re-pairs. Without `--service` it restarts whatever
the service manager runs (server first, then the tunnel agent). A
`termulaa` you started by hand keeps running the old binary — the
installer names those processes but never kills them. Pass
`--no-restart` to stage the binary without touching anything running.

**`termulaa update`.** termulaa updates itself through
[amarit](https://github.com/debkosh/amarit): it fetches the release
manifest (`releases.json` on the latest GitHub release), downloads the newest
version for this platform, checks size and sha256, smoke-tests it, swaps it
in keeping `termulaa.prev`, and re-execs; then it prints the version and
exits. A server that updates this way keeps every open terminal: it hands
its listening socket and the live PTYs to the new version, which picks
them up on the same PID. Other running copies keep the old binary until
they restart. `--update-url <manifest>` points it at a mirror.

**Under amarit.** `amarit run termulaa` and `amarit run termulaa -rc` keep
both running and turn auto-update on; termulaa then checks every five
minutes (`"interval": "5m"` in `amarit.json`; `AMARIT_UPDATE_INTERVAL=1h`
in the unit's environment or `--update-interval` change it). Where an
amarit daemon is running for the installing user, `install.sh --service`
registers exactly these two units instead of launchd or systemd
services. Anywhere else, `--auto-update` does the same loop and
is off by default; the installer's services run with it.

### Manual

Grab the binary for your platform from the
[Releases page](https://github.com/debkosh/termulaa/releases/latest)
and drop it somewhere on your `PATH`.

### From source

```bash
git clone https://github.com/debkosh/termulaa
cd termulaa
build/build.sh              # cross-compiles to dist/<os>/
./dist/darwin/termulaa-arm64-v$(cat VERSION)
```

## Run

```bash
termulaa
```

Then open <http://127.0.0.1:17380/> in your browser.
`termulaa -version` prints the installed version (also shown on
`/health`).

Change the port with `-port 17381`, or edit settings at
`http://127.0.0.1:17380/settings`.

### macOS Gatekeeper

The release binaries aren't signed or notarized. On first run macOS will
refuse to open them. Fix:

```bash
xattr -d com.apple.quarantine ~/.local/bin/termulaa
```

## Remote access

Optional. termulaa itself stays loopback-only — the server never listens
on anything but `127.0.0.1`, even in this mode. Remote access works
through a **reverse tunnel**: `termulaa -rc` runs a separate agent that
dials *out* to a rendezvous server over WebSocket and splices bytes
between the rendezvous and your local termulaa. No inbound port is ever
opened on your machine.

The protocol is owned by this repo and specified in
[docs/rc-protocol.md](docs/rc-protocol.md) — any server implementing it
works. The default is the one at termulaa.debkosh.com, which is the server
in [`relay/`](relay); [run your own](docs/hosting.md) and point the agent at
it with `-rc-server https://your.server` (persisted to `~/.termulaa/rc.json`, so you only pass it once).

The agent holds a small pool of long-lived outbound connections
(tunnels), each carrying an smux session; every browser connection is a
stream multiplexed inside one of them. The agent parses no HTTP and
knows nothing about terminals — it is a dumb byte pump.

Pairing:

1. Start termulaa normally (`termulaa`).
2. Open `<rendezvous>/rc` in a browser, sign in, mint a tunnel token,
   or a one-time pairing code where the rendezvous offers them.
3. With a code, run `termulaa -rc-code <code>` on the machine: it trades
   the code for a token and saves that. With a token, run `termulaa -rc`
   and paste it when prompted. It persists to `~/.termulaa/rc.json` along with the server
   URL; later runs reconnect without prompting. The agent stays in
   the foreground and stops with its terminal — to pair without running
   it, use `termulaa -rc-save -rc-code <code>` (or `-rc-token <token>`),
   which saves the settings and exits, then let a
   [service](#run-it-as-a-service) run the agent.
4. Open your terminal from the rendezvous in any browser — either a
   link on its `/rc` page (path-prefix serving) or its dedicated view
   host with the pairing link it gives you, depending on how the
   rendezvous is configured.

The token is an opaque string to termulaa — it is stored and presented
verbatim, never parsed. Tokens expire by design (the rendezvous decides
when); when one does, the agent stops with a message pointing at
`<rendezvous>/rc`. Mint a fresh code or token and pair again with
`-rc-code` / `-rc-token`, or re-run the installer with `--rc-code` /
`--rc-token`.

A pairing code is used once and lives for minutes; the token it turns
into is an ordinary token. The code is sent as typed (case, dashes and
spaces don't matter to the rendezvous). A wrong, used or expired code
gets one answer, `invalid or expired`: mint a new one.

Prefer the saved pairing over flags once a machine is paired: a token
passed as `-rc-token` sits on the agent's command line, readable by
every local user in `ps`, for as long as the agent runs.

### From a phone

There is a native Android app in [`android/`](android/): it lists your
connected machines from the rendezvous, opens their terminals, and —
the main point — notifies you when a session produces output while you
are away (useful when long-running agents work on remote machines).
Every release ships the APK as a sideloadable asset; grab
`termulaa.apk` from the
[latest release](https://github.com/debkosh/termulaa/releases/latest).
It signs in with your rendezvous account and needs a path-mode
rendezvous (the default).

It also tells you when a coding agent needs you, and lets you answer by typing
or talking. An agent reaches you, there and on the Agents page of your server,
in one of two ways:

```bash
claude mcp add -s user termulaa -- termulaa mcp   # agents that speak MCP: they find the tool themselves
termulaa notify decision "Tea or coffee?" -reply wait   # any agent or script: prints your answer
```

Settings on your server has both to copy, with what Codex needs and a line for
`AGENTS.md`. `termulaa notify install` also has Claude Code tell you when a
session stops or asks for permission and nobody is at the computer.

Notifications are encrypted to a key only the phone holds; the
list of agents passes through the server unencrypted, as terminals do. How it
works: [docs/agents.md](docs/agents.md), [docs/notify.md](docs/notify.md) and
[docs/call.md](docs/call.md).

The terminal UI itself is also usable straight from a phone browser
(e.g. over the reverse tunnel).
On touch devices a key bar docks above the on-screen keyboard with the
keys mobile keyboards lack: Tab, Esc, Ctrl, Alt, arrows, and characters
like `|` `~` and backtick. Ctrl and Alt are sticky — tap for one-shot,
double-tap to lock — and arrows send the right sequences inside
full-screen programs like vim. The terminal resizes to stay clear of
the keyboard, and the bar can be hidden (and stays hidden) if you use a
hardware keyboard.

Flags:

| Flag | Meaning |
|------|---------|
| `-rc` | run the tunnel agent (does not start the terminal server) |
| `-rc-server URL` | rendezvous base URL |
| `-rc-token TOKEN` | tunnel token (otherwise saved/prompted) |
| `-rc-code CODE` | one-time pairing code: redeemed for a token, which is saved like `-rc-token`'s (not with `-rc-token`) |
| `-rc-target HOST:PORT` | local termulaa to splice to (default `127.0.0.1:<port>`), or the socket path the server was given with `-socket` |
| `-rc-label NAME` | agent label shown on the rendezvous (saved to `~/.termulaa/rc.json`, so you only pass it once; default: saved label, else hostname) |
| `-rc-tunnels N` | pooled tunnel connections, 1–8 (default 4) |
| `-rc-takeover` | disconnect another agent that is connected with this token (default: refuse and exit) |
| `-rc-save` | pair without running the agent: save the server, label and token (a `-rc-code` is traded for one) to `~/.termulaa/rc.json`, then exit |
| `-rc-insecure` | skip TLS verification — dev-only, for self-signed rendezvous certs |

The server's `-socket PATH` listens on a Unix socket instead of
`127.0.0.1:<port>`, for a device whose loopback other users share: the
Android app uses it so other apps cannot reach the shell
([docs/phone-agent.md](docs/phone-agent.md)). On such a phone,
`termulaa pkg install curl` installs Termux packages into the app, and
`termulaa phone logs <package>` reads the logs another app of ours shares
with termulaa.

See [SECURITY.md](SECURITY.md) for why this does not violate the
loopback rule, and what the residual risks are.

### From the command line

The same binary is a terminal client. From any machine, it reaches a
machine running the agent through the rendezvous, with no browser:

```bash
termulaa pair -server https://your.server 483-920   # one-time code from its Settings
termulaa machines                                   # who is connected right now
termulaa shell laptop                               # interactive terminal, full-screen apps included
termulaa exec laptop -- 'cd ~/src/app && make test' # run a command, exit with its exit code
```

`shell` is a real terminal: raw keyboard, resizes follow your window,
vim and top work, and your local terminal is restored on every way out.
`exec` is for scripts and agents: the command runs under the machine's
login shell in a PTY, its output streams to stdout byte for byte
(stdout and stderr merged in the order written; `\n` stays `\n`, binary
output is intact), and the exit code is the command's own; 255 means
termulaa itself failed, 130 that you interrupted it.

Both run in a tab on the machine, so a dropped connection, a rendezvous
redeploy or a network change does not touch the work: the client
reconnects for up to fifteen minutes, the shell repaints from the
machine's own copy of the screen, and `exec` resumes the output exactly
where it stopped and still gets the exit code even if the command
finished meanwhile. `termulaa help exec`, `termulaa help shell` and
`termulaa help agents` (a walkthrough for automation with no TTY) have
the details. The protocol a client speaks is specified in
[docs/terminal-protocol.md](docs/terminal-protocol.md); the client
logic lives in `src/internal/termclient` for other front ends to reuse.

## Hosting under a path prefix

termulaa can be served behind a reverse proxy under a subpath (e.g.
`https://example.com/term/`), not just at a site root. The proxy must:

1. strip the prefix before forwarding (termulaa's routes never change —
   it still sees `/api/tabs`, `/ws/session/<id>`, …), and
2. set `X-Forwarded-Prefix` to the stripped prefix (no trailing slash),
   never passing through a client-supplied value.

termulaa then renders its pages with `<base href="<prefix>/">` so the
whole UI — fetches and WebSockets included — resolves under the prefix.
The header is strictly sanitized (see
[docs/rc-protocol.md §6.1](docs/rc-protocol.md) for the exact contract);
anything invalid falls back to root-relative pages. Served directly with
no proxy, nothing changes.

Reverse-proxying does **not** relax the loopback rule: the listener
still binds `127.0.0.1` only, and everything in [SECURITY.md](SECURITY.md)
about exposing termulaa beyond loopback applies to the proxy you put in
front of it.

## Run it as a service

Optional. `install.sh --service` installs the binary and sets both
processes up to start at login/boot and restart on failure — systemd
*user* units on Linux (no sudo), launchd LaunchAgents on macOS:

```bash
curl -fsSL https://raw.githubusercontent.com/debkosh/termulaa/main/install.sh | bash -s -- --service
```

Both services run with `--auto-update`, so from then on they move to
each new release by themselves (see [Updating](#updating)). Re-running
the installer is safe and changes only what differs: it rewrites the
service files in place, restarts the tunnel agent when its binary, token
or service file changed, and leaves a terminal server that is already on
the installed version running. A server set up by an older installer,
without `--auto-update`, is not restarted just to add the flag: the flag
is written to its service file and takes effect when it next starts (at
login or boot, or on the next upgrade), and the installer says so. The
templates live in [resources/service/](resources/service/) if you prefer
to install them by hand (replace the `@TERMULAA_BIN@` / `@HOME@`
placeholders).

**With an amarit daemon running** for the installing user (see
[amarit](https://github.com/debkosh/amarit): a per-user `amarit
install`, a machine-wide `sudo amarit install --system`, or root's own
daemon when the installer runs as root), `--service` hands both
processes to amarit instead, as the units `termulaa` and `termulaa-rc`
(`amarit run -name ...`; amarit turns auto-update on). They then live
as long as that daemon does: a system daemon starts at boot with nobody
logged in, a per-user one has the lifetimes in the table below. A
machine that already has the units is left exactly as it is. Services
an earlier install set up through launchd or systemd are removed on
that first switch, which closes the terminals they held, once. An
amarit whose daemon is not running does not count: the installer uses
the service manager then and says why, or stops, without touching
anything, when that amarit already holds termulaa units.

**Pair before the tunnel agent can run as a service.** The agent needs a
token, and under systemd/launchd there is no terminal to prompt on — it
exits immediately with `no token entered`. So the installer starts the
terminal server right away but leaves the agent service installed,
*not* started, until `~/.termulaa/rc.json` holds a token. Give the
installer a pairing code (or a token with `--rc-token`) and it does all
three steps — save the pairing, install the services, start the agent:

```bash
curl -fsSL https://raw.githubusercontent.com/debkosh/termulaa/main/install.sh \
  | bash -s -- --service --rc-server https://your.server --rc-code <code> --rc-label my-box
```

When a token expires the agent exits the same way; mint a fresh code and
run that command again with it. A terminal server that is already on
the installed version is left alone on every re-run, because restarting
it closes the terminals it holds — only the tunnel agent is restarted.

### What keeps running

| Started as | Close the terminal | Log out | Restart the machine |
|---|---|---|---|
| macOS LaunchAgents | keeps running | stops | starts when you log in at the desktop |
| Linux systemd user units | keeps running | keeps running | starts at boot, no login needed |
| WSL2 systemd user units | stops soon after the last WSL window closes | stops | starts when WSL is next started |
| Detached (no service manager) | keeps running | keeps running | stays down until you re-run the installer |

**Detached** is what `--service` falls back to where no per-user service
manager can serve the account: SSH into a Mac account that is not logged
in at the desktop (launchd has no `gui/<uid>` domain for it), or a Linux
login without a systemd user session. The installer says so, starts the
terminal server and the tunnel agent with `nohup`, and logs to
`~/.termulaa/logs/`. It replaces only the tunnel agent it started itself
(tracked in `~/.termulaa/rc.pid`); an agent you started by hand is
reported and left alone. Stop everything with `pkill -x termulaa`.

On a Mac, per-user services start only when that user logs in at the
desktop — an SSH login does not count, and with FileVault on nothing
starts until the disk is unlocked. To start at boot with nobody logged
in, run termulaa as a LaunchDaemon instead (needs sudo): copy the two
plists from `~/Library/LaunchAgents/` to `/Library/LaunchDaemons/`, add
a `UserName` key with your account and an `EnvironmentVariables` dict
setting `HOME`, `chown root:wheel` them, and load each with
`sudo launchctl bootstrap system <plist>`. Terminals started that way
run outside your desktop session, so they cannot reach your login
keychain.

### Linux (systemd user units)

Units are written to `~/.config/systemd/user/`. The installer also runs
`loginctl enable-linger $USER` so your user services keep running after
logout and start at boot; if that fails it prints the command for you to
run yourself. `systemctl --user` needs a systemd user session — where
there is none (some containers and SSH setups), the installer says so
and starts termulaa detached instead (see
[What keeps running](#what-keeps-running)).

```bash
systemctl --user enable --now termulaa-rc      # after pairing
systemctl --user status termulaa termulaa-rc   # status
journalctl --user -u termulaa -f               # server logs
journalctl --user -u termulaa-rc -f            # agent logs
```

If the agent service starts without a token it exits and systemd retries
briefly (`StartLimitBurst=5` over 2 minutes), then gives up rather than
looping forever. After pairing, `systemctl --user restart termulaa-rc`.

Disable / remove:

```bash
systemctl --user disable --now termulaa termulaa-rc
rm ~/.config/systemd/user/termulaa.service ~/.config/systemd/user/termulaa-rc.service
systemctl --user daemon-reload
```

### macOS (launchd LaunchAgents)

Plists are written to `~/Library/LaunchAgents/`; logs go to
`~/.termulaa/logs/server.log` and `~/.termulaa/logs/rc.log`.

```bash
launchctl bootstrap gui/$UID ~/Library/LaunchAgents/com.termulaa.rc.plist   # after pairing
launchctl print gui/$UID/com.termulaa.server                                # status
tail -f ~/.termulaa/logs/server.log ~/.termulaa/logs/rc.log                 # logs
```

Without a saved token the agent exits at start and launchd retries every
30 seconds (`ThrottleInterval`), logging to `rc.log`, until you pair.

Disable / remove:

```bash
launchctl bootout gui/$UID/com.termulaa.server
launchctl bootout gui/$UID/com.termulaa.rc
rm ~/Library/LaunchAgents/com.termulaa.server.plist ~/Library/LaunchAgents/com.termulaa.rc.plist
```

## Why

`ttyd` + `tmux` gets you "browser-rendered PTY with persistence," but
with seams — reattaching doesn't replay scrollback cleanly, layout lives
in tmux, and `ttyd` has no tab or pane concept of its own. termulaa
folds the pieces into one small binary and aims it at one use case: a
browser tab you leave open next to whatever you're building.

- **Persistent sessions** — the PTY stays alive after the browser tab
  closes; reopening the tab restores the exact screen and scrollback.
  The server runs a headless terminal emulator per session and hands a
  reconnecting client a snapshot of its state, so `vim`, `htop` or a
  coding agent redrawing inline come back as they are.

  ![reopening a persistent session](resources/images/persistence.gif)

- **Tabs + binary pane splits** — layout is first-class, persisted per
  tab. `Cmd/Ctrl+D` splits vertically, `Cmd/Ctrl+Shift+D` splits
  horizontally, `Cmd/Ctrl+W` closes a pane, `Cmd/Ctrl+]` / `Cmd/Ctrl+[`
  cycle focus. `Cmd/Ctrl+/` (or the `?` in the corner) shows the in-app
  shortcut guide; rebind any of them via the `terminalKeybindings`
  localStorage key.
- **Dead-session revival** — if the PTY exited, the last screen and
  scrollback are restored from disk and a new shell spawns below them in
  the last-known cwd.
- **Per-session CWD tracking** — follows `/proc/<pid>/cwd` on Linux,
  `lsof -p` on macOS.
- **Shell history** — per-session `HISTFILE`.
- **Side-by-side with your work** — it's a browser tab, so workspaces
  and tab groups work out of the box. Flip between projects by flipping
  workspaces; each one keeps its own termulaa tab.

  ![switching browser workspaces, each with its own termulaa tab](resources/images/workspaces.gif)

## Layout

```
install.sh           # release installer: binary, services, pairing
build/build.sh       # cross-compile to dist/<os>/
src/cmd/termulaa/    # Go sources + embedded ui/
src/cmd/ptyharness/  # drives `termulaa shell` under a PTY for the client end-to-end test
src/internal/        # vterm (headless terminal emulator), termclient (terminal client logic)
android/             # the Android app
npm/                 # the npm package, which fetches the release binary
docs/                # rc-protocol.md and terminal-protocol.md — the protocol specs; design and research notes; brand/
resources/plans/     # design docs
resources/scripts/   # run + benchmark helpers, installer smoke test, client end-to-end test
resources/service/   # systemd user unit + launchd plist templates
resources/images/    # README screenshots + GIFs
```

Six Go dependencies: [`creack/pty`](https://github.com/creack/pty),
[`gorilla/websocket`](https://github.com/gorilla/websocket),
[`xtaci/smux`](https://github.com/xtaci/smux) (multiplexes remote-access
viewers over the `-rc` tunnel pool),
[`debkosh/amarit`](https://github.com/debkosh/amarit) (opt-in
self-update from the release manifest, configured by `amarit.json`),
[`filippo.io/age`](https://github.com/FiloSottile/age) (encrypts
`termulaa notify` messages to the phone app's key) and
[`ulikunitz/xz`](https://github.com/ulikunitz/xz) (unpacks the
xz-compressed Termux packages that `termulaa pkg` installs). Frontend is vendored — Alpine.js,
Twind, xterm.js + addons — no npm, no bundler, no build step.

## Runtime state

```
~/.termulaa/
  config.json             # user settings (port, shell, scrollback size, ...)
  state.json              # tabs + session metadata
  scrollback/<id>.raw     # per-session raw PTY output (ring buffer)
  history/<id>.hist       # per-session shell HISTFILE
  rc.json                 # the agent's pairing (-rc)
  client.json             # the terminal client's pairing (termulaa pair), mode 0600
```

Settings are editable in-app at `/settings` or via `GET/PUT
/api/settings`.

## Platform support

Builds produced by `build/build.sh` and the release workflow:

- `darwin/amd64`, `darwin/arm64`
- `linux/amd64`, `linux/arm64`
- `android/arm64`: what the Android app carries, and what `install.sh`
  fetches under Termux. It is linked by the Android NDK
  (`ANDROID_NDK_HOME`, or one under `~/Library/Android/sdk/ndk/`);
  without one, `build/build.sh` still builds the other four and exits 1.

**Windows is not supported.** PTY handling via `creack/pty` is
POSIX-only; Windows would need a ConPTY port. Tracked as an open issue.

## Security

Loopback-only (`127.0.0.1`). Host-header allowlist and strict Origin
checks on both HTTP and WebSocket. Any page open in a browser on the
same machine can still talk to the server if it uses the right Host —
accepted risk for a single-user dev tool. Full threat model and the
controls required before exposing on a non-loopback interface are in
[SECURITY.md](SECURITY.md).

## License

[MIT](LICENSE)
