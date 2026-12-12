#!/usr/bin/env bash
# Self-test: scripts/land writes a "queued" line when it joins the queue (not only a run line at its
# end), to the queue log beside its run log (kaagaz-land-queue.log), so the queue can be read back.
#   1 refused   a land refused before it queues (a name not checked out, uncommitted changes)
#               writes no queued line
#   2 queued    a land waiting behind a held lock has one queued line already: lock_runline's
#               seven fields, "queued" third, its branch, "class C, arrival A, pid P" (A and P its
#               ticket's)
#   3 killed    a land killed (TERM) while queued keeps its queued line, and adds its stopped line
#               to the run log
#   4 runlog    the run log (and notes/land-runs.log after a landing) has no queued line: its
#               readers take each line as a run's end
# Throwaway repository, the real land and lock.sh, a stub check that waits for $GATE/WHO; a lock and
# run log of its own. Every case runs; every failure is named.
set -eu
unset CHECK_LOCKED CHECK_NOLOCK CHECK_LOCK_BAIL LOCK KAAGAZ_CHECK_LOCK KAAGAZ_LAND_LOG KAAGAZ_LAND_RUNS KAAGAZ_LAND_TREE LOCK_TICKET LOCK_ARRIVAL LAND_DETACHED LAND_FOREGROUND LAND_LOCK_POLL LAND_OUT LAND_WITHDRAW_WAIT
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

CASE=setup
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
for b in mach/a B K; do
	git -C "$M" worktree add -q -b "$b" "$T/${b//\//_}" editor
	(cd "$T/${b//\//_}" && echo "$b" >"own.txt" && git add . && git commit -q -m "$b")
done
land() { # land DIR: detached scripts/land in $T/DIR, polling every 0.1 s
	(cd "$T/$1" && WHO=$1 LAND_LOCK_POLL=0.1 exec scripts/land) >"$T/$1.out" 2>&1 &
	eval "pid_$1=$!"; echo $! >>"$T/pids"
}
pidof_() { eval "echo \$pid_$1"; }
lpid() { cat "$M/.git/kaagaz-land-out/"*".$(pidof_ "$1").pid" 2>/dev/null | head -1; }
until_() { local n=$(($1 * 10)); shift; while [ $n -gt 0 ]; do "$@" && return 0; sleep 0.1; n=$((n - 1)); done; return 1; }
ticket_of() { local p; p=$(lpid "$1") && [ -n "$p" ] && ls "$Q" 2>/dev/null | grep -E "^[012][0-9]{19}\.$p\$"; }
has_ticket() { [ -n "$(ticket_of "$1")" ]; }
finished() { local p; p=$(pidof_ "$1"); ! kill -0 "$p" 2>/dev/null || ps -o stat= -p "$p" | grep -q Z; }
reap() { local r=0 p; p=$(pidof_ "$1"); finished "$1" || kill -KILL "$p" 2>/dev/null; wait "$p" 2>/dev/null || r=$?; eval "rc_$1=$r"; }
QL="$T/kaagaz-land-queue.log"
queued() { awk -F'\t' -v b="$1" '$3 == "queued" && $4 == b' "$QL" 2>/dev/null; }

# 1. Refused before it queues.
CASE=1-refused
(
	rc=0; (cd "$T/mach_a" && scripts/land other) >/dev/null 2>&1 || rc=$?
	[ $rc = 2 ] || bad "a land of a name not checked out exited $rc"
	echo dirty >>"$T/B/own.txt"
	rc=0; (cd "$T/B" && scripts/land) >/dev/null 2>&1 || rc=$?
	git -C "$T/B" checkout -q -- own.txt
	[ $rc = 2 ] || bad "a land with uncommitted changes exited $rc"
	[ ! -s "$QL" ] || bad "a queued line for a refused land: $(cat "$QL")"
) || bad "case crashed"

# 2-4. mach/a and K wait behind a held lock; K is killed; mach/a lands.
CASE=2-queued
(
	sleep 300 & holder=$!; echo $holder >>"$T/pids"; mkdir "$KAAGAZ_CHECK_LOCK"; echo $holder >"$KAAGAZ_CHECK_LOCK/pid"
	land mach_a; until_ 10 has_ticket mach_a || bad "mach/a has no ticket"
	land K; until_ 10 has_ticket K || bad "K has no ticket"
	until_ 5 eval '[ -n "$(queued mach/a)" ]' || bad "no queued line while mach/a waits: $(cat "$QL" 2>/dev/null)"
	l=$(queued mach/a); t=$(ticket_of mach_a)
	[ "$(printf '%s\n' "$l" | wc -l | tr -d ' ')" = 1 ] || bad "not one queued line: $l"
	[ "$(printf '%s' "$l" | awk -F'\t' '{ print NF }')" = 7 ] || bad "not seven fields: $l"
	want="class 2, arrival $(printf '%s' "${t%.*}" | cut -c2-), pid $(lpid mach_a)"
	[ "$(printf '%s' "$l" | cut -f5)" = "$want" ] || bad "detail: [$(printf '%s' "$l" | cut -f5)], want [$want]"

	CASE=3-killed
	kill -TERM "$(lpid K)"; until_ 10 finished K || bad "K did not stop"
	[ -n "$(queued K)" ] || bad "K's queued line went"
	[ -n "$(awk -F'\t' '$3 == "K" && $4 == "stopped"' "$KAAGAZ_LAND_RUNS")" ] || bad "no stopped line for K: $(cat "$KAAGAZ_LAND_RUNS")"

	CASE=4-runlog
	rm -rf "$KAAGAZ_CHECK_LOCK"; kill $holder 2>/dev/null || :; wait $holder 2>/dev/null || :
	touch "$GATE/mach_a"
	until_ 30 finished mach_a || bad "mach/a did not finish"; reap mach_a
	[ "$rc_mach_a" = 0 ] || bad "mach/a did not land ($rc_mach_a): $(cat "$T/mach_a.out")"
	[ -z "$(awk -F'\t' '$3 == "queued"' "$KAAGAZ_LAND_RUNS")" ] || bad "a queued line in the run log: $(cat "$KAAGAZ_LAND_RUNS")"
	git -C "$M" show editor:notes/land-runs.log 2>/dev/null | grep -q queued && bad "a queued line in git: $(git -C "$M" show editor:notes/land-runs.log)"
	[ "$(awk -F'\t' '$3 == "queued"' "$QL" | wc -l | tr -d ' ')" = 2 ] || bad "queue log after the landing: $(cat "$QL")"
) || bad "case crashed"

if [ -s "$T/failed" ]; then echo "land_queueline: FAILED: $(sort -u "$T/failed" | tr '\n' ' ')"; exit 1; fi
echo "land_queueline: a land writes its queued line to the queue log when it joins the queue, never when refused before; it outlives a kill; the run log stays runs only"
