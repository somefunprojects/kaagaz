#!/usr/bin/env bash
# Self-test of the full tier's hold (Machinery lead, 2026-12-13): scripts/fulltier running the real
# scripts/check full, with a stub `go` that logs its flags and writes an event log.
#   1 flags      check full: -timeout 60m only for the go test of ui and embed (first phase) and for
#                embed's serial run; 20m for every other process; the serial phase one package per go
#                test. check fast keeps -timeout 10m everywhere.
#   2 cap        FULLTIER_TIMEOUT is 4500 s by default; a run that holds the lock past it is stopped, FAIL
# Throwaway repository, state, locks and run log; nothing real is touched.
set -u
unset CHECK_LOCKED CHECK_NOLOCK CHECK_LOCK_BAIL LOCK KAAGAZ_CHECK_LOCK KAAGAZ_BTEST_LOCK KAAGAZ_LAND_LOG KAAGAZ_LAND_RUNS LOCK_TICKET LOCK_ARRIVAL \
	KAAGAZ_FULLTIER_DIR FULLTIER_CHECK_CMD FULLTIER_TIMEOUT FULLTIER_LOCK_WAIT FULLTIER_DEADLINE FULLTIER_POLL FULLTIER_WT FULLTIER_SHA \
	FULLTIER_YIELD FULLTIER_PID FULLWARN_MAX_DAYS FULLWARN_MAX_LANDINGS BTEST_LOCKED BTEST_T0 CHECK_SHARDS CHECK_JOBS GATE SERIAL_SLEEP
ROOT=$(cd "$(dirname "$0")/.." && pwd)
. "$ROOT/scripts/internal/gitenv.sh" || exit 2
. "$ROOT/scripts/internal/absent.sh" || exit 2
absent_self "$0" fulltier
T=$(mktemp -d)
pids=""
cleanup() { local p; for p in $pids; do kill -TERM "$p" 2>/dev/null; done; sleep 1; for p in $pids; do kill -KILL "$p" 2>/dev/null; done; chmod -R u+w "$T" 2>/dev/null; rm -rf "$T" 2>/dev/null || :; }
trap cleanup EXIT
export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_SYSTEM=/dev/null GIT_AUTHOR_NAME=t GIT_AUTHOR_EMAIL=t@x GIT_COMMITTER_NAME=t GIT_COMMITTER_EMAIL=t@x
export TMPDIR="$T/tmp"; mkdir -p "$TMPDIR" "$T/bin"
export KAAGAZ_CHECK_LOCK="$T/check.lock" KAAGAZ_BTEST_LOCK="$T/btest.lock" KAAGAZ_LAND_RUNS="$T/runs.log" KAAGAZ_FULLTIER_DIR="$T/state" \
	KAAGAZ_MACVM_NAME=none GOROOT=/nonexistent GOLOG="$T/golog" EV="$T/events" BTEST_FULL_POLL=1
S="$KAAGAZ_FULLTIER_DIR"
fails=0
bad() { echo "FAIL [$CASE]: $*"; fails=$((fails + 1)); }
until_() { local i; for i in $(seq 1 $(($1 * 10))); do "${@:2}" && return 0; sleep 0.1; done; return 1; }
gone() { ! kill -0 "$1" 2>/dev/null; }

# The stub go: go list ./... names the four packages; go test logs "PWD|ARGS" to $GOLOG and, for a
# serial run (-p 1), "serial PKG HEAD" to $EV after SERIAL_SLEEP s; the first serial run waits for the
# file $GATE when GATE is set (writing $GATE.wait first).
cat >"$T/bin/go" <<'SH'
#!/bin/sh
case $1 in
list) for p in a b embed ui; do echo "example.com/t/$p"; done; exit 0 ;;
env) echo /nonexistent; exit 0 ;;
test) ;;
*) exit 0 ;;
esac
shift
case " $* " in *" -list "*) echo TestA; exit 0 ;; esac
echo "$PWD|$*" >>"$GOLOG"
case " $* " in *" -p 1 "*)
	if [ -n "${GATE:-}" ] && [ ! -e "$GATE.done" ]; then : >"$GATE.wait"; while [ ! -e "$GATE" ]; do sleep 0.2; done; : >"$GATE.done"; fi
	sleep "${SERIAL_SLEEP:-0}"
	for a; do p=$a; done
	echo "serial $p $(git rev-parse HEAD)" >>"$EV" ;;
*" -run TestA"*) echo "btest $(date +%s)" >>"$EV" ;;
esac
echo "ok  	x	0.01s"
SH
chmod +x "$T/bin/go"
export PATH="$T/bin:$PATH" FULLTIER_CHECK_CMD="PATH=$T/bin:\$PATH scripts/check full" # the real check full; fulltier puts the real go first on PATH

