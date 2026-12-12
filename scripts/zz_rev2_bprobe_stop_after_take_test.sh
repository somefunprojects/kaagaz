#!/usr/bin/env bash
# Reviewer test (round 2, mach/probe-rows-xs): promise (4) prints the resume line when bprobe is
# stopped while queued. Between lock_take succeeding and bprobe setting its cleanup traps
# (t_lock=$(date +%s), mktemp, the trap lines), the INT/TERM trap is still waitstop: a stop there
# says "stopped while queued; to keep its place, rerun: LOCK_ARRIVAL=..." although bprobe held the
# lock, and exits without lock_drop, leaving the check lock to a dead pid. A stand-in date on PATH
# holds bprobe in that window for 3 s. Private lock and TMPDIR; kills only the pids it recorded.
set -u
unset CHECK_LOCKED CHECK_NOLOCK LOCK KAAGAZ_CHECK_LOCK KAAGAZ_BTEST_LOCK KAAGAZ_LAND_LOG KAAGAZ_LAND_RUNS LOCK_TICKET LOCK_RETICKET LOCK_ARRIVAL BTEST_LOCKED BTEST_T0 BTEST_MAX
ROOT=$(cd "$(dirname "$0")/.." && pwd)
. "$ROOT/scripts/internal/gitenv.sh" || exit 2
T=$(mktemp -d)
PIDS=()
cleanup() {
	local p
	for p in "${PIDS[@]+"${PIDS[@]}"}"; do kill -9 "$p" 2>/dev/null || :; wait "$p" 2>/dev/null || :; done
	rm -rf "$T" 2>/dev/null || :
}
trap cleanup EXIT
export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_SYSTEM=/dev/null
export TMPDIR="$T/tmp" GOWORK=off
mkdir -p "$TMPDIR" "$T/bin"
export KAAGAZ_CHECK_LOCK="$TMPDIR/kaagaz-check.lock" KAAGAZ_BTEST_LOCK="$TMPDIR/kaagaz-btest.lock" KAAGAZ_LAND_RUNS="$T/runs.log"
case " ${GOFLAGS:-} " in *" -trimpath "*) ;; *) export GOFLAGS="${GOFLAGS:+$GOFLAGS }-trimpath" ;; esac
[ -n "${GOROOT:-}" ] || export GOROOT="$(go env GOROOT)"
cat >"$T/bin/date" <<STUB
#!/bin/sh
if [ "\$*" = +%s ] && [ -f "$KAAGAZ_CHECK_LOCK/pid" ] && [ ! -e "$T/inwin" ]; then : >"$T/inwin"; sleep 3; fi
exec /bin/date "\$@"
STUB
chmod +x "$T/bin/date"
PATH="$T/bin:$PATH" "$ROOT/scripts/bprobe" ./x 'TestA' -count=2 2>"$T/e" & bp=$!; PIDS+=("$bp")
for _ in $(seq 1 100); do [ -e "$T/inwin" ] && break; sleep 0.05; done
[ -e "$T/inwin" ] || { echo "FAIL: setup: bprobe never took the lock: $(cat "$T/e")"; exit 1; }
[ "$(cat "$KAAGAZ_CHECK_LOCK/pid" 2>/dev/null)" = "$bp" ] || { echo "FAIL: setup: the lock is not bprobe's"; exit 1; }
kill -TERM "$bp"
for _ in $(seq 1 100); do kill -0 "$bp" 2>/dev/null || break; sleep 0.1; done
wait "$bp" 2>/dev/null
bad=0
if grep -q 'stopped while queued' "$T/e"; then
	echo "FAIL: stopped while holding the check lock, bprobe says it was queued and prints a resume line:"
	grep 'stopped while queued' "$T/e" | sed 's/^/    /'
	bad=1
fi
if [ "$(cat "$KAAGAZ_CHECK_LOCK/pid" 2>/dev/null)" = "$bp" ]; then
	echo "FAIL: bprobe stopped and left the check lock held by its dead pid $bp"
	bad=1
fi
[ $bad = 0 ] || exit 1
echo "PASS zz_rev2_bprobe_stop_after_take_test"
