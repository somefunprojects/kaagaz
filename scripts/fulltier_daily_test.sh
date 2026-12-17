#!/usr/bin/env bash
# Self-test of scripts/fulltier's daily mode (FULLTIER_DAILY=1; front 2026-12-16): the daily shell
# self-test pass runs by itself and never holds a land back.
#   1 before   a land waiting: it ends at once, exit 3, nothing run, no record, no ticket, no checkout
#   2 during   a land arrives while it runs: its command's group stopped, exit 3, no record, the lock
#              free, no checkout, no process left
#   3 green    DAILY PASS in daily-results (results untouched); the lock never marked full; daily.pid gone
#   4 red      DAILY FAIL in daily-results, exit 1; results untouched
#   6 tidy     a daily pass runs its checkout's scripts/tidy as a report (never --clean), under its lock, after its record (front 2026-12-17)
#   7 env      the job sees none of FULLTIER_WT, FULLTIER_SHA, FULLTIER_DAILY (a self-test starting fulltier removed the live checkout)
#   5 warn     dailywarn_line: a line naming the last daily run while the stamp is not today; none once
#              it is (skipped from 00:00 to 04:00, when the line never shows)
# The setup of scripts/fulltier_yield_test.sh (stand-in land processes and tickets).
set -u
unset CHECK_LOCKED CHECK_NOLOCK CHECK_LOCK_BAIL LOCK KAAGAZ_CHECK_LOCK KAAGAZ_LAND_LOG KAAGAZ_LAND_RUNS LOCK_TICKET LOCK_ARRIVAL \
	KAAGAZ_FULLTIER_DIR FULLTIER_CHECK_CMD FULLTIER_TIMEOUT FULLTIER_LOCK_WAIT FULLTIER_DEADLINE FULLTIER_POLL FULLTIER_WT FULLTIER_SHA FULLTIER_DAILY FULLWARN_MAX_DAYS FULLWARN_MAX_LANDINGS
ROOT=$(cd "$(dirname "$0")/.." && pwd)
. "$ROOT/scripts/internal/gitenv.sh" || exit 2
. "$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)/internal/absent.sh" || exit 2 # what the public tree leaves out
absent_self "$0" fulltier # its subject; skipped, saying so, where that is kept out of the tree
T=$(mktemp -d)
pids=""
cleanup() { local p; for p in $pids; do kill -KILL "$p" 2>/dev/null; done; chmod -R u+w "$T" 2>/dev/null; rm -rf "$T" 2>/dev/null || :; }
trap cleanup EXIT
export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_SYSTEM=/dev/null GIT_AUTHOR_NAME=t GIT_AUTHOR_EMAIL=t@x GIT_COMMITTER_NAME=t GIT_COMMITTER_EMAIL=t@x
export TMPDIR="$T/tmp"; mkdir -p "$TMPDIR"
export KAAGAZ_CHECK_LOCK="$T/check.lock" KAAGAZ_LAND_RUNS="$T/runs.log" KAAGAZ_FULLTIER_DIR="$T/state" FULLTIER_POLL=1 FULLTIER_LOCK_WAIT=30
export FULLTIER_CHECK_CMD='date +%s >"$KAAGAZ_FULLTIER_DIR/ran"'
Q="$KAAGAZ_CHECK_LOCK.q" S="$KAAGAZ_FULLTIER_DIR"
fails=0
bad() { echo "FAIL [$CASE]: $*"; fails=$((fails + 1)); }
until_() { local i; for i in $(seq 1 $(($1 * 10))); do "${@:2}" && return 0; sleep 0.1; done; return 1; }
gone() { ! kill -0 "$1" 2>/dev/null; }
sigok() { exec perl -e '$SIG{INT} = "DEFAULT"; exec @ARGV' "$@"; } # as from a shell's foreground

