#!/usr/bin/env bash
# Self-test: scripts/land NAME lands only the branch checked out, and scripts/land --withdraw BRANCH
# stops that branch's land, found through the lands' own records (kaagaz-land-out/*.who).
#   1 name      NAME not the branch checked out (another name, a prefix of it): exit 2 at once, one
#               line naming both, no ticket, no lock, no run line; NAME equal to it lands
#   2 queued    withdraw of a queued mach/a: its ticket goes, it stops (exit 0); mach/ab, mach_a and
#               mach/a.b (a prefix, the same mangled name, a dot) stay queued
#   3 none      withdraw of a branch with no land: exit 1, "no land of X is running"
#   4 reused    a record whose pid is now an unrelated live process (start time or command differ)
#               is never signalled: exit 1, the process lives
#   5 check     withdraw while the land holds the lock in its check: exit 0, says it stops after the
#               check; the check runs on, then the land stops, editor and the branch not moved
#   6 two       two lands of one branch: withdraw stops both
#   7 gate      a land whose gate a withdraw took (no signal reached it) stops at the gate, editor
#               untouched; a withdraw of a land past its gate ("moving") is refused (exit 1), no signal
#   8 clean     a land's record goes when it ends: landed, withdrawn, TERM while queued, run in the
#               foreground (its own base name too); its gate stays (one-shot; the 7-day sweep)
# Throwaway repository, the real land and lock.sh, a stub check that records "full WHO" and waits for
# $GATE/WHO; a lock of its own. Every case runs; every failure is named.
set -eu
unset GOFLAGS CHECK_LOCKED CHECK_NOLOCK CHECK_LOCK_BAIL LOCK KAAGAZ_CHECK_LOCK KAAGAZ_LAND_LOG KAAGAZ_LAND_RUNS KAAGAZ_LAND_TREE LOCK_TICKET LOCK_ARRIVAL LAND_DETACHED LAND_FOREGROUND LAND_LOCK_POLL LAND_OUT LAND_WITHDRAW_WAIT
ROOT=$(cd "$(dirname "$0")/.." && pwd)
. "$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)/internal/gitenv.sh" || exit 2
T=$(mktemp -d)
cleanup() { # every background process this test started, killed by the pid it recorded
	local p
	for p in $(cat "$T/pids" $(find "$T" -path '*/kaagaz-land-out/*.pid') 2>/dev/null); do kill -KILL "$p" 2>/dev/null || :; done
	chmod -R u+w "$T" 2>/dev/null; rm -rf "$T" 2>/dev/null || :
}
trap cleanup EXIT
export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_SYSTEM=/dev/null GIT_AUTHOR_NAME=t GIT_AUTHOR_EMAIL=t@x GIT_COMMITTER_NAME=t GIT_COMMITTER_EMAIL=t@x
export TMPDIR="$T/tmp" GOWORK=off LAND_WITHDRAW_WAIT=20; mkdir -p "$TMPDIR"
bad() { echo "FAIL [$CASE]: $*"; echo "$CASE" >>"$T/failed"; }

