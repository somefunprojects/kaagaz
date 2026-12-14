#!/usr/bin/env bash
# Reviewer test (mach/promote-behind-notes): a waiting notes ticket N (class 1, arrived at t0) sits
# ahead of a promoted code ticket C (class 1, promoted behind N at t0 + 1 s). Once LOCK_PROMOTE
# passes for both (so both are eligible for 1 -> 0 in the same second or within land's 5 s poll
# window), C calling lock_turn before N promotes C to class 0 immediately, passing the waiting notes
# ticket N (C's lock_turn returns go while N is still waiting, and even after N promotes later in
# the same second, C's earlier class-0 arrival stays ahead of N).
set -eu
unset CHECK_LOCKED CHECK_NOLOCK CHECK_LOCK_BAIL LOCK KAAGAZ_CHECK_LOCK KAAGAZ_LAND_LOG KAAGAZ_LAND_RUNS KAAGAZ_LAND_TREE LOCK_TICKET LOCK_RETICKET LOCK_ARRIVAL LOCK_PROMOTE
ROOT=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
T=$(mktemp -d)
u=""
cleanup() {
	[ -z "$u" ] || { kill -KILL "$u" 2>/dev/null || :; wait "$u" 2>/dev/null || :; }
	rm -rf "$T" 2>/dev/null || :
}
trap cleanup EXIT

sleep 300 & u=$!
st=$(LC_ALL=C TZ=UTC ps -o lstart= -p "$u")
now=$(date +%s)

LOCK="$T/c1.lock"; Q="$LOCK.q"; mkdir -p "$Q"
# N (notes, class 1) arrived 4 h ago; C (promoted code, class 1) arrived 1 s after N (behind N).
n_tk="1$((now - 14400))000000000.$u"
printf '%s\n' "$st" >"$Q/$n_tk"

. "$ROOT/scripts/internal/lock.sh"
LOCK_ARRIVAL="$((now - 25200))000000000" # C's original arrival 7 h ago (promoted to class 1 4 h - 1 s ago)
lock_queue 1 "$((now - 14399))000000000"

# Sanity check: before C's look, N is ahead of C in class 1.
first_before=$(lock_order | head -1)
[ "$first_before" = "$n_tk" ] || { echo "SETUP FAIL: expected N ($n_tk) first, got $first_before"; lock_unqueue; exit 2; }

if lock_turn; then
	echo "FAIL: younger class-1 waiter C (${LOCK_TICKET##*/}) promoted 1 -> 0 ahead of older waiting notes ticket N ($n_tk) and took turn; order: $(lock_order | tr '\n' ' ')"
	lock_unqueue
	exit 1
fi
first_after=$(lock_order | head -1)
if [ "$first_after" != "$n_tk" ]; then
	echo "FAIL: younger class-1 waiter C (${LOCK_TICKET##*/}) moved ahead of older waiting notes ticket N ($n_tk) in lock_order: $(lock_order | tr '\n' ' ')"
	lock_unqueue
	exit 1
fi
lock_unqueue
echo PASS
