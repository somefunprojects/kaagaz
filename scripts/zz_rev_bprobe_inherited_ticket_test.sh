#!/usr/bin/env bash
# Reviewer test (mach/probe-rows-xs round 1): scripts/bprobe must never remove another live
# waiter's ticket in $LOCK.q even when LOCK_TICKET (or LOCK_RETICKET) is inherited in the
# environment (bprobe validates LOCK_ARRIVAL but does not clear LOCK_TICKET/LOCK_RETICKET).
# Sandboxed: private locks and TMPDIR; kills only PIDs it recorded.
set -eu
unset CHECK_LOCKED CHECK_NOLOCK LOCK KAAGAZ_CHECK_LOCK KAAGAZ_BTEST_LOCK KAAGAZ_LAND_LOG KAAGAZ_LAND_RUNS LOCK_TICKET LOCK_RETICKET LOCK_ARRIVAL BTEST_LOCKED BTEST_T0 BTEST_MAX
ROOT=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
. "$ROOT/scripts/internal/gitenv.sh" || exit 2
REAL_PS=$(command -v ps) || { echo "FAIL: no ps"; exit 1; }
T=$(mktemp -d)
PIDS=()
cleanup() {
	local p
	for p in "${PIDS[@]+"${PIDS[@]}"}"; do kill -9 "$p" 2>/dev/null || :; wait "$p" 2>/dev/null || :; done
	rm -rf "$T" 2>/dev/null || :
}
trap cleanup EXIT
fail() { echo "FAIL: $*"; exit 1; }
export TMPDIR="$T/tmp" KAAGAZ_CHECK_LOCK="$T/tmp/kaagaz-check.lock" KAAGAZ_BTEST_LOCK="$T/tmp/kaagaz-btest.lock" KAAGAZ_LAND_RUNS="$T/runs.log"
mkdir -p "$TMPDIR"
Q="$KAAGAZ_CHECK_LOCK.q"
BP="$ROOT/scripts/bprobe"
waitfor() { local i; for i in $(seq 1 "$2"); do grep -q "$1" "$3" 2>/dev/null && return 0; sleep 0.1; done; return 1; }
waitgone() { local i; for i in $(seq 1 "$2"); do kill -0 "$1" 2>/dev/null || return 0; sleep 0.1; done; return 1; }

sleep 300 & holder=$!; PIDS+=("$holder")
sleep 300 & other=$!; PIDS+=("$other")
mkdir "$KAAGAZ_CHECK_LOCK"; echo "$holder" >"$KAAGAZ_CHECK_LOCK/pid"
mkdir -p "$Q"
other_ticket="$Q/2100000000000000000.$other"
LC_ALL=C TZ=UTC "$REAL_PS" -o lstart= -p "$other" >"$other_ticket"

LOCK_TICKET="$other_ticket" "$BP" ./x TestA -count=2 2>"$T/err" & bp=$!; PIDS+=("$bp")
waitfor '^bprobe: queued' 50 "$T/err" || fail "bprobe never queued: $(cat "$T/err")"
[ -e "$other_ticket" ] || fail "bprobe deleted another live waiter's ticket ($other_ticket) on queue: $(ls "$Q")"
kill -TERM "$bp"
waitgone "$bp" 80 || fail "bprobe did not stop"
[ -e "$other_ticket" ] || fail "bprobe deleted another live waiter's ticket ($other_ticket) on stop: $(ls "$Q")"

echo "PASS zz_rev_bprobe_inherited_ticket_test"