# setup CASE BRANCH...: $M on editor, a worktree $T/CASE/<key> per branch (key: the name with / as S, . as D),
# one commit of its own on each; a lock and run log of the case's own.
key() { printf '%s' "$1" | sed -e 's,/,S,g' -e 's,\.,D,g'; }
setup() {
	local b
	CASE=$1; shift
	M="$T/$CASE/main"
	export RAN="$T/$CASE/ran" GATE="$T/$CASE/gate" KAAGAZ_CHECK_LOCK="$T/$CASE/check.lock" KAAGAZ_LAND_RUNS="$T/$CASE/runs.log" KAAGAZ_LAND_LOG="$T/$CASE/fail.log"
	Q="$KAAGAZ_CHECK_LOCK.q"
	mkdir -p "$GATE"; : >"$T/$CASE/ran"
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
	for b in "$@"; do
		git -C "$M" worktree add -q -b "$b" "$T/$CASE/$(key "$b")" editor
		(cd "$T/$CASE/$(key "$b")" && echo "$b" >"own-$(key "$b").txt" && git add . && git commit -q -m "$b")
	done
}
# land BRANCH [WHO]: detached scripts/land on BRANCH from its worktree, polling every 0.1 s; WHO (the
# stub check's name, default the key) names the caller's pid (pid_WHO) and output ($T/CASE/WHO.out)
land() {
	local w=${2:-$(key "$1")}
	(cd "$T/$CASE/$(key "$1")" && WHO=$w LAND_LOCK_POLL=0.1 exec scripts/land) >"$T/$CASE/$w.out" 2>&1 &
	eval "pid_$w=$!"; echo $! >>"$T/pids"
}
pidof_() { eval "echo \$pid_$1"; }
lpid() { cat "$M/.git/kaagaz-land-out/"*".$(pidof_ "$1").pid" 2>/dev/null | head -1; }
until_() { local n=$(($1 * 10)); shift; while [ $n -gt 0 ]; do "$@" && return 0; sleep 0.1; n=$((n - 1)); done; return 1; }
ticket_of() { local p; p=$(lpid "$1") && [ -n "$p" ] && ls "$Q" 2>/dev/null | grep -E "^[012][0-9]{19}\.$p\$"; }
has_ticket() { [ -n "$(ticket_of "$1")" ]; }
finished() { local p; p=$(pidof_ "$1"); ! kill -0 "$p" 2>/dev/null || ps -o stat= -p "$p" | grep -q Z; }
alive() { local p; p=$(lpid "$1"); [ -n "$p" ] && kill -0 "$p" 2>/dev/null; }
holds() { [ "$(cat "$KAAGAZ_CHECK_LOCK/pid" 2>/dev/null)" = "$(lpid "$1")" ]; }
reap() { local r=0 p; p=$(pidof_ "$1"); finished "$1" || kill -KILL "$p" 2>/dev/null; wait "$p" 2>/dev/null || r=$?; eval "rc_$1=$r"; }
hold() { sleep 300 & holder=$!; echo $holder >>"$T/pids"; mkdir "$KAAGAZ_CHECK_LOCK"; echo $holder >"$KAAGAZ_CHECK_LOCK/pid"; }
unhold() { rm -rf "$KAAGAZ_CHECK_LOCK"; kill $holder 2>/dev/null || :; wait $holder 2>/dev/null || :; }
withdraw() { wrc=0; wout=$(cd "$M" && scripts/land --withdraw "$1" 2>&1) || wrc=$?; }

# 1. A name that is not the branch checked out is refused before anything queues.
setup 1-name mach/ab
(
	W="$T/$CASE/machSab"
	for n in mach/a other mach/abc; do
		rc=0; out=$(cd "$W" && scripts/land "$n" 2>&1) || rc=$?
		[ $rc = 2 ] || bad "scripts/land $n on mach/ab exited $rc: $out"
		[ "$(printf '%s\n' "$out" | wc -l | tr -d ' ')" = 1 ] && printf '%s' "$out" | grep -qF "$n" && printf '%s' "$out" | grep -qF mach/ab ||
			bad "not one line naming $n and mach/ab: $out"
	done
	[ ! -e "$KAAGAZ_CHECK_LOCK" ] && [ -z "$(ls "$Q" 2>/dev/null)" ] || bad "a lock or ticket after a refusal: $(ls "$Q" 2>/dev/null)"
	[ ! -s "$KAAGAZ_LAND_RUNS" ] || bad "a run line after a refusal: $(cat "$KAAGAZ_LAND_RUNS")"
	[ ! -s "$RAN" ] || bad "a check ran: $(cat "$RAN")"
	touch "$GATE/machSab"
	rc=0; out=$(cd "$W" && WHO=machSab scripts/land mach/ab 2>&1) || rc=$?
	[ $rc = 0 ] && [ "$(git -C "$M" rev-parse editor)" = "$(git -C "$M" rev-parse mach/ab)" ] || bad "scripts/land mach/ab on mach/ab did not land ($rc): $out"
) || bad "case crashed"

