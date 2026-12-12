#!/usr/bin/env bash
# Self-test of scripts/check fast's fail fast ("Fail fast" in scripts/check) and what land makes of
# it. A throwaway Go module (real go test, as check_cap_test.sh): ui (sharded, five tests, one per
# shard), b (the chain) and c (a wall-clock test of scripts/check.serial). Each test logs
# "start NAME PID" and "end NAME". With FIRSTFAIL=1 the first ui test to start waits until a second
# ui test runs, then fails; with HANG=1 every other ui test hangs. Every case runs; every failure is
# named.
#   1 stop      two shards running, three queued, the first fails: the queued three and the serial
#               phase never start, the running one finishes and is reported, FAIL, the marker
#               printed and in CHECK.md, no test process left
#   1b vet      one slot, the chain fails first: nothing else starts, and go vet (run by the
#               chains) is not called clean
#   2 grace     the running shard hangs: stopped after CHECK_FAILFAST_GRACE, named as stopped
#               (not as a failure), no test process left
#   3 pass      every test passes: everything runs once, no marker, the same output as
#               CHECK_FAILFAST=0 (times aside)
#   4 full      check full, and fast with CHECK_FAILFAST=0, run every test after a failure;
#               scripts/fulltier runs check full
#   5 land      land's failure message names scripts/btest; its run-log line carries the marker
#               only when the check stopped early
set -eu
unset CHECK_LOCKED CHECK_NOLOCK LOCK KAAGAZ_CHECK_LOCK CHECK_SHARDS CHECK_JOBS CHECK_P CHECK_SHARD_TIMEOUT CHECK_FAILFAST CHECK_FAILFAST_GRACE
unset KAAGAZ_LAND_LOG KAAGAZ_LAND_RUNS KAAGAZ_LAND_TREE
ROOT=$(cd "$(dirname "$0")/.." && pwd)
. "$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)/internal/gitenv.sh" || exit 2
. "$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)/internal/absent.sh" || exit 2 # what the public tree leaves out
T=$(mktemp -d)
cleanup() { # any test process still alive (a failed case) is killed by the pid it logged
	local p
	for p in $(awk '$1 == "start" { print $3 }' "$T"/log* 2>/dev/null); do kill -KILL "$p" 2>/dev/null || :; done
	chmod -R u+w "$T" 2>/dev/null; rm -rf "$T" 2>/dev/null || :
}
trap cleanup EXIT
export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_SYSTEM=/dev/null GIT_AUTHOR_NAME=t GIT_AUTHOR_EMAIL=t@x GIT_COMMITTER_NAME=t GIT_COMMITTER_EMAIL=t@x
export TMPDIR="$T/tmp" CONC="$T/conc" LOG="$T/log" FIRSTFAIL="" HANG="" FIRSTWAIT=30 FAILB=""
export CHECK_NOLOCK=1 CHECK_NOCACHE=1 CHECK_SHARD_PKGS=ui CHECK_SHARDS=5 CHECK_JOBS=2 CHECK_P=1
mkdir -p "$TMPDIR" "$CONC"
bad() { echo "FAIL [$CASE]: $*"; echo "$CASE" >>"$T/failed"; }
cd "$T"; git init -q -b editor repo; cd repo
mkdir -p scripts/internal notes rec ui b c
cp "$ROOT/scripts/check" scripts/; cp "$ROOT/scripts/internal/lock.sh" "$ROOT/scripts/internal/gitenv.sh" scripts/internal/
printf 'module example.com/t\n\ngo 1.21\n' >go.mod
cat >rec/rec.go <<'GO'
// Package rec runs the tests of check_failfast_test.sh.
package rec

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func log(s string) {
	f, _ := os.OpenFile(os.Getenv("LOG"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	fmt.Fprintln(f, s)
	f.Close()
}

func uiRunning() int {
	ents, _ := os.ReadDir(os.Getenv("CONC"))
	return len(ents)
}

// Run logs the test's start and end; see the script's header for FIRSTFAIL and HANG.
func Run(t *testing.T) {
	name := t.Name()
	log(fmt.Sprintf("start %s %d", name, os.Getpid()))
	defer log("end " + name)
	if name == "TestB" && os.Getenv("FAILB") == "1" {
		t.Fatal("TestB fails")
	}
	if !strings.HasPrefix(name, "TestU") {
		return
	}
	os.WriteFile(filepath.Join(os.Getenv("CONC"), name), nil, 0o644)
	defer os.Remove(filepath.Join(os.Getenv("CONC"), name))
	if os.Getenv("FIRSTFAIL") == "1" {
		if f, err := os.OpenFile(filepath.Join(os.Getenv("CONC"), "..", "first"), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644); err == nil {
			f.Close()
			var wait time.Duration
			fmt.Sscan(os.Getenv("FIRSTWAIT"), &wait)
			for end := time.Now().Add(wait * time.Second); uiRunning() < 2 && time.Now().Before(end); {
				time.Sleep(50 * time.Millisecond)
			}
			t.Fatal("the first ui test fails")
		}
	}
	if os.Getenv("HANG") == "1" {
		time.Sleep(time.Minute)
	}
	time.Sleep(2 * time.Second)
}
GO
{
	printf 'package ui\n\nimport (\n\t"testing"\n\n\t"example.com/t/rec"\n)\n'
	for i in 1 2 3 4 5; do printf '\nfunc TestU%d(t *testing.T) { rec.Run(t) }\n' $i; done
} >ui/ui_test.go
printf 'package b\n\nimport (\n\t"testing"\n\n\t"example.com/t/rec"\n)\n\nfunc TestB(t *testing.T) { rec.Run(t) }\n' >b/b_test.go
printf 'package c\n\nimport (\n\t"testing"\n\n\t"example.com/t/rec"\n)\n\nfunc TestSerialC(t *testing.T) { rec.Run(t) }\n' >c/c_test.go
printf '# wall-clock tests\nc TestSerialC a budget in real time\n' >scripts/check.serial
gofmt -l . | grep . && { echo "rig not gofmt-clean"; exit 1; }
git add . && git commit -q -m x
reset() { rm -f "$LOG" "$CONC"/* "$T/first" notes/CHECK.md; }
started() { awk '$1 == "start" && $2 ~ /^TestU/' "$LOG" | wc -l | tr -d ' '; }
alive() { local p n=0; for p in $(awk '$1 == "start" { print $3 }' "$LOG"); do kill -0 "$p" 2>/dev/null && n=$((n + 1)); done; echo $n; }
runcheck() { rc=0; out=$(scripts/check "$@" 2>&1) || rc=$?; }

# 1. stop: two shards run, the first fails; three shards and the serial phase never start
CASE=1-stop
(
	reset
	FIRSTFAIL=1 runcheck fast
	cp "$LOG" "$T/log1"
	[ $rc = 1 ] || bad "exit $rc: $out"
	[ "$(started)" = 2 ] || bad "$(started) ui tests started, want 2: $(cat "$LOG")"
	second=$(awk '$1 == "start" && $2 ~ /^TestU/ { n++; if (n == 2) print $2 }' "$LOG")
	grep -qx "end $second" "$LOG" || bad "the running shard ($second) did not finish: $(cat "$LOG")"
	grep -q '^start TestSerialC' "$LOG" && bad "the serial phase ran after the failure"
	grep -q '^start TestB' "$LOG" || bad "the chain did not run"
	ff=$(grep '^stopped after first failure; not run: ' <<<"$out") || bad "no marker: $out"
	[ "$(grep -o 'ui shard [0-9]' <<<"$ff" | wc -l | tr -d ' ')" = 3 ] || bad "not three shards named: $ff"
	grep -q 'serial tests of \.' <<<"$ff" || bad "the serial phase is not named: $ff"
	grep -q '(stopped after' <<<"$ff" && bad "a job was stopped (the grace is 300 s): $ff"
	grep -qE '^shards \(limit [0-9]+ s\): ui [0-9]+ [0-9]+ s$' <<<"$out" || bad "the two shards are not both reported: $out"
	[ "$(grep -c '^  ui: ' <<<"$out")" = 1 ] || bad "what failed: $out"
	grep -qx 'modules (1; packages that ran tests): . FAIL (2)' <<<"$out" || bad "modules line: $(grep '^modules' <<<"$out")"
	grep -q '^stopped after first failure' notes/CHECK.md || bad "not in CHECK.md: $(cat notes/CHECK.md)"
	grep -q '^| [0-9a-f]* | FAIL |' notes/CHECK.md || bad "CHECK.md row: $(cat notes/CHECK.md)"
	[ "$(alive)" = 0 ] || bad "test processes left: $(alive)"
) || bad "case crashed"

# 1b. vet: one slot; TestB (the root module's chain) fails; the other chain (go vet) never starts
CASE=1b-vet
(
	reset
	FAILB=1 CHECK_JOBS=1 runcheck fast
	[ $rc = 1 ] || bad "exit $rc: $out"
	[ "$(started)" = 0 ] || bad "$(started) ui tests started: $(cat "$LOG")"
	grep -q '^stopped after first failure; not run: the other modules and go vet, ui shard' <<<"$out" || bad "marker: $(grep '^stopped' <<<"$out")"
	grep -qx 'static: go vet not run in full (0 module(s) with findings); gofmt: 0 file(s) to format' <<<"$out" || bad "static line: $(grep '^static' <<<"$out")"
	grep -qx '  b: TestB' <<<"$out" || bad "TestB not named: $out"
) || bad "case crashed"

# 2. grace: the running shard hangs; it is stopped after 3 s, named as stopped, not as failing
CASE=2-grace
(
	reset
	t0=$(date +%s)
	FIRSTFAIL=1 HANG=1 CHECK_FAILFAST_GRACE=3 runcheck fast
	cp "$LOG" "$T/log2"
	[ $rc = 1 ] || bad "exit $rc: $out"
	[ $(($(date +%s) - t0)) -lt 50 ] || bad "took $(($(date +%s) - t0)) s: the hung shard was waited for"
	[ "$(started)" = 2 ] || bad "$(started) ui tests started, want 2"
	grep -qE '^stopped after first failure; not run: .*ui shard [0-9] \(stopped after [0-9]+ s\)' <<<"$out" || bad "no stopped shard named: $out"
	[ "$(grep -c '^  ui: ' <<<"$out")" = 1 ] || bad "the stopped shard is named as a failure: $out"
	n=0; while [ "$(alive)" != 0 ] && [ $n -lt 50 ]; do sleep 0.1; n=$((n + 1)); done
	[ "$(alive)" = 0 ] || bad "test processes left: $(alive)"
) || bad "case crashed"

# 3. pass: every test runs once, no marker; output as with CHECK_FAILFAST=0, numbers aside
CASE=3-pass
(
	norm() { grep -vE '^(slowest packages:|  ok )' | sed -E 's/[0-9]+(\.[0-9]+)?/N/g; s/ +/ /g' | sort; }
	reset
	runcheck fast
	[ $rc = 0 ] || bad "exit $rc: $out"
	for n in TestU1 TestU2 TestU3 TestU4 TestU5 TestB TestSerialC; do
		[ "$(grep -c "^start $n " "$LOG")" = 1 ] || bad "$n did not run once: $(cat "$LOG")"
	done
	{ echo "$out"; cat notes/CHECK.md; } | grep -q 'stopped after first failure' && bad "marker on a pass"
	a=$(norm <<<"$out") a2=$(grep -v '^| ' notes/CHECK.md | norm)
	reset
	CHECK_FAILFAST=0 runcheck fast
	[ $rc = 0 ] || bad "CHECK_FAILFAST=0 exit $rc: $out"
	[ "$a" = "$(norm <<<"$out")" ] || bad "output differs: $(diff <(echo "$a") <(norm <<<"$out"))"
	[ "$a2" = "$(grep -v '^| ' notes/CHECK.md | norm)" ] || bad "CHECK.md differs"
) || bad "case crashed"

# 4. full and CHECK_FAILFAST=0 never stop early; fulltier runs check full
CASE=4-full
(
	reset
	FIRSTFAIL=1 FIRSTWAIT=1 runcheck full
	[ $rc = 1 ] || bad "full: exit $rc: $out"
	[ "$(started)" = 5 ] && grep -q '^start TestSerialC' "$LOG" || bad "full: not every test ran: $(cat "$LOG")"
	grep -q 'stopped after first failure' <<<"$out" && bad "full: marker"
	reset
	FIRSTFAIL=1 FIRSTWAIT=10 CHECK_FAILFAST=0 runcheck fast
	[ $rc = 1 ] || bad "CHECK_FAILFAST=0: exit $rc: $out"
	[ "$(started)" = 5 ] && grep -q '^start TestSerialC' "$LOG" || bad "CHECK_FAILFAST=0: not every test ran: $(cat "$LOG")"
	grep -q 'stopped after first failure' <<<"$out" && bad "CHECK_FAILFAST=0: marker"
	absent_skip check_failfast_test "case 4's look at scripts/fulltier" fulltier ||
		grep -q 'cmd=${FULLTIER_CHECK_CMD:-scripts/check full}' "$ROOT/scripts/fulltier" || bad "fulltier does not run scripts/check full"
) || bad "case crashed"

# 5. land: a stub check that fails, stopped early (STOPPED=1) or not
CASE=5-land
(
	M="$T/land/main" W="$T/land/wt"
	export KAAGAZ_CHECK_LOCK="$T/land/check.lock"
	git init -q -b editor "$M"
	cd "$M"
	mkdir -p scripts/internal notes
	cp "$ROOT/scripts/land" scripts/; cp "$ROOT/scripts/internal/lock.sh" "$ROOT/scripts/internal/gitenv.sh" scripts/internal/
	cat >scripts/check <<'STUB'
#!/bin/sh
printf 'fast   FAIL\nwhat failed (1):\n  ui: TestX\nfirst failure:\n  --- FAIL: TestX\n'
[ "${STOPPED:-}" = 1 ] && echo 'stopped after first failure; not run: shard 0 2'
exit 1
STUB
	chmod +x scripts/check
	printf '# NEXT\n' >notes/NEXT.md; echo a >a.txt
	git add . && git commit -q -m base
	git worktree add -q -b feat "$W" editor
	echo b >"$W/b.txt"; git -C "$W" add b.txt; git -C "$W" commit -q -m b
	for s in 1 0; do
		rc=0; out=$(cd "$W" && STOPPED=$s scripts/land 2>&1) || rc=$?
		line=$(tail -n 1 "$M/.git/kaagaz-land-runs.log")
		[ $rc = 1 ] || bad "STOPPED=$s: exit $rc: $out"
		grep -q '^land: before it queues, a branch should pass scripts/btest on the packages it touches$' <<<"$out" || bad "STOPPED=$s: no btest line: $out"
		[ "$(cut -f4 <<<"$line")" = check ] || bad "STOPPED=$s: run log: $line"
		want=""; [ $s = 1 ] && want="stopped after first failure"
		[ "$(cut -f8 <<<"$line")" = "$want" ] || bad "STOPPED=$s: run log field 8 '$(cut -f8 <<<"$line")', want '$want'"
		[ "$(tail -n 1 "$M/.git/kaagaz-land-failures.log" | cut -f6)" = ui:TestX ] || bad "STOPPED=$s: failure log: $(tail -n 1 "$M/.git/kaagaz-land-failures.log")"
		git -C "$W" reset -q --hard "$(git -C "$M" rev-parse editor)"; echo b >"$W/b.txt"; git -C "$W" add b.txt; git -C "$W" commit -q -m b
	done
) || bad "case crashed"

if [ -s "$T/failed" ]; then
	echo "check_failfast_test: FAIL ($(sort -u "$T/failed" | tr '\n' ' '))"
	exit 1
fi
echo "check_failfast_test: PASS (6 cases)"
