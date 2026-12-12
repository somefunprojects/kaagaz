#!/usr/bin/env bash
# Reviewer test (mach/queue-trio, Piece 2): lock_queue() failure during re-ticketing must neither
# drop the waiter's existing valid ticket (zero tickets) nor leave two tickets / a leaked live
# ticket behind once $LOCK.q is writable again.
#   1 ps-fail    while holding a valid class-2 ticket, lock_queue 0 fails (ps fails): the old
#                ticket is deleted by the else branch, leaving zero tickets in $LOCK.q.
#   2 unwritable while holding a valid class-2 ticket, $LOCK.q is temporarily chmod 555 during
#                lock_queue 0, then restored to 755: LOCK_TICKET was overwritten to 0... while
#                2... stayed on disk; lock_turn recreates 0... without removing 2... (two live
#                tickets for the same PID), and lock_unqueue only removes 0..., leaking live 2...
#                which blocks a no-ticket taker (tidy) while this process is still alive.
set -eu
unset CHECK_LOCKED CHECK_NOLOCK CHECK_LOCK_BAIL LOCK KAAGAZ_CHECK_LOCK KAAGAZ_BTEST_LOCK KAAGAZ_LAND_LOG KAAGAZ_LAND_RUNS KAAGAZ_LAND_TREE LOCK_TICKET LOCK_ARRIVAL LAND_DETACHED LAND_FOREGROUND LAND_LOCK_POLL
ROOT=$(cd "$(dirname "$0")/.." && pwd)
T=$(mktemp -d)
cleanup() { chmod -R u+w "$T" 2>/dev/null || :; rm -rf "$T" 2>/dev/null || :; }
trap cleanup EXIT
fails=0
bad() { echo "FAIL: $*"; fails=$((fails + 1)); }

# 1. ps fails during lock_queue 0: existing valid ticket must survive (never zero tickets).
(
	LOCK="$T/c1.lock"
	. "$ROOT/scripts/internal/lock.sh"
	lock_queue 2 || { echo "SETUP FAIL 1: lock_queue 2"; exit 1; }
	before=$LOCK_TICKET
	ps() { return 1; }
	lock_queue 0 && { echo "SETUP FAIL 1: lock_queue 0 unexpectedly succeeded"; exit 1; } || true
	unset -f ps
	n=$(ls "$LOCK.q" 2>/dev/null | grep -Ec "^[012][0-9]{19}\.$$\$" || true)
	if [ "$n" -eq 0 ]; then
		echo "FAIL [1-ps-fail]: failed lock_queue 0 deleted the waiter's valid ticket $before, leaving zero tickets"
		exit 1
	fi
	lock_unqueue
) || fails=$((fails + 1))

# 2. $LOCK.q temporarily unwritable during lock_queue 0, then writable again: must never leave two
#    tickets or leak a live ticket after lock_unqueue.
(
	LOCK="$T/c2.lock"
	. "$ROOT/scripts/internal/lock.sh"
	lock_queue 2 || { echo "SETUP FAIL 2: lock_queue 2"; exit 1; }
	chmod 555 "$LOCK.q"
	lock_queue 0 2>/dev/null || true
	chmod 755 "$LOCK.q"
	lock_turn || true
	n=$(ls "$LOCK.q" 2>/dev/null | grep -Ec "^[012][0-9]{19}\.$$\$" || true)
	if [ "$n" -gt 1 ]; then
		echo "FAIL [2-unwritable]: waiter ended up with $n tickets for pid $$: $(ls "$LOCK.q" | tr '\n' ' ')"
		lock_unqueue
		rm -f "$LOCK.q"/[012]*."$$"
		exit 1
	fi
	lock_unqueue
	left=$(ls "$LOCK.q" 2>/dev/null | grep -E "^[012][0-9]{19}\.$$\$" || true)
	if [ -n "$left" ]; then
		echo "FAIL [2-unwritable]: lock_unqueue leaked live ticket(s) for pid $$: $left"
		rm -f "$LOCK.q"/[012]*."$$"
		exit 1
	fi
) || fails=$((fails + 1))

[ $fails = 0 ] || exit 1
echo PASS
