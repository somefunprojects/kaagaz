#!/usr/bin/env bash
# Reviewer failing tests (review/rules-checks) for scripts/githooks/reference-transaction,
# scripts/hooks, and scripts/land:
#   1. [SMALL] With >=2 pre-existing stashes, `git stash drop` and `git stash pop`
#      succeed (exit 0) and update refs/stash without firing reference-transaction.
#   2. [SMALL] With 1 pre-existing stash, `git stash branch <name>` switches branches,
#      applies the diff, and truncates .git/logs/refs/stash to 0 bytes before refusal.
#   3. [SMALL] With extensions.worktreeConfig=true and a linked worktree overriding
#      core.hooksPath, scripts/land in that worktree succeeds and `git stash` is unblocked.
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
	)
}

# 1. [SMALL] >=2 pre-existing stashes: drop and pop bypass reference-transaction.
setup_repo "$T/r1"
(
	cd "$T/r1"
	printf 's1\n' >a.txt && git stash push -q -m s1
	printf 's2\n' >a.txt && git stash push -q -m s2
	./scripts/hooks install >/dev/null
	before=$(git rev-parse refs/stash)
	rc=0; out=$(git stash drop 2>&1) || rc=$?
	after=$(git rev-parse refs/stash)
	if [ $rc -eq 0 ] || [ "$before" != "$after" ]; then
		bad multi_stash_drop "git stash drop with 2 stashes exited $rc and moved refs/stash ($before -> $after): $out"
	fi
)

# 2. [SMALL] 1 pre-existing stash: git stash branch mutates branch, worktree, and truncates stash reflog.
setup_repo "$T/r2"
(
	cd "$T/r2"
	printf 's1\n' >a.txt && git stash push -q -m s1
	./scripts/hooks install >/dev/null
	before_branch=$(git symbolic-ref --short HEAD)
	before_log=$(wc -c <.git/logs/refs/stash | tr -d ' ')
	rc=0; out=$(git stash branch rescued 2>&1) || rc=$?
	after_branch=$(git symbolic-ref --short HEAD)
	after_log=$(wc -c <.git/logs/refs/stash | tr -d ' ')
	if [ "$after_branch" != "$before_branch" ] || [ "$after_log" != "$before_log" ]; then
		bad stash_branch "git stash branch left branch=$after_branch (was $before_branch) and stash log=${after_log}B (was ${before_log}B) before rc=$rc"
	fi
)

# 3. [SMALL] extensions.worktreeConfig override in a linked worktree bypasses hook and scripts/land check.
setup_repo "$T/r3"
(
	cd "$T/r3"
	./scripts/hooks install >/dev/null
	git config extensions.worktreeConfig true
	git worktree add -q -b feat "$T/r3-wt" editor
	git -C "$T/r3-wt" config --worktree core.hooksPath /dev/null
	printf 'wt-edit\n' >"$T/r3-wt/a.txt"
	rc_stash=0; git -C "$T/r3-wt" stash push -q >/dev/null 2>&1 || rc_stash=$?
	(cd "$T/r3-wt" && git checkout -q -- a.txt && printf 'c\n' >c.txt && git add c.txt && git commit -q -m c)
	rc_land=0; out=$(cd "$T/r3-wt" && scripts/land 2>&1) || rc_land=$?
	if [ $rc_stash -eq 0 ] && [ $rc_land -eq 0 ]; then
		bad worktree_config_bypass "linked worktree with --worktree core.hooksPath=/dev/null allowed both git stash (rc=0) and scripts/land (rc=0)"
	fi
)

if [ -s "$T/failed" ]; then
	echo "zz_rulesrev_hooks_test: FAIL ($(tr '\n' ' ' <"$T/failed"))"
	exit 1
fi
echo "zz_rulesrev_hooks_test: ok"
