#!/usr/bin/env bash
# scripts/bprobe: a class-2 (long or whole-package) probe never goes ahead of a land or a prequeue
# (front, 2026-12-16): it refuses, exit 75, naming the branch that waits, before its ticket and before
# each take of the check lock. A class-1 probe keeps its place. A prequeue marker whose pid is gone or
# reused is removed and refuses nothing. Temp locks only; never the machine's.
set -u
unset CHECK_LOCKED CHECK_NOLOCK LOCK KAAGAZ_CHECK_LOCK KAAGAZ_BTEST_LOCK GOFLAGS LOCK_ARRIVAL
ROOT=$(cd "$(dirname "$0")/.." && pwd)
. "$ROOT/scripts/internal/gitenv.sh" || exit 2
T=$(mktemp -d)
PIDS=()
cleanup() { local p; for p in ${PIDS[@]+"${PIDS[@]}"}; do kill "$p" 2>/dev/null; done; rm -rf "$T" 2>/dev/null || :; }
trap cleanup EXIT
fails=0
bad() { echo "FAIL [$case]: $*"; fails=$((fails + 1)); }
export TMPDIR="$T/tmp" GOWORK=off
mkdir -p "$TMPDIR"
export KAAGAZ_CHECK_LOCK="$TMPDIR/kaagaz-check.lock" KAAGAZ_BTEST_LOCK="$TMPDIR/kaagaz-btest.lock"
Q=$KAAGAZ_CHECK_LOCK.q P=$KAAGAZ_CHECK_LOCK.preq
MOD="$T/mod"
mkdir -p "$MOD" "$T/fake/scripts"
printf 'module tmp.test/yieldmod\n\ngo 1.21\n' >"$MOD/go.mod"
cat >"$MOD/a_test.go" <<'EOF'
package yieldmod

import (
	"fmt"
	"testing"
)

func TestAlpha(t *testing.T) { fmt.Println("ran-alpha") }
EOF
git -C "$MOD" init -q && mkdir -p "$MOD/.git/kaagaz-land-out"
# A fake land: a live process whose command is .../scripts/land.
printf '#!/usr/bin/env bash\ntrap '"'"'kill $! 2>/dev/null; exit 0'"'"' TERM\nsleep 60 &\nwait\n' >"$T/fake/scripts/land"
chmod +x "$T/fake/scripts/land"
lstart() { LC_ALL=C TZ=UTC ps -o lstart= -p "$1"; }
start_land() { # start_land BRANCH: a fake land with a ticket in the queue and a .who record; sets LP
	"$T/fake/scripts/land" &
	LP=$!; PIDS+=("$LP"); sleep 0.3
	mkdir -p "$Q"; lstart "$LP" >"$Q/2$(date +%s)000000000.$LP"
	printf '%s\t%s\t%s\t%s\n' "$LP" "$(lstart "$LP")" "$1" "bash $T/fake/scripts/land" >"$MOD/.git/kaagaz-land-out/b.$LP.x.who"
}
stop_land() { kill "$LP" 2>/dev/null; wait "$LP" 2>/dev/null; rm -f "$Q"/*."$LP" "$MOD/.git/kaagaz-land-out/b.$LP.x.who"; }
probe() { (cd "$MOD" && exec "$ROOT/scripts/bprobe" "$@" >"$T/out" 2>&1); }
clean() { # nothing of the probe left behind
	[ ! -d "$KAAGAZ_CHECK_LOCK" ] || bad "the check lock was left behind"
	[ -z "$(ls "$Q" 2>/dev/null | grep -v "\.${LP:-x}$")" ] || bad "a ticket was left: $(ls "$Q")"
}

case=land-waits
start_land mach/some-branch
probe --long . TestAlpha -v -count=2; rc=$?
[ $rc = 75 ] || bad "exit $rc, want 75: $(cat "$T/out")"
grep -q 'refused: a land of mach/some-branch waits' "$T/out" || bad "the refusal does not name the waiting branch: $(cat "$T/out")"
grep -q ran-alpha "$T/out" && bad "the long probe ran its test"
clean

case=class1-keeps-place
probe . '^(TestAlpha)$' -v -count=2; rc=$?
[ $rc = 0 ] && grep -q ran-alpha "$T/out" || bad "a class-1 probe did not run beside a waiting land (exit $rc): $(cat "$T/out")"
clean
stop_land

case=prequeue-live
sleep 60 & S=$!; PIDS+=("$S")
mkdir -p "$P"; { lstart "$S"; echo t3/pq-branch; } >"$P/$S"
probe --long . TestAlpha -v -count=2; rc=$?
[ $rc = 75 ] && grep -q 'refused: a prequeue of t3/pq-branch runs' "$T/out" || bad "exit $rc, want 75 naming the prequeue: $(cat "$T/out")"
[ -f "$P/$S" ] || bad "a live prequeue's marker was removed"
kill "$S"; wait "$S" 2>/dev/null; clean

case=prequeue-dead
[ -f "$P/$S" ] || { mkdir -p "$P"; echo stale >"$P/$S"; }
probe --long . TestAlpha -v -count=2; rc=$?
[ $rc = 0 ] && grep -q ran-alpha "$T/out" || bad "a dead prequeue's marker refused (exit $rc): $(cat "$T/out")"
[ ! -e "$P/$S" ] || bad "a dead prequeue's marker was not removed"
clean

case=prequeue-pid-reused
sleep 60 & S=$!; PIDS+=("$S")
{ echo "Thu Jan  1 00:00:00 2026"; echo old/branch; } >"$P/$S"
probe --long . TestAlpha -v -count=2; rc=$?
[ $rc = 0 ] && grep -q ran-alpha "$T/out" || bad "a reused pid's marker refused (exit $rc): $(cat "$T/out")"
[ ! -e "$P/$S" ] || bad "a reused pid's marker was not removed"
kill "$S"; wait "$S" 2>/dev/null; clean

case=land-arrives-while-queued
sleep 60 & H=$!; PIDS+=("$H")
mkdir -p "$KAAGAZ_CHECK_LOCK"; echo "$H" >"$KAAGAZ_CHECK_LOCK/pid"
(cd "$MOD" && exec "$ROOT/scripts/bprobe" --long . TestAlpha -v -count=2 >"$T/out" 2>&1) & B=$!; PIDS+=("$B")
sleep 1.5
kill -0 "$B" 2>/dev/null || bad "the probe did not wait for the held lock: $(cat "$T/out")"
start_land later/branch
rm -rf "$KAAGAZ_CHECK_LOCK"; kill "$H"; wait "$H" 2>/dev/null
i=0; while kill -0 "$B" 2>/dev/null && [ $i -lt 100 ]; do sleep 0.1; i=$((i + 1)); done
wait "$B"; rc=$?
[ $rc = 75 ] && grep -q 'refused: a land of later/branch waits' "$T/out" || bad "exit $rc, want 75 naming the land that came while it waited: $(cat "$T/out")"
grep -q ran-alpha "$T/out" && bad "the probe ran after a land came"
clean
stop_land

[ $fails = 0 ] && echo "bprobe_yield_test: ok" || exit 1
