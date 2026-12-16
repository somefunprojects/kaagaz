#!/usr/bin/env bash
# Reviewer test for 89ea41f08 (mach/land-onecheckout): trial_clean() now runs on every land
# (even when the lock is free) and executes `git worktree prune` with no expiry, wiping out
# unrelated prunable worktree registrations even with gc.worktreePruneExpire=never.
set -eu
unset CHECK_LOCKED CHECK_NOLOCK LOCK KAAGAZ_CHECK_LOCK KAAGAZ_LAND_TREE LAND_DETACHED LAND_FOREGROUND
ROOT=$(cd "$(dirname "$0")/.." && pwd)
. "$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)/internal/gitenv.sh" || exit 2
T=$(mktemp -d)
trap 'chmod -R u+w "$T" 2>/dev/null; rm -rf "$T" 2>/dev/null || :' EXIT
fail() { echo "FAIL: $*"; exit 1; }
export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_SYSTEM=/dev/null GIT_AUTHOR_NAME=t GIT_AUTHOR_EMAIL=t@x GIT_COMMITTER_NAME=t GIT_COMMITTER_EMAIL=t@x
export TMPDIR="$T/tmp"; mkdir -p "$TMPDIR"
export KAAGAZ_CHECK_LOCK="$T/check.lock"

M="$T/main" W="$T/b1"
git init -q -b editor "$M"
mkdir -p "$M/scripts/internal" "$M/notes"
cp "$ROOT/scripts/land" "$M/scripts/"
cp "$ROOT/scripts/internal/lock.sh" "$ROOT/scripts/internal/gitenv.sh" "$M/scripts/internal/"
printf '#!/bin/sh\nexit 0\n' >"$M/scripts/check"; chmod +x "$M/scripts/check"
printf 'v1\n' >"$M/s.txt"
git -C "$M" add . && git -C "$M" commit -q -m base
git -C "$M" config gc.auto 0
git -C "$M" config maintenance.auto false
git -C "$M" config gc.worktreePruneExpire never

# An unrelated prunable worktree (its directory missing, kept by gc.worktreePruneExpire=never).
git -C "$M" worktree add -q --detach "$T/stale-wt" editor
rm -rf "$T/stale-wt"
[ "$(git -C "$M" worktree list --porcelain | grep -c '^prunable')" = 1 ] || fail "setup: want 1 prunable worktree"

git -C "$M" worktree add -q -b b1 "$W" editor
printf 'b1\n' >"$W/b1.txt" && git -C "$W" add b1.txt && git -C "$W" commit -q -m b1
(cd "$W" && LAND_FOREGROUND=1 scripts/land >"$T/out" 2>&1) || fail "land failed: $(cat "$T/out")"

[ "$(git -C "$M" worktree list --porcelain | grep -c '^prunable')" = 1 ] ||
	fail "land pruned an unrelated prunable worktree (gc.worktreePruneExpire=never)"

echo "zz_rev_onecheck_prune_test: ok"
