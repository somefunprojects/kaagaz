#!/usr/bin/env bash
# Self-contained test of the cap in scripts/check fast ("The cap"): the shard processes and the
# chains share CHECK_JOBS slots; every test still runs once; a failing test in a shard or in a
# chain fails the check and is named; a hung shard hits its own timeout; SIGINT and SIGTERM stop
# every job and the test processes under it; the phase times are printed and recorded.
# A throwaway Go module: ui (sharded) with six tests, b and c (the chain); each test logs how many
# tests run at that moment across processes (a file per running test in $CONC), its GOMAXPROCS and
# its pid. Real go test; no GOCACHE is set, nothing outside the temp dir is touched.
set -eu
unset CHECK_LOCKED CHECK_NOLOCK LOCK KAAGAZ_CHECK_LOCK CHECK_SHARDS CHECK_JOBS CHECK_P CHECK_SHARD_TIMEOUT
ROOT=$(cd "$(dirname "$0")/.." && pwd)
. "$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)/internal/gitenv.sh" || exit 2
T=$(mktemp -d)
trap 'chmod -R u+w "$T" 2>/dev/null || :; rm -rf "$T" 2>/dev/null || :' EXIT
fail() { echo "FAIL: $*"; exit 1; }
export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_SYSTEM=/dev/null GIT_AUTHOR_NAME=t GIT_AUTHOR_EMAIL=t@x GIT_COMMITTER_NAME=t GIT_COMMITTER_EMAIL=t@x
export TMPDIR="$T/tmp" CONC="$T/conc" LOG="$T/log" HANG="" FAILS="" CHECK_NOLOCK=1 CHECK_NOCACHE=1 CHECK_SHARD_PKGS=ui
mkdir -p "$TMPDIR" "$CONC"
cd "$T"; git init -q -b editor repo; cd repo
mkdir -p scripts/internal notes rec ui b c
cp "$ROOT/scripts/check" scripts/; cp "$ROOT/scripts/internal/lock.sh" "$ROOT/scripts/internal/gitenv.sh" scripts/internal/
printf 'module example.com/t\n\ngo 1.21\n' >go.mod
cat >rec/rec.go <<'GO'
// Package rec records each test's start for check_cap_test.sh.
package rec

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func has(list, name string) bool { return strings.Contains(" "+list+" ", " "+name+" ") }

