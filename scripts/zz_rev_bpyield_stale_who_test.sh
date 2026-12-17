#!/usr/bin/env bash
# Reviewer test (mach/probe-yield, Attack 6 - SMALL): scripts/land keeps .who files of SIGKILLed
# runs for 7 days and verifies $2 (lstart) and $4 (command) before trusting one.
# lock_priority_waiter matches only `$1 == p` and exits on the first .who file in glob order, so a
# stale .who from a dead land whose PID was reused makes bprobe name the wrong branch.
set -u
unset CHECK_LOCKED CHECK_NOLOCK LOCK KAAGAZ_CHECK_LOCK KAAGAZ_BTEST_LOCK KAAGAZ_LAND_LOG KAAGAZ_LAND_RUNS LOCK_TICKET LOCK_ARRIVAL LOCK_PROMOTE GOFLAGS
ROOT=$(cd "$(dirname "$0")/.." && pwd)
. "$ROOT/scripts/internal/gitenv.sh" || exit 2
T=$(mktemp -d)
PIDS=()
cleanup() { local p; for p in ${PIDS[@]+"${PIDS[@]}"}; do kill -TERM "$p" 2>/dev/null || :; wait "$p" 2>/dev/null || :; done; rm -rf "$T" 2>/dev/null || :; }
trap cleanup EXIT

export TMPDIR="$T/tmp" GOWORK=off
mkdir -p "$TMPDIR"
export KAAGAZ_CHECK_LOCK="$TMPDIR/kaagaz-check.lock" KAAGAZ_BTEST_LOCK="$TMPDIR/kaagaz-btest.lock"
Q="$KAAGAZ_CHECK_LOCK.q"
MOD="$T/mod"
mkdir -p "$MOD" "$T/fake/scripts"
printf 'module tmp.test/stalewhomod\n\ngo 1.21\n' >"$MOD/go.mod"
cat >"$MOD/a_test.go" <<'EOF'
package stalewhomod

import (
	"fmt"
	"testing"
)

func TestAlpha(t *testing.T) { fmt.Println("ran-alpha") }
EOF
git -C "$MOD" init -q && mkdir -p "$MOD/.git/kaagaz-land-out"

printf '#!/usr/bin/env bash\ntrap '"'"'kill $! 2>/dev/null; exit 0'"'"' TERM\nsleep 60 &\nwait\n' >"$T/fake/scripts/land"
chmod +x "$T/fake/scripts/land"

"$T/fake/scripts/land" &
LP=$!
PIDS+=("$LP")
sleep 0.3
LIVE_START=$(LC_ALL=C TZ=UTC ps -o lstart= -p "$LP")
LIVE_CMD=$(LC_ALL=C ps -o command= -p "$LP")
mkdir -p "$Q"
printf '%s\n' "$LIVE_START" >"$Q/2$(date +%s)000000000.$LP"

# Stale .who from an earlier SIGKILLed land that had the same PID (sorts before z_new.*.who).
printf '%s\t%s\t%s\t%s\n' "$LP" "Thu Jan  1 00:00:00 2026" "a/stale-branch" "$LIVE_CMD" >"$MOD/.git/kaagaz-land-out/a_old.$LP.111.who"
# Live .who for the actual waiting land.
printf '%s\t%s\t%s\t%s\n' "$LP" "$LIVE_START" "z/live-branch" "$LIVE_CMD" >"$MOD/.git/kaagaz-land-out/z_new.$LP.222.who"

rc=0
(cd "$MOD" && exec "$ROOT/scripts/bprobe" --long . TestAlpha -v -count=2 >"$T/out" 2>&1) || rc=$?
if [ "$rc" -ne 75 ]; then
	echo "FAIL [stale-who]: exit $rc, want 75: $(cat "$T/out")"
	exit 1
fi
if grep -q 'a/stale-branch' "$T/out" || ! grep -q 'refused: a land of z/live-branch waits' "$T/out"; then
	echo "FAIL [stale-who]: named wrong waiting branch: $(cat "$T/out")"
	exit 1
fi

echo "zz_rev_bpyield_stale_who_test: ok"