# 2. Withdraw of a queued land, beside branches whose names are a prefix, the same mangled name, a dot.
setup 2-queued mach/a mach/ab mach_a mach/a.b
(
	hold
	for b in mach/a mach/ab mach_a mach/a.b; do land "$b"; until_ 10 has_ticket "$(key "$b")" || bad "$b has no ticket"; done
	withdraw mach/a
	[ $wrc = 0 ] || bad "withdraw exited $wrc: $wout"
	printf '%s' "$wout" | grep -q 'withdrew mach/a' || bad "withdraw did not say so: $wout"
	until_ 10 finished machSa || bad "mach/a still running"
	has_ticket machSa && bad "mach/a's ticket is left: $(ls "$Q")"
	for k in machSab mach_a machSaDb; do alive "$k" && has_ticket "$k" || bad "$k was stopped too or lost its ticket: $(ls "$Q")"; done
	reap machSa
	unhold
	for b in mach/ab mach_a mach/a.b; do touch "$GATE/$(key "$b")"; done
	for k in machSab mach_a machSaDb; do until_ 30 finished "$k" || bad "$k did not finish"; done
	! grep -q 'full machSa$' "$RAN" || bad "mach/a was checked: $(cat "$RAN")"
	[ "$(grep -c full "$RAN")" = 3 ] || bad "not three checks: $(cat "$RAN")"
	[ -z "$(git -C "$M" log --format=%s editor | grep -x 'mach/a')" ] || bad "mach/a landed"
) || bad "case crashed"

# 3. No land of the branch.
setup 3-none A
(
	withdraw A
	[ $wrc = 1 ] && [ "$wout" = "land: no land of A is running" ] || bad "withdraw of nothing: $wrc: $wout"
	rc=0; out=$(cd "$M" && scripts/land --withdraw 2>&1) || rc=$?
	[ $rc = 2 ] || bad "--withdraw with no branch exited $rc: $out"
) || bad "case crashed"

# 4. Records whose pid is now someone else: a live sleep, recorded with another start time, or with
# its own start time but land's command. Neither is signalled.
setup 4-reused A
(
	o="$M/.git/kaagaz-land-out"; mkdir -p "$o"
	sleep 300 & s=$!; echo $s >>"$T/pids"
	st=$(LC_ALL=C TZ=UTC ps -o lstart= -p $s)
	printf '%s\t%s\t%s\t%s\n' $s "Mon Jan  1 00:00:00 2024" A "$(ps -o command= -p $s)" >"$o/A.111.aaaaaa.who"
	printf '%s\t%s\t%s\t%s\n' $s "$st" A "/bin/bash $M/scripts/land" >"$o/A.112.bbbbbb.who"
	withdraw A
	[ $wrc = 1 ] && printf '%s' "$wout" | grep -q 'no land of A is running' || bad "withdraw of a reused pid: $wrc: $wout"
	kill -0 $s 2>/dev/null || bad "the unrelated process was killed"
	[ ! -e "$o/A.111.aaaaaa.gate" ] && [ ! -e "$o/A.112.bbbbbb.gate" ] || bad "a gate was written for a stale record"
	kill $s 2>/dev/null || :
) || bad "case crashed"

# 5. Withdraw while the land holds the lock in its check: it says so, the check runs on, then it stops.
setup 5-check A
(
	land A
	until_ 10 grep -q 'full A' "$RAN" || bad "A's check did not start"
	holds A || bad "A does not hold the lock"
	e0=$(git -C "$M" rev-parse editor) b0=$(git -C "$M" rev-parse A)
	withdraw A
	[ $wrc = 0 ] || bad "withdraw exited $wrc: $wout"
	printf '%s' "$wout" | grep -q 'stops when the check ends' || bad "withdraw did not say it stops after the check: $wout"
	sleep 0.5
	alive A || bad "A stopped during its check"
	touch "$GATE/A"
	until_ 10 finished A || bad "A did not stop after its check"
	reap A
	[ "$rc_A" != 0 ] || bad "A exited 0: $(cat "$T/$CASE/A.out")"
	[ "$(git -C "$M" rev-parse editor)" = "$e0" ] || bad "editor moved"
	[ "$(git -C "$M" rev-parse A)" = "$b0" ] || bad "A's branch moved"
	[ ! -e "$KAAGAZ_CHECK_LOCK" ] || bad "the lock is left"
	[ "$(grep -c 'full A' "$RAN")" = 1 ] || bad "A checked again: $(cat "$RAN")"
) || bad "case crashed"