// Run logs "NAME RUNNING GOMAXPROCS PID", sleeps, and fails or hangs when asked.
func Run(t *testing.T) {
	name := t.Name()
	me := filepath.Join(os.Getenv("CONC"), fmt.Sprintf("%d-%s", os.Getpid(), name))
	os.WriteFile(me, nil, 0o644)
	ents, _ := os.ReadDir(os.Getenv("CONC"))
	f, _ := os.OpenFile(os.Getenv("LOG"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	fmt.Fprintf(f, "%s %d %d %d\n", name, len(ents), runtime.GOMAXPROCS(0), os.Getpid())
	f.Close()
	if has(os.Getenv("HANG"), name) {
		time.Sleep(10 * time.Minute)
	}
	time.Sleep(2 * time.Second)
	os.Remove(me)
	if has(os.Getenv("FAILS"), name) {
		t.Fatal("asked to fail")
	}
}
GO
{
	printf 'package ui\n\nimport (\n\t"testing"\n\n\t"example.com/t/rec"\n)\n'
	for i in 1 2 3 4 5 6; do printf '\nfunc TestU%d(t *testing.T) { rec.Run(t) }\n' $i; done
} >ui/ui_test.go
for p in b c; do
	P=$(echo $p | tr a-z A-Z)
	printf 'package %s\n\nimport (\n\t"testing"\n\n\t"example.com/t/rec"\n)\n\nfunc Test%s(t *testing.T) { rec.Run(t) }\n' $p "$P" >$p/${p}_test.go
done
gofmt -l . | grep . && fail "rig not gofmt-clean"
git add . && git commit -q -m x
reset() { rm -f "$LOG" "$CONC"/*; }
maxrun() { awk '$2 > m { m = $2 } END { print m + 0 }' "$LOG"; }

# 1. two slots, three ui shards, chains at -p 1: at most two tests at once; each test once;
#    shards and chain ran with the same GOMAXPROCS (no per-shard limit); phase lines printed and recorded
reset
rc=0; out=$(CHECK_SHARDS=3 CHECK_JOBS=2 CHECK_P=1 scripts/check fast 2>&1) || rc=$?
[ $rc -eq 0 ] || fail "pass run: exit $rc: $out"
for n in TestU1 TestU2 TestU3 TestU4 TestU5 TestU6 TestB TestC; do
	[ "$(grep -c "^$n " "$LOG")" = 1 ] || fail "$n did not run exactly once: $(cat "$LOG")"
done
[ "$(maxrun)" -le 2 ] || fail "more than 2 tests at once with CHECK_JOBS=2: $(cat "$LOG")"
echo "$out" | grep -qE '^shards \(limit [0-9]+ s\): ui [0-9]+ [0-9]+ [0-9]+ s$' || fail "ui did not run as 3 shards: $out"
[ "$(awk '{ print $3 }' "$LOG" | sort -u | wc -l | tr -d ' ')" = 1 ] || fail "GOMAXPROCS differs between shards and chain: $(cat "$LOG")"
for ph in scans shards+chains serial total; do
	echo "$out" | awk -v p="phase $ph: " 'index($0, p) == 1 && NF == 4 && $3 ~ /^[0-9]+$/ && $4 == "s" { f = 1 } END { exit !f }' || fail "no 'phase $ph' line: $out"
done
grep -qE '^phases: scans [0-9]+ s, shards\+chains [0-9]+ s, serial [0-9]+ s, total [0-9]+ s$' notes/CHECK.md || fail "no phases line in CHECK.md: $(cat notes/CHECK.md)"
git checkout -q -- . 2>/dev/null; rm -f notes/CHECK.md

# 1b. control: with eight slots the shards overlap (the cap above was what held them to two)
reset
rc=0; out=$(CHECK_SHARDS=3 CHECK_JOBS=8 CHECK_P=1 scripts/check fast 2>&1) || rc=$?
[ $rc -eq 0 ] || fail "control run: exit $rc: $out"
[ "$(maxrun)" -ge 3 ] || fail "control: eight slots never ran three tests at once: $(cat "$LOG")"
rm -f notes/CHECK.md

# 2. a failing test in a shard and one in the chain: FAIL, both named under their packages
#    (CHECK_FAILFAST=0: fail fast would stop the shards; check_failfast_test.sh tests that)
reset
rc=0; out=$(FAILS="TestU5 TestB" CHECK_FAILFAST=0 CHECK_SHARDS=3 CHECK_JOBS=2 scripts/check fast 2>&1) || rc=$?
[ $rc -eq 1 ] || fail "failing tests: exit $rc: $out"
echo "$out" | grep -qx '  ui: TestU5' || fail "TestU5 not named under ui: $out"
echo "$out" | grep -qx '  b: TestB' || fail "TestB not named under b: $out"
[ "$(grep -c '^TestU' "$LOG")" = 6 ] || fail "a failure stopped other shards: $(cat "$LOG")"
rm -f notes/CHECK.md

# 3. a hung shard hits its own timeout (CHECK_SHARD_TIMEOUT), the rest still run, FAIL names it
#    (CHECK_FAILFAST=0, as in 2)
reset
t0=$(date +%s)
rc=0; out=$(HANG=TestU2 CHECK_FAILFAST=0 CHECK_SHARD_TIMEOUT=6s CHECK_SHARDS=3 CHECK_JOBS=2 scripts/check fast 2>&1) || rc=$?
[ $rc -eq 1 ] || fail "hung shard: exit $rc: $out"
echo "$out" | grep -qE '^  ui: .*timed out after 6s' || fail "the timeout is not named under ui: $out"
[ $(($(date +%s) - t0)) -lt 300 ] || fail "hung shard: the check took $(($(date +%s) - t0)) s"
# the hung shard's other test may come after it; the other two shards and the chain all ran
[ "$(grep -c '^TestU' "$LOG")" -ge 4 ] && grep -q '^TestB ' "$LOG" && grep -q '^TestC ' "$LOG" || fail "the rest did not run beside the hung shard: $(cat "$LOG")"
rm -f notes/CHECK.md

# 4. SIGINT and SIGTERM to the check alone (not its process group) stop it and every test
#    process under it. INT is reset to default first: a background job starts with it ignored.
for sig in INT TERM; do
	reset
	HANG=TestU1 CHECK_SHARDS=3 CHECK_JOBS=2 perl -e '$SIG{INT} = "DEFAULT"; exec @ARGV' scripts/check fast >"$T/sig.out" 2>&1 &
	cpid=$!
	n=0; until grep -q '^TestU1 ' "$LOG" 2>/dev/null; do sleep 1; n=$((n + 1)); [ $n -lt 240 ] || fail "$sig: TestU1 never started"; done
	hpid=$(awk '$1 == "TestU1" { print $4 }' "$LOG")
	kill -"$sig" "$cpid"
	n=0; while kill -0 "$cpid" 2>/dev/null; do sleep 1; n=$((n + 1)); [ $n -lt 30 ] || { kill -9 "$hpid" 2>/dev/null; fail "$sig: the check did not stop"; }; done
	rc=0; wait "$cpid" || rc=$?
	[ $rc -ne 0 ] || fail "$sig: the check exited 0"
	n=0; while kill -0 "$hpid" 2>/dev/null; do sleep 1; n=$((n + 1)); [ $n -lt 10 ] || { kill -9 "$hpid"; fail "$sig: the hung test process $hpid outlived the check"; }; done
	rm -f notes/CHECK.md
done
# 5. a slot runner killed with SIGKILL (the job's own subshell, under the check) fails the check
#    and is named; the rest still run
reset
HANG=TestU1 CHECK_SHARDS=3 CHECK_JOBS=2 scripts/check fast >"$T/k.out" 2>&1 &
cpid=$!
n=0; until grep -q '^TestU1 ' "$LOG" 2>/dev/null; do sleep 1; n=$((n + 1)); [ $n -lt 240 ] || fail "5: TestU1 never started"; done
hpid=$(awk '$1 == "TestU1" { print $4 }' "$LOG") job=$hpid
while [ -n "$job" ] && [ "$(ps -o ppid= -p "$job" | tr -d ' ')" != "$cpid" ]; do job=$(ps -o ppid= -p "$job" | tr -d ' '); done
[ -n "$job" ] || fail "5: no job subshell above the test process $hpid"
kill -9 "$job"
rc=0; wait "$cpid" || rc=$?
kill -9 "$hpid" 2>/dev/null || :
[ $rc -eq 1 ] || fail "5: a killed slot runner: exit $rc: $(cat "$T/k.out")"
grep -q 'check-job: no test named; last output: check: job "shard 0 ' "$T/k.out" || fail "5: the killed job is not named: $(cat "$T/k.out")"
grep -q '^TestB ' "$LOG" && grep -q '^TestC ' "$LOG" || fail "5: the chain did not run beside the killed job"
rm -f notes/CHECK.md
echo "ok: check_cap_test"
