#!/usr/bin/env bash
# Self-test: scripts/bprobe refuses, before any ticket or lock, a run scripts/btest would take (one
# package, a narrow -run matching at most BTEST_MAX top-level tests, no flags but -short and
# -count=1); every other run goes through as before (front, 2026-12-09). Both share
# scripts/internal/btestrule.sh. Throwaway Go module; a check lock and btest lock of its own.
#   1 a flag (-count=5) runs        2 -race runs                  3 ./... runs
#   4 a broad -run (.) runs         5 one match is refused        6 -short -count=1 is refused
#   7 more than 20 matches run      8 a package that won't build is not refused
#   9 a refusal leaves no ticket and takes no lock, even while the check lock is held
#  10 btest takes -short -count=1 itself (no ping-pong between the two)
set -u
unset CHECK_LOCKED CHECK_NOLOCK CHECK_LOCK_BAIL LOCK KAAGAZ_CHECK_LOCK KAAGAZ_BTEST_LOCK KAAGAZ_LAND_LOG KAAGAZ_LAND_RUNS LOCK_TICKET LOCK_ARRIVAL BTEST_MAX BTEST_LOCKED
ROOT=$(cd "$(dirname "$0")/.." && pwd)
. "$ROOT/scripts/internal/gitenv.sh" || exit 2
T=$(mktemp -d)
holder=""
cleanup() { [ -z "$holder" ] || kill "$holder" 2>/dev/null; rm -rf "$T" 2>/dev/null || :; }
trap cleanup EXIT
export TMPDIR="$T/tmp" GOWORK=off; mkdir -p "$TMPDIR"
export KAAGAZ_CHECK_LOCK="$T/check.lock" KAAGAZ_BTEST_LOCK="$T/btest.lock" KAAGAZ_LAND_RUNS="$T/runs.log"
Q="$KAAGAZ_CHECK_LOCK.q"
MSG='bprobe: one package, a narrow -run, no flags: use scripts/btest'
fails=0
bad() { echo "FAIL [$CASE]: $*"; fails=$((fails + 1)); }

M="$T/mod"
mkdir -p "$M/bad"
printf 'module tmp.test/bprefuse\n\ngo 1.21\n' >"$M/go.mod"
{
	printf 'package bprefuse\n\nimport (\n\t"os"\n\t"testing"\n)\n\n'
	printf 'func mark(s string) {\n\tif p := os.Getenv("BP_LOG"); p != "" {\n\t\tf, _ := os.OpenFile(p, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)\n\t\tf.WriteString(s + "\\n")\n\t\tf.Close()\n\t}\n}\n\n'
	printf 'func TestAlpha(t *testing.T) { mark("alpha") }\n'
	for i in $(seq -w 1 21); do printf 'func TestM%s(t *testing.T) { mark("m") }\n' "$i"; done
} >"$M/a_test.go"
printf 'package bad\n\nimport "testing"\n\nfunc TestAlpha(t *testing.T) { undefined() }\n' >"$M/bad/b_test.go"

# probe WANT ARGS...: run bprobe in the module; WANT is "refuse" or "run".
probe() {
	local want=$1 rc=0
	shift
	: >"$T/log"
	(cd "$M" && BP_LOG="$T/log" "$ROOT/scripts/bprobe" "$@") >"$T/out" 2>&1 || rc=$?
	if [ "$want" = refuse ]; then
		[ "$rc" = 2 ] && [ "$(cat "$T/out")" = "$MSG" ] || bad "bprobe $*: exit $rc, want 2 and the btest message: $(cat "$T/out")"
		[ ! -s "$T/log" ] || bad "bprobe $* ran a test after refusing"
	else
		grep -qF "$MSG" "$T/out" && bad "bprobe $* was refused: $(cat "$T/out")"
	fi
	return "$rc"
}