R="$T/repo"
git init -q -b editor "$R"
(
	cd "$R"
	mkdir -p scripts/internal
	cp "$ROOT/scripts/fulltier" scripts/
	cp "$ROOT/scripts/internal/lock.sh" "$ROOT/scripts/internal/gitenv.sh" "$ROOT/scripts/internal/fullwarn.sh" scripts/internal/
	echo a >a; git add . && git commit -q -m base
)
head=$(git -C "$R" rev-parse HEAD)
# Stand-ins that hold tickets: a process whose command is .../scripts/NAME
mkdir -p "$T/fake/scripts"
for nm in land bprobe check; do printf '#!/bin/sh\nwhile :; do sleep 1; done\n' >"$T/fake/scripts/$nm"; chmod +x "$T/fake/scripts/$nm"; done
P=""
# proc NAME: start one; its pid in P (a child killed before its exec would run this test's EXIT trap in bash 3.2)
proc() { (trap - EXIT; exec "$T/fake/scripts/$1") & P=$!; pids="$pids $P"; until_ 5 eval 'ps -o command= -p $P | grep -q "scripts/$1"'; }
ticket() { # ticket PID CLASS [LSTART]: a queue ticket for PID, as lock_queue writes it
	mkdir -p "$Q"
	sleep 0.01
	if [ $# -ge 3 ]; then echo "$3"; else LC_ALL=C TZ=UTC ps -o lstart= -p "$1"; fi >"$Q/$2$(date +%s)000000000.$1"
}
ours() { ls "$Q" 2>/dev/null | grep -q "\.$1\$"; } # ours PID: PID has a ticket
results() { wc -l <"$S/results" 2>/dev/null | tr -d ' ' || echo 0; }
FP=""
ft() { (cd "$R" && sigok scripts/fulltier) >"$T/ft.out" 2>&1 & FP=$!; pids="$pids $FP"; } # in the background; pid in FP
rcof() { ! kill -0 "$1" 2>/dev/null || { bad "pid $1 still running: stopped"; kill -TERM "$1"; }; wait "$1"; } # never hangs the test

export FULLTIER_DAILY=1
nores() { [ ! -s "$S/results" ] || bad "a line in results: $(cat "$S/results")"; }
nowork() { [ -z "$(ls "$S/work" 2>/dev/null | grep -v '\.pid$')" ] || bad "a checkout is left: $(ls "$S/work")"; }

CASE=1-before
proc land; land=$P; ticket "$land" 2
ft; until_ 15 gone "$FP" || bad "did not end with a land waiting"
rcof "$FP"; r=$?; [ $r = 3 ] || bad "exit $r, want 3: $(cat "$T/ft.out")"
[ -e "$S/ran" ] && bad "ran with a land waiting"
ours "$FP" && bad "left a ticket"
nores; nowork; [ ! -s "$S/daily-results" ] || bad "a daily record: $(cat "$S/daily-results")"
kill "$land"; wait "$land" 2>/dev/null; rm -rf "$Q"

CASE=2-during
FULLTIER_CHECK_CMD='echo $$ >"$KAAGAZ_FULLTIER_DIR/cmd.pid"; exec sleep 60' ft
until_ 15 test -s "$S/cmd.pid" || bad "the command did not start: $(cat "$T/ft.out")"
cmd=$(cat "$S/cmd.pid" 2>/dev/null)
proc land; land=$P; ticket "$land" 2
until_ 15 gone "$FP" || bad "did not stop for a land that arrived"
rcof "$FP"; r=$?; [ $r = 3 ] || bad "exit $r, want 3: $(cat "$T/ft.out")"
[ -n "$cmd" ] && until_ 10 gone "$cmd" || bad "its command (pid $cmd) is still running"
[ ! -e "$KAAGAZ_CHECK_LOCK" ] || bad "the lock is held: $(ls "$KAAGAZ_CHECK_LOCK")"
nores; nowork; [ ! -s "$S/daily-results" ] || bad "a daily record: $(cat "$S/daily-results")"
kill "$land"; wait "$land" 2>/dev/null; rm -rf "$Q"; rm -f "$S/cmd.pid"

CASE=3-green
FULLTIER_CHECK_CMD='[ ! -e "$KAAGAZ_CHECK_LOCK/full" ] || : >"$KAAGAZ_FULLTIER_DIR/fullseen"; : >"$KAAGAZ_FULLTIER_DIR/ran"' ft
until_ 30 gone "$FP" || bad "did not end"
rcof "$FP"; r=$?; [ $r = 0 ] || bad "exit $r: $(cat "$T/ft.out")"
[ -e "$S/ran" ] || bad "did not run its command"
[ ! -e "$S/fullseen" ] || bad "marked the lock as a full-tier run"
tail -n 1 "$S/daily-results" 2>/dev/null | grep -q "^DAILY PASS $head " || bad "daily-results: $(cat "$S/daily-results" 2>&1)"
[ ! -e "$S/daily.pid" ] || bad "daily.pid left after it ended: $(cat "$S/daily.pid")"
nores; nowork; rm -f "$S/ran"

CASE=4-red
FULLTIER_CHECK_CMD='exit 1' ft
until_ 30 gone "$FP" || bad "did not end"
rcof "$FP"; r=$?; [ $r = 1 ] || bad "exit $r, want 1: $(cat "$T/ft.out")"
tail -n 1 "$S/daily-results" 2>/dev/null | grep -q "^DAILY FAIL $head " || bad "daily-results: $(cat "$S/daily-results" 2>&1)"
nores; nowork

CASE=5-warn
case $(date +%H) in
0[0-3]) echo "5-warn skipped: before 04:00 the line never shows" ;;
*)
	rm -f "$R/.git/kaagaz-scans-all.stamp"
	w=$(cd "$R" && . scripts/internal/fullwarn.sh && dailywarn_line)
	case $w in *"no green daily self-test pass today (last never; DAILY FAIL $head "*) ;; *) bad "the line: $w" ;; esac
	date +%Y-%m-%d >"$R/.git/kaagaz-scans-all.stamp"
	w=$(cd "$R" && . scripts/internal/fullwarn.sh && dailywarn_line)
	[ -z "$w" ] || bad "a line with today's stamp: $w" ;;
