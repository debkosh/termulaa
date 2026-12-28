#!/bin/bash
# Before a release that touches the website: what it does on an iPhone
# (docs/iphone.md), in Chromium at an iPhone's size, with a relay, a server and an
# agent from this tree under a scratch HOME. The push service is made up and no
# push leaves this machine. Needs Go, python3, curl, and Playwright with its
# Chromium where node finds it (NODE_PATH). Pictures and logs are left in
# .tmp/iphone-e2e/.
set -eu
ROOT="$(cd "$(dirname "$0")/../.." && pwd)"
T="$ROOT/.tmp/iphone-e2e"; H="$T/home"; SRV=http://127.0.0.1:17988; TP=17991
rm -rf "$T"; mkdir -p "$H" "$T/bin"
OS=$(uname -s | tr '[:upper:]' '[:lower:]'); ARCH=$(uname -m | sed s/x86_64/amd64/)
# Each build empties dist/.
bash "$ROOT/build/build.sh" relay > "$T/build.log" && cp "$ROOT/dist/$OS/termulaa-relay-$ARCH"-v* "$T/bin/relay"
bash "$ROOT/build/build.sh" >> "$T/build.log" && cp "$ROOT/dist/$OS/termulaa-$ARCH"-v* "$T/bin/termulaa"

PIDS=(); trap 'kill "${PIDS[@]}" 2>/dev/null' EXIT
CLEAN=(env -i HOME="$H" PATH="$PATH")
until_ok() { for _ in $(seq 60); do "$@" >/dev/null 2>&1 && return; sleep 0.25; done; echo "ABORT: $*"; exit 1; }
PASS=$(head -c 18 /dev/urandom | base64)
"${CLEAN[@]}" "$T/bin/relay" user --data "$T/relay" add admin <<< "$PASS"
# A proxy that is not there keeps the relay from reaching Apple.
"${CLEAN[@]}" HTTPS_PROXY=http://127.0.0.1:9 "$T/bin/relay" serve --data "$T/relay" --addr 127.0.0.1:17988 > "$T/relay.log" 2>&1 & PIDS+=($!)
"${CLEAN[@]}" "$T/bin/termulaa" -port $TP > "$T/termulaa.log" 2>&1 & PIDS+=($!)
until_ok curl -fs $SRV/; until_ok curl -fs http://127.0.0.1:$TP/health
python3 -c 'import json,sys;print(json.dumps({"username":"admin","password":sys.stdin.read().strip()}))' <<< "$PASS" | curl -fs -c "$T/jar" -H 'Content-Type: application/json' -d @- -o /dev/null $SRV/api/auth/login
TOKEN=$(curl -fs -b "$T/jar" -H 'Content-Type: application/json' -d '{"label":"studio","ttl":30}' $SRV/rc/api/tokens | python3 -c 'import json,sys;print(json.load(sys.stdin)["token"])')
"${CLEAN[@]}" "$T/bin/termulaa" -rc -rc-server $SRV -rc-token "$TOKEN" -rc-target 127.0.0.1:$TP -rc-label studio > "$T/agent.log" 2>&1 & PIDS+=($!)
until_ok grep -q 'tunnel 0 connected' "$T/agent.log"
E2E_PASS="$PASS" node "$ROOT/resources/scripts/iphone-e2e/main.mjs" "$T" $SRV
