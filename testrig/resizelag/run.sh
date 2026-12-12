#!/bin/bash
# Run in the macOS guest: scripts/macvm run testrig/resizelag/run.sh [SPEC...]
# SPEC is MODE[:FLAGS], FLAGS comma-separated (split:-nsevent,-rightfirst).
# By hand or in check full, never in fast: it opens a window and drives the pointer.
# Builds the resize-lag host and runs each; prints each run's summary, then
# its trace and samples between markers (testrig/resizelag/analyze.py reads them).
set -euo pipefail
cd testrig/resizelag/host
rm -f /tmp/rlhost; go build -o /tmp/rlhost . 2>/tmp/rlbuild.log || { cat /tmp/rlbuild.log; exit 1; }
[ $# -gt 0 ] || set -- split edge resize
for spec in "$@"; do
	rest=$spec
	mode=${rest%%:*}
	extra=""
	[ "$rest" = "$mode" ] || extra=$(echo "${rest#*:}" | tr ',' ' ')
	tag=$(echo "$spec" | tr -c 'a-z0-9\n' '_')
	rm -f /tmp/rl.$tag.trace /tmp/rl.$tag.samples
	echo "=== MODE $spec"
	KGZ_TRACE_RESIZE=/tmp/rl.$tag.trace KGZ_RL_SAMPLES=/tmp/rl.$tag.samples /tmp/rlhost -mode $mode $extra 2>&1 | grep -v '^$' | head -80 &
	pid=$!
	( sleep 40; kill $pid 2>/dev/null ) >/dev/null 2>&1 & w=$!
	wait $pid || true
	kill $w 2>/dev/null || true
	echo "=== TRACE $spec"; cat /tmp/rl.$tag.trace 2>/dev/null || true
	echo "=== SAMPLES $spec"; cat /tmp/rl.$tag.samples 2>/dev/null || true
	echo "=== END $spec"
done
