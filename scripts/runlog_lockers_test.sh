#!/usr/bin/env bash
# Self-test: every other taker of the check lock leaves one line in land's run log per hold, written
# while it still holds the lock (machinery lead 2026-12-09: the full tier held the lock 48 min and the
# log showed nothing). scripts/fulltier ("full") and scripts/review-speed ("speed") through lock.sh's
# lock_runline; scripts/check fast its own six-field "check-direct" line, none under scripts/land.
#   1 full       fulltier PASS, FAIL, and a TERM and an INT mid-run: one line each, "full", the short
#                sha tested, pass | fail | stopped; the lock is gone after
#   2 fullwait   fulltier stopped while it waits for a held lock: no line, no ticket
#   3 speed      review-speed: one line per hold ("speed", the branch, the set: b, then idle); a red
#                build writes "build"; an INT mid-run writes its line and drops the lock
#   4 check      a bare check fast writes exactly one line on a red and on an INT (fail, stopped);
#                under land (CHECK_LOCKED=1) none
#   5 nopath     no line holds a path (the log goes into git)
#   6 landrate   landrate prints the same with and without full and speed lines
# Throwaway repositories, a lock and run log of their own, stand-ins for go and for the full check.
set -u
unset CHECK_LOCKED CHECK_NOLOCK CHECK_LOCK_BAIL LOCK KAAGAZ_CHECK_LOCK KAAGAZ_BTEST_LOCK KAAGAZ_LAND_LOG KAAGAZ_LAND_RUNS LOCK_TICKET LOCK_ARRIVAL \
	KAAGAZ_FULLTIER_DIR FULLTIER_CHECK_CMD FULLTIER_TIMEOUT FULLTIER_LOCK_WAIT FULLTIER_DEADLINE FULLTIER_POLL FULLTIER_WT FULLTIER_SHA UNLOCKED
ROOT=$(cd "$(dirname "$0")/.." && pwd)
. "$ROOT/scripts/internal/gitenv.sh" || exit 2
. "$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)/internal/absent.sh" || exit 2 # what the public tree leaves out
T=$(mktemp -d)
pids=""
cleanup() { local p; for p in $pids; do kill -KILL "$p" 2>/dev/null; done; chmod -R u+w "$T" 2>/dev/null; rm -rf "$T" 2>/dev/null || :; }
trap cleanup EXIT
export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_SYSTEM=/dev/null GIT_AUTHOR_NAME=t GIT_AUTHOR_EMAIL=t@x GIT_COMMITTER_NAME=t GIT_COMMITTER_EMAIL=t@x
export TMPDIR="$T/tmp" GOWORK=off; mkdir -p "$TMPDIR"
export KAAGAZ_CHECK_LOCK="$T/check.lock" KAAGAZ_LAND_RUNS="$T/runs.log" KAAGAZ_FULLTIER_DIR="$T/state"
fails=0
bad() { echo "FAIL [$CASE]: $*"; fails=$((fails + 1)); }
n() { wc -l <"$KAAGAZ_LAND_RUNS" 2>/dev/null | tr -d ' ' || echo 0; }
ts() { [[ $1 =~ ^20[0-9]{2}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}[+-][0-9]{4}$ ]]; }
last() { # last KIND BRANCH DETAIL: the log's last line has these seven fields
	local l a b k br d w h x
	l=$(tail -n 1 "$KAAGAZ_LAND_RUNS" 2>/dev/null)
	IFS=$'\t' read -r a b k br d w h x <<<"$l"
	ts "$a" && ts "$b" && [ "$k" = "$1" ] && [ "$br" = "$2" ] && [ "$d" = "$3" ] && [ -z "$x" ] &&
		[[ $w =~ ^[0-9]+$ ]] && [[ $h =~ ^[0-9]+$ ]] || bad "last line: '$l' (want $1 $2 $3)"
}
# sigok CMD...: as from a shell's foreground (a background job of this script starts with SIGINT ignored)
sigok() { exec perl -e '$SIG{INT} = "DEFAULT"; exec @ARGV' "$@"; }
until_() { local i; for i in $(seq 1 $(($1 * 10))); do "${@:2}" && return 0; sleep 0.1; done; return 1; }
nolock() { [ ! -e "$KAAGAZ_CHECK_LOCK" ] && [ -z "$(ls "$KAAGAZ_CHECK_LOCK.q" 2>/dev/null)" ] || bad "lock or ticket left: $(ls -R "$KAAGAZ_CHECK_LOCK"* 2>&1)"; }

