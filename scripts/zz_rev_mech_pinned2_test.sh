#!/usr/bin/env bash
# Reviewer test (rev-mech, a721eb83a): two false greens where editor moves to a commit whose tree
# scripts/check fast fails on:
#  1. An untracked non-.go file (e.g. testdata/fixture.txt or //go:embed asset) in the worktree
#     makes scripts/check pass in the live worktree, passes land's *.go-only untracked guards
#     (scripts/land:60,196), and lands a tree onto editor that lacks the file and fails check.
#  2. When editor moves by a notes-only commit during try 1, a commit made on the branch before
#     try 2's cur=$(git rev-parse HEAD) (:182) touching notes/ (here with merge-conflict markers
#     that real scripts/check:104 rejects) passes notes_only "$checked_head" "$cur" (:183),
#     skips check, and lands on editor unchecked.
# Throwaway repos, stub scripts/check, own TMPDIR, lock and logs.
set -eu
unset CHECK_LOCKED CHECK_NOLOCK LOCK KAAGAZ_CHECK_LOCK KAAGAZ_LAND_LOG KAAGAZ_LAND_RUNS
ROOT=$(cd "$(dirname "$0")/.." && pwd)
. "$ROOT/scripts/internal/gitenv.sh" || exit 2
T=$(mktemp -d)
trap 'chmod -R u+w "$T" 2>/dev/null; rm -rf "$T" 2>/dev/null || :' EXIT
export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_SYSTEM=/dev/null GIT_AUTHOR_NAME=t GIT_AUTHOR_EMAIL=t@x GIT_COMMITTER_NAME=t GIT_COMMITTER_EMAIL=t@x
export TMPDIR="$T/tmp"; mkdir -p "$TMPDIR"
export KAAGAZ_CHECK_LOCK="$TMPDIR/kaagaz-check.lock"

init_repo() { # init_repo DIR
	local d=$1
	git init -q -b editor "$d"
	mkdir -p "$d/scripts/internal" "$d/notes"
	cp "$ROOT/scripts/land" "$d/scripts/"
	cp "$ROOT/scripts/internal/lock.sh" "$ROOT/scripts/internal/gitenv.sh" "$d/scripts/internal/"
	cat >"$d/scripts/check" <<'STUB'
#!/bin/sh
if [ -f need-fixture ] && [ ! -f testdata/fixture.txt ]; then
	echo "missing testdata/fixture.txt" >&2
	exit 1
fi
if git grep -qE '^<<<<<<< ' -- . 2>/dev/null; then
	echo "merge-conflict marker found" >&2
	exit 1
fi
if [ -n "${MOVE_EDITOR_ONCE:-}" ] && [ ! -f "$MOVE_EDITOR_ONCE" ]; then
	: >"$MOVE_EDITOR_ONCE"
	(cd "$MAIN_WT" && echo "front update" >>notes/NOW.md && git add notes/NOW.md && git commit -q -m "front: notes/NOW.md")
fi
echo "| row $(date +%s) |" >>notes/CHECK.md
exit 0
STUB
	chmod +x "$d/scripts/check"
	printf '# NEXT\n' >"$d/notes/NEXT.md"
	printf '# CHECK\n' >"$d/notes/CHECK.md"
	printf '# NOW\n' >"$d/notes/NOW.md"
	echo a >"$d/a"
	(cd "$d" && git add . && git commit -q -m base)
}

failed=0

# Case 1: untracked non-.go file in worktree lets check pass on a tree editor never gets.
M1="$T/m1"; W1="$T/wt1"
init_repo "$M1"
git -C "$M1" worktree add -q -b f1 "$W1" editor
(cd "$W1" && echo need >need-fixture && git add need-fixture && git commit -q -m "needs fixture")
mkdir -p "$W1/testdata" && echo ok >"$W1/testdata/fixture.txt"
before1=$(git -C "$M1" rev-parse editor)
out1=$(cd "$W1" && scripts/land 2>&1) || :
after1=$(git -C "$M1" rev-parse editor)
if [ "$after1" != "$before1" ] && ! (cd "$M1" && scripts/check fast >/dev/null 2>&1); then
	echo "FAIL: case 1 (untracked non-.go file): editor moved to $after1 which FAILS scripts/check; land said: $out1"
	failed=1
fi

# Case 2: branch commit touching notes/ made after try 1's check rides try 2's notes_only skip.
M2="$T/m2"; W2="$T/wt2"
init_repo "$M2"
git -C "$M2" worktree add -q -b f2 "$W2" editor
(cd "$W2" && echo b >b && git add b && git commit -q -m "code change")
cat >"$M2/.git/hooks/post-rewrite" <<HOOK
#!/bin/sh
[ ! -f "$T/hook-fired" ] || exit 0
: >"$T/hook-fired"
(cd "$W2" && printf '<<<<<<< HEAD\nbad\n' >notes/late.md && git add notes/late.md && git commit -q -m "unchecked branch notes commit")
HOOK
chmod +x "$M2/.git/hooks/post-rewrite"
out2=$(cd "$W2" && MAIN_WT="$M2" MOVE_EDITOR_ONCE="$T/moved" scripts/land 2>&1) || :
after2=$(git -C "$M2" rev-parse editor)
if git -C "$M2" show editor:notes/late.md >/dev/null 2>&1; then
	echo "FAIL: case 2 (try 2 notes_only skip): unchecked branch commit notes/late.md (with conflict marker) reached editor ($after2); land said: $out2"
	failed=1
fi

[ $failed -eq 0 ] || exit 1
echo "zz_rev_mech_pinned2: ok"
