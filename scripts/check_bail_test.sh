#!/usr/bin/env bash
# scripts/check fast's bail counts ONE holder's hold, not the whole wait (front, 2026-12-16: a check
# queued behind two 26-min ui lands bailed at 40 min of waiting in all and ran beside the second):
#  1. holders that change (the queue moving) never add up to a bail, however long the wait;
#  2. one holder that keeps the lock past CHECK_LOCK_BAIL is still bailed from, and the line names it.
# A stub `go`, a planted failing scans (so the check ends at once once it runs), throwaway locks.
set -u
unset CHECK_LOCKED CHECK_NOLOCK LOCK KAAGAZ_CHECK_LOCK KAAGAZ_BTEST_LOCK BTEST_LOCKED GOFLAGS LOCK_ARRIVAL
ROOT=$(cd "$(dirname "$0")/.." && pwd)
. "$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)/internal/gitenv.sh" || exit 2
T=$(mktemp -d)
pids=""
trap '{ for p in $pids; do kill "$p" 2>/dev/null || :; done; rm -rf "$T" 2>/dev/null || :; } 2>/dev/null' EXIT
fails=0
bad() { echo "FAIL [$case]: $*"; fails=1; }
export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_SYSTEM=/dev/null GIT_AUTHOR_NAME=t GIT_AUTHOR_EMAIL=t@x GIT_COMMITTER_NAME=t GIT_COMMITTER_EMAIL=t@x
export TMPDIR="$T/tmp"; mkdir -p "$TMPDIR" "$T/bin"
export KAAGAZ_CHECK_LOCK="$TMPDIR/kaagaz-check.lock" KAAGAZ_BTEST_LOCK="$TMPDIR/kaagaz-btest.lock"
printf '#!/bin/sh\nexit 0\n' >"$T/bin/go"; chmod +x "$T/bin/go"
export PATH="$T/bin:$PATH"
cd "$T" && git init -q -b editor repo && cd repo || exit 2
mkdir -p scripts/internal; cp "$ROOT/scripts/check" scripts/; cp "$ROOT/scripts/internal/lock.sh" "$ROOT/scripts/internal/gitenv.sh" scripts/internal/
printf '#!/bin/sh\necho "scans: planted FAIL"\nexit 1\n' >scripts/scans; chmod +x scripts/scans
git add . && git commit -q -m x
hold() { # a new live holder of the check lock; sets holder
	sleep 300 >/dev/null 2>&1 & holder=$!; pids="$pids $holder"
	rm -rf "$KAAGAZ_CHECK_LOCK"; mkdir "$KAAGAZ_CHECK_LOCK"; echo $holder >"$KAAGAZ_CHECK_LOCK/pid"
}

case=queue-moves
hold
CHECK_LOCK_BAIL=8 scripts/check fast >"$T/c1.out" 2>&1 & ck=$!; pids="$pids $ck"
for _ in 1 2 3 4; do sleep 5; old=$holder; hold; kill $old 2>/dev/null; done # four holders, 5 s each: 20 s of waiting
kill -0 $ck 2>/dev/null || bad "the check ended while the queue moved: $(cat "$T/c1.out")"
grep -q 'running without it' "$T/c1.out" && bad "it bailed after 20 s of waiting behind four holders of 5 s each (bail 8 s)"

case=one-holder-stays
for _ in $(seq 1 30); do kill -0 $ck 2>/dev/null || break; sleep 1; done # the last holder keeps it
kill -0 $ck 2>/dev/null && bad "it never bailed from one holder that held past the bail"
grep -q "pid $holder has held the check lock" "$T/c1.out" || bad "the bail line does not name the holder: $(cat "$T/c1.out")"
grep -q 'running without it' "$T/c1.out" || bad "no bail line: $(cat "$T/c1.out")"
kill $ck 2>/dev/null; wait $ck 2>/dev/null

[ $fails = 0 ] && echo "check_bail_test: ok" || exit 1
