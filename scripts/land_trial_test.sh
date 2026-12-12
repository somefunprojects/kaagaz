#!/usr/bin/env bash
# Self-test of land's trial while it waits (scripts/land trial()): a land that would be refused
# after the lock is refused while it waits, its ticket gone, and one that would land is not. One
# throwaway repository per case, the lock held by a stand-in so every land waits: the real land,
# lock.sh and nextrows, a stub scripts/check fast that records "full WHO" (it never waits here).
#   1 conflict   a branch that conflicts with editor is refused while waiting: the conflicting
#                file named, "found while waiting", its ticket gone, no check run, the branch and
#                the caller's worktree as they were, no trial worktree left, one conflict line in
#                the failure log
#   2 nextrows   a branch that adds an IN REVIEW row without its fields is refused while waiting
#   3 moved      a clean branch waits; editor then gets a conflicting commit: refused then
#   4 clean      a clean branch is not refused: it still waits after its trial, then lands
#   5 merged     a branch whose only overlap with editor is notes/land-runs.log (changed and taken
#                back) and a union-merged notes file (notes/LEAD-RULINGS.md) is not refused, lands
#   6 testedits  a branch that edits an existing *_test.go with no "Tests edited:" row is refused
#                while waiting
#   7 bound      a trial that runs past its time (LAND_TRIAL_SECS=2; a nextrows that hangs while a
#                file exists) counts as not run: not refused, its worktree and directory removed, and
#                the land lands once the lock is free
set -eu
unset CHECK_LOCKED CHECK_NOLOCK CHECK_LOCK_BAIL LOCK KAAGAZ_CHECK_LOCK KAAGAZ_LAND_LOG KAAGAZ_LAND_RUNS KAAGAZ_LAND_TREE LOCK_TICKET LOCK_ARRIVAL LAND_DETACHED LAND_FOREGROUND LAND_LOCK_POLL
ROOT=$(cd "$(dirname "$0")/.." && pwd)
. "$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)/internal/gitenv.sh" || exit 2
. "$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)/internal/absent.sh" || exit 2 # what the public tree leaves out
T=$(mktemp -d)
cleanup() { # every background process this test started, killed by the pid it recorded
	local p
	for p in $(cat "$T/pids" $(find "$T" -path '*/kaagaz-land-out/*.pid') 2>/dev/null); do kill -KILL "$p" 2>/dev/null || :; done
	chmod -R u+w "$T" 2>/dev/null; rm -rf "$T" 2>/dev/null || :
}
trap cleanup EXIT
export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_SYSTEM=/dev/null GIT_AUTHOR_NAME=t GIT_AUTHOR_EMAIL=t@x GIT_COMMITTER_NAME=t GIT_COMMITTER_EMAIL=t@x
export TMPDIR="$T/tmp"; mkdir -p "$TMPDIR"
export GOWORK=off
bad() { echo "FAIL [$CASE]: $*"; echo "$CASE" >>"$T/failed"; }