R="$T/repo"
git init -q -b editor "$R"
(
	cd "$R"
	mkdir -p scripts/internal testrig ui
	cp "$ROOT/scripts/review-speed" "$ROOT/scripts/check" scripts/; absent_cp runlog_lockers_test scripts fulltier
	cp "$ROOT/scripts/internal/lock.sh" "$ROOT/scripts/internal/gitenv.sh" scripts/internal/
	printf 'module t\n\ngo 1.21\n' >go.mod
	printf 'package p\n\nimport (\n\t"os"\n\t"testing"\n\t"time"\n)\n\nfunc TestP(t *testing.T) {\n\tif os.Getenv("RED") != "" {\n\t\tt.Fatal("red")\n\t}\n\tif g := os.Getenv("GATE"); g != "" {\n\t\tos.WriteFile(g+".started", nil, 0o644)\n\t\tfor i := 0; i < 600; i++ {\n\t\t\ttime.Sleep(100 * time.Millisecond)\n\t\t}\n\t}\n}\n' >p_test.go
	git add . && git commit -q -m base
)
short=$(git -C "$R" rev-parse --short HEAD)

skipped=""
if absent_skip runlog_lockers_test "cases 1-full and 2-fullwait" fulltier; then skipped="$skipped 1 2"; else
	# ---- 1. scripts/fulltier: pass, fail, TERM and INT mid-run ----
	CASE=1-full
	ft() { (cd "$R" && FULLTIER_CHECK_CMD="$1" exec scripts/fulltier) >"$T/ft.out" 2>&1; }
	ft 'exit 0' || bad "pass: exit $?: $(cat "$T/ft.out")"
	[ "$(n)" = 1 ] || bad "pass: want one line: $(cat "$KAAGAZ_LAND_RUNS" 2>&1)"
	last full "$short" pass
	nolock
	ft 'exit 3'; [ $? = 1 ] || bad "fail: exit: $(cat "$T/ft.out")"
	[ "$(n)" = 2 ] || bad "fail: want two lines: $(cat "$KAAGAZ_LAND_RUNS")"
	last full "$short" fail
	for sig in TERM INT; do
		before=$(n)
		(cd "$R" && FULLTIER_CHECK_CMD='touch "$KAAGAZ_FULLTIER_DIR/running"; sleep 60' sigok scripts/fulltier) >"$T/ft.out" 2>&1 &
		p=$!; pids="$pids $p"
		until_ 20 test -e "$KAAGAZ_FULLTIER_DIR/running" || bad "$sig: the stand-in never started: $(cat "$T/ft.out")"
		kill -"$sig" "$p"
		until_ 20 eval '! kill -0 '"$p"' 2>/dev/null' || bad "$sig: fulltier still running"
		rm -f "$KAAGAZ_FULLTIER_DIR/running"
		[ "$(n)" = $((before + 1)) ] || bad "$sig: want one more line: $(cat "$KAAGAZ_LAND_RUNS")"
		last full "$short" stopped
		nolock
	done

	# ---- 2. fulltier stopped while it waits for the lock: no line ----
	CASE=2-fullwait
	sleep 300 & holder=$!; pids="$pids $holder"
	mkdir "$KAAGAZ_CHECK_LOCK"; echo $holder >"$KAAGAZ_CHECK_LOCK/pid"
	before=$(n)
	(cd "$R" && FULLTIER_CHECK_CMD='exit 0' exec scripts/fulltier) >"$T/ft.out" 2>&1 &
	p=$!; pids="$pids $p"
	until_ 10 eval 'ls "$KAAGAZ_CHECK_LOCK.q" 2>/dev/null | grep -q "\.$p\$"' || bad "no ticket: $(cat "$T/ft.out")"
	kill -TERM "$p"
	until_ 20 eval '! kill -0 '"$p"' 2>/dev/null' || bad "still waiting after TERM"
	[ "$(n)" = "$before" ] || bad "a line without the lock: $(tail -n 1 "$KAAGAZ_LAND_RUNS")"
	kill "$holder" 2>/dev/null; wait "$holder" 2>/dev/null; rm -rf "$KAAGAZ_CHECK_LOCK"
	nolock
