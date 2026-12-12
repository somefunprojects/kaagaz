#!/usr/bin/env bash
# Reviewer test (mach/land-xs-rev1, BIG): scripts/land --withdraw reads land_live once into a pipe
# (`done < <(land_live)`), then waits up to LAND_WITHDRAW_WAIT (75 s) per matching land without
# re-checking land_rec_live "$r.who" before acting on the next buffered entry, and deletes every
# ticket matching *.$p without checking that the ticket's recorded start time matches the land's.
#
# When branch A has two queued lands (first, second) and the second ends while --withdraw waits for
# the first to finish its poll sleep, --withdraw still writes second's .gate, deletes a ticket in
# $LOCK.q whose pid is second's but whose lstart belongs to another process (reused PID), and
# claims it withdrew the already-ended second land.
set -eu
unset CHECK_LOCKED CHECK_NOLOCK CHECK_LOCK_BAIL LOCK KAAGAZ_CHECK_LOCK KAAGAZ_LAND_LOG KAAGAZ_LAND_RUNS KAAGAZ_LAND_TREE LOCK_TICKET LOCK_ARRIVAL LAND_DETACHED LAND_FOREGROUND LAND_LOCK_POLL LAND_OUT LAND_WITHDRAW_WAIT
ROOT=$(cd "$(dirname "$0")/.." && pwd)
. "$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)/internal/gitenv.sh" || exit 2
T=$(mktemp -d)
cleanup() { # kill only PIDs this test started
	local p
	for p in $(cat "$T/pids" $(find "$T" -path '*/kaagaz-land-out/*.pid') 2>/dev/null); do kill -KILL "$p" 2>/dev/null || :; done
	chmod -R u+w "$T" 2>/dev/null || :
	rm -rf "$T" 2>/dev/null || :
}
trap cleanup EXIT
export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_SYSTEM=/dev/null GIT_AUTHOR_NAME=t GIT_AUTHOR_EMAIL=t@x GIT_COMMITTER_NAME=t GIT_COMMITTER_EMAIL=t@x
export TMPDIR="$T/tmp" GOWORK=off LAND_WITHDRAW_WAIT=15; mkdir -p "$TMPDIR"

M="$T/main"
export RAN="$T/ran" GATE="$T/gate" KAAGAZ_CHECK_LOCK="$T/check.lock" KAAGAZ_LAND_RUNS="$T/runs.log" KAAGAZ_LAND_LOG="$T/fail.log"
Q="$KAAGAZ_CHECK_LOCK.q"
mkdir -p "$GATE"; : >"$RAN"
git init -q -b editor "$M"
(
	cd "$M"
	mkdir -p scripts/internal notes
	cp "$ROOT/scripts/land" scripts/
	cp "$ROOT/scripts/internal/lock.sh" "$ROOT/scripts/internal/gitenv.sh" scripts/internal/
	printf '#!/bin/sh\necho "full $WHO" >>"$RAN"\nwhile [ ! -e "$GATE/$WHO" ] && kill -0 $PPID 2>/dev/null; do sleep 0.1; done\nexit 0\n' >scripts/check
	chmod +x scripts/check
	printf '# NEXT\n' >notes/NEXT.md; printf '# CHECK\n' >notes/CHECK.md; echo a >a.txt
	git add . && git commit -q -m base
)
git -C "$M" worktree add -q -b A "$T/A" editor
(cd "$T/A" && echo A >own.txt && git add own.txt && git commit -q -m A)

