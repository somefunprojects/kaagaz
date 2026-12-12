#!/usr/bin/env bash
# Self-test of btest's run line (Machinery lead, 2026-12-09): scripts/btest writes one line per run,
# a refusal too, through lock.sh's lock_runline, just before it execs go test (lead, round 2: no
# outcome), and is otherwise unchanged. Temp TMPDIR, check
# lock, btest lock and run log; a throwaway module in a git repository on branch b1.
#   1 same      pass, fail and four refusals: exit code and output as btest before (714ac7ce1),
#               timings masked
#   2 lines     one line per run: start, end, btest, b1, "<pkg> run|refused", waited, held 0
#   3 nopath    an absolute package is "(outside)"; no line holds a local path
#   4 landrate  landrate's output is the same with the btest lines added
#   5 private   a private KAAGAZ_BTEST_LOCK alone (no check lock, no run log set) writes no line
#               to the shared log
#   6 term      TERM to the run's process group: its one "run" line, no test process left
set -eu
unset CHECK_LOCKED CHECK_NOLOCK LOCK KAAGAZ_CHECK_LOCK KAAGAZ_BTEST_LOCK KAAGAZ_LAND_LOG KAAGAZ_LAND_RUNS BTEST_LOCKED BTEST_T0 BTEST_MAX
ROOT=$(cd "$(dirname "$0")/.." && pwd)
. "$ROOT/scripts/internal/gitenv.sh" || exit 2
. "$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)/internal/absent.sh" || exit 2 # what the public tree leaves out
T=$(mktemp -d)
bg=""
cleanup() {
	[ -z "$bg" ] || kill -KILL -- "-$bg" 2>/dev/null || :
	rm -rf "$T" 2>/dev/null || :
}
trap cleanup EXIT
bad() { echo "FAIL [$CASE]: $*" >&2; : >"$T/failed"; } # also from inside $(...)
export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_SYSTEM=/dev/null GIT_AUTHOR_NAME=t GIT_AUTHOR_EMAIL=t@x GIT_COMMITTER_NAME=t GIT_COMMITTER_EMAIL=t@x
export TMPDIR="$T/tmp" GOWORK=off BTEST_FULL_POLL=1
mkdir -p "$TMPDIR"
export KAAGAZ_CHECK_LOCK="$TMPDIR/kaagaz-check.lock" KAAGAZ_BTEST_LOCK="$TMPDIR/kaagaz-btest.lock" KAAGAZ_LAND_RUNS="$T/runs.log"
case " ${GOFLAGS:-} " in *" -trimpath "*) ;; *) export GOFLAGS="${GOFLAGS:+$GOFLAGS }-trimpath" ;; esac
[ -n "${GOROOT:-}" ] || export GOROOT="$(go env GOROOT)"

OLD="$T/old"
mkdir -p "$OLD/scripts/internal"
# A tree without the history (the public tree): case 1 still runs the new btest, for its exit
# codes and case 2's lines, but compares with nothing, saying so.
skipped=""
if absent_commit btest_runlog_test 714ac7ce1 "case 1's comparison with btest before its run line"; then
	OLD="" skipped=" 1-compare"
else
	git -C "$ROOT" show 714ac7ce1:scripts/btest >"$OLD/scripts/btest" && git -C "$ROOT" show 714ac7ce1:scripts/internal/lock.sh >"$OLD/scripts/internal/lock.sh" ||
		{ echo "FAIL: no 714ac7ce1 (btest before its run line) in this clone"; exit 1; }
	chmod +x "$OLD/scripts/btest"
fi

MOD="$T/mod"
mkdir -p "$MOD/sub"
printf 'module tmp.test/btestmod\n\ngo 1.21\n' >"$MOD/go.mod"
cat >"$MOD/a_test.go" <<'GOTEST'
package btestmod

import (
	"fmt"
	"os"
	"testing"
	"time"
)