# setup NAME: $M (main checkout on editor) and worktree $W on branch A; a lock, failure log and run
# log of the case's own.
setup() {
	CASE=$1
	M="$T/$CASE/main" W="$T/$CASE/A"
	export RAN="$T/$CASE/ran" KAAGAZ_CHECK_LOCK="$T/$CASE/check.lock" KAAGAZ_LAND_LOG="$T/$CASE/fail.log" KAAGAZ_LAND_RUNS="$T/$CASE/runs.log"
	Q="$KAAGAZ_CHECK_LOCK.q"
	git init -q -b editor "$M"
	(
		cd "$M"
		mkdir -p scripts/internal notes
		cp "$ROOT/scripts/land" "$ROOT/scripts/testedits" scripts/ && absent_cp land_trial_test scripts nextrows
		cp "$ROOT/scripts/internal/lock.sh" "$ROOT/scripts/internal/gitenv.sh" scripts/internal/
		printf '#!/bin/sh\necho "full $WHO" >>"$RAN"\nexit 0\n' >scripts/check
		chmod +x scripts/check
		printf 'notes/land-runs.log merge=kaagaz-landruns\nnotes/LEAD-RULINGS.md merge=union\nnotes/NEXT.md merge=union\n' >.gitattributes
		printf '# NEXT\n' >notes/NEXT.md; printf '# CHECK\n' >notes/CHECK.md; printf 'r1\n' >notes/LEAD-RULINGS.md
		printf 'run1\n' >notes/land-runs.log; printf 'a\nb\nc\n' >a.txt
		mkdir -p pkg; printf 'package pkg\n' >pkg/a_test.go
		git add . && git commit -q -m base
	)
	git -C "$M" worktree add -q -b A "$W" editor
	: >"$RAN"
}
put() { # put DIR FILE TEXT: FILE in DIR set to TEXT and committed
	printf '%s\n' "$3" >"$1/$2"; git -C "$1" add -A && git -C "$1" commit -q -m "$2"
}
land() {
	(cd "$W" && WHO=A LAND_LOCK_POLL=0.1 exec scripts/land) >"$T/$CASE/A.out" 2>&1 &
	pid_A=$!; echo $! >>"$T/pids"
}
reap() { finished || kill -KILL "$pid_A" 2>/dev/null; rc_A=0; wait "$pid_A" 2>/dev/null || rc_A=$?; }
lpid() { cat "$M/.git/kaagaz-land-out/A.$pid_A".*.pid 2>/dev/null; }
until_() { local n=$(($1 * 10)); shift; while [ $n -gt 0 ]; do "$@" && return 0; sleep 0.1; n=$((n - 1)); done; return 1; }
has_ticket() { local p; p=$(lpid) && [ -n "$p" ] && ls "$Q" 2>/dev/null | grep -qE "^[012][0-9]{19}\.$p\$"; }
finished() { ! kill -0 "$pid_A" 2>/dev/null || ps -o stat= -p "$pid_A" | grep -q Z; }
hold() { sleep 300 & holder=$!; echo $holder >>"$T/pids"; mkdir "$KAAGAZ_CHECK_LOCK"; echo $holder >"$KAAGAZ_CHECK_LOCK/pid"; }
release() { rm -rf "$KAAGAZ_CHECK_LOCK"; kill "$holder" 2>/dev/null || :; wait "$holder" 2>/dev/null || :; }
out() { cat "$T/$CASE/A.out"; }
# refused_waiting KIND: A ended while the lock was still held, exit 1, "found while waiting", its
# ticket gone, no check run, one KIND line in the failure log and a KIND run line, no trial left
refused_waiting() {
	until_ 15 finished || bad "A was not refused while waiting: $(out)"
	reap
	[ "$rc_A" = 1 ] || bad "exit $rc_A: $(out)"
	grep -q '^land: found while waiting: fix and run again$' "$T/$CASE/A.out" || bad "no found-while-waiting line: $(out)"
	[ -z "$(ls "$Q" 2>/dev/null)" ] || bad "tickets left: $(ls "$Q")"
	[ ! -s "$RAN" ] || bad "a check ran: $(cat "$RAN")"
	[ "$(cut -f2 "$KAAGAZ_LAND_LOG" 2>/dev/null | tr '\n' ' ')" = "$1 " ] || bad "failure log: $(cat "$KAAGAZ_LAND_LOG" 2>/dev/null)"
	[ "$(cut -f4 "$KAAGAZ_LAND_RUNS" 2>/dev/null | tr '\n' ' ')" = "$1 " ] || bad "run log: $(cat "$KAAGAZ_LAND_RUNS" 2>/dev/null)"
	no_trial_left
}
no_trial_left() {
	[ -z "$(ls "$TMPDIR" | grep kaagaz-land-trial)" ] || bad "trial dir left: $(ls "$TMPDIR")"
	! git -C "$M" worktree list --porcelain | grep -q kaagaz-land-trial || bad "trial worktree left: $(git -C "$M" worktree list)"
}

# 1. editor and A change the same line of a.txt.
setup 1-conflict
(
	put "$M" a.txt $'a\nEDITOR\nc'; put "$W" a.txt $'a\nBRANCH\nc'
	tip=$(git -C "$W" rev-parse HEAD)
	hold
	land
	refused_waiting conflict
	grep -q '^land: A conflicts with editor' "$T/$CASE/A.out" && grep -q '^land: conflicting files: a.txt' "$T/$CASE/A.out" || bad "conflict lines: $(out)"
	[ "$(git -C "$W" rev-parse HEAD)" = "$tip" ] && [ -z "$(git -C "$W" status --porcelain)" ] || bad "branch or worktree changed"
	release
) || bad "case crashed"

# 2. A adds an IN REVIEW row with no builder, reviewer or fields.
skipped=""
if absent_skip land_trial_test "case 2-nextrows" nextrows; then skipped=" 2-nextrows"; else
setup 2-nextrows
(
	printf -- '- IN REVIEW something\n' >>"$W/notes/NEXT.md"; put "$W" b.txt b
	hold
	land
	refused_waiting nextrows
	grep -q '^nextrows: a row' "$T/$CASE/A.out" && grep -q '^land: a NEXT.md row lacks' "$T/$CASE/A.out" || bad "nextrows lines: $(out)"
	release
) || bad "case crashed"
fi

