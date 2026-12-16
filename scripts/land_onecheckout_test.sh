#!/usr/bin/env bash
# Self-test of scripts/land's one checkout: the branch is rebased in a throwaway worktree, then the
# land tree goes from the last land's files to the rebased ones in one checkout, so a file that
# editor changed since the branch forked, and the branch did not, keeps the mtime the last land
# gave it (Go's test cache keys opened files by mtime). Throwaway repository, stub check (PASS).
#   1 mtime     an old branch lands after editor changed s.txt: s.txt in the land tree not rewritten
#   2 conflict  land exits 1: land tree, editor and branch as they were, no throwaway tree left
#   3 dirty     a land tree left dirty (edit, junk, ignored file) by an earlier red: cleaned, lands
#   4 killed    a throwaway tree a killed land left (registered, directory there or gone): lands
#   5 twice     two lands back to back: each lands, no throwaway tree left
set -eu
unset CHECK_LOCKED CHECK_NOLOCK LOCK KAAGAZ_CHECK_LOCK KAAGAZ_LAND_TREE
ROOT=$(cd "$(dirname "$0")/.." && pwd)
. "$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)/internal/gitenv.sh" || exit 2
T=$(mktemp -d)
trap 'chmod -R u+w "$T" 2>/dev/null; rm -rf "$T" 2>/dev/null || :' EXIT
fail() { echo "FAIL: $*"; exit 1; }
export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_SYSTEM=/dev/null GIT_AUTHOR_NAME=t GIT_AUTHOR_EMAIL=t@x GIT_COMMITTER_NAME=t GIT_COMMITTER_EMAIL=t@x
export TMPDIR="$T/tmp"; mkdir -p "$TMPDIR"
export KAAGAZ_CHECK_LOCK="$TMPDIR/kaagaz-check.lock"
M="$T/main"; LT="$M-land-tree"
git init -q -b editor "$M"
cd "$M"
mkdir -p scripts/internal notes
cp "$ROOT/scripts/land" scripts/; cp "$ROOT/scripts/internal/lock.sh" "$ROOT/scripts/internal/gitenv.sh" scripts/internal/
printf '#!/bin/sh\nexit 0\n' >scripts/check; chmod +x scripts/check
printf 'v1\n' >s.txt; printf 'ign\n' >.gitignore
git add . && git commit -q -m base
fork=$(git rev-parse HEAD)
old() { touch -t 200001010000 "$1" && git -C "$LT" update-index -q --refresh; } # the index refreshed, as after any land
rewritten() { [ -n "$(find "$1" -newermt 2001-01-01 2>/dev/null)" ]; }
trials() { ls "$TMPDIR" | grep kaagaz-land-trial || :; }
extra() { git -C "$M" worktree list | grep -c kaagaz-land-trial || :; }
# land NAME FILE TEXT [FROM]: a branch NAME off FROM (default editor) changing FILE to TEXT, landed
land() {
	git -C "$M" worktree add -q -b "$1" "$T/$1" "${4:-editor}"
	(cd "$T/$1" && printf '%s\n' "$3" >"$2" && git add "$2" && git commit -q -m "$1" && scripts/land >"$T/$1.out" 2>&1)
}

# 1 mtime. b1 changes s.txt and lands (the land tree is made); s.txt there is aged. b2, off the
# fork (s.txt still v1 there), changes only f.txt and lands: s.txt must not be rewritten.
land b1 s.txt v2 || fail "1: b1 did not land: $(cat "$T/b1.out")"
[ "$(cat "$LT/s.txt")" = v2 ] || fail "1: land tree s.txt is not v2"
old "$LT/s.txt"
land b2 f.txt f "$fork" || fail "1: b2 did not land: $(cat "$T/b2.out")"
[ "$(cat "$LT/s.txt")" = v2 ] && [ -f "$LT/f.txt" ] || fail "1: land tree does not hold editor plus b2"
rewritten "$LT/s.txt" && fail "1: s.txt was rewritten in the land tree (a file the branch did not change)"
[ -z "$(trials)" ] && [ "$(extra)" = 0 ] || fail "1: a throwaway tree is left: $(trials)"

# 2 conflict. b3 off the fork changes s.txt: conflicts with editor's v2.
e=$(git -C "$M" rev-parse editor); h=$(git -C "$LT" rev-parse HEAD); old "$LT/s.txt"
rc=0; land b3 s.txt mine "$fork" || rc=$?
[ $rc = 1 ] || fail "2: land exit $rc, want 1: $(cat "$T/b3.out")"
grep -q 'conflicts with editor' "$T/b3.out" || fail "2: the conflict is not said: $(cat "$T/b3.out")"
[ "$(git -C "$M" rev-parse editor)" = "$e" ] || fail "2: editor moved"
[ "$(git -C "$LT" rev-parse HEAD)" = "$h" ] && [ -z "$(git -C "$LT" status --porcelain)" ] || fail "2: the land tree moved or is dirty"
rewritten "$LT/s.txt" && fail "2: the land tree's s.txt was rewritten"
[ "$(git -C "$T/b3" rev-parse HEAD)" = "$(git -C "$M" rev-parse b3)" ] && [ "$(cat "$T/b3/s.txt")" = mine ] || fail "2: the branch or its worktree changed"
git -C "$T/b3" status | grep -q 'rebase in progress' && fail "2: the branch's worktree is mid-rebase"
[ -z "$(trials)" ] && [ "$(extra)" = 0 ] || fail "2: a throwaway tree is left: $(trials)"

# 3 dirty. An edit, an untracked and an ignored file left in the land tree.
echo junk >>"$LT/s.txt"; echo j >"$LT/junk.txt"; echo i >"$LT/ign"
land b4 g.txt g || fail "3: b4 did not land: $(cat "$T/b4.out")"
[ "$(cat "$LT/s.txt")" = v2 ] && [ ! -e "$LT/junk.txt" ] && [ ! -e "$LT/ign" ] || fail "3: the land tree was not cleaned"

# 4 killed. A throwaway tree a SIGKILLed land left, registered, one with its directory, one without.
for k in a b; do mkdir -p "$TMPDIR/kaagaz-land-trial.$k"; git -C "$M" worktree add -q --detach "$TMPDIR/kaagaz-land-trial.$k/w" "$fork"; done
rm -rf "$TMPDIR/kaagaz-land-trial.b"
land b5 h.txt h || fail "4: b5 did not land: $(cat "$T/b5.out")"
[ "$(git -C "$M" rev-parse editor)" = "$(git -C "$M" rev-parse b5)" ] || fail "4: editor is not at b5"
git -C "$M" worktree remove -f -f "$TMPDIR/kaagaz-land-trial.a/w"; rm -rf "$TMPDIR/kaagaz-land-trial.a"; git -C "$M" worktree prune

# 5 twice. Two lands back to back, each off the fork.
land b6 i.txt i "$fork" || fail "5: b6 did not land: $(cat "$T/b6.out")"
land b7 j.txt j "$fork" || fail "5: b7 did not land: $(cat "$T/b7.out")"
[ -f "$LT/i.txt" ] && [ -f "$LT/j.txt" ] && [ "$(git -C "$M" rev-parse editor)" = "$(git -C "$M" rev-parse b7)" ] || fail "5: editor does not hold b6 and b7"
[ -z "$(trials)" ] && [ "$(extra)" = 0 ] || fail "5: a throwaway tree is left: $(trials)"
echo "land_onecheckout_test: ok"