func TestAlpha(t *testing.T) { fmt.Println("ran-alpha") }
func TestBeta(t *testing.T)  { fmt.Println("ran-beta") }
func TestFail(t *testing.T)  { fmt.Println("ran-fail"); t.Fatal("boom") }
func TestSlow(t *testing.T) {
	_ = os.WriteFile(os.Getenv("BTEST_STARTED"), []byte("started\n"), 0o644)
	time.Sleep(30 * time.Second)
}
GOTEST
printf 'package sub\n\nimport "testing"\n\nfunc TestAlpha(t *testing.T) {}\n' >"$MOD/sub/a_test.go"
git init -q -b b1 "$MOD" && git -C "$MOD" add -A && git -C "$MOD" commit -q -m base

mask() { sed -E 's/[0-9]+\.[0-9]+s/Ns/g'; }
# both WHAT ARGS...: the new and old btest's exit code and masked output, which must be equal
both() {
	local what=$1 rn=0 ro=0 on oo
	shift
	on=$(cd "$MOD" && "$ROOT/scripts/btest" "$@" 2>&1) || rn=$?
	[ -n "$OLD" ] || { echo "$rn"; return; }
	oo=$(cd "$MOD" && "$OLD/scripts/btest" "$@" 2>&1) || ro=$?
	[ "$rn" = "$ro" ] || bad "$what: exit $rn, before $ro"
	[ "$(mask <<<"$on")" = "$(mask <<<"$oo")" ] || bad "$what: output differs:
--- now
$on
--- before
$oo"
	echo "$rn"
}

CASE=1-same
[ "$(both pass ./sub TestAlpha)" = 0 ] || bad "pass: not exit 0"
[ "$(both fail . TestFail)" = 1 ] || bad "fail: not exit 1"
[ "$(both usage .)" = 2 ] || bad "usage: not exit 2"
[ "$(both ellipsis ./... TestAlpha)" = 2 ] || bad "./...: not exit 2"
[ "$(both broad . Test)" = 2 ] || bad "broad -run: not exit 2"
[ "$(BTEST_MAX=1 both cap . 'TestAlpha|TestBeta')" = 2 ] || bad "cap: not exit 2"

CASE=2-lines
want=$'./sub run\n. run\n. refused\n./... refused\n. refused\n. refused'
[ "$(cut -f5 "$KAAGAZ_LAND_RUNS")" = "$want" ] || bad "details: $(cat "$KAAGAZ_LAND_RUNS")"
awk -F'\t' 'NF != 7 || $3 != "btest" || $4 != "b1" || $6 !~ /^[0-9]+$/ || $7 !~ /^[01]$/ { bad = 1 } END { exit bad }' "$KAAGAZ_LAND_RUNS" ||
	bad "a line is not start, end, btest, b1, detail, waited, held 0 (1 at a second's edge): $(cat "$KAAGAZ_LAND_RUNS")"
# a refusal before the lock waited nothing
[ "$(sed -n 3p "$KAAGAZ_LAND_RUNS" | cut -f6)" = 0 ] || bad "usage refusal times: $(sed -n 3p "$KAAGAZ_LAND_RUNS")"

CASE=3-nopath
(cd "$MOD" && "$ROOT/scripts/btest" "$MOD/sub" TestAlpha >/dev/null 2>&1) || bad "absolute package did not pass"
[ "$(tail -1 "$KAAGAZ_LAND_RUNS" | cut -f5)" = "(outside) run" ] || bad "absolute package: $(tail -1 "$KAAGAZ_LAND_RUNS")"
(cd "$MOD" && "$ROOT/scripts/btest" ./sub/../sub TestAlpha >/dev/null 2>&1) || :
[ "$(tail -1 "$KAAGAZ_LAND_RUNS" | cut -f5)" = "(outside) run" ] || bad "./sub/../sub: $(tail -1 "$KAAGAZ_LAND_RUNS")"
! grep -qF -e "$T" -e "$HOME" -e /private/ -e /tmp/ "$KAAGAZ_LAND_RUNS" || bad "a local path in the log: $(cat "$KAAGAZ_LAND_RUNS")"

