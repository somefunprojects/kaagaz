#!/usr/bin/env bash
# Reviewer test (mach/bprobe-refuse-narrow, SMALL): scripts/btest omits `CDPATH=` when resolving
# its own directory to source scripts/internal/btestrule.sh (line 5) and lock.sh (line 23), whereas
# scripts/bprobe clears CDPATH=. With CDPATH=. and relative invocation, bprobe refuses a narrow run
# pointing to scripts/btest, while scripts/btest fails with "No such file or directory" (false
# refusal pair leaving the user with neither tool).
set -eu
unset CHECK_LOCKED CHECK_NOLOCK CHECK_LOCK_BAIL LOCK KAAGAZ_CHECK_LOCK KAAGAZ_BTEST_LOCK KAAGAZ_LAND_LOG KAAGAZ_LAND_RUNS LOCK_TICKET LOCK_ARRIVAL BTEST_MAX BTEST_LOCKED
ROOT=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
. "$ROOT/scripts/internal/gitenv.sh" || exit 2
T=$(mktemp -d)
cleanup() { rm -rf "$T" 2>/dev/null || :; }
trap cleanup EXIT
export TMPDIR="$T/tmp" GOWORK=off
mkdir -p "$TMPDIR"
export KAAGAZ_CHECK_LOCK="$T/check.lock" KAAGAZ_BTEST_LOCK="$T/btest.lock" KAAGAZ_LAND_RUNS="$T/runs.log"

R="$T/repo"
mkdir -p "$R/scripts/internal"
cp "$ROOT/scripts/bprobe" "$ROOT/scripts/btest" "$R/scripts/"
cp "$ROOT/scripts/internal/btestrule.sh" "$ROOT/scripts/internal/gitenv.sh" "$ROOT/scripts/internal/lock.sh" "$R/scripts/internal/"
printf 'module tmp.test/cdpath\n\ngo 1.21\n' >"$R/go.mod"
cat >"$R/a_test.go" <<'EOF'
package cdpath

import (
	"os"
	"testing"
)

func TestAlpha(t *testing.T) {
	if p := os.Getenv("BP_LOG"); p != "" {
		_ = os.WriteFile(p, []byte("ran\n"), 0o644)
	}
}
EOF

bp_rc=0
(cd "$R" && CDPATH=. scripts/bprobe . TestAlpha) >"$T/bp.out" 2>&1 || bp_rc=$?
[ "$bp_rc" -eq 2 ] && grep -q 'use scripts/btest' "$T/bp.out" || {
	echo "SETUP FAIL: expected bprobe to refuse under CDPATH=., got exit $bp_rc: $(cat "$T/bp.out")"
	exit 1
}

: >"$T/log"
bt_rc=0
(cd "$R" && CDPATH=. BP_LOG="$T/log" scripts/btest . TestAlpha) >"$T/bt.out" 2>&1 || bt_rc=$?
if [ "$bt_rc" -ne 0 ] || ! grep -q '^ran$' "$T/log"; then
	echo "FAIL: bprobe refused pointing to scripts/btest, but scripts/btest failed under CDPATH=. (exit $bt_rc): $(cat "$T/bt.out")"
	exit 1
fi
echo PASS
