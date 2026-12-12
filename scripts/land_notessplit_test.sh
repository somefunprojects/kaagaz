#!/usr/bin/env bash
# Self-test of the notes split (front, observer run 10, 2026-12-09): a branch that is not notes-only
# (land's notesonly) and touches notes/KNOWN-LIMITS.md or notes/FLAKES.md is refused by
# scripts/nextrows under scripts/land, at the trial while it waits and at the final check; a
# notes-only branch touching them, or a code branch touching other notes, lands. One throwaway
# repository per case, the real land, lock.sh, nextrows and testedits, a stub check.
#   1 trial      code + FLAKES.md, the lock held: refused while waiting, the file named
#   2 final      code + FLAKES.md + KNOWN-LIMITS.md, the lock free (no trial): refused at the
#                final check, both files named, editor untouched
#   3 notes      notes only, FLAKES.md + KNOWN-LIMITS.md + NEXT.md: waits (trial passes), lands
#   4 othernotes code + NEXT.md + a state log: waits (trial passes), lands
#   5 direct     nextrows alone: no KAAGAZ_LAND_TIER or "notes" passes; "fast" refuses
set -eu
unset CHECK_LOCKED CHECK_NOLOCK CHECK_LOCK_BAIL LOCK KAAGAZ_CHECK_LOCK KAAGAZ_LAND_LOG KAAGAZ_LAND_RUNS KAAGAZ_LAND_TREE LOCK_TICKET LOCK_ARRIVAL LAND_DETACHED LAND_FOREGROUND LAND_LOCK_POLL KAAGAZ_LAND_TIER
ROOT=$(cd "$(dirname "$0")/.." && pwd)
. "$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)/internal/gitenv.sh" || exit 2
. "$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)/internal/absent.sh" || exit 2 # what the public tree leaves out
absent_self "$0" nextrows # its subject; skipped, saying so, where that is kept out of the tree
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
		cp "$ROOT/scripts/land" "$ROOT/scripts/nextrows" "$ROOT/scripts/testedits" scripts/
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
lands() { # A lands: exit 0, FILE on editor
	until_ 30 finished || bad "A did not finish"
	reap
	[ "$rc_A" = 0 ] || bad "exit $rc_A: $(out)"
	git -C "$M" cat-file -e "editor:$1" || bad "A did not land: $(out)"
	grep -q 'land these as notes' "$T/$CASE/A.out" && bad "a notes-split line: $(out)"
	no_trial_left
}

# 1. code and FLAKES.md on one branch, refused while waiting.
setup 1-trial
(
	put "$W" b.txt b; put "$W" notes/FLAKES.md 'pkg TestX, Machinery, flake, 2026-12-09'
	hold
	land
	refused_waiting nextrows
	grep -qx 'land these as notes after the piece: notes/FLAKES.md' "$T/$CASE/A.out" || bad "no notes-split line: $(out)"
	release
) || bad "case crashed"

# 2. the lock free, so no trial: refused at the final check.
setup 2-final
(
	put "$W" b.txt b; put "$W" notes/FLAKES.md f; put "$W" notes/KNOWN-LIMITS.md k
	ed=$(git -C "$M" rev-parse editor)
	land
	until_ 30 finished || bad "A did not finish"
	reap
	[ "$rc_A" = 1 ] || bad "exit $rc_A: $(out)"
	grep -q 'found while waiting' "$T/$CASE/A.out" && bad "a trial ran: the case proves nothing: $(out)"
	grep -qx 'land these as notes after the piece: notes/FLAKES.md, notes/KNOWN-LIMITS.md' "$T/$CASE/A.out" || bad "no notes-split line: $(out)"
	grep -q '^land: a NEXT.md row lacks its builder or reviewer model, or notes ride with code' "$T/$CASE/A.out" || bad "no land line: $(out)"
	[ "$(git -C "$M" rev-parse editor)" = "$ed" ] || bad "editor moved"
	[ ! -s "$RAN" ] || bad "a check ran: $(cat "$RAN")"
	[ "$(cut -f2 "$KAAGAZ_LAND_LOG" 2>/dev/null)" = nextrows ] || bad "failure log: $(cat "$KAAGAZ_LAND_LOG" 2>/dev/null)"
) || bad "case crashed"

# 3. notes only, touching both files: the trial passes and it lands as notes.
setup 3-notes
(
	put "$W" notes/FLAKES.md f; put "$W" notes/KNOWN-LIMITS.md k; printf -- '- QUEUED x\n' >>"$W/notes/NEXT.md"; put "$W" notes/NOW.md now
	hold
	land; until_ 10 has_ticket || bad "A has no ticket"
	sleep 2
	has_ticket || bad "A was refused while waiting: $(out)"
	release
	lands notes/FLAKES.md
	[ "$(tail -1 "$KAAGAZ_LAND_RUNS" 2>/dev/null | cut -f8)" = notes ] || bad "not a notes land: $(cat "$KAAGAZ_LAND_RUNS" 2>/dev/null)"
) || bad "case crashed"

# 4. code with other notes (NEXT.md, a state log): the trial passes and it lands with check fast.
setup 4-othernotes
(
	put "$W" b.txt b; printf -- '- QUEUED x\n' >>"$W/notes/NEXT.md"; put "$W" notes/machinery-state.md s
	hold
	land; until_ 10 has_ticket || bad "A has no ticket"
	sleep 2
	has_ticket || bad "A was refused while waiting: $(out)"
	release
	lands b.txt
	[ -s "$RAN" ] || bad "check fast did not run"
) || bad "case crashed"

# 5. nextrows by hand: the rule is land's; without its tier nothing is refused.
setup 5-direct
(
	put "$W" b.txt b; put "$W" notes/FLAKES.md f
	cd "$W"
	scripts/nextrows check editor HEAD 2>/dev/null || bad "refused with no tier"
	KAAGAZ_LAND_TIER=notes scripts/nextrows check editor HEAD 2>/dev/null || bad "refused with tier notes"
	o=$(KAAGAZ_LAND_TIER=fast scripts/nextrows check editor HEAD 2>&1) && bad "passed with tier fast: $o"
	[ "$o" = 'land these as notes after the piece: notes/FLAKES.md' ] || bad "tier fast output: $o"
) || bad "case crashed"

if [ -s "$T/failed" ]; then
	echo "land_notessplit_test: FAIL ($(sort -u "$T/failed" | tr '\n' ' '))"
	exit 1
fi
echo "land_notessplit_test: PASS (5 cases)"
