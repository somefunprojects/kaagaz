#!/usr/bin/env bash
# Self-test: notes/LAND-FIRST takes effect while a land waits (scripts/land's wait_lock re-reads
# editor's copy at each look; lock.sh's lock_queue writes the new ticket before the old one goes).
#   1 waiting   B then A wait as full checks behind a held lock; the front adds A to editor's
#               LAND-FIRST: A's ticket becomes class 0 with its first arrival, stays class 0 when
#               the line is taken off again, and A takes the lock before B
#   2 nogap     lock_queue moving a ticket to another class removes the old ticket only once the
#               new one is in place
# Throwaway repository, the real land and lock.sh, a stub check that records "full WHO" and waits
# for $GATE/WHO; a lock of its own. Every case runs; every failure is named.
set -eu
unset CHECK_LOCKED CHECK_NOLOCK CHECK_LOCK_BAIL LOCK KAAGAZ_CHECK_LOCK KAAGAZ_LAND_LOG KAAGAZ_LAND_RUNS KAAGAZ_LAND_TREE LOCK_TICKET LOCK_ARRIVAL LAND_DETACHED LAND_FOREGROUND LAND_LOCK_POLL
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
export TMPDIR="$T/tmp" GOWORK=off; mkdir -p "$TMPDIR"
bad() { echo "FAIL [$CASE]: $*"; echo "$CASE" >>"$T/failed"; }

CASE=1-waiting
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
for b in A B; do
	git -C "$M" worktree add -q -b "$b" "$T/$b" editor
	(cd "$T/$b" && echo "$b" >"own-$b.txt" && git add "own-$b.txt" && git commit -q -m "$b")
	touch "$GATE/$b"
done
land() { # land WHO: detached scripts/land on WHO, polling every 0.1 s
	(cd "$T/$1" && WHO=$1 LAND_LOCK_POLL=0.1 exec scripts/land) >"$T/$1.out" 2>&1 &
	eval "pid_$1=$!"; echo $! >>"$T/pids"
}
pidof_() { eval "echo \$pid_$1"; }
lpid() { cat "$M/.git/kaagaz-land-out/$1.$(pidof_ "$1").pid" 2>/dev/null; }
until_() { local n=$(($1 * 10)); shift; while [ $n -gt 0 ]; do "$@" && return 0; sleep 0.1; n=$((n - 1)); done; return 1; }
ticket_of() { local p; p=$(lpid "$1") && [ -n "$p" ] && ls "$Q" 2>/dev/null | grep -E "^[012][0-9]{19}\.$p\$"; }
has_ticket() { [ -n "$(ticket_of "$1")" ]; }
class0() { case "$(ticket_of "$1")" in 0*) return 0 ;; *) return 1 ;; esac; }
finished() { local p; p=$(pidof_ "$1"); ! kill -0 "$p" 2>/dev/null || ps -o stat= -p "$p" | grep -q Z; }
reap() { local r=0 p; p=$(pidof_ "$1"); finished "$1" || kill -KILL "$p" 2>/dev/null; wait "$p" 2>/dev/null || r=$?; eval "rc_$1=$r"; }
mark() { # mark LINES: editor's notes/LAND-FIRST is LINES (empty: the file removed), committed in the main checkout
	if [ -n "$1" ]; then printf '%s\n' "$1" >"$M/notes/LAND-FIRST"; git -C "$M" add notes/LAND-FIRST; else git -C "$M" rm -q notes/LAND-FIRST; fi
	git -C "$M" commit -q -m "LAND-FIRST: ${1:-none}"
}
(
	sleep 300 & holder=$!; echo $holder >>"$T/pids"; mkdir "$KAAGAZ_CHECK_LOCK"; echo $holder >"$KAAGAZ_CHECK_LOCK/pid"
	land B; until_ 10 has_ticket B || bad "B has no ticket"
	land A; until_ 10 has_ticket A || bad "A has no ticket"
	a0=$(ticket_of A)
	case "$a0" in 2*) ;; *) bad "A's first ticket is not class 2: $a0" ;; esac
	mark A
	until_ 10 class0 A || bad "A did not move to class 0: $(ls "$Q")"
	a1=$(ticket_of A)
	[ "${a1#0}" = "${a0#2}" ] || bad "A's arrival changed: $a0 -> $a1"
	[ "$(ls "$Q" | grep -c "\.$(lpid A)\$")" = 1 ] || bad "A has more than one ticket: $(ls "$Q")"
	until_ 5 grep -q 'marked first' "$T/A.out" || bad "A did not say it moved: $(cat "$T/A.out")" # the caller prints it within 0.5 s
	mark ""
	sleep 1 # ten looks with the line gone
	class0 A || bad "A dropped back when the line was taken off: $(ls "$Q")"
	rm -rf "$KAAGAZ_CHECK_LOCK"; kill $holder 2>/dev/null || :; wait $holder 2>/dev/null || :
	until_ 30 finished A && until_ 30 finished B || bad "did not finish: $(tr '\n' , <"$RAN")"
	reap A; reap B
	[ "$rc_A$rc_B" = 00 ] || bad "exit A $rc_A B $rc_B: $(cat "$T/A.out" "$T/B.out")"
	[ "$(tr '\n' , <"$RAN")" = "full A,full B," ] || bad "order $(tr '\n' , <"$RAN")"
	[ -z "$(ls "$Q")" ] || bad "tickets left: $(ls "$Q")"
) || bad "case crashed"

# 2. A shadow rm (bash calls a function before the command) records whether the new ticket is in
# place each time lock_queue removes an old one.
CASE=2-nogap
(
	LOCK="$T/nogap.lock"
	. "$ROOT/scripts/internal/lock.sh"
	rm() { # rm -f OLD: is there another ticket of this pid?
		local f n=0
		for f in "$LOCK.q"/[012]*."$$"; do [ -e "$f" ] && [ "$f" != "$2" ] && n=$((n + 1)); done
		echo "$n" >>"$T/nogap.seen"
		command rm "$@"
	}
	lock_queue 2 || bad "no first ticket"
	lock_queue 0 || bad "no second ticket"
	[ "$(cat "$T/nogap.seen" 2>/dev/null)" = 1 ] || bad "the old ticket went before the new one was in place (others seen at removal: $(cat "$T/nogap.seen" 2>/dev/null))"
	[ "$(ls "$LOCK.q" | grep -c "\.$$\$")" = 1 ] && [ -e "$LOCK_TICKET" ] || bad "tickets after the move: $(ls "$LOCK.q")"
	lock_unqueue
) || bad "case crashed"

if [ -s "$T/failed" ]; then echo "land_firstwait: FAILED: $(sort -u "$T/failed" | tr '\n' ' ')"; exit 1; fi
echo "land_firstwait: a waiter marked first moves to class 0 at its arrival, with no moment without a ticket, and goes next"
