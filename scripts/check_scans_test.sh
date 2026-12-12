#!/usr/bin/env bash
# Self-contained test that scripts/check fast runs scripts/scans first and stops, with exit 1
# and a message, when it fails; that a part run (arguments) and a tree without scripts/scans do
# not run it. A throwaway repository holding only scripts/check and a stub scans; the failing
# stub makes the check stop before any `go test`.
set -eu
unset CHECK_LOCKED CHECK_NOLOCK LOCK KAAGAZ_CHECK_LOCK # hermetic: a test run inside scripts/check (CHECK_LOCKED=1, the real lock held) must not inherit its lock state
ROOT=$(cd "$(dirname "$0")/.." && pwd)
. "$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)/internal/gitenv.sh" || exit 2
T=$(mktemp -d)
trap 'rm -rf "$T" 2>/dev/null || :' EXIT # cleanup never decides the verdict (land 2026-12-05: rm hit "Directory not empty" under load)
fail() { echo "FAIL: $*"; exit 1; }
export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_SYSTEM=/dev/null GIT_AUTHOR_NAME=t GIT_AUTHOR_EMAIL=t@x GIT_COMMITTER_NAME=t GIT_COMMITTER_EMAIL=t@x
export TMPDIR="$T/tmp"; mkdir -p "$TMPDIR"
export KAAGAZ_CHECK_LOCK="$TMPDIR/kaagaz-check.lock"
cd "$T"
git init -q -b editor .
mkdir scripts
cp "$ROOT/scripts/check" scripts/check
mkdir scripts/internal; cp "$ROOT/scripts/internal/lock.sh" "$ROOT/scripts/internal/gitenv.sh" scripts/internal/
printf '#!/bin/sh\necho "scans: planted FAIL"\nexit 1\n' >scripts/scans; chmod +x scripts/scans
git add . && git commit -q -m x

rc=0; out=$(CHECK_NOLOCK=1 scripts/check fast 2>&1) || rc=$?
[ $rc -eq 1 ] || fail "failing scans: check exit $rc, want 1: $out"
echo "$out" | grep -q 'scripts/scans failed' || fail "failing scans: no message: $out"
echo "$out" | grep -q 'planted FAIL' || fail "failing scans: the scan's own output is lost: $out"
echo "$out" | grep -q 'go test\|ok  \|package(s) ran' && fail "failing scans: the check went on to the tests: $out"

# a part run does not run the scans (it goes on and fails later, with no go.mod here)
out=$(CHECK_NOLOCK=1 scripts/check fast ./nothing 2>&1) || true
echo "$out" | grep -q 'scripts/scans failed' && fail "a part run ran the scans: $out"

# no scripts/scans: nothing to run, no complaint
rm scripts/scans
out=$(CHECK_NOLOCK=1 scripts/check fast 2>&1) || true
echo "$out" | grep -q 'scripts/scans' && fail "without scripts/scans the check mentioned it: $out"

# The check lock (scripts/internal/lock.sh), with the scans stub failing at once. A free lock is
# taken and dropped; a dead holder's lock is replaced; a live holder's makes the check wait, and
# it goes on when the lock is released; a lock that is not ours is not removed at exit.
L="$TMPDIR/kaagaz-check.lock"
printf '#!/bin/sh\necho "scans: planted FAIL"\nexit 1\n' >scripts/scans; chmod +x scripts/scans
rc=0; out=$(scripts/check fast 2>&1) || rc=$?
[ $rc -eq 1 ] && grep -q 'scripts/scans failed' <<<"$out" && [ ! -d "$L" ] || fail "free lock: exit $rc, lock left: $out"
mkdir "$L"; echo 99999999 >"$L/pid"
rc=0; out=$(scripts/check fast 2>&1) || rc=$?
[ $rc -eq 1 ] && grep -q 'scripts/scans failed' <<<"$out" && [ ! -d "$L" ] || fail "dead holder: exit $rc, lock left: $out"
sleep 60 & HOLDER=$!; disown $HOLDER; trap 'kill $HOLDER 2>/dev/null; rm -rf "$T" 2>/dev/null || :' EXIT
mkdir "$L"; echo $HOLDER >"$L/pid"
scripts/check fast >"$T/waiter.out" 2>&1 & WAITER=$!
sleep 2; grep -q 'another check is running' "$T/waiter.out" || fail "live holder: the check did not say it waits: $(cat "$T/waiter.out")"
kill -0 $WAITER 2>/dev/null || fail "live holder: the check did not wait"
rm -rf "$L"
rc=0; wait $WAITER || rc=$?
[ $rc -eq 1 ] && grep -q 'scripts/scans failed' "$T/waiter.out" && [ ! -d "$L" ] || fail "after release: exit $rc: $(cat "$T/waiter.out")"
echo "check_scans_test: ok"
