#!/usr/bin/env bash
# Self-test: a branch cut before the check lock's queue runs its own, old scripts/land (no ticket,
# unseen by the queue). Nothing on editor runs before that copy holds the lock; the first of
# editor's code it runs is scripts/nextrows in the rebased land tree, which refuses it. Throwaway
# repository: its first commit holds land, lock.sh and gitenv.sh as they were before the queue
# (f3c490b97^, from this repository's history), the branch is cut there, then editor gets today's
# land, lock.sh, gitenv.sh and nextrows.
#   1 refused   the old copy exits non-zero with the rebase message; editor does not move; the
#               lock is free again
#   2 relanded  run again (the old land moved the branch to the rebased commit, so this is
#               today's copy): it lands
#   3 queued    a branch cut when the queue landed (its land has the queue) lands
#   4 named     a shell whose command line names scripts/land, on a branch, is not refused
set -eu
unset CHECK_LOCKED CHECK_NOLOCK CHECK_LOCK_BAIL LOCK KAAGAZ_CHECK_LOCK KAAGAZ_LAND_LOG KAAGAZ_LAND_RUNS KAAGAZ_LAND_TREE LOCK_TICKET LOCK_ARRIVAL LAND_DETACHED LAND_FOREGROUND LAND_LOCK_POLL
ROOT=$(cd "$(dirname "$0")/.." && pwd)
. "$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)/internal/gitenv.sh" || exit 2
. "$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)/internal/absent.sh" || exit 2 # what the public tree leaves out
absent_self "$0" nextrows # its subject; skipped, saying so, where that is kept out of the tree
OLD=f3c490b97^ # editor just before the queue landed
T=$(mktemp -d)
cleanup() {
	local p
	for p in $(find "$T" -path '*/kaagaz-land-out/*.pid' -exec cat {} + 2>/dev/null); do kill -KILL "$p" 2>/dev/null || :; done
	chmod -R u+w "$T" 2>/dev/null; rm -rf "$T" 2>/dev/null || :
}
trap cleanup EXIT
export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_SYSTEM=/dev/null GIT_AUTHOR_NAME=t GIT_AUTHOR_EMAIL=t@x GIT_COMMITTER_NAME=t GIT_COMMITTER_EMAIL=t@x
export TMPDIR="$T/tmp" GOWORK=off; mkdir -p "$TMPDIR"
fails=0
bad() { echo "FAIL: $*"; fails=$((fails + 1)); }

# mk NAME REV: $T/NAME/main on editor, whose first commit has land, lock.sh and gitenv.sh as at REV
# (this repository's history), branch NAME cut there with one commit, then editor gets today's
# land, lock.sh, gitenv.sh and nextrows; its own lock and logs.
mk() {
	M="$T/$1/main"
	export KAAGAZ_CHECK_LOCK="$T/$1/check.lock" KAAGAZ_LAND_LOG="$T/$1/fail.log" KAAGAZ_LAND_RUNS="$T/$1/runs.log"
	git init -q -b editor "$M"
	(
		cd "$M"
		mkdir -p scripts/internal notes
		git -C "$ROOT" show "$2:scripts/land" >scripts/land
		for f in lock.sh gitenv.sh; do git -C "$ROOT" show "$2:scripts/internal/$f" >"scripts/internal/$f"; done
		printf '#!/bin/sh\nexit 0\n' >scripts/check
		chmod +x scripts/land scripts/check
		printf '# NEXT\n' >notes/NEXT.md; printf '# CHECK\n' >notes/CHECK.md; echo a >a.txt
		git add . && git commit -q -m "as at $2"
	)
	git -C "$M" worktree add -q -b "$1" "$T/$1/wt" editor
	(cd "$T/$1/wt" && echo b >b.txt && git add b.txt && git commit -q -m "branch $1")
	(
		cd "$M"
		cp "$ROOT/scripts/land" "$ROOT/scripts/nextrows" scripts/
		cp "$ROOT/scripts/internal/lock.sh" "$ROOT/scripts/internal/gitenv.sh" scripts/internal/
		git add . && git commit -q -m "today"
	)
}
mk old "$OLD"
grep -q '^lock_queue()' "$T/old/wt/scripts/internal/lock.sh" && bad "fixture: the branch's lock.sh already has lock_queue"
tip=$(git -C "$M" rev-parse editor)

# 1. The old copy is refused.
rc=0
(cd "$T/old/wt" && perl -e 'alarm 60; exec @ARGV' scripts/land) >"$T/1.out" 2>&1 || rc=$?
[ $rc != 0 ] || bad "1: the old copy exited 0: $(cat "$T/1.out")"
grep -qF "land: this branch's scripts/land is older than editor's queue; rebase the branch on editor, then land" "$T/1.out" ||
	bad "1: no rebase message: $(cat "$T/1.out")"
[ "$(git -C "$M" rev-parse editor)" = "$tip" ] || bad "1: editor moved"
[ ! -e "$KAAGAZ_CHECK_LOCK" ] || bad "1: the lock is still held"
git -C "$M" cat-file -e editor:b.txt 2>/dev/null && bad "1: b.txt landed"

# 2. The branch now has today's land (the old copy moved it to the rebased commit): it lands.
grep -q '^lock_queue()' "$T/old/wt/scripts/internal/lock.sh" || bad "2: the branch was not moved to the rebased commit"
rc=0
(cd "$T/old/wt" && perl -e 'alarm 60; exec @ARGV' scripts/land) >"$T/2.out" 2>&1 || rc=$?
[ $rc = 0 ] || bad "2: today's copy exited $rc: $(cat "$T/2.out")"
git -C "$M" cat-file -e editor:b.txt 2>/dev/null || bad "2: b.txt did not land"

# 3. A land from the queue's own landing (ae3bb465a: a ticket, but older than this check) lands.
mk queued ae3bb465a
rc=0
(cd "$T/queued/wt" && perl -e 'alarm 60; exec @ARGV' scripts/land) >"$T/3.out" 2>&1 || rc=$?
[ $rc = 0 ] || bad "3: the queue-era copy exited $rc: $(cat "$T/3.out")"
git -C "$M" cat-file -e editor:b.txt 2>/dev/null || bad "3: b.txt did not land"

# 4. Not a land: a shell whose command line names scripts/land runs nextrows on a branch.
rc=0
(cd "$T/queued/wt" && bash -c 'scripts/nextrows check editor HEAD; exit $? # a second command keeps this shell the parent: not scripts/land itself' >"$T/4.out" 2>&1) || rc=$?
[ $rc = 0 ] || bad "4: nextrows refused a shell that only names scripts/land (exit $rc): $(cat "$T/4.out")"

[ $fails = 0 ] || exit 1
echo "land_oldcopy: an old scripts/land is refused at editor's nextrows; the rebased branch, and a queue-era one, land"
