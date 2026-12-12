#!/usr/bin/env bash
# Self-contained test of scripts/tidy --gobuild's wait for the check lock and its kill of lsof
# (Machinery, 2026-12-12), on a stand-in TMPDIR and a private check lock:
#   1. lock busy: it waits in the fair queue with a class-1 ticket (ahead of an older class-2 one),
#      removes nothing while it waits, and sweeps once the lock is free;
#   2. a TERM while queued: exits, leaves no ticket, removes nothing, the holder's lock untouched;
#   3. lsof's pid turns into another process (start time and command, as ps reports them) before
#      the timeout kill or a TERM: that pid is never killed.
# Pids are reused at random, so (3) changes what ps reports for the pid with a ps stub on PATH.
# It kills only the pids it recorded.
set -eu
unset CHECK_LOCKED CHECK_NOLOCK LOCK KAAGAZ_CHECK_LOCK KAAGAZ_LAND_RUNS KAAGAZ_LAND_LOG LOCK_TICKET LOCK_ARRIVAL
ROOT=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
. "$ROOT/scripts/internal/gitenv.sh" || exit 2
. "$ROOT/scripts/internal/absent.sh" || exit 2
absent_self "$0" tidy
REAL_LSOF=$(command -v lsof) || { echo "FAIL: no lsof"; exit 1; }
REAL_PS=$(command -v ps) || { echo "FAIL: no ps"; exit 1; }
T=$(CDPATH= cd -- "$(mktemp -d)" && pwd -P)
PIDS=()
cleanup() {
	local p
	for p in "${PIDS[@]+"${PIDS[@]}"}"; do kill -9 "$p" 2>/dev/null || :; wait "$p" 2>/dev/null || :; done
	[ ! -s "$T/lsof.pid" ] || kill -9 "$(cat "$T/lsof.pid")" 2>/dev/null || :
	rm -rf "$T"
}
trap cleanup EXIT
CASE=""
fail() { echo "FAIL: $CASE: $*"; exit 1; }
export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_SYSTEM=/dev/null GIT_AUTHOR_NAME=t GIT_AUTHOR_EMAIL=t@x GIT_COMMITTER_NAME=t GIT_COMMITTER_EMAIL=t@x
export KAAGAZ_CHECK_LOCK="$T/kaagaz-check.lock" KAAGAZ_LAND_RUNS="$T/runs.log"
Q="$KAAGAZ_CHECK_LOCK.q"
R="$T/repo"; git init -q -b editor "$R"; (cd "$R" && git commit -q --allow-empty -m base)
TD="$T/td"; mkdir -p "$TD"
fill() { rm -rf "$TD/go-build111"; mkdir -p "$TD/go-build111/sub"; echo x >"$TD/go-build111/sub/f"; touch -t 202001010000 "$TD/go-build111"; }
run() { (cd "$R" && exec env TMPDIR="$TD/" TIDY_GUESTS=0 TIDY_WT_ROOTS= GB_LOCK_POLL=1 "$ROOT/scripts/tidy" "$@"); } # $! of "run ... &" is tidy
ticket() { # ticket CLASS ARRIVAL PID: a queue ticket as lock.sh writes it
	mkdir -p "$Q"; LC_ALL=C TZ=UTC "$REAL_PS" -o lstart= -p "$3" >"$Q/$1$2.$3"
}
waitgone() { local i; for i in $(seq 1 "$2"); do kill -0 "$1" 2>/dev/null || return 0; sleep 0.1; done; return 1; }

# 1. busy lock: queued as class 1, ahead of an older class-2 waiter; sweeps once the lock is free
CASE="queued while busy"; fill
sleep 600 & holder=$!; PIDS+=("$holder")
sleep 600 & other=$!; PIDS+=("$other")
mkdir "$KAAGAZ_CHECK_LOCK"; echo "$holder" >"$KAAGAZ_CHECK_LOCK/pid"
ticket 2 1000000000000000000 "$other" # a class-2 waiter that came long before
run --gobuild >"$T/out1" 2>&1 & tp=$!; PIDS+=("$tp")
for _ in $(seq 1 50); do ls "$Q" 2>/dev/null | grep -qE '^1[0-9]{19}\.[0-9]+$' && break; sleep 0.1; done
ls "$Q" 2>/dev/null | grep -qE '^1[0-9]{19}\.[0-9]+$' || fail "no class-1 ticket in the queue: $(ls "$Q" 2>/dev/null) $(cat "$T/out1")"
sleep 1.5
kill -0 "$tp" 2>/dev/null || fail "did not wait: $(cat "$T/out1")"
[ -d "$TD/go-build111" ] || fail "removed while another process held the lock"
[ "$(cat "$KAAGAZ_CHECK_LOCK/pid")" = "$holder" ] || fail "the holder's lock changed"
grep -q 'waiting in the queue' "$T/out1" || fail "no waiting line: $(cat "$T/out1")"
kill -9 "$holder"; wait "$holder" 2>/dev/null || :; rm -rf "$KAAGAZ_CHECK_LOCK" # the holder is done
waitgone "$tp" 100 || fail "still waiting once the lock was free (the class-2 waiter went first?): $(cat "$T/out1")"
wait "$tp" || fail "exit $?: $(cat "$T/out1")"
grep -q '^go-build: removed 1 ' "$T/out1" || fail "no removed line: $(cat "$T/out1")"
[ ! -e "$TD/go-build111" ] || fail "go-build111 kept"
[ ! -e "$KAAGAZ_CHECK_LOCK" ] || fail "lock left behind"
[ -e "$Q/21000000000000000000.$other" ] || fail "the class-2 waiter's ticket was touched"
! ls "$Q" | grep -q '^1' || fail "its ticket was left: $(ls "$Q")"
rm -rf "$Q"

