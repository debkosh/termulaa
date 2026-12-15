#!/bin/bash
# Proves the move from memd: a machine, a phone and a CLI paired with memd go on
# working, without pairing again, when memd's address forwards them to the relay.
# It runs memd, the relay and nginx (in Docker, with nginx.conf's own lines) on
# scratch ports, and contacts nothing else. Needs Docker as a Mac has it, where
# host.docker.internal is the Mac.
#
#   MEMD_SRC=~/src/memd TERMULAA_BIN=<a released termulaa> relay/from-memd/check.sh
#
# MEMD_SRC is memd from before it dropped what moved here (3785913 or older),
# with its page built. MEMD_AFTER_SRC, when set, is the memd to run after the
# move, such as the one without it.
#
# With HOLD=1 it leaves everything running at the end, until Enter.
set -u
ROOT="$(cd "$(dirname "$0")/../.." && pwd)"
HERE="$ROOT/relay/from-memd"; T="$ROOT/.tmp/from-memd"
PROXY=18700; MEMD=18701; RELAY=18702; TERM_PORT=18703
OLD="http://127.0.0.1:$PROXY"; NEW="http://127.0.0.1:$RELAY"
OS=$(uname -s | tr '[:upper:]' '[:lower:]'); ARCH=$(uname -m); [ "$ARCH" = x86_64 ] && ARCH=amd64
RELAY_BIN="$ROOT/dist/$OS/termulaa-relay-$ARCH-v$(tr -d ' \r\n' < "$ROOT/VERSION")"
PIDS=(); bad=0
check() { if [ "$2" = "$3" ]; then echo "PASS $1"; else echo "FAIL $1: want [$3] got [$2]"; bad=1; fi; }
die() { echo "ABORT: $*" >&2; exit 1; }
cleanup() { docker rm -f termulaa-from-memd >/dev/null 2>&1; for p in "${PIDS[@]}"; do kill "$p" 2>/dev/null; done; }
trap cleanup EXIT
field() { python3 -c 'import json,sys
v=json.load(sys.stdin)
for k in sys.argv[1].split("."): v=v and v[int(k) if k.isdigit() else k]
print(v)' "$1"; }
status() { curl -s -o /dev/null -w '%{http_code}' "$@"; }
until_ok() { for _ in $(seq 60); do "$@" >/dev/null 2>&1 && return 0; sleep 0.25; done; return 1; }

[ -x "$RELAY_BIN" ] || die "no $RELAY_BIN; run build/build.sh relay"
[ -x "${TERMULAA_BIN:-}" ] || die "set TERMULAA_BIN to a released termulaa"
rm -rf "$T"; mkdir -p "$T/home" "$T/memd" "$T/relay"
(cd "$MEMD_SRC/server" && go build -o "$T/memd/memd" ./cmd/memd) || die "memd does not build"
(cd "${MEMD_AFTER_SRC:-$MEMD_SRC}/server" && go build -o "$T/memd/after" ./cmd/memd) || die "the memd for after the move does not build"
DOCKER_HOST=${DOCKER_HOST:-$(docker context inspect -f '{{.Endpoints.docker.Host}}')}; export DOCKER_HOST # its context is in the real HOME
export HOME="$T/home"; unset TMUX TMUX_PANE KEYKOSH_ROOT
echo "MEMD_SESSION_SECRET=$(head -c 24 /dev/urandom | base64)" > "$T/memd/env"

start_memd() { # the binary to run, then its flags
  local bin="$T/memd/$1"; shift
  (set -a; . "$T/memd/env"; MEMD_CREATE_SUPER_ADMIN_PASSWORD="long enough for memd" exec "$bin" serve --port $MEMD --init-db "$@") >>"$T/memd.log" 2>&1 &
  MEMD_PID=$!; PIDS+=($MEMD_PID); until_ok curl -fs "http://127.0.0.1:$MEMD/api/session" || die "memd did not start; see $T/memd.log"
}
# The site memd has, with and without the lines that forward.
nginx_site() {
  local forward=""; [ "$1" = forward ] && forward=$(cat "$HERE/nginx.conf")
  { cat <<'N'
map $http_upgrade $connection_upgrade { default upgrade; '' close; }
server {
  listen 80;
  client_max_body_size 64m;
  proxy_http_version 1.1;
  proxy_set_header Host $http_host;
  proxy_set_header X-Real-IP $remote_addr;
  proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
  proxy_set_header X-Forwarded-Proto $scheme;
  proxy_set_header Upgrade $http_upgrade;
  proxy_set_header Connection $connection_upgrade;
  proxy_buffering off;
  proxy_read_timeout 3600s;
  proxy_send_timeout 3600s;
N
    printf '%s\n' "$forward"; echo '  location / { proxy_pass http://127.0.0.1:7878; }'; echo '}'
  } | sed "s/127\.0\.0\.1:8585/host.docker.internal:$RELAY/; s/127\.0\.0\.1:7878/host.docker.internal:$MEMD/" | docker exec -i termulaa-from-memd sh -c 'cat > /etc/nginx/conf.d/default.conf && nginx -t && nginx -s reload' 2>"$T/nginx.log" || die "$(cat "$T/nginx.log")"
}

echo "== everything on memd, as it is today"
start_memd memd --create-super-admin admin
docker run -d --name termulaa-from-memd -p 127.0.0.1:$PROXY:80 nginx:alpine >/dev/null || die "nginx did not start"
nginx_site plain
until_ok curl -fs "$OLD/api/session" || die "nginx does not answer"

BROWSER="Mozilla/5.0 (Macintosh) Chrome/140"; APP="okhttp/4.12.0"
curl -fs -A "$BROWSER" -c "$T/browser" -H 'Content-Type: application/json' -d '{"username":"admin","password":"long enough for memd"}' "$OLD/api/auth/login" >/dev/null || die "memd sign-in failed"
pair_code() { curl -fs -b "$T/browser" -X POST "$OLD/api/app/pair" | field code; }
PHONE_TOKEN=$(curl -fs -A "$APP" -c "$T/phone" -d "{\"code\":\"$(pair_code)\",\"label\":\"Old phone\"}" "$OLD/api/app/redeem" | field token)
"$TERMULAA_BIN" pair -server "$OLD" "$(pair_code)" >/dev/null || die "the CLI did not pair"
CHANNEL=$(curl -fs -b "$T/browser" -H 'Content-Type: application/json' -d '{"name":"Phone"}' "$OLD/api/notify/channels" | field channel.url)
CHANNEL="$OLD/notify/${CHANNEL##*/}"
curl -fs -d "before the move" "$CHANNEL" >/dev/null || die "memd did not take a notification"
RC_CODE=$(curl -fs -b "$T/browser" -X POST "$OLD/rc/api/codes" | field code)
"$TERMULAA_BIN" -port $TERM_PORT >"$T/term.log" 2>&1 & PIDS+=($!)
"$TERMULAA_BIN" -rc -rc-server "$OLD" -rc-code "$RC_CODE" -rc-label box -rc-target 127.0.0.1:$TERM_PORT >"$T/agent.log" 2>&1 & PIDS+=($!)
run_there() { "$TERMULAA_BIN" exec box -- echo "$1" 2>/dev/null; }
for _ in $(seq 40); do [ "$(run_there x)" = x ] && break; sleep 0.25; done
check "the machine is reached through memd" "$(run_there hello)" hello

echo "== the move"
kill $MEMD_PID; wait $MEMD_PID 2>/dev/null
"$RELAY_BIN" user --data "$T/relay" list >/dev/null
python3 "$HERE/move.py" "$(find "$HOME" -name memd.db | head -1)" "$T/memd/env" "$T/relay" || die "the move failed"
"$RELAY_BIN" serve --data "$T/relay" --addr 0.0.0.0:$RELAY --url "$NEW" >"$T/relay.log" 2>&1 & PIDS+=($!)
nginx_site forward
until_ok curl -fs -A "$APP" "$OLD/api/session" || die "the relay is not reached"
# memd last: a machine that reconnects to it before nginx forwards stays there.
start_memd after

echo "== the machine and the CLI, untouched since"
for _ in $(seq 160); do [ "$(run_there x)" = x ] && break; sleep 0.25; done
check "the CLI reaches the machine" "$(run_there again)" again
check "through the relay" "$(curl -s -A "$APP" "$NEW/rc/api/agents" -H "Cookie: $(curl -s -D - -o /dev/null -X POST -H "Authorization: Bearer $PHONE_TOKEN" "$NEW/api/app/session" | sed -n 's/^[Ss]et-[Cc]ookie: \([^;]*\).*/\1/p')" | field agents.0.label)" box

echo "== the phone, with the cookie and token memd gave it"
check "memd's cookie is refused, so it signs in again" "$(status -A "$APP" -b "$T/phone" "$OLD/rc/api/agents")" 401
check "its token gives it a session" "$(status -A "$APP" -b "$T/phone" -c "$T/phone" -X POST -H "Authorization: Bearer $PHONE_TOKEN" "$OLD/api/app/session")" 200
check "its session says who it is" "$(curl -s -A "$APP" -b "$T/phone" "$OLD/api/session" | field user.username)" admin
AGENT=$(curl -s -A "$APP" -b "$T/phone" "$OLD/rc/api/agents" | field agents.0.url)
check "it opens a terminal page" "$(status -A "$BROWSER" -b "$T/phone" "$OLD$AGENT")" 200
check "a password signs it in too" "$(curl -s -A "$APP" -H 'Content-Type: application/json' -d '{"username":"admin","password":"long enough for memd"}' "$OLD/api/auth/login" | field user.username)" admin

echo "== its notifications, on the address it has"
check "one from before the move is there" "$(curl -s "$CHANNEL/json?poll=1&since=all" | field message)" "before the move"
curl -fs -d "after the move" "$CHANNEL" >/dev/null
check "a new one comes" "$(curl -s "$CHANNEL/json?poll=1&since=all" | tail -1 | field message)" "after the move"

echo "== memd in a browser"
check "still signed in" "$(curl -s -A "$BROWSER" -b "$T/browser" -c "$T/browser" "$OLD/api/session" | field user.username)" admin
check "a terminal there asks to sign in on the new address" "$(curl -s -A "$BROWSER" -b "$T/browser" -c "$T/browser" "$OLD$AGENT" | grep -c "$NEW/auth/login")" 1
check "which does not sign it out of memd" "$(curl -s -A "$BROWSER" -b "$T/browser" "$OLD/api/session" | field user.username)" admin
check "its pages are memd's" "$(curl -s "$OLD/" | grep -ci '<title>.*memd')" 1
echo "MEMD_PROXY=$OLD PHONE_TOKEN=$PHONE_TOKEN" > "$T/phone.env"
[ -n "${HOLD:-}" ] && { echo "holding; Enter to end"; read -r _; }
[ $bad = 0 ] && echo "ALL PASS"; exit $bad