esac
CASE=6-tidy
(cd "$R" && printf '#!/bin/sh\necho "$* held=$(cat "$KAAGAZ_CHECK_LOCK/pid" 2>/dev/null) records=$(grep -c . "$KAAGAZ_FULLTIER_DIR/daily-results")" >>"$KAAGAZ_FULLTIER_DIR/tidy.ran"\n' >scripts/tidy && chmod +x scripts/tidy && git add scripts/tidy && git commit -q -m tidy)
n0=$(grep -c . "$S/daily-results")
ft; until_ 30 gone "$FP" || bad "did not end"
rcof "$FP"; r=$?; [ $r = 0 ] || bad "exit $r: $(cat "$T/ft.out")"
grep -q "^ held=[0-9]" "$S/tidy.ran" 2>/dev/null || bad "tidy (report only, no --clean) did not run under the lock: $(cat "$S/tidy.ran" 2>&1)"
grep -q "records=$((n0 + 1))\$" "$S/tidy.ran" 2>/dev/null || bad "tidy ran before the record: $(cat "$S/tidy.ran" 2>&1)"
nores; nowork
CASE=7-env
# The job never sees fulltier's own FULLTIER_WT, FULLTIER_SHA or FULLTIER_DAILY: a self-test it runs that starts
# a copy of fulltier would otherwise take the live checkout as its own and remove it at its end (2026-12-17).
FULLTIER_CHECK_CMD='env | grep -E "^FULLTIER_(WT|SHA|DAILY)=" >"$KAAGAZ_FULLTIER_DIR/envleak"; :' ft
until_ 30 gone "$FP" || bad "did not end"
rcof "$FP"; r=$?; [ $r = 0 ] || bad "exit $r: $(cat "$T/ft.out")"
[ -e "$S/envleak" ] || bad "did not run its command"
[ ! -s "$S/envleak" ] || bad "the job saw: $(tr '\n' ' ' <"$S/envleak")"
nores; nowork
[ $fails = 0 ] || { echo "fulltier_daily_test: $fails failed"; exit 1; }
echo "fulltier_daily_test: ok"
