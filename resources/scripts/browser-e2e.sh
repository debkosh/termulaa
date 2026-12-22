#!/bin/sh
# Before a release that touches the browser (docs/browser.md): its checks, against
# a real Chrome, side by side. Needs Go, Chrome, and Playwright where node finds it
# (NODE_PATH). Pictures and logs are left in .tmp/browser-e2e/.
cd "$(dirname "$0")/browser-e2e" || exit 1
node main.mjs & main=$!
node profiles.mjs & profiles=$!
wait $main; a=$?
wait $profiles; b=$?
exit $((a | b))
