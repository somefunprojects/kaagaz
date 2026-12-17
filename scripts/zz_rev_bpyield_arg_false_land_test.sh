#!/usr/bin/env bash
# Reviewer test (mach/probe-yield, Attack 3 - SMALL): lock_priority_waiter identifies a waiting
# land with `ps -o command= -p $p | grep -Eq '(^|[ /])scripts/land( |$)'`. Because `ps -o command=`
# includes arguments, any non-land waiter whose arguments contain `scripts/land` (such as
# `scripts/check fast -run scripts/land` or `scripts/bprobe --long . 'scripts/land'`) is mistaken
# for a waiting land and refuses a class-2 bprobe with exit 75.
set -u
unset CHECK_LOCKED CHECK_NOLOCK LOCK KAAGAZ_CHECK_LOCK KAAGAZ_BTEST_LOCK KAAGAZ_LAND_LOG KAAGAZ_LAND_RUNS LOCK_TICKET LOCK_ARRIVAL LOCK_PROMOTE GOFLAGS
ROOT=$(cd "$(dirname "$0")/.." && pwd)
. "$ROOT/scripts/internal/gitenv.sh" || exit 2
T=$(mktemp -d)
PIDS=()
cleanup() { local p; for p in ${PIDS[@]+"${PIDS[@]}"}; do kill -TERM "$p" 2>/dev/null || :; wait "$p" 2>/dev/null || :; done; rm -rf "$T" 2>/dev/null || :; }
trap cleanup EXIT

export TMPDIR="$T/tmp" GOWORK=off
mkdir -p "$TMPDIR" "$T/fake/scripts"
export KAAGAZ_CHECK_LOCK="$TMPDIR/kaagaz-check.lock" KAAGAZ_BTEST_LOCK="$TMPDIR/kaagaz-btest.lock"
Q="$KAAGAZ_CHECK_LOCK.q"
MOD="$T/mod"
mkdir -p "$MOD"
printf 'module tmp.test/argfalse\n\ngo 1.21\n' >"$MOD/go.mod"
cat >"$MOD/a_test.go" <<'EOF'
package argfalse

import (
	"fmt"
	"testing"
)

func TestAlpha(t *testing.T) { fmt.Println("ran-alpha") }
EOF
git -C "$MOD" init -q

# Case 1: a waiting scripts/check (NOT scripts/land) with `-run scripts/land` in its args.
printf '#!/usr/bin/env bash\ntrap '"'"'kill $! 2>/dev/null; exit 0'"'"' TERM\nsleep 60 &\nwait\n' >"$T/fake/scripts/check"
chmod +x "$T/fake/scripts/check"
"$T/fake/scripts/check" fast -run scripts/land &
CP=$!
PIDS+=("$CP")
sleep 0.3
mkdir -p "$Q"
LC_ALL=C TZ=UTC ps -o lstart= -p "$CP" >"$Q/2$(date +%s)000000000.$CP"

rc=0
(cd "$MOD" && exec "$ROOT/scripts/bprobe" --long . TestAlpha -v -count=2 >"$T/c1.out" 2>&1) || rc=$?
kill "$CP" 2>/dev/null || :; wait "$CP" 2>/dev/null || :; rm -f "$Q"/*."$CP"
if [ "$rc" -ne 0 ] || ! grep -q ran-alpha "$T/c1.out"; then
	echo "FAIL [arg-false-land/check]: non-land check ticket with 'scripts/land' arg refused bprobe (exit $rc): $(cat "$T/c1.out")"
	exit 1
fi

# Case 2: bprobe --long . 'scripts/land' -count=2 on an idle lock sees its own ticket and refuses itself.
rc=0
(cd "$MOD" && exec "$ROOT/scripts/bprobe" --long . 'scripts/land' -count=2 >"$T/c2.out" 2>&1) || rc=$?
if [ "$rc" -ne 0 ]; then
	echo "FAIL [arg-false-land/self]: bprobe with 'scripts/land' arg refused itself on idle lock (exit $rc): $(cat "$T/c2.out")"
	exit 1
fi

echo "zz_rev_bpyield_arg_false_land_test: ok"
