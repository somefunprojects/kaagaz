#!/usr/bin/env bash
# Self-contained test of scripts/btest narrow guards and scripts/bprobe locking, btest-lock
# exclusion, and the --burn refusal. Uses temp TMPDIR, KAAGAZ_CHECK_LOCK, and KAAGAZ_BTEST_LOCK so
# it never touches the real locks.
set -eu
unset CHECK_LOCKED CHECK_NOLOCK LOCK KAAGAZ_CHECK_LOCK KAAGAZ_BTEST_LOCK # hermetic: may run inside scripts/check
ROOT=$(cd "$(dirname "$0")/.." && pwd)
T=$(mktemp -d)
PIDS_TO_CLEAN=()
cleanup() {
	local p
	for p in ${PIDS_TO_CLEAN[@]+"${PIDS_TO_CLEAN[@]}"}; do
		kill "$p" 2>/dev/null || true
	done
	rm -rf "$T" 2>/dev/null || : # cleanup never decides the verdict
}
trap cleanup EXIT
fail() { echo "FAIL: $*"; exit 1; }

export TMPDIR="$T/tmp"
mkdir -p "$TMPDIR"
export KAAGAZ_CHECK_LOCK="$TMPDIR/kaagaz-check.lock"
export KAAGAZ_BTEST_LOCK="$TMPDIR/kaagaz-btest.lock"
export GOWORK=off

# Tiny throwaway Go module in $T/mod.
MOD="$T/mod"
mkdir -p "$MOD"
cat >"$MOD/go.mod" <<'GOMOD'
module tmp.test/bprobemod

go 1.21
GOMOD
cat >"$MOD/a_test.go" <<'GOTEST'
package bprobemod

import (
	"fmt"
	"os"
	"testing"
	"time"
)

