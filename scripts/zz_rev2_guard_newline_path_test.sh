#!/usr/bin/env bash
# Reviewer (guard-par6-xs, rev2, SMALL): scripts/githooks/pre-commit (and pre-merge-commit) fails
# open and lets a commit on editor in the main worktree through when the repository path contains a
# newline. The hook joins both git rev-parse outputs into one string and splits on the first
# newline (`${dirs%%$'\n'*}` vs `${dirs#*$'\n'}`), so an embedded newline in --absolute-git-dir
# splits the path itself instead of separating the two paths; `[ -ef ]` is false and the hook
# exits 0. Hermetic: temp repo, own TMPDIR, no global config.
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

mkdir -p "$T/hooks"
cp "$ROOT/scripts/githooks/pre-commit" "$ROOT/scripts/githooks/pre-merge-commit" "$T/hooks/"

# Sanity: a plain-path main worktree on editor refuses commits.
P="$T/plain"
git init -q -b editor "$P"
git -C "$P" config core.hooksPath "$T/hooks"
printf 'base\n' >"$P/a.txt"
git -C "$P" add a.txt && KAAGAZ_EDITOR_COMMIT=1 git -C "$P" commit -q -m base
printf 'next\n' >>"$P/a.txt" && git -C "$P" add a.txt
rc=0; git -C "$P" commit -q -m plain >/dev/null 2>&1 || rc=$?
[ $rc -ne 0 ] || fail "sanity: plain main worktree did not refuse"

# Bug: main worktree under a directory whose name contains a newline.
M="$T/dir"$'\n'"two/main"
git init -q -b editor "$M"
git -C "$M" config core.hooksPath "$T/hooks"
printf 'base\n' >"$M/a.txt"
git -C "$M" add a.txt && KAAGAZ_EDITOR_COMMIT=1 git -C "$M" commit -q -m base

before=$(git -C "$M" rev-parse editor)
printf 'c1\n' >>"$M/a.txt" && git -C "$M" add a.txt
rc=0; out=$(git -C "$M" commit -q -m nl-commit 2>&1) || rc=$?
if [ $rc -eq 0 ] || [ "$(git -C "$M" rev-parse editor)" != "$before" ]; then
	fail "commit in main worktree with newline in path went through (rc $rc): $out"
fi
git -C "$M" reset -q --hard "$before"

# Merge commit (pre-merge-commit) in the same main worktree must also be refused.
git -C "$M" branch feat "$before"
W="$T/wt"
git -C "$M" worktree add -q "$W" feat
printf 'feat\n' >"$W/f.txt" && git -C "$W" add f.txt && git -C "$W" commit -q -m feat
before=$(git -C "$M" rev-parse editor)
rc=0; out=$(git -C "$M" merge -q --no-ff -m nl-merge feat 2>&1) || rc=$?
if [ $rc -eq 0 ] || [ "$(git -C "$M" rev-parse editor)" != "$before" ]; then
	fail "merge --no-ff in main worktree with newline in path went through (rc $rc): $out"
fi

[ $fails = 0 ] || { echo "zz_rev2_guard_newline_path_test: FAIL ($fails)"; exit 1; }
echo "zz_rev2_guard_newline_path_test: PASS"