until_() { local n=$(($1 * 10)); shift; while [ $n -gt 0 ]; do "$@" && return 0; sleep 0.1; n=$((n - 1)); done; return 1; }
live_who_count() {
	local n=0 f
	for f in "$M/.git/kaagaz-land-out"/*.who; do [ -f "$f" ] && n=$((n + 1)); done
	[ "$n" -ge 2 ]
}

# Hold the check lock so both lands of A queue and enter their poll sleep (LAND_LOCK_POLL=4).
sleep 300 & holder=$!; echo "$holder" >>"$T/pids"
mkdir "$KAAGAZ_CHECK_LOCK"; echo "$holder" >"$KAAGAZ_CHECK_LOCK/pid"

(cd "$T/A" && WHO=A1 LAND_LOCK_POLL=4 exec scripts/land) >"$T/A1.out" 2>&1 &
c1=$!; echo "$c1" >>"$T/pids"
(cd "$T/A" && WHO=A2 LAND_LOCK_POLL=4 exec scripts/land) >"$T/A2.out" 2>&1 &
c2=$!; echo "$c2" >>"$T/pids"

until_ 10 live_who_count || { echo "SETUP FAIL: two .who files did not appear"; exit 1; }
until_ 10 grep -q 'waiting for the check lock' "$T/A1.out" || { echo "SETUP FAIL: A1 not sleeping"; exit 1; }
until_ 10 grep -q 'waiting for the check lock' "$T/A2.out" || { echo "SETUP FAIL: A2 not sleeping"; exit 1; }
# Glob order matches land_live's `for f in "$(land_rec_dir)"/*.who`:
whos=()
for f in "$M/.git/kaagaz-land-out"/*.who; do whos+=("$f"); done
r1=${whos[0]%.who}
r2=${whos[1]%.who}
p1=$(cut -f1 "${whos[0]}")
p2=$(cut -f1 "${whos[1]}")

until_ 10 eval 'ls "$Q" 2>/dev/null | grep -qE "^[012][0-9]{19}\.'"$p1"'$"' || { echo "SETUP FAIL: p1 has no ticket"; exit 1; }
until_ 10 eval 'ls "$Q" 2>/dev/null | grep -qE "^[012][0-9]{19}\.'"$p2"'$"' || { echo "SETUP FAIL: p2 has no ticket"; exit 1; }

# Start withdraw in the background; once it takes r1.gate it has already buffered r2 in land_live
# and is waiting up to ~4 s for p1's poll sleep to end.
(cd "$M" && scripts/land --withdraw A) >"$T/w.out" 2>&1 &
wp=$!; echo "$wp" >>"$T/pids"
until_ 10 test -e "$r1.gate" || { echo "SETUP FAIL: withdraw did not take r1.gate: $(cat "$T/w.out")"; exit 1; }

# Now p2 ends before withdraw ever reaches r2, and a ticket with pid p2 but a DIFFERENT start time
# (as from a reused PID belonging to another branch's land) sits in $Q.
kill -KILL "$p2" 2>/dev/null || :
until_ 5 eval '! kill -0 '"$p2"' 2>/dev/null || ps -o stat= -p '"$p2"' 2>/dev/null | grep -q Z' || { echo "SETUP FAIL: p2 did not die"; exit 1; }
for t in $(ls "$Q" 2>/dev/null | LC_ALL=C grep -E "^[012][0-9]{19}\.$p2\$"); do rm -f "$Q/$t"; done
foreign_ticket="$Q/20000000000000000001.$p2"
echo "Mon Jan  1 00:00:00 2024" >"$foreign_ticket"

wrc=0; wait "$wp" || wrc=$?
rm -rf "$KAAGAZ_CHECK_LOCK"; kill "$holder" 2>/dev/null || :; wait "$holder" 2>/dev/null || :
wait "$c1" 2>/dev/null || :; wait "$c2" 2>/dev/null || :

fails=0
bad() { echo "FAIL: $*"; fails=$((fails + 1)); }
[ ! -e "$r2.gate" ] || bad "withdraw wrote $r2.gate for already-ended land p2 ($p2)"
[ -e "$foreign_ticket" ] || bad "withdraw deleted a ticket with pid $p2 whose start time did not match r2 (reused-PID ticket)"
grep -q "withdrew A (pid $p2)" "$T/w.out" && bad "withdraw claimed to withdraw already-ended land p2 ($p2): $(cat "$T/w.out")"

[ "$fails" = 0 ] || exit 1
echo "PASS"
