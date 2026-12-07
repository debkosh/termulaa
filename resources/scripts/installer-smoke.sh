#!/bin/bash
# Installer smoke test for CI. Runs install.sh against the locally built
# binary and checks what a user would see: the terminal server answers, the
# pairing is saved, the tunnel agent runs without the token on its command
# line, both run with --auto-update, and every kind of re-run is idempotent:
# nothing new changes nothing, a new token restarts only the agent, a
# pairing code is redeemed for a token (a bad one is refused), a machine
# set up by the old installer (no --auto-update) is brought over without
# restarting its server, and where an amarit daemon runs the services are
# handed to amarit once and then left alone.
#
# Run build/build.sh first. It installs into the real ~/.local/bin and starts
# real processes, so it is meant for throwaway CI machines. The amarit part
# runs when `amarit` is on PATH: against the scratch daemon AMARIT_HOME names
# when set (local use), else a system-wide daemon where passwordless sudo
# allows (CI), else a per-user `amarit install`. The pairing-code part needs
# python3 for its fake rendezvous; without it that part is skipped.

set -euo pipefail

root="$(cd "$(dirname "$0")/../.." && pwd)"
ver="v$(tr -d ' \r\n' < "$root/VERSION")"
os=$(uname -s | tr '[:upper:]' '[:lower:]')
case "$(uname -m)" in
    x86_64|amd64)  arch=amd64 ;;
    arm64|aarch64) arch=arm64 ;;
    *) echo "unsupported arch: $(uname -m)" >&2; exit 1 ;;
esac

bin="$root/dist/$os/termulaa-$arch-$ver"
if [ ! -x "$bin" ]; then
    echo "missing $bin — run build/build.sh first" >&2
    exit 1
fi

# Pin the installer to the version the built binary reports (an untagged
# build says v0.5.2-dev+sha), so it never reaches for a GitHub release and
# the test works offline and before the release of this very version exists.
export INSTALL_DIR="$HOME/.local/bin"
export VERSION
VERSION="$("$bin" -version)"
mkdir -p "$INSTALL_DIR"
cp "$bin" "$INSTALL_DIR/termulaa"
dest="$INSTALL_DIR/termulaa"

fail() {
    echo "FAIL: $*" >&2
    # What amarit saw, when it is in play: its view of the units, the
    # daemon's own log, and the system service that is meant to run it.
    if command -v amarit >/dev/null 2>&1; then
        echo "--- amarit ls" >&2; amarit ls >&2 || true
        echo "--- daemon.log" >&2; tail -n 30 "${AMARIT_HOME:-$HOME/.amarit}/daemon.log" >&2 2>/dev/null || true
        if [ "$os" = linux ]; then
            echo "--- systemctl status amarit-$(id -un)" >&2; systemctl status "amarit-$(id -un)" --no-pager >&2 2>&1 || true
        fi
    fi
    exit 1
}

# Only processes running the installed binary count, so a termulaa from
# elsewhere on the machine never gets mistaken for one of ours.
# kind: "rc" for the tunnel agent, "server" for the terminal server.
pid_of() {
    local kind="$1" pid args
    for pid in $(pgrep -u "$(id -u)" -f "^$dest( |\$)" 2>/dev/null || true); do
        args=$(ps -p "$pid" -o args= 2>/dev/null || true)
        case " $args " in
            *" -rc"*) if [ "$kind" = "rc" ]; then echo "$pid"; return 0; fi ;;
            *)        if [ "$kind" = "server" ]; then echo "$pid"; return 0; fi ;;
        esac
    done
    return 0
}

# amarit's output is read whole: a reader that stops early (head) can give
# amarit SIGPIPE, and pipefail would make that the pipeline's verdict.
amarit_daemon_up() { amarit ls | awk 'NR == 1 && $1 == "daemon" && $2 == "pid" { ok = 1 } END { exit !ok }'; }
amarit_state() { amarit ls | awk -v u="$1" '!done && $1 == u { print $2; done = 1 }'; }
amarit_pid() { amarit ls | awk -v u="$1" '!done && $1 == u { print $3; done = 1 }'; }

count_termulaa() { pgrep -u "$(id -u)" -f "^$dest( |\$)" 2>/dev/null | wc -l | tr -d ' '; }

# The server's port: ~/.termulaa/config.json may move it off 17380.
port=17380
if [ -f "$HOME/.termulaa/config.json" ]; then
    port=$(sed -n 's/.*"port"[[:space:]]*:[[:space:]]*\([0-9][0-9]*\).*/\1/p' "$HOME/.termulaa/config.json" | head -1)
    port=${port:-17380}
fi

has_flag() { ps -p "$1" -o args= 2>/dev/null | grep -q -- '--auto-update'; }

