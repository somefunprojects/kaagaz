#!/usr/bin/env bash
# Reviewer test (mach/probe-yield, Attack 1 - BIG): a killed scripts/prequeue whose process
# is still a zombie (Z state, not yet reaped by its parent) keeps the same ps -o lstart= on macOS.
# lock_priority_waiter checks only `ps -o lstart= -p $p = line1` without checking `stat` for Z
# (unlike lock_ticket_live), so a zombie prequeue marker is never removed and refuses long probes.
set -u
unset CHECK_LOCKED CHECK_NOLOCK LOCK KAAGAZ_CHECK_LOCK KAAGAZ_BTEST_LOCK KAAGAZ_LAND_LOG KAAGAZ_LAND_RUNS LOCK_TICKET LOCK_ARRIVAL LOCK_PROMOTE GOFLAGS
ROOT=$(cd "$(dirname "$0")/.." && pwd)
. "$ROOT/scripts/internal/gitenv.sh" || exit 2
T=$(mktemp -d)
PIDS=()
cleanup() { local p; for p in ${PIDS[@]+"${PIDS[@]}"}; do kill -KILL "$p" 2>/dev/null || :; wait "$p" 2>/dev/null || :; done; rm -rf "$T" 2>/dev/null || :; }
trap cleanup EXIT

export TMPDIR="$T/tmp" GOWORK=off
mkdir -p "$TMPDIR"
export KAAGAZ_CHECK_LOCK="$TMPDIR/kaagaz-check.lock" KAAGAZ_BTEST_LOCK="$TMPDIR/kaagaz-btest.lock"
P="$KAAGAZ_CHECK_LOCK.preq"
MOD="$T/mod"
mkdir -p "$MOD" "$P"
printf 'module tmp.test/zombiemod\n\ngo 1.21\n' >"$MOD/go.mod"
cat >"$MOD/a_test.go" <<'EOF'
package zombiemod

import (
	"fmt"
	"testing"
)

func TestAlpha(t *testing.T) { fmt.Println("ran-alpha") }
EOF
git -C "$MOD" init -q

# Parent process spawns a child that exits at once and stays unreaped (zombie) for up to 30s.
python3 - "$T/zpid" <<'PY' &
import os, sys, time
pidfile = sys.argv[1]
p = os.fork()
if p == 0:
    os._exit(0)
with open(pidfile, "w") as f:
    f.write(str(p))
time.sleep(30)
PY
PARENT=$!
PIDS+=("$PARENT")

for _ in $(seq 1 50); do [ -s "$T/zpid" ] && break; sleep 0.1; done
ZPID=$(cat "$T/zpid" 2>/dev/null || true)
[ -n "$ZPID" ] || { echo "SETUP FAIL: no zombie pid"; exit 2; }
for _ in $(seq 1 50); do ps -o stat= -p "$ZPID" 2>/dev/null | grep -q Z && break; sleep 0.1; done
ps -o stat= -p "$ZPID" 2>/dev/null | grep -q Z || { echo "SETUP FAIL: pid $ZPID is not a zombie: $(ps -o stat= -p "$ZPID" 2>/dev/null)"; exit 2; }

{ LC_ALL=C TZ=UTC ps -o lstart= -p "$ZPID"; echo "dead/zombie-branch"; } >"$P/$ZPID"

rc=0
(cd "$MOD" && exec "$ROOT/scripts/bprobe" --long . TestAlpha -v -count=2 >"$T/out" 2>&1) || rc=$?
if [ "$rc" -ne 0 ] || ! grep -q ran-alpha "$T/out"; then
	echo "FAIL [zombie-prequeue]: zombie pid $ZPID refused class-2 bprobe (exit $rc): $(cat "$T/out")"
	exit 1
fi
if [ -e "$P/$ZPID" ]; then
	echo "FAIL [zombie-prequeue]: zombie marker $P/$ZPID was not removed"
	exit 1
fi

echo "zz_rev_bpyield_zombie_preq_test: ok"
