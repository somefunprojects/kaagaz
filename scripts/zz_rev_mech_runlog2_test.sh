#!/usr/bin/env bash
# Reviewer test: after `git merge --ff-only` succeeds, a TERM/INT before `run_end=landed` still hits
# the 'lock_drop; exit 130' trap, so the run is logged "stopped" though editor moved. The INT/HUP/TERM
# ignore (and run_end=landed) must be in force before the merge, not after it.
. "$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)/internal/gitenv.sh" || exit 2
ROOT=$(cd "$(dirname "$0")/.." && pwd)
m=$(grep -n 'merge -q --ff-only' "$ROOT/scripts/land" | head -1 | cut -d: -f1)
t=$(grep -n "^trap '' INT HUP TERM" "$ROOT/scripts/land" | head -1 | cut -d: -f1)
if [ -n "$m" ] && [ -n "$t" ] && [ "$t" -gt "$m" ]; then
	echo "FAIL: land:$t ignores signals only after the merge at land:$m; a signal in between logs 'stopped' for a landed branch"
	exit 1
fi
echo PASS
