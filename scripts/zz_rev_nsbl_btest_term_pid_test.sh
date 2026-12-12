#!/usr/bin/env bash
# Reviewer test (BIG, mach/notes-split-btest-log, Piece 2): scripts/btest signal handling.
# Case 1's assertion rewritten by lead ruling (round 2: btest execs go test again and logs "run"
# just before, no outcome): a TERM to btest's PID releases the btest lock and leaves the one
# "run" line, never "pass" or "fail", also after go test ends. go test runs on after that TERM
# (lockf does not pass it on), as on editor: a known limit, not asserted here.
# Neon's original description:
# 1. Killing btest's PID with TERM (what a caller records) kills lockf immediately (exit 143,
#    dropping the btest lock), leaves inner bash + go test orphaned, writes no fail line on exit,
#    and then writes "<pkg> pass" when the orphaned go test finishes.
# 2. Removing `exec go test` and running `go test` in the foreground under bash traps causes
#    TERM sent to the inner btest PID (which was `go test` before 80021b417) to be deferred until
#    go test exits on its own; go test is never killed and holds the btest lock for its full run.
set -eu
unset CHECK_LOCKED CHECK_NOLOCK LOCK KAAGAZ_CHECK_LOCK KAAGAZ_BTEST_LOCK KAAGAZ_LAND_LOG KAAGAZ_LAND_RUNS BTEST_LOCKED BTEST_T0 BTEST_MAX
ROOT=$(cd "$(dirname "$0")/.." && pwd)
. "$ROOT/scripts/internal/gitenv.sh" || exit 2
T=$(mktemp -d)
pgids=""
cleanup() {
	local g
	for g in $pgids; do kill -KILL -- "-$g" 2>/dev/null || :; done
	rm -rf "$T" 2>/dev/null || :
}
trap cleanup EXIT
export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_SYSTEM=/dev/null GIT_AUTHOR_NAME=t GIT_AUTHOR_EMAIL=t@x GIT_COMMITTER_NAME=t GIT_COMMITTER_EMAIL=t@x
export TMPDIR="$T/tmp" GOWORK=off BTEST_FULL_POLL=1
mkdir -p "$TMPDIR"
export KAAGAZ_CHECK_LOCK="$TMPDIR/kaagaz-check.lock" KAAGAZ_BTEST_LOCK="$TMPDIR/kaagaz-btest.lock" KAAGAZ_LAND_RUNS="$T/runs.log"
case " ${GOFLAGS:-} " in *" -trimpath "*) ;; *) export GOFLAGS="${GOFLAGS:+$GOFLAGS }-trimpath" ;; esac
[ -n "${GOROOT:-}" ] || export GOROOT="$(go env GOROOT)"

MOD="$T/mod"
mkdir -p "$MOD"
printf 'module tmp.test/btestsig\n\ngo 1.21\n' >"$MOD/go.mod"
cat >"$MOD/a_test.go" <<'GOTEST'
package btestsig

import (
	"os"
	"testing"
	"time"
)

func TestThree(t *testing.T) {
	_ = os.WriteFile(os.Getenv("BTEST_STARTED"), []byte("1\n"), 0o644)
	time.Sleep(3 * time.Second)
}

func TestSlow(t *testing.T) {
	_ = os.WriteFile(os.Getenv("BTEST_STARTED"), []byte("1\n"), 0o644)
	time.Sleep(15 * time.Second)
}
GOTEST
git init -q -b b1 "$MOD" && git -C "$MOD" add -A && git -C "$MOD" commit -q -m base

fails=0
bad() { echo "FAIL [$CASE]: $*" >&2; fails=$((fails + 1)); }

# Case 1: kill -TERM $pid (the caller's PID for scripts/btest) releases the lock; the log keeps its
# one "run" line, and no "pass" is written when the orphaned go test ends.
CASE=1-term-outer-pid
: >"$KAAGAZ_LAND_RUNS"
rm -f "$T/s1"
set -m
(cd "$MOD" && BTEST_STARTED="$T/s1" exec "$ROOT/scripts/btest" . TestThree) >"$T/1.out" 2>&1 &
p1=$!
set +m
pgids="$pgids $p1"
for _ in $(seq 200); do [ -e "$T/s1" ] && break; sleep 0.1; done
[ -e "$T/s1" ] || { bad "TestThree did not start: $(cat "$T/1.out")"; exit 1; }
kill -TERM "$p1" 2>/dev/null || :
wait "$p1" 2>/dev/null || :
lockf -t 2 "$KAAGAZ_BTEST_LOCK" true || bad "btest lock still held 2 s after TERM to btest PID"
sleep 4
line=$(tail -1 "$KAAGAZ_LAND_RUNS" 2>/dev/null || true)
[ "$(wc -l <"$KAAGAZ_LAND_RUNS" | tr -d ' ')" = 1 ] && [ "$(printf '%s\n' "$line" | cut -f5)" = ". run" ] ||
	bad "want one '. run' line after TERM to btest PID, got: $(cat "$KAAGAZ_LAND_RUNS")"

# Case 2: kill -TERM $inner (the child inside lockf, which was go test before 80021b417) must kill
# go test promptly rather than hanging until TestSlow finishes on its own (15 s).
CASE=2-term-inner-pid
: >"$KAAGAZ_LAND_RUNS"
rm -f "$T/s2"
set -m
(cd "$MOD" && BTEST_STARTED="$T/s2" exec "$ROOT/scripts/btest" . TestSlow) >"$T/2.out" 2>&1 &
p2=$!
set +m
pgids="$pgids $p2"
for _ in $(seq 200); do [ -e "$T/s2" ] && break; sleep 0.1; done
[ -e "$T/s2" ] || { bad "TestSlow did not start: $(cat "$T/2.out")"; exit 1; }
inner=$(pgrep -P "$p2" | head -1 || true)
[ -n "$inner" ] || { bad "could not find inner child of lockf ($p2)"; exit 1; }
kill -TERM "$inner" 2>/dev/null || :
stopped=0
for _ in $(seq 30); do
	if ! kill -0 "$p2" 2>/dev/null; then stopped=1; break; fi
	sleep 0.1
done
if [ "$stopped" = 0 ]; then
	bad "btest hung >3s after TERM to inner PID $inner (foreground go test deferred bash trap): $(ps -o pid=,ppid=,comm= -g "$p2" 2>/dev/null | tr '\n' ';')"
	kill -KILL -- "-$p2" 2>/dev/null || :
fi
wait "$p2" 2>/dev/null || :

[ "$fails" -eq 0 ] || exit 1
echo "zz_rev_nsbl_btest_term_pid_test: PASS"