func TestAlpha(t *testing.T) {
	if p := os.Getenv("BPROBE_LOG"); p != "" {
		f, err := os.OpenFile(p, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
		if err == nil {
			_, _ = f.WriteString("ran-alpha\n")
			_ = f.Close()
		}
	}
	fmt.Println("ran-alpha")
}

func TestBeta(t *testing.T) {
	if p := os.Getenv("BPROBE_LOG"); p != "" {
		f, err := os.OpenFile(p, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
		if err == nil {
			_, _ = f.WriteString("ran-beta\n")
			_ = f.Close()
		}
	}
	fmt.Println("ran-beta")
}

func TestSlow(t *testing.T) {
	if p := os.Getenv("BPROBE_STARTED"); p != "" {
		_ = os.WriteFile(p, []byte("started\n"), 0o644)
	}
	time.Sleep(20 * time.Second)
}
GOTEST

# 1. btest refuses '', '.', '.*', 'Test', './...', and extra flags, and points to scripts/bprobe.
refuse_btest() {
	local desc=$1 rc=0 out
	shift
	out=$(cd "$MOD" && "$ROOT/scripts/btest" "$@" 2>&1) || rc=$?
	[ "$rc" -eq 2 ] || fail "btest $desc: exit $rc, want 2: $out"
	grep -q 'scripts/bprobe' <<<"$out" || fail "btest $desc: missing scripts/bprobe hint: $out"
}
refuse_btest "empty run" . ''
refuse_btest "dot run" . .
refuse_btest "dot-star run" . '.*'
refuse_btest "bare Test run" . Test
refuse_btest "ellipses pkg" ./... TestAlpha
refuse_btest "extra flag -race" . TestAlpha -race
refuse_btest "extra flag -count" . TestAlpha -count=2
refuse_btest "flag as run" . -race

# 1b. btest refuses a -run matching more than BTEST_MAX top-level tests.
out=$(cd "$MOD" && BTEST_MAX=2 "$ROOT/scripts/btest" . 'TestAlpha|TestBeta|TestSlow' 2>&1) && fail "btest ran 3 tests with BTEST_MAX=2: $out"
grep -q 'matches 3 tests' <<<"$out" || fail "btest over the cap: want 'matches 3 tests': $out"
grep -q 'scripts/bprobe' <<<"$out" || fail "btest over the cap: missing scripts/bprobe hint: $out"

# 2. btest allows a narrow single-package run and runs only that test.
: >"$T/runs.log"
out=$(cd "$MOD" && BPROBE_LOG="$T/runs.log" "$ROOT/scripts/btest" . TestAlpha)
grep -q 'ran-alpha' "$T/runs.log" || fail "btest narrow did not run TestAlpha: $out ($(cat "$T/runs.log"))"
grep -q 'ran-beta' "$T/runs.log" && fail "btest narrow ran TestBeta: $(cat "$T/runs.log")"
[ ! -e "$KAAGAZ_BTEST_LOCK" ] || fail "btest left $KAAGAZ_BTEST_LOCK behind"

# Start an unrelated bystander process; bprobe must never kill it.
sleep 60 &
BYSTANDER=$!
disown "$BYSTANDER" 2>/dev/null || true
PIDS_TO_CLEAN+=("$BYSTANDER")

# 2b. --burn is refused (no CPU burners on this machine), before any lock or test.
rc=0
(cd "$MOD" && exec "$ROOT/scripts/bprobe" --burn 2 . TestAlpha >"$T/bprobe-burn.out" 2>&1) || rc=$?
[ "$rc" -eq 2 ] || fail "bprobe --burn exited $rc, want 2: $(cat "$T/bprobe-burn.out")"
grep -q 'no CPU burners' "$T/bprobe-burn.out" || fail "bprobe --burn did not say why: $(cat "$T/bprobe-burn.out")"
grep -q 'ran-alpha' "$T/bprobe-burn.out" && fail "bprobe --burn ran the test"
# names no machine: the refusal is this one line and nothing else
want='bprobe: no CPU burners on this machine (machinery lead, 2026-12-07): force the delay in a throwaway copy, or run on another machine'
[ "$(cat "$T/bprobe-burn.out")" = "$want" ] || fail "bprobe --burn said more than its one refusal line: $(cat "$T/bprobe-burn.out")"

# 3. bprobe waits on a held fake check lock, then runs with -count=2.
sleep 60 &
HOLDER=$!
disown "$HOLDER" 2>/dev/null || true
PIDS_TO_CLEAN+=("$HOLDER")
mkdir -p "$KAAGAZ_CHECK_LOCK"
echo "$HOLDER" >"$KAAGAZ_CHECK_LOCK/pid"

(cd "$MOD" && exec "$ROOT/scripts/bprobe" . TestAlpha -v -count=2 >"$T/bprobe1.out" 2>&1) &
BP1=$!
PIDS_TO_CLEAN+=("$BP1")

sleep 1.5
kill -0 "$BP1" 2>/dev/null || fail "bprobe exited instead of waiting on fake check lock"
grep -q 'waiting' "$T/bprobe1.out" || fail "bprobe did not report waiting: $(cat "$T/bprobe1.out")"

rm -rf "$KAAGAZ_CHECK_LOCK"
kill "$HOLDER" 2>/dev/null || true
wait "$HOLDER" 2>/dev/null || true

rc=0
wait "$BP1" || rc=$?
[ "$rc" -eq 0 ] || fail "bprobe after lock release exited $rc: $(cat "$T/bprobe1.out")"
[ "$(grep -c 'ran-alpha' "$T/bprobe1.out")" -eq 2 ] || fail "bprobe did not run -count=2: $(cat "$T/bprobe1.out")"
[ ! -d "$KAAGAZ_CHECK_LOCK" ] || fail "bprobe left $KAAGAZ_CHECK_LOCK behind"
[ ! -e "$KAAGAZ_BTEST_LOCK" ] || fail "bprobe left $KAAGAZ_BTEST_LOCK behind"
[ -z "$(pgrep -P "$BP1" 2>/dev/null || true)" ] || fail "bprobe left child processes alive"
kill -0 "$BYSTANDER" 2>/dev/null || fail "bprobe killed unrelated bystander process"

# 4. bprobe holds btest lock while running, and on SIGTERM stops its test and releases both locks.
(cd "$MOD" && BPROBE_STARTED="$T/slow.started" exec "$ROOT/scripts/bprobe" . TestSlow -v >"$T/bprobe2.out" 2>&1) &
BP2=$!
PIDS_TO_CLEAN+=("$BP2")

i=0
while [ ! -f "$T/slow.started" ]; do
	i=$((i + 1))
	[ "$i" -le 100 ] || fail "bprobe TestSlow did not start in time: $(cat "$T/bprobe2.out")"
	sleep 0.1
done

[ -d "$KAAGAZ_CHECK_LOCK" ] || fail "bprobe did not hold check lock while running"
[ -f "$KAAGAZ_BTEST_LOCK" ] || fail "bprobe did not hold btest lock while running"


# Narrow btest must wait while bprobe holds btest lock.
(cd "$MOD" && exec "$ROOT/scripts/btest" . TestAlpha >"$T/btest-wait.out" 2>&1) &
BT=$!
PIDS_TO_CLEAN+=("$BT")
sleep 0.5
kill -0 "$BT" 2>/dev/null || fail "btest did not wait while bprobe held btest lock"

# Terminate bprobe: both locks must drop, bystander must survive, waiting btest must finish.
kill -TERM "$BP2"
rc=0
wait "$BP2" || rc=$?
[ "$rc" -ne 0 ] || fail "killed bprobe unexpectedly exited 0"

kill -0 "$BYSTANDER" 2>/dev/null || fail "bprobe SIGTERM killed unrelated bystander process"
[ ! -d "$KAAGAZ_CHECK_LOCK" ] || fail "bprobe left $KAAGAZ_CHECK_LOCK after SIGTERM"

rc=0
wait "$BT" || rc=$?
[ "$rc" -eq 0 ] || fail "waiting btest failed after bprobe exit ($rc): $(cat "$T/btest-wait.out")"
[ ! -e "$KAAGAZ_BTEST_LOCK" ] || fail "btest lock left after btest finished"

echo "bprobe_test: ok"