fi

# ---- 3. scripts/review-speed with a stand-in go ----
CASE=3-speed
mkdir -p "$T/bin"
cat >"$T/bin/go" <<'EOF'
#!/bin/sh
case "$1 $2" in
"env GOROOT") echo /nonexistent ;;
"test -c")
	[ -z "${SPEED_RED:-}" ] || exit 1
	printf '#!/bin/sh\n[ -z "${SPEED_GATE:-}" ] || { touch "$SPEED_GATE.started"; i=0; while [ ! -e "$SPEED_GATE" ] && [ $i -lt 600 ]; do sleep 0.1; i=$((i+1)); done; }\necho "REVIEWSPEED {}"\n' >"$4"
	chmod +x "$4" ;;
"test -v") echo "IDLECOST {}" ;;
esac
exit 0
EOF
chmod +x "$T/bin/go"
speed() { (cd "$R" && PATH="$T/bin:$PATH" QUIET=100000 OUT="$T/speed" exec scripts/review-speed b 1) >"$T/speed.out" 2>&1; }
git -C "$R" checkout -q -b speed-br
before=$(n)
speed || bad "speed: exit $?: $(cat "$T/speed.out")"
[ "$(n)" = $((before + 2)) ] || bad "speed: want two lines (b, idle): $(tail -n 3 "$KAAGAZ_LAND_RUNS")"
[ "$(tail -n 2 "$KAAGAZ_LAND_RUNS" | cut -f3-5 | tr '\t\n' ' ')" = "speed speed-br b speed speed-br idle " ] ||
	bad "speed lines: $(tail -n 2 "$KAAGAZ_LAND_RUNS")"
nolock
before=$(n)
SPEED_RED=1 speed && bad "red build: exit 0"
[ "$(n)" = $((before + 1)) ] || bad "red build: want one line: $(tail -n 2 "$KAAGAZ_LAND_RUNS")"
last speed speed-br build
nolock
before=$(n)
(cd "$R" && PATH="$T/bin:$PATH" QUIET=100000 OUT="$T/speed2" SPEED_GATE="$T/gate" sigok scripts/review-speed b 1) >"$T/speed.out" 2>&1 &
p=$!; pids="$pids $p"
until_ 30 test -e "$T/gate.started" || bad "INT: the run never started: $(cat "$T/speed.out")"
kill -INT "$p"; sleep 0.5; touch "$T/gate"
until_ 20 eval '! kill -0 '"$p"' 2>/dev/null' || bad "INT: still running"
[ "$(n)" = $((before + 1)) ] || bad "INT: want one line: $(tail -n 2 "$KAAGAZ_LAND_RUNS")"
last speed speed-br b
nolock
UNLOCKED=1 speed || bad "UNLOCKED: exit $?"
[ "$(n)" = $((before + 1)) ] || bad "UNLOCKED wrote a line: $(tail -n 1 "$KAAGAZ_LAND_RUNS")"
git -C "$R" checkout -q editor