# 2. TERM while queued: no ticket left, nothing removed, the lock is the holder's still
CASE="stopped while queued"; fill
sleep 600 & holder=$!; PIDS+=("$holder")
mkdir "$KAAGAZ_CHECK_LOCK"; echo "$holder" >"$KAAGAZ_CHECK_LOCK/pid"
run --gobuild >"$T/out2" 2>&1 & tp=$!; PIDS+=("$tp")
for _ in $(seq 1 50); do ls "$Q" 2>/dev/null | grep -q '^1' && break; sleep 0.1; done
tk=$(ls "$Q" 2>/dev/null | grep '^1' | head -1) || :
[ -n "$tk" ] || fail "never queued: $(cat "$T/out2")"
kill -TERM "${tk##*.}"
waitgone "$tp" 50 || fail "did not stop on TERM"
! ls "$Q" 2>/dev/null | grep -q '^1' || fail "ticket left after TERM: $(ls "$Q")"
[ -d "$TD/go-build111" ] || fail "removed after a TERM while queued"
[ "$(cat "$KAAGAZ_CHECK_LOCK/pid")" = "$holder" ] || fail "the holder's lock changed"
kill -9 "$holder"; wait "$holder" 2>/dev/null || :; rm -rf "$KAAGAZ_CHECK_LOCK" "$Q"

# 3. lsof's pid is another process by the time of the kill: never killed
mkdir -p "$T/bin"
cat >"$T/bin/lsof" <<EOF
#!/usr/bin/env bash
echo \$\$ >"$T/lsof.pid"
while :; do sleep 0.2; done
EOF
cat >"$T/bin/ps" <<EOF
#!/usr/bin/env bash
# after "$T/flip" exists, ps reports lsof's pid as an unrelated process (start time and command)
if [ -e "$T/flip" ] && [ -s "$T/lsof.pid" ]; then
	for a in "\$@"; do
		if [ "\$a" = "\$(cat "$T/lsof.pid")" ]; then echo "Thu Jan  1 00:00:00 1970 /usr/libexec/unrelated"; exit 0; fi
	done
fi
exec "$REAL_PS" "\$@"
EOF
chmod +x "$T/bin/lsof" "$T/bin/ps"
for how in timeout term; do
	CASE="pid reused before the $how kill"; fill; rm -f "$T/flip" "$T/lsof.pid"
	(cd "$R" && exec env PATH="$T/bin:$PATH" TMPDIR="$TD/" TIDY_GUESTS=0 TIDY_WT_ROOTS= GB_LSOF_TIMEOUT=3 "$ROOT/scripts/tidy" --gobuild --dry) >"$T/out3" 2>&1 & tp=$!; PIDS+=("$tp")
	for _ in $(seq 1 50); do [ -s "$T/lsof.pid" ] && break; sleep 0.1; done
	[ -s "$T/lsof.pid" ] || fail "lsof stub never ran: $(cat "$T/out3")"
	lp=$(cat "$T/lsof.pid")
	sleep 0.5 # tidy has read lsof's start time and command
	touch "$T/flip"
	sleep 0.3 # a poll or more with the pid now "another process"
	[ "$how" = timeout ] || kill -TERM "$tp"
	waitgone "$tp" 80 || fail "tidy did not end: $(cat "$T/out3")"
	kill -0 "$lp" 2>/dev/null || fail "killed pid $lp though ps showed another process there: $(cat "$T/out3")"
	kill -9 "$lp" 2>/dev/null || :; rm -f "$T/lsof.pid"
	[ -d "$TD/go-build111" ] || fail "--dry removed go-build111"
done
# the same hung lsof, its pid still itself: killed at the timeout
CASE="hung lsof, same process"; fill; rm -f "$T/flip" "$T/lsof.pid"
(cd "$R" && exec env PATH="$T/bin:$PATH" TMPDIR="$TD/" TIDY_GUESTS=0 TIDY_WT_ROOTS= GB_LSOF_TIMEOUT=1 "$ROOT/scripts/tidy" --gobuild --dry) >"$T/out4" 2>&1 & tp=$!; PIDS+=("$tp")
waitgone "$tp" 60 || fail "tidy did not end: $(cat "$T/out4")"
lp=$(cat "$T/lsof.pid" 2>/dev/null) || fail "lsof stub never ran"
waitgone "$lp" 10 || fail "the hung lsof (pid $lp) was not killed: $(cat "$T/out4")"
grep -q 'lsof did not finish' "$T/out4" || fail "no timeout line: $(cat "$T/out4")"
echo "PASS tidy_gobuild_queue_test"