# 3. A (clean) waits past its first trial; editor then gets a commit A conflicts with.
setup 3-moved
(
	put "$W" a.txt $'a\nBRANCH\nc'
	hold
	land; until_ 10 has_ticket || bad "A has no ticket"
	sleep 2
	finished && bad "A was refused before editor moved: $(out)"
	put "$M" a.txt $'a\nEDITOR\nc'
	refused_waiting conflict
	release
) || bad "case crashed"

# 4. A (clean) waits, is not refused, and lands once the lock is free.
setup 4-clean
(
	put "$W" b.txt b
	hold
	land; until_ 10 has_ticket || bad "A has no ticket"
	sleep 2
	has_ticket || bad "A lost its ticket while waiting: $(out)"
	release
	until_ 30 finished || bad "A did not finish"
	reap
	[ "$rc_A" = 0 ] || bad "exit $rc_A: $(out)"
	git -C "$M" cat-file -e editor:b.txt || bad "A did not land"
	grep -q 'found while waiting' "$T/$CASE/A.out" && bad "a trial line: $(out)"
	no_trial_left
) || bad "case crashed"

# 5. A changes notes/land-runs.log and takes it back, and appends to notes/LEAD-RULINGS.md; editor
# changes both (as a landing's CHECK commit and a lead's ruling do). A plain rebase conflicts on
# both; land's (merge driver, union) does not, so the trial lets A wait and A lands.
setup 5-merged
(
	put "$W" notes/land-runs.log $'run1\nbranch-run'; put "$W" notes/land-runs.log run1
	put "$W" notes/LEAD-RULINGS.md $'r1\nr-branch'
	put "$M" notes/land-runs.log $'run1\nrun2'; put "$M" notes/LEAD-RULINGS.md $'r1\nr-editor'
	git -C "$M" worktree add -q --detach "$T/$CASE/plain" A
	if git -C "$T/$CASE/plain" rebase -q editor >/dev/null 2>&1; then bad "a plain rebase did not conflict: the case proves nothing"; fi
	git -C "$T/$CASE/plain" rebase --abort >/dev/null 2>&1 || :; git -C "$M" worktree remove --force "$T/$CASE/plain"
	hold
	land; until_ 10 has_ticket || bad "A has no ticket"
	sleep 2
	has_ticket || bad "A was refused: $(out)"
	release
	until_ 30 finished || bad "A did not finish"
	reap
	[ "$rc_A" = 0 ] || bad "exit $rc_A: $(out)"
	git -C "$M" show editor:notes/LEAD-RULINGS.md | grep -qx r-branch || bad "A's ruling did not land"
	no_trial_left
) || bad "case crashed"

# 6. A edits pkg/a_test.go and names it nowhere.
setup 6-testedits
(
	put "$W" pkg/a_test.go $'package pkg\n\n// edited'
	hold
	land
	refused_waiting testedits
	grep -q '^testedits: ' "$T/$CASE/A.out" && grep -q '^land: edited or skipped tests are not named' "$T/$CASE/A.out" || bad "testedits lines: $(out)"
	release
) || bad "case crashed"

# 7. nextrows hangs while $T/7-slow exists (its sleep's pid recorded for cleanup); the trial is cut at 2 s.
setup 7-bound
(
	printf '#!/bin/sh\n[ -e "%s" ] || exit 0\necho $$ >>"%s"\nexec sleep 30\n' "$T/7-slow" "$T/pids" >"$M/scripts/nextrows"
	chmod +x "$M/scripts/nextrows"; git -C "$M" add scripts/nextrows # a stand-in: new where the real one is absent
	git -C "$M" commit -qam "a nextrows that hangs"; git -C "$W" merge -q --ff-only editor
	put "$W" b.txt b; : >"$T/7-slow"
	hold
	LAND_TRIAL_SECS=2 land; until_ 10 has_ticket || bad "A has no ticket"
	sleep 4
	has_ticket || bad "A was refused or stopped: $(out)"
	no_trial_left
	rm -f "$T/7-slow"
	release
	until_ 30 finished || bad "A did not finish"
	reap
	[ "$rc_A" = 0 ] || bad "exit $rc_A: $(out)"
	git -C "$M" cat-file -e editor:b.txt || bad "A did not land"
) || bad "case crashed"

if [ -s "$T/failed" ]; then
	echo "land_trial_test: FAIL ($(sort -u "$T/failed" | tr '\n' ' '))"
	exit 1
fi
if [ -n "$skipped" ]; then echo "land_trial_test: PASS (7 cases, 1 skipped:$skipped)"; else echo "land_trial_test: PASS (7 cases)"; fi
