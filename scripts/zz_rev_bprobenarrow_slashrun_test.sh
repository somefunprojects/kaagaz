#!/usr/bin/env bash
# Reviewer test (mach/bprobe-refuse-narrow, BIG): a leading-slash -run pattern (e.g. /sub) makes
# ${2%%/*} expand to "" in scripts/internal/btestrule.sh's btest_count(). Go treats `go test -list ""`
# as list-disabled and EXECUTES every test in the package unfiltered and without -short.
# As a result:
#   1. scripts/bprobe . '/sub' executes the entire package (including non-short tests) BEFORE taking
#      any ticket or lock, even while KAAGAZ_CHECK_LOCK is held, then counts 0 '^Test' lines and
#      refuses with exit 2 even on a package with > BTEST_MAX (22) top-level tests.
#   2. scripts/btest . '/sub' executes all 22 tests (non-short!) inside btest_count(), counts 0,
#      bypasses the BTEST_MAX=20 cap, and runs the package a second time.
set -eu
unset CHECK_LOCKED CHECK_NOLOCK CHECK_LOCK_BAIL LOCK KAAGAZ_CHECK_LOCK KAAGAZ_BTEST_LOCK KAAGAZ_LAND_LOG KAAGAZ_LAND_RUNS LOCK_TICKET LOCK_ARRIVAL BTEST_MAX BTEST_LOCKED
ROOT=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
. "$ROOT/scripts/internal/gitenv.sh" || exit 2
T=$(mktemp -d)
PIDS=""
cleanup() {
	local p
	for p in $PIDS; do kill "$p" 2>/dev/null || :; done
	rm -rf "$T" 2>/dev/null || :
}
trap cleanup EXIT
export TMPDIR="$T/tmp" GOWORK=off
mkdir -p "$TMPDIR"
export KAAGAZ_CHECK_LOCK="$T/check.lock" KAAGAZ_BTEST_LOCK="$T/btest.lock" KAAGAZ_LAND_RUNS="$T/runs.log"

M="$T/mod"
mkdir -p "$M"
printf 'module tmp.test/slashrun\n\ngo 1.21\n' >"$M/go.mod"
{
	printf 'package slashrun\n\nimport (\n\t"os"\n\t"testing"\n)\n\n'
	printf 'func mark(s string) {\n\tif p := os.Getenv("BP_LOG"); p != "" {\n\t\tf, _ := os.OpenFile(p, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)\n\t\tf.WriteString(s + "\\n")\n\t\tf.Close()\n\t}\n}\n\n'
	for i in $(seq -w 1 21); do
		printf 'func TestM%s(t *testing.T) { mark("M%s"); t.Run("sub", func(t *testing.T) { mark("M%s/sub") }) }\n' "$i" "$i" "$i"
	done
	printf 'func TestNonShort(t *testing.T) { if !testing.Short() { mark("nonshort") } }\n'
} >"$M/a_test.go"

fails=0
bad() { echo "FAIL [$CASE]: $*"; fails=$((fails + 1)); }

# Case 1: bprobe . '/sub' while KAAGAZ_CHECK_LOCK is held on a 22-test package.
# Must not execute any test before acquiring the lock, and must not refuse a >BTEST_MAX run.
CASE=1-bprobe-slashrun
sleep 300 &
holder=$!
PIDS="$PIDS $holder"
mkdir "$KAAGAZ_CHECK_LOCK"
echo "$holder" >"$KAAGAZ_CHECK_LOCK/pid"

: >"$T/log1"
(cd "$M" && BP_LOG="$T/log1" exec "$ROOT/scripts/bprobe" . '/sub') >"$T/bp.out" 2>&1 &
bp=$!
PIDS="$PIDS $bp"

# Wait up to 3s: either bprobe queues and stays waiting (expected), or it wrongly runs/refuses early.
for _ in $(seq 1 30); do
	if ! kill -0 "$bp" 2>/dev/null; then break; fi
	if [ -s "$T/log1" ]; then break; fi
	sleep 0.1
done

if [ -s "$T/log1" ]; then
	bad "bprobe . '/sub' executed tests while KAAGAZ_CHECK_LOCK was held ($(wc -l <"$T/log1" | tr -d ' ') log lines; nonshort=$(grep -c nonshort "$T/log1" || true))"
fi

if ! kill -0 "$bp" 2>/dev/null; then
	rc=0; wait "$bp" || rc=$?
	bad "bprobe . '/sub' exited $rc while check lock was held instead of waiting (22 top-level tests > BTEST_MAX=20): $(cat "$T/bp.out")"
else
	# Release lock and confirm bprobe completes cleanly under the lock.
	rm -rf "$KAAGAZ_CHECK_LOCK"
	kill "$holder" 2>/dev/null || :
	wait "$holder" 2>/dev/null || :
	rc=0; wait "$bp" || rc=$?
	[ "$rc" -eq 0 ] || bad "bprobe . '/sub' failed after lock release (exit $rc): $(cat "$T/bp.out")"
fi
rm -rf "$KAAGAZ_CHECK_LOCK"

# Case 2: btest . '/sub' on the 22-test package must refuse (exit 2) without executing any test.
CASE=2-btest-slashrun
: >"$T/log2"
rc=0
(cd "$M" && BP_LOG="$T/log2" "$ROOT/scripts/btest" . '/sub') >"$T/bt.out" 2>&1 || rc=$?
if [ -s "$T/log2" ]; then
	bad "btest . '/sub' executed tests on a 22-test package ($(wc -l <"$T/log2" | tr -d ' ') log lines; nonshort=$(grep -c nonshort "$T/log2" || true))"
fi
if [ "$rc" -ne 2 ] || ! grep -q 'scripts/bprobe' "$T/bt.out"; then
	bad "btest . '/sub' on 22 tests: exit $rc, want 2 pointing to scripts/bprobe: $(cat "$T/bt.out")"
fi

[ "$fails" -eq 0 ] || exit 1
echo PASS