wait_for() {
    local what="$1" i=0
    shift
    until "$@" >/dev/null 2>&1; do
        i=$((i + 1))
        if [ "$i" -ge 30 ]; then
            fail "timed out waiting for $what"
        fi
        sleep 1
    done
}

server_answers() { curl -fsS -o /dev/null -m 3 "http://127.0.0.1:$port/"; }
agent_runs() { [ -n "$(pid_of rc)" ]; }

install() {
    bash "$root/install.sh" "$@" 2>&1 | tee "$root/.tmp/smoke-last.out"
    return "${PIPESTATUS[0]}"
}
mkdir -p "$root/.tmp"

# Which path the installer takes on this machine.
if [ "$os" = linux ] && systemctl --user show-environment >/dev/null 2>&1; then
    path=systemd
elif [ "$os" = darwin ] && launchctl print "gui/$(id -u)" >/dev/null 2>&1; then
    path=launchd
else
    path=detached
fi
echo "service path on this machine: $path"

echo "── 1. fresh install: pair, start, both with --auto-update ──"
install --service --rc-server http://127.0.0.1:9 --rc-token v1.smoke-one --rc-label ci-smoke
wait_for "the terminal server" server_answers
wait_for "the tunnel agent" agent_runs
grep -q 'smoke-one' "$HOME/.termulaa/rc.json" || fail "token not saved to rc.json"
grep -q 'ci-smoke' "$HOME/.termulaa/rc.json" || fail "label not saved to rc.json"
server1=$(pid_of server); agent1=$(pid_of rc)
[ -n "$server1" ] || fail "no terminal server process"
ps -p "$agent1" -o args= | grep -q 'smoke-one' && fail "the token is on the tunnel agent's command line"
has_flag "$server1" || fail "the terminal server runs without --auto-update"
has_flag "$agent1" || fail "the tunnel agent runs without --auto-update"
[ "$(count_termulaa)" = 2 ] || fail "expected one server and one agent, found $(count_termulaa) processes"

echo "── 2. re-run with nothing new, twice: nothing restarts ──"
for n in 1 2; do
    install --service
    wait_for "the terminal server" server_answers
    [ "$(pid_of server)" = "$server1" ] || fail "re-run $n restarted the terminal server ($server1 → $(pid_of server))"
    [ "$(pid_of rc)" = "$agent1" ] || fail "re-run $n restarted the tunnel agent ($agent1 → $(pid_of rc))"
done

echo "── 3. new token: the agent restarts, the server is kept ──"
install --service --rc-token v1.smoke-two
wait_for "the terminal server" server_answers
wait_for "the tunnel agent" agent_runs
grep -q 'smoke-two' "$HOME/.termulaa/rc.json" || fail "new token not saved to rc.json"
grep -q 'ci-smoke' "$HOME/.termulaa/rc.json" || fail "label lost on re-pair"
[ "$(pid_of server)" = "$server1" ] || fail "the terminal server was restarted for a new token; its terminals would be gone"
agent3=$(pid_of rc)
[ "$agent3" != "$agent1" ] || fail "the tunnel agent did not pick up the new token"
has_flag "$agent3" || fail "the restarted tunnel agent runs without --auto-update"

echo "── 3b. pairing code: redeemed for a token, a bad code refused ──"
if command -v python3 >/dev/null 2>&1; then
    # A fake rendezvous that only knows /rc/api/redeem and one good code.
    rm -f "$root/.tmp/smoke-rendezvous.port"
    python3 - > "$root/.tmp/smoke-rendezvous.port" 2> "$root/.tmp/smoke-rendezvous.log" <<'PY' &
import http.server, json, sys
class H(http.server.BaseHTTPRequestHandler):
    def do_POST(self):
        body = json.loads(self.rfile.read(int(self.headers["Content-Length"])))
        ok = self.path == "/rc/api/redeem" and body.get("code") == "smk-cod e22" and body.get("label") == "ci-smoke"
        out = {"token": "v1.smoke-code", "expires_at": "2099-01-01T00:00:00Z"} if ok else {"error": "invalid or expired code"}
        data = json.dumps(out).encode()
        self.send_response(200 if ok else 401)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(data)))
        self.end_headers()
        self.wfile.write(data)