# ---- 4. scripts/check fast: a red and an INT write one line each; under land none ----
CASE=4-check
check6() { # check6 OUTCOME: the last line is check-direct, editor, OUTCOME, seconds
	awk -F'\t' -v o="$1" 'NF == 6 && $3 == "check-direct" && $4 == "editor" && $5 == o && $6 ~ /^[0-9]+$/ { ok = 1 } END { exit !ok }' \
		<<<"$(tail -n 1 "$KAAGAZ_LAND_RUNS")" || bad "want check-direct $1: $(tail -n 1 "$KAAGAZ_LAND_RUNS")"
}
before=$(n)
(cd "$R" && RED=1 exec scripts/check fast) >"$T/check.out" 2>&1 && bad "red: exit 0"
[ "$(n)" = $((before + 1)) ] || bad "red: want one line: $(tail -n 2 "$KAAGAZ_LAND_RUNS")"
check6 fail
nolock
before=$(n)
(cd "$R" && GATE="$T/cgate" sigok scripts/check fast) >"$T/check.out" 2>&1 &
p=$!; pids="$pids $p"
until_ 60 test -e "$T/cgate.started" || bad "INT: the test never started: $(cat "$T/check.out")"
kill -INT "$p"
until_ 30 eval '! kill -0 '"$p"' 2>/dev/null' || bad "INT: still running"
[ "$(n)" = $((before + 1)) ] || bad "INT: want one line: $(tail -n 2 "$KAAGAZ_LAND_RUNS")"
check6 stopped
nolock
before=$(n)
(cd "$R" && CHECK_LOCKED=1 exec scripts/check fast) >"$T/check.out" 2>&1 || bad "under land: exit $?: $(tail -5 "$T/check.out")"
[ "$(n)" = "$before" ] || bad "under land wrote a line: $(tail -n 1 "$KAAGAZ_LAND_RUNS")"

# ---- 5. no path in any line ----
CASE=5-nopath
grep -F -e "$T" -e "$HOME" -e /private/ "$KAAGAZ_LAND_RUNS" && bad "a path in the log"
awk -F'\t' '{ for (i = 1; i <= NF; i++) if ($i ~ /^\//) bad = 1 } END { exit bad }' "$KAAGAZ_LAND_RUNS" || bad "a field starts with /"

if absent_skip runlog_lockers_test "case 6-landrate" landrate; then skipped="$skipped 6"; else
	# ---- 6. landrate skips full and speed lines ----
	CASE=6-landrate
	L="$T/lr.log" L2="$T/lr2.log"
	{
		printf '2026-12-08T06:10:00+0000\t2026-12-08T06:20:00+0000\tbr\tcheck\t0\t600\t1\n'
		printf '2026-12-08T06:30:00+0000\t2026-12-08T06:40:00+0000\tbr\tlanded\t0\t600\t1\n'
		printf '2026-12-08T06:50:00+0000\t2026-12-08T06:55:00+0000\tn1\tlanded\t0\t300\t1\tnotes\n'
	} >"$L"
	{
		printf '2026-12-08T04:00:00+0000\t2026-12-08T04:48:00+0000\tfull\tabc1234\tpass\t0\t2880\n'
		printf '2026-12-08T05:00:00+0000\t2026-12-08T05:01:00+0000\tspeed\tbr\tb\t3\t60\n'
		sed -n 1,2p "$L"
		printf '2026-12-08T06:45:00+0000\t2026-12-08T06:45:00+0000\tfull\tabc1234\tskipped\t10800\t0\n'
		printf '2026-12-08T06:46:00+0000\t2026-12-08T06:47:00+0000\tspeed\tbr\tidle\t0\t60\n'
		sed -n 3p "$L"
		printf '2026-12-08T07:00:00+0000\t2026-12-08T07:30:00+0000\tfull\tdef5678\tstopped\t0\t1800\n'
	} >"$L2"
	a=$(cd "$R" && KAAGAZ_LAND_RUNS="$L" KAAGAZ_LAND_LOG="$T/none.log" python3 "$ROOT/scripts/landrate" 2>&1)
	b=$(cd "$R" && KAAGAZ_LAND_RUNS="$L2" KAAGAZ_LAND_LOG="$T/none.log" python3 "$ROOT/scripts/landrate" 2>&1)
	[ "$a" = "$b" ] || bad "landrate differs: '$a' vs '$b'"
	grep -q 'check fast 1, first try 0/1' <<<"$a" || bad "landrate: $a"
fi

[ $fails = 0 ] || exit 1
if [ -n "$skipped" ]; then set -- $skipped; echo "runlog_lockers: PASS (6 cases, $# skipped:$skipped)"; exit 0; fi
echo "runlog_lockers: fulltier and review-speed log each hold, check fast logs once (none under land); landrate skips them"
