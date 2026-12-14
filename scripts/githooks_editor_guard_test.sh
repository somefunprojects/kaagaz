#!/usr/bin/env bash
# The editor commit guard (scripts/githooks/pre-commit, pre-merge-commit): a commit in the main
# worktree with HEAD on refs/heads/editor is refused; every other commit, KAAGAZ_EDITOR_COMMIT=1
# and scripts/land are not. A temp repo whose core.hooksPath is a copy of this branch's hooks.
set -eu
unset CHECK_LOCKED CHECK_NOLOCK LOCK KAAGAZ_CHECK_LOCK KAAGAZ_LAND_LOG KAAGAZ_LAND_RUNS KAAGAZ_EDITOR_COMMIT
ROOT=$(cd "$(dirname "$0")/.." && pwd)
. "$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)/internal/gitenv.sh" || exit 2
T=$(mktemp -d)
trap 'rm -rf "$T" 2>/dev/null || :' EXIT
fails=0
fail() { echo "FAIL: $*"; fails=$((fails + 1)); }
export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_SYSTEM=/dev/null GIT_AUTHOR_NAME=t GIT_AUTHOR_EMAIL=t@x GIT_COMMITTER_NAME=t GIT_COMMITTER_EMAIL=t@x
export TMPDIR="$T/tmp"; mkdir -p "$TMPDIR"
export KAAGAZ_CHECK_LOCK="$TMPDIR/kaagaz-check.lock" KAAGAZ_LAND_LOG="$T/land-fail.log" KAAGAZ_LAND_RUNS="$T/land-runs.log"
WANT="refused: editor takes commits only through scripts/land; make a worktree and commit there: git worktree add <path> -b <branch> editor"