s = http.server.HTTPServer(("127.0.0.1", 0), H)
print(s.server_address[1], flush=True)
s.serve_forever()
PY
    fake_pid=$!
    trap 'kill $fake_pid 2>/dev/null || true' EXIT
    wait_for "the fake rendezvous" test -s "$root/.tmp/smoke-rendezvous.port"
    fake="http://127.0.0.1:$(cat "$root/.tmp/smoke-rendezvous.port")"

    install --service --rc-server "$fake" --rc-code WRONG-CODE && fail "a bad pairing code was accepted"
    grep -q 'invalid or expired' "$root/.tmp/smoke-last.out" || fail "a bad code does not say it is invalid or expired"
    grep -q 'smoke-two' "$HOME/.termulaa/rc.json" || fail "a bad code changed the saved pairing"
    install --service --rc-token x --rc-code y && fail "--rc-token with --rc-code was accepted"

    install --service --rc-server "$fake" --rc-code "smk-cod e22"
    wait_for "the terminal server" server_answers
    wait_for "the tunnel agent" agent_runs
    grep -q 'smoke-code' "$HOME/.termulaa/rc.json" || fail "the redeemed token was not saved to rc.json"
    grep -q "$fake" "$HOME/.termulaa/rc.json" || fail "the rendezvous was not saved with the redeemed token"
    [ "$(pid_of server)" = "$server1" ] || fail "the terminal server was restarted for a pairing code"
    [ "$(pid_of rc)" != "$agent3" ] || fail "the tunnel agent did not pick up the redeemed token"
    ps -p "$(pid_of rc)" -o args= | grep -q 'smoke-code\|smk' && fail "the token or code is on the tunnel agent's command line"
else
    echo "SKIP: python3 is not available for the fake rendezvous"
fi

echo "── 4. a machine set up by the old installer (no --auto-update) ──"
# Put the machine in the state the 0.6.0 installer left: the same services,
# without the flag, running.
strip_flag() { sed 's/ --auto-update//; /<string>--auto-update<\/string>/d' "$1" > "$1.tmp" && mv "$1.tmp" "$1"; }
case "$path" in
    systemd)
        for u in termulaa termulaa-rc; do strip_flag "$HOME/.config/systemd/user/$u.service"; done
        systemctl --user daemon-reload
        systemctl --user restart termulaa.service termulaa-rc.service
        ;;
    launchd)
        for l in com.termulaa.server com.termulaa.rc; do
            strip_flag "$HOME/Library/LaunchAgents/$l.plist"
            launchctl bootout "gui/$(id -u)/$l" 2>/dev/null || true
            sleep 1
            launchctl bootstrap "gui/$(id -u)" "$HOME/Library/LaunchAgents/$l.plist"
        done
        ;;
    detached)
        pkill -u "$(id -u)" -f "^$dest( |\$)" || true
        sleep 1
        nohup "$dest" >> "$HOME/.termulaa/logs/server.log" 2>&1 < /dev/null &
        nohup "$dest" -rc >> "$HOME/.termulaa/logs/rc.log" 2>&1 < /dev/null &
        echo $! > "$HOME/.termulaa/rc.pid"
        ;;
esac
wait_for "the old-style terminal server" server_answers
wait_for "the old-style tunnel agent" agent_runs
server4=$(pid_of server); agent4=$(pid_of rc)
has_flag "$server4" && fail "precondition: old-style server should run without the flag"
install --service
wait_for "the terminal server" server_answers
wait_for "the tunnel agent" agent_runs
[ "$(pid_of server)" = "$server4" ] || fail "the server was restarted just to add --auto-update ($server4 → $(pid_of server))"
grep -q 'takes effect\|gets it when it next starts' "$root/.tmp/smoke-last.out" || fail "the output does not say when --auto-update takes effect"
case "$path" in
    systemd) grep -q -- '--auto-update' "$HOME/.config/systemd/user/termulaa.service" || fail "unit file not updated" ;;
    launchd) grep -q -- '--auto-update' "$HOME/Library/LaunchAgents/com.termulaa.server.plist" || fail "plist not updated" ;;
esac
agent4b=$(pid_of rc)
[ "$agent4b" != "$agent4" ] || fail "the old-style tunnel agent was not restarted with the flag"
has_flag "$agent4b" || fail "the restarted tunnel agent runs without --auto-update"
[ "$(count_termulaa)" = 2 ] || fail "duplicate processes after the old-installer re-run: $(count_termulaa)"
install --service
[ "$(pid_of server)" = "$server4" ] && [ "$(pid_of rc)" = "$agent4b" ] || fail "a further re-run restarted something"

echo "── 5. an amarit daemon is running: hand over once, then leave alone ──"
amarit_ready=0
if ! command -v amarit >/dev/null 2>&1; then
    echo "SKIP: amarit is not on PATH"
elif [ -n "${AMARIT_HOME:-}" ]; then
    if amarit_daemon_up; then amarit_ready=1; else echo "SKIP: no scratch daemon at AMARIT_HOME=$AMARIT_HOME"; fi
elif sudo -n true 2>/dev/null; then
    sudo "$(command -v amarit)" install --system
    for i in $(seq 20); do amarit_daemon_up && break; sleep 0.5; done
    amarit_daemon_up || fail "amarit daemon did not come up after install --system"
    amarit_ready=1
