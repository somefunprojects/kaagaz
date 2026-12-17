#!/usr/bin/env bash
# scripts/land runs scripts/guards on the branch rebased onto editor BEFORE it takes a ticket (front,
# 2026-12-16: a 2 s guard red held the lock 44 min):
#  1. a guard red: land exits 1 with the guard's output, takes no ticket, starts no check, moves nothing,
#     and logs the failure as "guards";
#  2. the guards run on the branch REBASED onto editor (a guard that only editor's newer commit makes pass);
#  3. a notes-only branch does not run guards;
#  4. guards green: the land goes on and lands;
#  5. a branch with no scripts/guards makes no throwaway worktree for it.
# Stand-in check, guards and nextrows; throwaway locks and repository.
set -u
unset CHECK_LOCKED CHECK_NOLOCK LOCK KAAGAZ_CHECK_LOCK KAAGAZ_LAND_TREE LAND_DETACHED LAND_FOREGROUND LOCK_ARRIVAL GOFLAGS
ROOT=$(cd "$(dirname "$0")/.." && pwd)
. "$ROOT/scripts/internal/gitenv.sh" || exit 2
T=$(mktemp -d)
trap 'chmod -R u+rwX "$T" 2>/dev/null; rm -rf "$T" 2>/dev/null || :' EXIT
fails=0
bad() { echo "FAIL [$case]: $*"; fails=1; }
export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_SYSTEM=/dev/null GIT_AUTHOR_NAME=t GIT_AUTHOR_EMAIL=t@x GIT_COMMITTER_NAME=t GIT_COMMITTER_EMAIL=t@x
export TMPDIR="$T/tmp"; mkdir -p "$TMPDIR"
export KAAGAZ_CHECK_LOCK="$T/check.lock" KAAGAZ_LAND_LOG="$T/fail.log" KAAGAZ_LAND_RUNS="$T/runs.log"
M="$T/main"
git init -q -b editor "$M"
mkdir -p "$M/scripts/internal" "$M/notes"
cp "$ROOT/scripts/land" "$M/scripts/"
cp "$ROOT/scripts/internal/lock.sh" "$ROOT/scripts/internal/gitenv.sh" "$M/scripts/internal/"
printf '#!/bin/sh\necho ran >>"%s/check.ran"\nexit 0\n' "$T" >"$M/scripts/check"
# The stand-in guard: red while the tree has a file named RED, unless it also has CURE; it says where it ran.
printf '#!/bin/sh\necho "$PWD" >>"%s/guards.ran"\nif [ -e RED ] && [ ! -e CURE ]; then echo "guard: planted red (RED)"; exit 1; fi\necho "guards ok"\n' "$T" >"$M/scripts/guards"
printf '#!/bin/sh\nexit 0\n' >"$M/scripts/nextrows"
chmod +x "$M/scripts/check" "$M/scripts/guards" "$M/scripts/nextrows"
echo v1 >"$M/s.txt"; echo n >"$M/notes/a.md"
git -C "$M" add . && git -C "$M" commit -q -m base
branch() { # branch NAME FILE...: a worktree on a new branch off editor with FILEs added; sets W
	W="$T/$1"; git -C "$M" worktree add -q -b "$1" "$W" editor; shift
	for f; do echo x >"$W/$f"; done
	git -C "$W" add . && git -C "$W" commit -q -m b
}
land() { (cd "$W" && LAND_FOREGROUND=1 scripts/land >"$T/out" 2>&1); }

case=guard-red
branch red RED
: >"$T/guards.ran"; rm -f "$T/check.ran"; e0=$(git -C "$M" rev-parse editor)
land; rc=$?
[ $rc = 1 ] || bad "exit $rc, want 1: $(cat "$T/out")"
grep -q 'guard: planted red' "$T/out" || bad "the guard's output is not shown: $(cat "$T/out")"
grep -q 'scripts/guards fails on red rebased onto editor; not queued' "$T/out" || bad "no refusal line: $(cat "$T/out")"
[ ! -e "$T/check.ran" ] || bad "a check started"
[ -z "$(ls "$KAAGAZ_CHECK_LOCK.q" 2>/dev/null)" ] || bad "a ticket was left: $(ls "$KAAGAZ_CHECK_LOCK.q")"
[ ! -d "$KAAGAZ_CHECK_LOCK" ] || bad "the lock was taken"
[ "$(git -C "$M" rev-parse editor)" = "$e0" ] || bad "editor moved"
grep -q 'kaagaz-land-trial' "$T/guards.ran" || bad "guards did not run in a throwaway worktree: $(cat "$T/guards.ran")"
grep -qP '\tguards\tred\t' "$T/fail.log" 2>/dev/null || grep -q "	guards	red	" "$T/fail.log" || bad "the failure log has no guards line: $(cat "$T/fail.log" 2>/dev/null)"
[ -z "$(ls "$TMPDIR" | grep kaagaz-land-trial)" ] || bad "the throwaway worktree was left: $(ls "$TMPDIR")"

case=rebased
echo c >"$M/CURE" && git -C "$M" add CURE && git -C "$M" commit -q -m cure # editor now cures the guard
: >"$T/guards.ran"
land; rc=$?
[ $rc = 0 ] || bad "the branch, red alone but green rebased onto editor, did not land (exit $rc): $(cat "$T/out")"
[ -s "$T/guards.ran" ] || bad "guards did not run"

case=notes-only
branch notes notes/b.md
echo x >"$M/RED" && rm -f "$M/CURE" && git -C "$M" add -A && git -C "$M" commit -q -m red-on-editor # a guard red on editor itself
: >"$T/guards.ran"
land; rc=$?
[ $rc = 0 ] || bad "exit $rc: $(cat "$T/out")"
[ ! -s "$T/guards.ran" ] || bad "a notes-only land ran guards"
grep -q 'not queued' "$T/out" && bad "a notes-only land was refused by guards: $(cat "$T/out")"

case=guards-green
git -C "$M" rm -q RED && git -C "$M" commit -q -m green
branch green g.txt
rm -f "$T/check.ran"; : >"$T/guards.ran"
land; rc=$?
[ $rc = 0 ] || bad "exit $rc: $(cat "$T/out")"
[ -s "$T/guards.ran" ] && [ -e "$T/check.ran" ] || bad "guards then the check did not both run"

case=no-guards
branch noguards n.txt
git -C "$W" rm -q scripts/guards && git -C "$W" commit -q -m no-guards
: >"$T/guards.ran"; rm -f "$T/check.ran"
mkdir -p "$T/bin"; printf '#!/bin/sh\ncase " $* " in *" worktree add "*kaagaz-land-trial*refs/heads/*) echo "$*" >>"%s/trial.adds" ;; esac\nexec %s "$@"\n' "$T" "$(command -v git)" >"$T/bin/git"; chmod +x "$T/bin/git"
(cd "$W" && PATH="$T/bin:$PATH" LAND_FOREGROUND=1 scripts/land >"$T/out" 2>&1); rc=$?
[ $rc = 0 ] || bad "exit $rc: $(cat "$T/out")"
[ ! -s "$T/trial.adds" ] || bad "a throwaway worktree was made with no guards to run: $(cat "$T/trial.adds")"

[ $fails = 0 ] && echo "land_guards_test: ok" || exit 1
