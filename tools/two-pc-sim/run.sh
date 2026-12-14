#!/bin/bash
# Simulates two PCs on one Linux machine: the "streaming PC" runs in its own network namespace
# (needs root or unprivileged user namespaces) with a mock Lumia API, the real Stream Board Games
# plugin and the 2-PC Bridge plugin; this machine plays the gaming PC with the bridge app.
# Usage: SBG_PLUGIN_DIR=/path/to/Twitch-Board-Games/lumia-plugin ./run.sh
set -e
HERE="$(cd "$(dirname "$0")" && pwd)"
: "${SBG_PLUGIN_DIR:?set SBG_PLUGIN_DIR to the Stream Board Games lumia-plugin folder}"
export SBG_PLUGIN_DIR
export NODE_PATH="$HERE/../node_modules:$HERE/../../plugin/node_modules"
mkdir -p /tmp/lb
rm -f /tmp/lb/events.jsonl /tmp/lb/key /tmp/lb/ns.sock /tmp/lb/stream.out
unshare -rn bash -c "python3 '$HERE/lo_up.py' && exec node '$HERE/stream-side.js'" > /tmp/lb/stream.out 2>&1 &
NS=$!
sleep 1
node "$HERE/gaming-side.js" && STATUS=0 || STATUS=$?
kill $NS 2>/dev/null || true
exit $STATUS
