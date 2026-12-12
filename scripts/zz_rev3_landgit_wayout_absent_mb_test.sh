#!/usr/bin/env bash
# Reviewer test (round 3, land-runs-in-git): when a branch is refused for changing
# notes/land-runs.log and its merge-base ($mb) predates notes/land-runs.log (e.g. a refused
# fast-forward on the first landing, or a branch cut before notes/land-runs.log existed),
# scripts/land tells the user to run `git checkout <mb> -- notes/land-runs.log, commit, run again`.
# That command fails with "pathspec 'notes/land-runs.log' did not match any file(s) known to git"
# because notes/land-runs.log did not exist at $mb (`git rm notes/land-runs.log` is needed).
set -eu
unset CHECK_LOCKED CHECK_NOLOCK LOCK KAAGAZ_CHECK_LOCK KAAGAZ_LAND_LOG KAAGAZ_LAND_RUNS KAAGAZ_LAND_TREE
ROOT=$(cd "$(dirname "$0")/.." && pwd)
. "$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)/internal/gitenv.sh" || exit 2
T=$(mktemp -d)
trap 'chmod -R u+w "$T" 2>/dev/null; rm -rf "$T" 2>/dev/null || :' EXIT
export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_SYSTEM=/dev/null GIT_AUTHOR_NAME=t GIT_AUTHOR_EMAIL=t@x GIT_COMMITTER_NAME=t GIT_COMMITTER_EMAIL=t@x
export TMPDIR="$T/tmp"; mkdir -p "$TMPDIR"
export KAAGAZ_CHECK_LOCK="$TMPDIR/kaagaz-check.lock"

M="$T/main"
git init -q -b editor "$M"; cd "$M"
mkdir -p scripts/internal notes
cp "$ROOT/scripts/land" scripts/
cp "$ROOT/scripts/internal/lock.sh" "$ROOT/scripts/internal/gitenv.sh" scripts/internal/
cp "$ROOT/.gitattributes" .
printf '#!/bin/sh\nexit 0\n' >scripts/check; chmod +x scripts/check
printf '# NEXT\n' >notes/NEXT.md; echo a >a; git add . && git commit -q -m base

# Shim git so the first landing's fast-forward merge fails after adopt moved b1 to the CHECK commit
# (which added notes/land-runs.log on top of a base where notes/land-runs.log did not exist).
mkdir -p "$T/shim"
real=$(command -v git)
printf '#!/bin/sh\nfor a; do case "$a" in merge) [ "${FAILGIT:-}" = merge ] && exit 1;; esac; done\nexec "%s" "$@"\n' "$real" >"$T/shim/git"
chmod +x "$T/shim/git"

git -C "$M" worktree add -q -b b1 "$T/b1" editor
(cd "$T/b1" && echo 1 >f1 && git add f1 && git commit -q -m b1)

rc=0; out=$(cd "$T/b1" && FAILGIT=merge PATH="$T/shim:$PATH" scripts/land 2>&1) || rc=$?
[ $rc -eq 1 ] || { echo "SETUP FAIL: expected refused fast-forward (exit 1), got $rc: $out"; exit 1; }

# Retry without the shim: b1 now holds land's CHECK commit (with notes/land-runs.log) and is refused.
rc=0; out=$(cd "$T/b1" && scripts/land 2>&1) || rc=$?
[ $rc -eq 1 ] && grep -q 'changes notes/land-runs.log' <<<"$out" || { echo "SETUP FAIL: expected refusal on retry, got exit $rc: $out"; exit 1; }

# Extract the exact git recovery command printed by scripts/land and run it.
cmd=$(sed -n 's/.*editor untouched: \(git [^,]*\), commit, run again.*/\1/p' <<<"$out" | head -n 1)
if [ -z "$cmd" ]; then
	echo "FAIL: could not parse recovery command from refusal output: $out"
	exit 1
fi

rc=0; cmdout=$(cd "$T/b1" && eval "$cmd" 2>&1) || rc=$?
if [ $rc -ne 0 ]; then
	echo "FAIL: suggested recovery command '$cmd' failed (exit $rc): $cmdout"
	exit 1
fi

(cd "$T/b1" && git commit -q -m "take notes/land-runs.log back")
rc=0; out=$(cd "$T/b1" && scripts/land 2>&1) || rc=$?
if [ $rc -ne 0 ]; then
	echo "FAIL: landing after suggested recovery command failed (exit $rc): $out"
	exit 1
fi
echo PASS
