#!/usr/bin/env bash
# Reviewer test for mach/land-onecheckout (Cure 1: trial_clean):
# When SIGTERM interrupts `git worktree add` mid-checkout, `worktree remove -f -f` fails on
# the half-made throwaway tree, so `trial_clean` falls back to global `git worktree prune`
# and deletes unrelated prunable worktrees.
set -eu
unset CHECK_LOCKED CHECK_NOLOCK LOCK KAAGAZ_CHECK_LOCK KAAGAZ_LAND_TREE LAND_DETACHED LAND_FOREGROUND
ROOT=$(cd "$(dirname "$0")/.." && pwd)
. "$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)/internal/gitenv.sh" || exit 2
T=$(mktemp -d)
trap 'chmod -R u+w "$T" 2>/dev/null; rm -rf "$T" 2>/dev/null || :' EXIT
fails=0
bad() { echo "FAIL: $*"; fails=1; }
export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_SYSTEM=/dev/null GIT_AUTHOR_NAME=t GIT_AUTHOR_EMAIL=t@x GIT_COMMITTER_NAME=t GIT_COMMITTER_EMAIL=t@x
export TMPDIR="$T/tmp"; mkdir -p "$TMPDIR"
export KAAGAZ_CHECK_LOCK="$T/check.lock"

M="$T/main" W="$T/b1"
git init -q -b editor "$M"
mkdir -p "$M/scripts/internal" "$M/notes"
cp "$ROOT/scripts/land" "$M/scripts/"
cp "$ROOT/scripts/internal/lock.sh" "$ROOT/scripts/internal/gitenv.sh" "$M/scripts/internal/"
printf '#!/bin/sh\nexit 0\n' >"$M/scripts/check"; chmod +x "$M/scripts/check"
printf 's.txt filter=slow\n' >"$M/.gitattributes"
printf 'v1\n' >"$M/s.txt"
git -C "$M" add . && git -C "$M" commit -q -m base
git -C "$M" config gc.auto 0
git -C "$M" config maintenance.auto false
git -C "$M" config gc.worktreePruneExpire never

git -C "$M" worktree add -q --detach "$T/stale-wt" editor
rm -rf "$T/stale-wt"
[ "$(git -C "$M" worktree list --porcelain | grep -c '^prunable')" = 1 ] || bad "setup: want 1 prunable worktree"

git -C "$M" worktree add -q -b b1 "$W" editor
printf 'b1\n' >"$W/b1.txt" && git -C "$W" add b1.txt && git -C "$W" commit -q -m b1
printf 'e2\n' >"$M/e2.txt" && git -C "$M" add e2.txt && git -C "$M" commit -q -m e2
git -C "$M" config filter.slow.smudge "sh -c 'case \"\$PWD\" in *kaagaz-land-trial*) touch \"$T/in_add\"; sleep 3 ;; esac; cat'"
git -C "$M" config filter.slow.clean cat

perl -MPOSIX -e 'POSIX::setsid(); exec @ARGV' bash -c "cd '$W' && LAND_FOREGROUND=1 scripts/land >'$T/out' 2>&1" &
lpid=$!
for _ in $(seq 1 60); do [ -f "$T/in_add" ] && break; sleep 0.05; done
[ -f "$T/in_add" ] || bad "setup: smudge filter did not run inside throwaway worktree"
kill -TERM -- "-$lpid" 2>/dev/null || kill -TERM "$lpid" 2>/dev/null || :
wait "$lpid" 2>/dev/null || :
sleep 0.2

trials=$(ls "$TMPDIR" | grep kaagaz-land-trial || :)
[ -z "$trials" ] || bad "trial_clean left directory in TMPDIR: $trials"
[ "$(git -C "$M" worktree list --porcelain | grep -c 'kaagaz-land-trial')" = 0 ] ||
	bad "trial_clean left throwaway worktree registered"
[ "$(git -C "$M" worktree list --porcelain | grep -c '^prunable')" = 1 ] ||
	bad "trial_clean pruned an unrelated prunable worktree after SIGTERM mid-worktree-add"

[ "$fails" = 0 ] || exit 1
echo "zz_rev2_onecheck_sigterm_add_test: ok"
