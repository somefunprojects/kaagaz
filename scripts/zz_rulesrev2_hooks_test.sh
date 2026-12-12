#!/usr/bin/env bash
# Reviewer round-2 failing tests (review/rules-checks2) for scripts/hooks and scripts/land:
#   1. [BIG] A prunable worktree whose directory still exists on disk without .git
#      breaks scripts/land for every branch (land:88-95 checks only `[ -d "$_wt" ]`,
#      so `git -C "$_wt" config --get core.hooksPath` fails and reports `<unset>`).
#   2. [BIG] A locked worktree whose mountpoint directory exists on disk without .git
#      (unmounted volume) breaks scripts/land the same way (land:88-95).
#   3. [BIG] With extensions.worktreeConfig=true and core.hooksPath=$want set only in
#      main's --worktree config (not --local), `scripts/hooks install` (hooks:39,51-54)
#      exits 0 ("already installed") while linked worktrees have core.hooksPath unset
#      (unblocking `git stash` there and breaking `scripts/land`).
set -eu
unset CHECK_LOCKED CHECK_NOLOCK LOCK KAAGAZ_CHECK_LOCK KAAGAZ_LAND_LOG
ROOT=$(cd "$(dirname "$0")/.." && pwd)
. "$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)/internal/gitenv.sh" || exit 2
T=$(mktemp -d)
trap 'rm -rf "$T" 2>/dev/null || :' EXIT
export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_SYSTEM=/dev/null GIT_AUTHOR_NAME=t GIT_AUTHOR_EMAIL=t@x GIT_COMMITTER_NAME=t GIT_COMMITTER_EMAIL=t@x
export TMPDIR="$T/tmp"; mkdir -p "$TMPDIR"
export KAAGAZ_CHECK_LOCK="$TMPDIR/kaagaz-check.lock"

bad() { echo "FAIL [$1]: $2"; echo "$1" >>"$T/failed"; }

setup_repo() {
	local d="$1"
	rm -rf "$d"
	git init -q -b editor "$d"
	(
		cd "$d"
		mkdir -p scripts/internal scripts/githooks
		cp "$ROOT/scripts/land" "$ROOT/scripts/hooks" scripts/
		cp "$ROOT/scripts/githooks/reference-transaction" scripts/githooks/
		cp "$ROOT/scripts/internal/lock.sh" "$ROOT/scripts/internal/gitenv.sh" scripts/internal/
		printf '#!/bin/sh\nexit 0\n' >scripts/check
		chmod +x scripts/check scripts/hooks scripts/land scripts/githooks/reference-transaction
		printf 'base\n' >a.txt
		git add . && git commit -q -m base
		./scripts/hooks install >/dev/null
	)
}

# 1. [BIG] Prunable worktree whose directory remains on disk without .git must not break land.
setup_repo "$T/r1"
git -C "$T/r1" worktree add -q -b feat "$T/r1-good" editor
git -C "$T/r1" worktree add -q -b stale "$T/r1-stale" editor
rm -f "$T/r1-stale/.git"
(cd "$T/r1-good" && printf 'c1\n' >c1.txt && git add c1.txt && git commit -q -m c1)
rc=0; out=$(cd "$T/r1-good" && scripts/land 2>&1) || rc=$?
[ $rc -eq 0 ] || bad prunable_dir_breaks_land "scripts/land exited $rc with prunable dir missing .git: $out"

# 2. [BIG] Locked worktree whose empty mountpoint dir exists without .git must not break land.
setup_repo "$T/r2"
git -C "$T/r2" worktree add -q -b feat "$T/r2-good" editor
git -C "$T/r2" worktree add -q -b rem "$T/r2-locked" editor
git -C "$T/r2" worktree lock --reason "removable volume" "$T/r2-locked"
rm -rf "$T/r2-locked" && mkdir -p "$T/r2-locked"
(cd "$T/r2-good" && printf 'c2\n' >c2.txt && git add c2.txt && git commit -q -m c2)
rc=0; out=$(cd "$T/r2-good" && scripts/land 2>&1) || rc=$?
[ $rc -eq 0 ] || bad locked_mountpoint_breaks_land "scripts/land exited $rc with locked empty mountpoint dir: $out"

# 3. [BIG] hooks install must not report "already installed" when only main's --worktree
#    config sets core.hooksPath and a linked worktree is left unprotected.
setup_repo "$T/r3"
git -C "$T/r3" worktree add -q -b feat "$T/r3-wt" editor
git -C "$T/r3" config --local --unset core.hooksPath
git -C "$T/r3" config --local extensions.worktreeConfig true
MAIN3_P=$(cd "$T/r3" && pwd -P)
git -C "$T/r3" config --worktree core.hooksPath "$MAIN3_P/scripts/githooks"
rc_inst=0; out_inst=$(cd "$T/r3" && scripts/hooks install 2>&1) || rc_inst=$?
printf 'dirty\n' >"$T/r3-wt/a.txt"
rc_stash=0; git -C "$T/r3-wt" stash push -q >/dev/null 2>&1 || rc_stash=$?
if [ $rc_inst -eq 0 ] && [ $rc_stash -eq 0 ]; then
	bad hooks_install_main_worktree_only "hooks install exited 0 ('$out_inst') while linked worktree remained unprotected (git stash exited 0)"
fi

if [ -s "$T/failed" ]; then
	echo "zz_rulesrev2_hooks_test: FAIL ($(tr '\n' ' ' <"$T/failed"))"
	exit 1
fi
echo "zz_rulesrev2_hooks_test: ok"
