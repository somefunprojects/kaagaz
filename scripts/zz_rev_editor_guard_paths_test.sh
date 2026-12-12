#!/usr/bin/env bash
# Reviewer (guard-par6-xs, rev1): the editor commit guard (scripts/githooks/pre-commit) lets a
# commit through in the main worktree on editor when the shell's own path spelling differs from
# git's. The hook compares `cd <absolute git dir> && pwd -P` with `cd <common dir> && pwd -P`, and
# in the main worktree git prints the common dir relative (".git"), so the second one is the
# caller's spelling of the path:
#   1. macOS's file system ignores case: a shell that did `cd /users/me/code/kaagaz` (lower
#      case u) keeps that spelling in $PWD, bash's pwd -P keeps it too, git's absolute git dir is
#      /Users/...: the strings differ, the hook says "a linked worktree", the commit lands on editor.
#   2. An exported CDPATH whose first directory holds a .git makes `cd .git` go there (and print
#      it), so the common dir is another directory: allowed again.
# Both fail open (no commit is refused that should go through); `[ "$gd" -ef "$common" ]` (same
# inode) and `CDPATH= cd` would close them. Hermetic: temp repo, own TMPDIR, no global config.
set -eu
unset KAAGAZ_EDITOR_COMMIT CDPATH
ROOT=$(cd "$(dirname "$0")/.." && pwd)
. "$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)/internal/gitenv.sh" || exit 2
T=$(mktemp -d)
trap 'rm -rf "$T" 2>/dev/null || :' EXIT
export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_SYSTEM=/dev/null GIT_AUTHOR_NAME=t GIT_AUTHOR_EMAIL=t@x GIT_COMMITTER_NAME=t GIT_COMMITTER_EMAIL=t@x
export TMPDIR="$T/tmp"; mkdir -p "$TMPDIR"
fails=0
fail() { echo "FAIL: $*"; fails=$((fails + 1)); }

M="$T/Main"
git init -q -b editor "$M"
mkdir -p "$T/hooks"
cp "$ROOT/scripts/githooks/pre-commit" "$ROOT/scripts/githooks/pre-merge-commit" "$T/hooks/"
git -C "$M" config core.hooksPath "$T/hooks"
printf 'base\n' >"$M/a.txt"
git -C "$M" add a.txt && KAAGAZ_EDITOR_COMMIT=1 git -C "$M" commit -q -m base
n=0
change() { n=$((n + 1)); printf '%s\n' "$n" >>"$M/a.txt"; git -C "$M" add a.txt; }
# expect_refused NAME CMD...: CMD fails and editor does not move.
expect_refused() {
	local name=$1 before rc=0 out; shift
	before=$(git -C "$M" rev-parse editor)
	out=$("$@" 2>&1) || rc=$?
	[ $rc -ne 0 ] && [ "$(git -C "$M" rev-parse editor)" = "$before" ] ||
		fail "$name: a commit on editor in the main worktree went through (rc $rc): $out"
	git -C "$M" reset -q --hard "$before"
}

# Sanity: the plain spelling is refused (the guard is installed and live).
change
expect_refused "plain path" bash -c 'cd "$1" && git commit -q -m plain' _ "$M"

# 1. The same directory entered with another case (only on a case-insensitive file system).
if [ -d "$T/main" ] && [ "$(cd "$T/main" && ls -di . | awk '{print $1}')" = "$(cd "$M" && ls -di . | awk '{print $1}')" ]; then
	change
	expect_refused "cwd spelled $T/main (case differs)" bash -c 'cd "$1" && git commit -q -m lower' _ "$T/main"
else
	echo "skip: file system is case-sensitive"
fi

# 2. An exported CDPATH whose first entry holds a .git directory.
mkdir -p "$T/decoy/.git"
change
expect_refused "CDPATH=$T/decoy" env CDPATH="$T/decoy" bash -c 'cd "$1" && git commit -q -m cdpath' _ "$M"

[ $fails = 0 ] || { echo "zz_rev_editor_guard_paths_test: FAIL ($fails)"; exit 1; }
echo "zz_rev_editor_guard_paths_test: PASS"