R="$T/repo"
git init -q -b editor "$R"
(
	cd "$R"
	mkdir -p scripts/internal notes a b embed ui
	: >notes/CHECK.md
	cp "$ROOT/scripts/fulltier" "$ROOT/scripts/check" "$ROOT/scripts/btest" scripts/
	cp "$ROOT/scripts/internal/lock.sh" "$ROOT/scripts/internal/gitenv.sh" "$ROOT/scripts/internal/fullwarn.sh" "$ROOT/scripts/internal/btestrule.sh" scripts/internal/
	printf 'module example.com/t\n\ngo 1.21\n' >go.mod
	for p in a b embed ui; do printf 'package %s\n\nimport "testing"\n\nfunc TestSer%s(t *testing.T) {}\n\nfunc TestA(t *testing.T) {}\n' "$p" "$p" >"$p/x_test.go"; done
	printf 'a TestSera\nb TestSerb\nembed TestSerembed\n' >scripts/check.serial
	git add . && git commit -q -m base
)
head=$(git -C "$R" rev-parse HEAD)
FP=""
ft() { : >"$GOLOG"; : >"$EV"; (cd "$R" && exec scripts/fulltier) >"$T/ft.out" 2>&1 & FP=$!; pids="$pids $FP"; }
rcof() { until_ 60 gone "$1" || { bad "pid $1 still running: stopped"; kill -TERM "$1"; }; wait "$1"; }
lastlog() { ls -t "$S"/full-*.log 2>/dev/null | grep -v whole | head -n 1; }

# 1. flags
CASE=1-flags
ft
rc=0; rcof "$FP" || rc=$?
[ $rc = 0 ] || bad "exit $rc: $(cat "$T/ft.out"; cat "$(lastlog)")"
tail -n 1 "$S/results" | grep -q "^FULL PASS $head " || bad "results: $(tail -n 1 "$S/results")"
t60=$(grep -c -- '-timeout 60m' "$GOLOG")
[ "$t60" = 2 ] || bad "want 2 processes with -timeout 60m, got $t60: $(cat "$GOLOG")"
grep -- '-timeout 60m' "$GOLOG" | grep -v -- '-p 1' | grep -Eq '\$ example.com/t/(embed example.com/t/ui|ui example.com/t/embed)$' || bad "first phase: ui and embed not run together with 60m: $(cat "$GOLOG")"
grep -- '-timeout 60m' "$GOLOG" | grep -- '-p 1' | grep -q ' ./embed$' || bad "embed's serial run without 60m: $(cat "$GOLOG")"
grep -- '-timeout 20m' "$GOLOG" | grep -v -- '-p 1' | grep -q ' example.com/t/a example.com/t/b$' || bad "first phase: the rest not with 20m: $(cat "$GOLOG")"
for p in a b; do grep -- '-timeout 20m' "$GOLOG" | grep -- '-p 1' | grep -q " ./$p\$" || bad "serial $p not with 20m: $(cat "$GOLOG")"; done
n=$(grep -c -- '-p 1' "$GOLOG"); [ "$n" = 3 ] || bad "want 3 serial go tests, one a package, got $n: $(cat "$GOLOG")"
[ "$(grep -c -- '-timeout' "$GOLOG")" = "$(wc -l <"$GOLOG" | tr -d ' ')" ] || bad "a go test without -timeout: $(cat "$GOLOG")"
# check fast: 10m everywhere, as before
: >"$GOLOG"
(cd "$R" && CHECK_NOLOCK=1 scripts/check fast) >"$T/fast.out" 2>&1 || bad "check fast: $(cat "$T/fast.out")"
[ -s "$GOLOG" ] && ! grep -v -- '-timeout 10m' "$GOLOG" | grep -q . || bad "check fast: a process without -timeout 10m: $(cat "$GOLOG")"

# 2. cap
CASE=2-cap
grep -q 'timeout=${FULLTIER_TIMEOUT:-4500}$' "$R/scripts/fulltier" || bad "FULLTIER_TIMEOUT's default is not 4500"
FULLTIER_TIMEOUT=4 SERIAL_SLEEP=30 ft
rc=0; rcof "$FP" || rc=$?
[ $rc = 1 ] || bad "exit $rc: $(cat "$T/ft.out")"
tail -n 1 "$S/results" | grep -q "^FULL FAIL $head " || bad "results: $(tail -n 1 "$S/results")"
grep -q 'FAIL on editor .*(exit 124, [0-9]* s)' "$T/ft.out" || bad "not stopped by the cap: $(cat "$T/ft.out")"

[ $fails = 0 ] || exit 1
echo "fulltier_hold: check full's per-process timeouts (60m ui and embed, 20m the rest) and the 75 min cap hold"
