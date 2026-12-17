#!/usr/bin/env bash
# Reviewer test (mach/probe-yield, Attack 2 - BIG): an empty (or blank-line-1) marker in
# $LOCK.preq/<dead_pid> matches `"" = ""` in lock_priority_waiter because `ps -o lstart= -p $p`
# returns empty for a dead pid and `sed -n 1p $f` also returns empty. The stale marker is never
# removed and permanently refuses every class-2 bprobe with exit 75.
set -u
unset CHECK_LOCKED CHECK_NOLOCK LOCK KAAGAZ_CHECK_LOCK KAAGAZ_BTEST_LOCK KAAGAZ_LAND_LOG KAAGAZ_LAND_RUNS LOCK_TICKET LOCK_ARRIVAL LOCK_PROMOTE GOFLAGS
ROOT=$(cd "$(dirname "$0")/.." && pwd)
. "$ROOT/scripts/internal/gitenv.sh" || exit 2
T=$(mktemp -d)
cleanup() { rm -rf "$T" 2>/dev/null || :; }
trap cleanup EXIT

export TMPDIR="$T/tmp" GOWORK=off
mkdir -p "$TMPDIR"
export KAAGAZ_CHECK_LOCK="$TMPDIR/kaagaz-check.lock" KAAGAZ_BTEST_LOCK="$TMPDIR/kaagaz-btest.lock"
P="$KAAGAZ_CHECK_LOCK.preq"
MOD="$T/mod"
mkdir -p "$MOD" "$P"
printf 'module tmp.test/emptymod\n\ngo 1.21\n' >"$MOD/go.mod"
cat >"$MOD/a_test.go" <<'EOF'
package emptymod

import (
	"fmt"
	"testing"
)

func TestAlpha(t *testing.T) { fmt.Println("ran-alpha") }
EOF
git -C "$MOD" init -q

# Obtain a guaranteed dead, reaped PID.
true &
DEAD_PID=$!
wait "$DEAD_PID" 2>/dev/null || :
! kill -0 "$DEAD_PID" 2>/dev/null || { echo "SETUP FAIL: $DEAD_PID still alive"; exit 2; }

: >"$P/$DEAD_PID"

rc=0
(cd "$MOD" && exec "$ROOT/scripts/bprobe" --long . TestAlpha -v -count=2 >"$T/out" 2>&1) || rc=$?
if [ "$rc" -ne 0 ] || ! grep -q ran-alpha "$T/out"; then
	echo "FAIL [empty-prequeue]: empty marker for dead pid $DEAD_PID refused class-2 bprobe (exit $rc): $(cat "$T/out")"
	exit 1
fi
if [ -e "$P/$DEAD_PID" ]; then
	echo "FAIL [empty-prequeue]: empty marker $P/$DEAD_PID was not removed"
	exit 1
fi

echo "zz_rev_bpyield_empty_preq_test: ok"