M="$T/main"; W="$T/wt"
git init -q -b editor "$M"
cd "$M"
mkdir -p scripts/internal scripts/githooks sub
cp "$ROOT/scripts/land" "$ROOT/scripts/hooks" scripts/
cp "$ROOT"/scripts/githooks/* scripts/githooks/
cp "$ROOT/scripts/internal/lock.sh" "$ROOT/scripts/internal/gitenv.sh" scripts/internal/
printf '#!/bin/sh\nexit 0\n' >scripts/check
chmod +x scripts/check scripts/hooks scripts/land
printf 'one\n' >a.txt; printf 's\n' >sub/s.txt
git add . && git commit -q -m base # before the hooks are installed: a fresh repo has no hooksPath
# A temp repo made the way the test sandboxes make theirs sees no core.hooksPath at all.
[ -z "$(git config --get core.hooksPath || :)" ] || fail "fresh temp repo already has a core.hooksPath"
scripts/hooks install >/dev/null || fail "scripts/hooks install"
[ -x scripts/githooks/pre-commit ] && [ -x scripts/githooks/pre-merge-commit ] || fail "hooks not executable"

edsha() { git -C "$M" rev-parse refs/heads/editor; }
# refused NAME CMD...: CMD fails, prints WANT as one line, and editor does not move.
refused() {
	local name=$1 before rc=0 out; shift
	before=$(edsha)
	out=$("$@" 2>&1) || rc=$?
	[ $rc -ne 0 ] || fail "$name: exited 0: $out"
	printf '%s\n' "$out" | grep -Fqx "$WANT" || fail "$name: want the guard line, got: $out"
	[ "$(edsha)" = "$before" ] || fail "$name: editor moved"
}
# allowed NAME CMD...: CMD succeeds and the guard line is not printed.
allowed() {
	local name=$1 rc=0 out; shift
	out=$("$@" 2>&1) || rc=$?
	[ $rc -eq 0 ] || fail "$name: exited $rc: $out"
	printf '%s\n' "$out" | grep -Fq "refused: editor" && fail "$name: guard line printed: $out"
	return 0
}
n=0
change() { n=$((n + 1)); printf '%s\n' "$n" >>"$1/a.txt"; git -C "$1" add a.txt; }

# 1. The main worktree on editor: commit, --amend, commit from a subdirectory refused.
change "$M"; refused "main commit" git -C "$M" commit -q -m c1
refused "main amend" git -C "$M" commit -q --amend -m amended
refused "main --amend --no-edit" git -C "$M" commit -q --amend --no-edit
refused "main commit from sub/" bash -c 'cd "$1/sub" && git commit -q -m c2' _ "$M"
git -C "$M" reset -q --hard

# 2. KAAGAZ_EDITOR_COMMIT=1 lets it through (the owner, the front).
change "$M"; allowed "main commit with KAAGAZ_EDITOR_COMMIT=1" env KAAGAZ_EDITOR_COMMIT=1 git -C "$M" commit -q -m owner
# Only exactly 1.
change "$M"; refused "KAAGAZ_EDITOR_COMMIT=0" env KAAGAZ_EDITOR_COMMIT=0 git -C "$M" commit -q -m c3
git -C "$M" reset -q --hard

# 3. Linked worktree on its own branch: commits, amends and merges go through, from any cwd.
git -C "$M" worktree add -q -b feat "$W" editor
change "$W"; allowed "linked commit" git -C "$W" commit -q -m w1
allowed "linked amend" git -C "$W" commit -q --amend -m w1b
change "$W"; allowed "linked commit from sub/" bash -c 'cd "$1/sub" && git commit -q -m w2' _ "$W"
# git -C <main> commit run from inside a linked worktree's shell: the main worktree, so refused.
change "$M"; refused "git -C main from a linked shell" bash -c 'cd "$1" && git -C "$2" commit -q -m c4' _ "$W" "$M"
git -C "$M" reset -q --hard
# A linked worktree cannot check editor out while the main worktree has it (git refuses).
rc=0; git -C "$M" worktree add -q "$T/wt-editor" editor >/dev/null 2>&1 || rc=$?
[ $rc -ne 0 ] || fail "git let a linked worktree check out editor"
# A detached linked worktree (scripts/land's land tree) commits.
git -C "$M" worktree add -q --detach "$T/wt-det" editor
change "$T/wt-det"; allowed "detached linked commit" git -C "$T/wt-det" commit -q -m det

# 4. Main worktree detached at editor's sha, or on another branch: allowed.
git -C "$M" checkout -q --detach editor
change "$M"; allowed "main detached at editor" git -C "$M" commit -q -m det-main
git -C "$M" checkout -q -b other editor
change "$M"; allowed "main on another branch" git -C "$M" commit -q -m other
git -C "$M" checkout -q editor

# 5. Merges onto editor in main: --no-ff refused by pre-merge-commit; a conflicted merge's
# commit refused by pre-commit; KAAGAZ_EDITOR_COMMIT=1 lets the merge through.
refused "main merge --no-ff" git -C "$M" merge -q --no-ff -m m1 feat
git -C "$M" merge --abort 2>/dev/null || :
git -C "$M" reset -q --hard
(cd "$W" && printf 'feat-side\n' >sub/s.txt && git commit -q -am conflict-feat)
(cd "$M" && printf 'editor-side\n' >sub/s.txt && KAAGAZ_EDITOR_COMMIT=1 git commit -q -am conflict-editor)
rc=0; git -C "$M" merge -q --no-ff -m m2 feat >/dev/null 2>&1 || rc=$?
[ $rc -ne 0 ] || fail "conflicting merge did not conflict"
(cd "$M" && printf 'both\n' >sub/s.txt && git add sub/s.txt)
refused "conflicted merge's commit" git -C "$M" commit -q --no-edit
git -C "$M" merge --abort
allowed "merge --no-ff with KAAGAZ_EDITOR_COMMIT=1" env KAAGAZ_EDITOR_COMMIT=1 git -C "$M" merge -q --no-ff -X theirs -m m3 feat
# A merge in the linked worktree (its own branch) goes through.
allowed "linked merge --no-ff" git -C "$W" merge -q --no-ff -m m4 editor

# 6. GIT_DIR / GIT_WORK_TREE from the caller.
change "$M"
refused "GIT_DIR=main" env GIT_DIR="$M/.git" GIT_WORK_TREE="$M" git commit -q -m c5
refused "relative GIT_DIR from sub/" bash -c 'cd "$1/sub" && GIT_DIR=../.git GIT_WORK_TREE=.. git commit -q -m c6' _ "$M"
git -C "$M" reset -q --hard
WGD=$(git -C "$W" rev-parse --absolute-git-dir)
change "$W"; allowed "GIT_DIR=linked" env GIT_DIR="$WGD" GIT_WORK_TREE="$W" git commit -q -m w3

# 7. The stash guard still holds beside the new hooks.
printf 'dirty\n' >"$M/a.txt"
rc=0; out=$(git -C "$M" stash push 2>&1) || rc=$?
[ $rc -ne 0 ] && printf '%s\n' "$out" | grep -Fq "refused: git stash is shared" || fail "stash not refused: $out"
git -C "$M" checkout -- a.txt

# 8. scripts/land still lands (its commits are in its land tree, editor moves by fast-forward).
git -C "$M" worktree remove --force "$T/wt-det"
(cd "$W" && git reset -q --hard editor && printf 'landed\n' >l.txt && git add l.txt && git commit -q -m to-land)
rc=0; out=$(cd "$W" && scripts/land 2>&1) || rc=$?
[ $rc -eq 0 ] || fail "land exited $rc: $out"
git -C "$M" merge-base --is-ancestor "$(git -C "$W" rev-parse feat)" editor 2>/dev/null || [ "$(edsha)" = "$(git -C "$W" rev-parse HEAD)" ] || fail "land did not move editor: $out"
[ -f "$M/l.txt" ] || fail "land: main checkout lacks the landed file"
printf '%s\n' "$out" | grep -Fq "refused: editor" && fail "land printed the guard line: $out"

# 9. Speed: the guard off editor is one git call; on editor in main, two (no go, no network).
if grep -Eq '(^|[^a-z])(go|curl|wget|ssh) ' "$ROOT/scripts/githooks/pre-commit"; then fail "pre-commit runs go or the network"; fi

[ $fails = 0 ] || { echo "githooks_editor_guard_test: FAIL ($fails)"; exit 1; }
echo "githooks_editor_guard_test: PASS"