CASE=4-landrate
if absent_skip btest_runlog_test "case 4-landrate" landrate; then skipped="$skipped 4-landrate"; else
	L="$T/lands.log" R="$T/rate"
	{
		printf '2026-12-08T06:00:00+0000\t2026-12-08T06:10:00+0000\ta\tcheck\t5\t600\t1\n'
		printf '2026-12-08T06:20:00+0000\t2026-12-08T06:30:00+0000\ta\tlanded\t5\t600\t1\n'
		printf '2026-12-08T06:31:00+0000\t2026-12-08T06:32:00+0000\tn\tlanded\t0\t60\t1\tnotes\n'
		printf '2026-12-08T06:40:00+0000\t2026-12-08T06:50:00+0000\tb\tlanded\t0\t600\t1\n'
	} >"$L"
	: >"$T/fail.log"
	r1=$(cd "$MOD" && KAAGAZ_LAND_RUNS="$L" KAAGAZ_LAND_LOG="$T/fail.log" "$ROOT/scripts/landrate" 20 2>&1)
	cat "$L" "$KAAGAZ_LAND_RUNS" >"$R"
	r2=$(cd "$MOD" && KAAGAZ_LAND_RUNS="$R" KAAGAZ_LAND_LOG="$T/fail.log" "$ROOT/scripts/landrate" 20 2>&1)
	grep -q 'check fast 2' <<<"$r1" || bad "landrate read no lands, so this proves nothing: $r1"
	[ "$r1" = "$r2" ] || bad "landrate changed with btest lines:
--- without
$r1
--- with
$r2"
fi

CASE=5-private
(
	unset KAAGAZ_CHECK_LOCK KAAGAZ_LAND_RUNS KAAGAZ_LAND_LOG
	cd "$MOD" && . "$ROOT/scripts/internal/lock.sh" && lock_runline btest "./sub pass" "$(date +%s)" "$(date +%s)"
)
[ ! -e "$MOD/.git/kaagaz-land-runs.log" ] || bad "a private btest lock wrote the shared log: $(cat "$MOD/.git/kaagaz-land-runs.log")"
(
	unset KAAGAZ_CHECK_LOCK KAAGAZ_BTEST_LOCK KAAGAZ_LAND_RUNS KAAGAZ_LAND_LOG
	cd "$MOD" && . "$ROOT/scripts/internal/lock.sh" && lock_runline btest "./sub pass" "$(date +%s)" "$(date +%s)"
)
[ "$(cut -f3,5 "$MOD/.git/kaagaz-land-runs.log" 2>/dev/null)" = $'btest\t./sub pass' ] || bad "with no private lock no shared line, so this proves nothing"

CASE=6-term
n0=$(($(wc -l <"$KAAGAZ_LAND_RUNS")))
set -m
(cd "$MOD" && BTEST_STARTED="$T/started" exec "$ROOT/scripts/btest" . TestSlow) >"$T/slow.out" 2>&1 &
bg=$!
set +m
for _ in $(seq 300); do [ -e "$T/started" ] && break; sleep 0.1; done
[ -e "$T/started" ] || bad "TestSlow did not start: $(cat "$T/slow.out")"
kill -TERM -- "-$bg" 2>/dev/null || :
wait "$bg" 2>/dev/null || :
for _ in $(seq 50); do [ -z "$(ps -o pid= -g "$bg" 2>/dev/null)" ] && break; sleep 0.1; done
[ -z "$(ps -o pid= -g "$bg" 2>/dev/null)" ] || bad "processes left: $(ps -o pid=,command= -g "$bg")"
bg=""
[ $(($(wc -l <"$KAAGAZ_LAND_RUNS"))) = $((n0 + 1)) ] && [ "$(tail -1 "$KAAGAZ_LAND_RUNS" | cut -f5)" = ". run" ] ||
	bad "after TERM, want one '. run' line: $(tail -2 "$KAAGAZ_LAND_RUNS")"

[ ! -e "$T/failed" ] || { echo "btest_runlog_test: FAIL"; exit 1; }
if [ -n "$skipped" ]; then set -- $skipped; echo "btest_runlog_test: PASS (6 cases, $# skipped:$skipped)"; else echo "btest_runlog_test: PASS (6 cases)"; fi