else
    amarit install
    for i in $(seq 20); do amarit_daemon_up && break; sleep 0.5; done
    amarit_daemon_up || fail "amarit daemon did not come up after a per-user install"
    amarit_ready=1
fi
if [ "$amarit_ready" = 1 ]; then
    if [ "$path" = detached ]; then
        # The installer never kills a server it did not start as a service;
        # a user would stop a hand-started one, as its message says.
        kill "$server4"; sleep 1
    fi
    install --service
    sleep 1
    amarit_daemon_up || fail "amarit daemon gone right after the hand-over"
    [ "$(amarit_state termulaa)" = running ] || fail "amarit unit termulaa not running"
    [ "$(amarit_state termulaa-rc)" = running ] || fail "amarit unit termulaa-rc not running"
    grep -q "\"$dest\"" "${AMARIT_HOME:-$HOME/.amarit}/units/termulaa.json" || fail "amarit unit does not run the installed binary"
    case "$path" in
        systemd) [ ! -f "$HOME/.config/systemd/user/termulaa.service" ] || fail "old systemd unit left behind"
                 systemctl --user is-active --quiet termulaa.service && fail "old systemd unit still active" ;;
        launchd) [ ! -f "$HOME/Library/LaunchAgents/com.termulaa.server.plist" ] || fail "old plist left behind"
                 launchctl print "gui/$(id -u)/com.termulaa.server" >/dev/null 2>&1 && fail "old LaunchAgent still loaded" ;;
    esac
    grep -q 'moves from the service manager to amarit' "$root/.tmp/smoke-last.out" || fail "the output does not say the switch closes terminals"
    wait_for "the terminal server under amarit" server_answers
    [ "$(count_termulaa)" = 2 ] || fail "duplicate processes after the amarit switch: $(count_termulaa)"
    u5=$(amarit_pid termulaa); r5=$(amarit_pid termulaa-rc)
    for n in 1 2; do
        install --service
        [ "$(amarit_pid termulaa)" = "$u5" ] || fail "amarit re-run $n restarted the server unit"
        [ "$(amarit_pid termulaa-rc)" = "$r5" ] || fail "amarit re-run $n restarted the agent unit"
        [ "$(grep -c 'left alone' "$root/.tmp/smoke-last.out")" = 2 ] || fail "amarit re-run $n did not report both units left alone"
    done
    echo "amarit: switched once, then left alone (server unit pid $u5, agent unit pid $r5)"

    echo "── 6. a registered unit that is not running is started again ──"
    amarit stop termulaa-rc; amarit stop termulaa
    for i in $(seq 20); do [ "$(amarit_state termulaa)" = stopped ] && break; sleep 0.5; done
    install --service
    [ "$(amarit_state termulaa)" = running ] || fail "a stopped server unit was not started again"
    [ "$(amarit_state termulaa-rc)" = running ] || fail "a stopped agent unit was not started again"
    [ "$(grep -c 'started again' "$root/.tmp/smoke-last.out")" = 2 ] || fail "the re-run did not report both units started again"
    wait_for "the terminal server after a stopped unit" server_answers

    # Backoff: something else holds the port, so the server unit keeps
    # exiting; once the port is free a re-run brings it up without waiting.
    if command -v python3 >/dev/null 2>&1; then
        amarit stop termulaa
        # ls says stopped before the old server lets go of the port.
        for i in $(seq 40); do server_answers 2>/dev/null || break; sleep 0.5; done
        python3 -c 'import socket,time; s=socket.socket(); s.setsockopt(socket.SOL_SOCKET, socket.SO_REUSEADDR, 1); s.bind(("127.0.0.1", '"$port"')); s.listen(); time.sleep(600)' &
        blocker=$!
        sleep 1
        kill -0 "$blocker" 2>/dev/null || fail "could not hold port $port for the backoff case"
        amarit start termulaa
        for i in $(seq 40); do [ "$(amarit_state termulaa)" = backoff ] && break; sleep 0.5; done
        [ "$(amarit_state termulaa)" = backoff ] || fail "the server unit did not back off with its port taken (state $(amarit_state termulaa))"
        kill "$blocker"; wait "$blocker" 2>/dev/null || true
        install --service
        [ "$(amarit_state termulaa)" = running ] || fail "a backed-off server unit was not started again"
        grep -q 'amarit unit termulaa started again' "$root/.tmp/smoke-last.out" || fail "the re-run did not report the server unit started again"
        wait_for "the terminal server after backoff" server_answers
        echo "amarit: stopped and backed-off units started again by a re-run"
    else
        echo "SKIP: backoff case needs python3 to hold the port"
    fi
fi

echo "OK: installer smoke test passed ($path path; server PID $(pid_of server), agent PID $(pid_of rc))"