CASE=1-count5; probe run ./ TestAlpha -count=5 || bad "exit $?: $(cat "$T/out")"
[ "$(grep -c alpha "$T/log")" = 5 ] || bad "want 5 runs: $(cat "$T/log")"
CASE=2-race; probe run . TestAlpha -race || bad "exit $?: $(cat "$T/out")"
grep -q alpha "$T/log" || bad "TestAlpha did not run"
CASE=3-dots; probe run ./... TestAlpha; grep -q alpha "$T/log" || bad "TestAlpha did not run: $(cat "$T/out")"
CASE=4-broad; probe run . . || bad "exit $?: $(cat "$T/out")"
[ "$(grep -c m "$T/log")" = 21 ] || bad "want 21 TestM runs: $(cat "$T/log")"
CASE=5-one; probe refuse . TestAlpha
probe refuse . 'TestAlpha/sub'
probe refuse . TestNone # btest takes a run that matches nothing too
CASE=6-noflags; probe refuse . TestAlpha -short -count=1
probe refuse . TestAlpha -count 1
probe refuse . TestAlpha -short
probe run . TestAlpha -count 2 || bad "exit $?: $(cat "$T/out")"
probe run . TestAlpha -count || : # -count with no value is a flag btest never took
CASE=7-many; probe run . TestM || bad "exit $?: $(cat "$T/out")"
[ "$(grep -c m "$T/log")" = 21 ] || bad "want 21 TestM runs: $(cat "$T/log")"
probe refuse . 'TestM([01]|20)' # 20 exactly: btest takes it
BTEST_MAX=1 probe run . 'TestM0[12]' || bad "BTEST_MAX=1, 2 matches: exit $?: $(cat "$T/out")"
CASE=8-nobuild; rc=0; probe run ./bad TestAlpha || rc=$?
[ "$rc" = 1 ] && grep -q undefined "$T/out" || bad "want go test's build failure (exit 1), got exit $rc: $(cat "$T/out")"

CASE=9-noticket
sleep 300 & holder=$!
mkdir "$KAAGAZ_CHECK_LOCK"; echo "$holder" >"$KAAGAZ_CHECK_LOCK/pid"
s=$(date +%s) lines=$(wc -l <"$KAAGAZ_LAND_RUNS")
probe refuse . TestAlpha
[ $(($(date +%s) - s)) -lt 30 ] || bad "a refusal waited on the held check lock"
[ -z "$(ls "$Q" 2>/dev/null)" ] || bad "tickets left: $(ls "$Q")"
[ "$(cat "$KAAGAZ_CHECK_LOCK/pid")" = "$holder" ] || bad "the held check lock changed"
[ ! -e "$KAAGAZ_BTEST_LOCK" ] || bad "btest lock taken"
[ "$(wc -l <"$KAAGAZ_LAND_RUNS")" = "$lines" ] || bad "a run-log line for a refusal: $(tail -1 "$KAAGAZ_LAND_RUNS")"
rm -rf "$KAAGAZ_CHECK_LOCK"; kill "$holder" 2>/dev/null; wait "$holder" 2>/dev/null; holder=""

CASE=10-btest
: >"$T/log"
(cd "$M" && BP_LOG="$T/log" "$ROOT/scripts/btest" . TestAlpha -short -count=1) >"$T/out" 2>&1 || bad "btest -short -count=1: $(cat "$T/out")"
grep -q alpha "$T/log" || bad "btest -short -count=1 did not run TestAlpha"
rc=0; (cd "$M" && "$ROOT/scripts/btest" . TestAlpha -count=2) >"$T/out" 2>&1 || rc=$?
[ "$rc" = 2 ] && grep -q scripts/bprobe "$T/out" || bad "btest -count=2: exit $rc, want 2 and the bprobe hint: $(cat "$T/out")"
rc=0; (cd "$M" && "$ROOT/scripts/btest" . TestM) >"$T/out" 2>&1 || rc=$?
[ "$rc" = 2 ] && grep -q 'matches 21 tests' "$T/out" || bad "btest TestM: exit $rc, want the cap refusal: $(cat "$T/out")"
[ -z "$(ls "$Q" 2>/dev/null)" ] || bad "tickets left: $(ls "$Q")"

[ "$fails" = 0 ] || exit 1
echo "bprobe_refuse_test: ok"