# 6. Two lands of one branch: the second is refused while the first is queued (one land a branch,
# mach/gate-dup); withdraw stops the one.
setup 6-two A
(
	hold
	land A A1; until_ 10 has_ticket A1 || bad "A1 has no ticket: $(ls "$Q")"
	land A A2; until_ 10 finished A2 || bad "A2 did not end"
	grep -q 'scripts/land --withdraw A first' "$T/$CASE/A2.out" || bad "A2 not refused as a second land of A: $(cat "$T/$CASE/A2.out")"
	withdraw A
	[ $wrc = 0 ] || bad "withdraw exited $wrc: $wout"
	[ "$(printf '%s\n' "$wout" | grep -c 'withdrew A')" = 1 ] || bad "not one withdrawn: $wout"
	until_ 10 finished A1 || bad "a land of A still runs"
	[ -z "$(ls "$Q")" ] || bad "tickets left: $(ls "$Q")"
	unhold
) || bad "case crashed"

# 7. The gate: taken by a withdraw that sent no signal, the land stops at it; taken by the land
# ("moving"), a withdraw is refused and sends nothing.
setup 7-gate A B
(
	land A
	until_ 10 grep -q 'full A' "$RAN" || bad "A's check did not start"
	r=$(grep -l "	A	" "$M/.git/kaagaz-land-out/"*.who | head -1); r=${r%.who}
	[ -n "$r" ] || bad "no record of A"
	echo withdraw >"$r.gate"
	e0=$(git -C "$M" rev-parse editor)
	touch "$GATE/A"
	until_ 10 finished A || bad "A did not end"
	reap A
	[ "$rc_A" != 0 ] && grep -q 'withdrawn' "$T/$CASE/A.out" || bad "A did not stop at the gate ($rc_A): $(cat "$T/$CASE/A.out")"
	[ "$(git -C "$M" rev-parse editor)" = "$e0" ] || bad "editor moved"
	hold
	land B
	until_ 10 has_ticket B || bad "B has no ticket"
	r=$(grep -l "	B	" "$M/.git/kaagaz-land-out/"*.who | head -1); r=${r%.who}
	echo moving >"$r.gate"
	withdraw B
	[ $wrc = 1 ] && printf '%s' "$wout" | grep -q 'cannot be stopped' || bad "withdraw past the gate: $wrc: $wout"
	alive B && has_ticket B || bad "B was signalled or lost its ticket"
	rm -f "$r.gate" # the stand-in "moving" gate would stop B at its own gate
	unhold
	touch "$GATE/B"
	until_ 30 finished B || bad "B did not finish"
	reap B
	[ "$rc_B" = 0 ] || bad "B did not land ($rc_B): $(cat "$T/$CASE/B.out")"
) || bad "case crashed"

# 8. Records go with their land, however it ends.
setup 8-clean A B C D
(
	o="$M/.git/kaagaz-land-out"
	left() { ls "$o" 2>/dev/null | grep -E '\.who$|^D\.[0-9]+\.[A-Za-z0-9]{6}$' || :; }
	touch "$GATE/A"; land A; until_ 30 finished A || bad "A did not finish"; reap A
	[ "$rc_A" = 0 ] || bad "A did not land ($rc_A)"
	hold
	land B; until_ 10 has_ticket B || bad "B has no ticket"
	withdraw B; [ $wrc = 0 ] || bad "withdraw B: $wrc: $wout"
	land C; until_ 10 has_ticket C || bad "C has no ticket"
	kill -TERM "$(lpid C)"; until_ 10 finished C || bad "C did not stop"
	unhold
	touch "$GATE/D"
	rc=0; (cd "$T/$CASE/D" && WHO=D LAND_FOREGROUND=1 scripts/land) >"$T/$CASE/D.out" 2>&1 || rc=$?
	[ $rc = 0 ] || bad "foreground D did not land ($rc): $(cat "$T/$CASE/D.out")"
	until_ 5 eval '[ -z "$(left)" ]' || bad "records left: $(left)"
) || bad "case crashed"

if [ -s "$T/failed" ]; then echo "land_withdraw: FAILED: $(sort -u "$T/failed" | tr '\n' ' ')"; exit 1; fi
echo "land_withdraw: a named branch must be the one checked out; --withdraw stops only that branch's live lands, never a reused pid, never editor half way"
