#!/usr/bin/env bash
# Reviewer test (mach/queue-trio, Piece 2): if a waiter receives SIGTERM inside lock_queue() after
# LOCK_TICKET is switched to the new class-0 ticket and moved into place, but before `rm -f "$old"`
# runs, the EXIT trap calls lock_unqueue(), which only removes LOCK_TICKET (0...) and leaves the old
# ticket (2...) behind in $LOCK.q — violating "a waiter stopped by INT, TERM or HUP leaves no ticket".
set -eu
unset CHECK_LOCKED CHECK_NOLOCK CHECK_LOCK_BAIL LOCK KAAGAZ_CHECK_LOCK KAAGAZ_BTEST_LOCK KAAGAZ_LAND_LOG KAAGAZ_LAND_RUNS KAAGAZ_LAND_TREE LOCK_TICKET LOCK_ARRIVAL LAND_DETACHED LAND_FOREGROUND LAND_LOCK_POLL
ROOT=$(cd "$(dirname "$0")/.." && pwd)
T=$(mktemp -d)
cleanup() { chmod -R u+w "$T" 2>/dev/null || :; rm -rf "$T" 2>/dev/null || :; }
trap cleanup EXIT

LOCK="$T/sig.lock"
export LOCK ROOT

# Run a child bash process that joins as class 2, then upgrades to class 0 with a shadow mv that
# delivers SIGTERM right after the new ticket is moved into place (before rm -f "$old" runs).
bash -c '
	. "$ROOT/scripts/internal/lock.sh"
	trap "lock_unqueue" EXIT
	trap "exit 130" INT TERM HUP
	lock_queue 2 || exit 2
	mv() {
		command mv "$@"
		kill -TERM $$
	}
	lock_queue 0
' || true

left=$(ls "$LOCK.q" 2>/dev/null | grep -E '^[012][0-9]{19}\.[0-9]+$' || true)
if [ -n "$left" ]; then
	echo "FAIL: waiter stopped by SIGTERM mid-re-ticket left old ticket(s) in \$LOCK.q: $left"
	exit 1
fi
echo PASS
