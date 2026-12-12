#!/usr/bin/env bash
# Review (round 2, mach/land-xs): the front's marks reach editor only through its own notes branch,
# front-land, landed with scripts/land (notes/streams/machinery-state.md: "the front's notes go
# through its own worktree (front-land) and scripts/land, never the main checkout"; editor's history:
# f22cfe81c "notes: LAND-FIRST: t3/review-idle-frames" landed as "CHECK notes-only: front-land").
# The landing now keeps editor's copy of notes/LAND-FIRST and drops the branch's change to it, so:
#   1 mark     front-land adds a name (its only change): editor still lacks it after the landing
#   2 drop     front-land drops a stale name (observer run 22's rule): editor still has it
#   3 own      front-land's own branch is moved to the landing, so the front's edit is gone there too
# Throwaway repository, the real land and lock.sh, a lock of its own; notes-only lands run the short
# check (no scripts/check). Every case runs; every failure is named.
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

M="$T/main" CASE=setup
export KAAGAZ_CHECK_LOCK="$T/check.lock" KAAGAZ_LAND_RUNS="$T/runs.log" KAAGAZ_LAND_LOG="$T/fail.log"
git init -q -b editor "$M"
(
	cd "$M"
	mkdir -p scripts/internal notes
	cp "$ROOT/scripts/land" scripts/
	cp "$ROOT/scripts/internal/lock.sh" "$ROOT/scripts/internal/gitenv.sh" scripts/internal/
	printf '#!/bin/sh\necho "scripts/check ran: a notes-only land should not" >&2\nexit 1\n' >scripts/check
	chmod +x scripts/check
	printf '# NEXT\n' >notes/NEXT.md; printf '# CHECK\n' >notes/CHECK.md; echo a >a.txt
	printf '# Only the front writes this file.\nOLD\nKEEP\n' >notes/LAND-FIRST
	git add . && git commit -q -m base
)
git -C "$M" worktree add -q -b front-land "$T/front-land" editor
(cd "$T/front-land" && printf '# Only the front writes this file.\nKEEP\nt3/new-mark\n' >notes/LAND-FIRST &&
	git commit -qam "notes: LAND-FIRST: t3/new-mark; OLD out (no land in two hours)")
(cd "$T/front-land" && LAND_LOCK_POLL=0.1 exec scripts/land) >"$T/out" 2>&1 &
p=$!; echo $p >>"$T/pids"
n=300; while [ $n -gt 0 ] && kill -0 $p 2>/dev/null; do sleep 0.1; n=$((n - 1)); done
kill -0 $p 2>/dev/null && { kill -KILL $p 2>/dev/null; bad "the land did not finish in 30 s: $(cat "$T/out")"; }
rc=0; wait $p || rc=$?
[ "$rc" = 0 ] || bad "front-land did not land ($rc): $(cat "$T/out")"
ed=$(git -C "$M" show editor:notes/LAND-FIRST 2>/dev/null || :)

CASE=1-mark
printf '%s\n' "$ed" | grep -qxF t3/new-mark ||
	bad "the front's mark t3/new-mark, front-land's only change, is not on editor after front-land landed (editor's LAND-FIRST: $(printf '%s' "$ed" | tr '\n' '|')); land said: $(grep -i 'LAND-FIRST' "$T/out" | head -2 | tr '\n' ' ')"

CASE=2-drop
printf '%s\n' "$ed" | grep -qxF OLD &&
	bad "the stale name OLD the front took out on front-land is still on editor (editor's LAND-FIRST: $(printf '%s' "$ed" | tr '\n' '|'))"

CASE=3-own
own=$(git -C "$M" show front-land:notes/LAND-FIRST 2>/dev/null || :)
printf '%s\n' "$own" | grep -qxF t3/new-mark ||
	bad "front-land itself no longer has t3/new-mark: the landing moved the front's branch to a commit without its edit (front-land's LAND-FIRST: $(printf '%s' "$own" | tr '\n' '|'))"

if [ -s "$T/failed" ]; then echo "zz_rev2_frontland_marks: FAILED: $(sort -u "$T/failed" | tr '\n' ' ')"; exit 1; fi
echo "zz_rev2_frontland_marks: the front's marks and removals on front-land reach editor"
