#!/usr/bin/env bash
# Self-contained test that nothing heavy runs beside a full-tier run (scripts/fulltier marks the
# check lock with $LOCK/full; lock_full_held in scripts/internal/lock.sh):
#  1. scripts/btest waits while the holder of the check lock is a full run, and runs once the
#     marker is gone; a marker whose holder died is stale and does not block;
#  2. scripts/btest beside a fast check or a land (no marker) runs at once, as before;
#  3. scripts/check fast gives up its wait after CHECK_LOCK_BAIL (40 min by default) beside a
#     plain holder, but keeps waiting while the holder is a full run.
# A stub `go`, throwaway locks and repository; nothing real runs.
set -eu
unset CHECK_LOCKED CHECK_NOLOCK LOCK KAAGAZ_CHECK_LOCK KAAGAZ_BTEST_LOCK BTEST_LOCKED
ROOT=$(cd "$(dirname "$0")/.." && pwd)
. "$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)/internal/gitenv.sh" || exit 2
T=$(mktemp -d)
pids=""
trap '{ for p in $pids; do kill "$p" 2>/dev/null || :; done; chmod -R u+w "$T" 2>/dev/null; rm -rf "$T" 2>/dev/null || :; } 2>/dev/null' EXIT
fail() { echo "FAIL: $*"; exit 1; }
export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_SYSTEM=/dev/null GIT_AUTHOR_NAME=t GIT_AUTHOR_EMAIL=t@x GIT_COMMITTER_NAME=t GIT_COMMITTER_EMAIL=t@x
export TMPDIR="$T/tmp"; mkdir -p "$TMPDIR" "$T/bin"
export KAAGAZ_CHECK_LOCK="$TMPDIR/kaagaz-check.lock" KAAGAZ_BTEST_LOCK="$TMPDIR/kaagaz-btest.lock" BTEST_FULL_POLL=1
printf '#!/bin/sh\n[ "$1 $2" = "test -list" ] && echo TestA\n[ "$1" = test ] && [ "$2" != -list ] && echo "go-ran $*"\nexit 0\n' >"$T/bin/go"; chmod +x "$T/bin/go"
export PATH="$T/bin:$PATH"
cd "$T"; git init -q -b editor repo; cd repo
mkdir -p scripts/internal; cp "$ROOT/scripts/btest" "$ROOT/scripts/check" scripts/; cp "$ROOT/scripts/internal/lock.sh" "$ROOT/scripts/internal/gitenv.sh" "$ROOT/scripts/internal/btestrule.sh" scripts/internal/
printf '#!/bin/sh\necho "scans: planted FAIL"\nexit 1\n' >scripts/scans; chmod +x scripts/scans
git add . && git commit -q -m x

hold() { # hold [full]: a live holder of the check lock (with the full marker if asked)
	sleep 300 >/dev/null 2>&1 & holder=$!; pids="$pids $holder"
	rm -rf "$KAAGAZ_CHECK_LOCK"; mkdir "$KAAGAZ_CHECK_LOCK"; echo $holder >"$KAAGAZ_CHECK_LOCK/pid"
	[ "${1:-}" = full ] && echo $holder >"$KAAGAZ_CHECK_LOCK/full"
	return 0
}

# 1. a full run holds the lock: btest waits, then runs when the marker goes
hold full
scripts/btest ./pkg TestA >"$T/b1.out" 2>&1 & bt=$!; pids="$pids $bt"
sleep 4
kill -0 $bt 2>/dev/null || fail "1: btest did not wait for the full run: $(cat "$T/b1.out")"
grep -q 'go-ran' "$T/b1.out" && fail "1: btest ran beside a full run"
grep -q 'full test tier is running' "$T/b1.out" || fail "1: no waiting message: $(cat "$T/b1.out")"
rm -f "$KAAGAZ_CHECK_LOCK/full" # the full run is over (the lock itself may remain for a fast check)
for _ in 1 2 3 4 5 6; do kill -0 $bt 2>/dev/null || break; sleep 1; done
wait $bt || fail "1: btest after the full run: $(cat "$T/b1.out")"
grep -q 'go-ran' "$T/b1.out" || fail "1: btest did not run after the full run: $(cat "$T/b1.out")"
# a stale marker (the holder died) does not block
hold full; kill $holder; wait $holder 2>/dev/null || true
out=$(scripts/btest ./pkg TestA 2>&1) || fail "1: stale marker blocked btest: $out"
case $out in *go-ran*) ;; *) fail "1: stale marker: btest did not run: $out" ;; esac

# 2. beside a fast check (live holder, no marker) btest runs at once
hold
t0=$(date +%s); out=$(scripts/btest ./pkg TestA 2>&1) || fail "2: $out"; t1=$(date +%s)
case $out in *go-ran*) ;; *) fail "2: btest did not run beside a plain holder: $out" ;; esac
[ $((t1 - t0)) -lt 4 ] || fail "2: btest was slowed beside a plain holder ($((t1 - t0)) s)"

# 3. check fast: bails (runs without the lock) beside a plain holder, keeps waiting beside a full run
hold
out=$(CHECK_LOCK_BAIL=3 scripts/check fast 2>&1) && fail "3: planted scans should fail the check"
case $out in *"running without it"*) ;; *) fail "3: check did not give up beside a plain holder: $out" ;; esac
hold full
CHECK_LOCK_BAIL=3 scripts/check fast >"$T/c3.out" 2>&1 & ck=$!; pids="$pids $ck"
sleep 14
kill -0 $ck 2>/dev/null || fail "3: check fast gave up beside a full run: $(cat "$T/c3.out")"
grep -q 'running without it' "$T/c3.out" && fail "3: check fast bailed beside a full run"
grep -q 'another check is running' "$T/c3.out" || fail "3: check fast not waiting: $(cat "$T/c3.out")"
kill $ck 2>/dev/null; wait $ck 2>/dev/null || true
echo "ok: btest_full_test"
