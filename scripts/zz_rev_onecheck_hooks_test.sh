#!/usr/bin/env bash
# Reviewer test for 89ea41f08 (mach/land-onecheckout): the real rebase in the throwaway worktree
# (scripts/land lines 725-727) omits `-c core.hooksPath=/dev/null`, `-c commit.gpgsign=false`,
# `-c tag.gpgsign=false`, and `-c rerere.enabled=false` (unlike trial_run and trial_clean).
# A post-checkout or pre-rebase hook fires inside kaagaz-land-trial.*, and failing hooks or
# commit.gpgsign=true cause scripts/land to falsely report a rebase conflict.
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

mkrepo() {
	local d="$T/$1"
	export KAAGAZ_CHECK_LOCK="$d/check.lock"
	M="$d/main" W="$d/b1"
	git init -q -b editor "$M"
	mkdir -p "$M/scripts/internal" "$M/notes"
	cp "$ROOT/scripts/land" "$M/scripts/"
	cp "$ROOT/scripts/internal/lock.sh" "$ROOT/scripts/internal/gitenv.sh" "$M/scripts/internal/"
	printf '#!/bin/sh\nexit 0\n' >"$M/scripts/check"; chmod +x "$M/scripts/check"
	printf 'v1\n' >"$M/s.txt"
	git -C "$M" add . && git -C "$M" commit -q -m base
	git -C "$M" worktree add -q -b b1 "$W" editor
	printf 'b1\n' >"$W/b1.txt" && git -C "$W" add b1.txt && git -C "$W" commit -q -m b1
	printf 'e2\n' >"$M/e2.txt" && git -C "$M" add e2.txt && git -C "$M" commit -q -m e2
}

# 1. post-checkout must not fire in the throwaway rebase tree (kaagaz-land-trial.*).
mkrepo postcheckout
printf '#!/bin/sh\ncase "$PWD" in *kaagaz-land-trial*) echo "$PWD" >>"%s/hook.log"; echo dirty >>s.txt ;; esac\nexit 0\n' "$T/postcheckout" >"$M/.git/hooks/post-checkout"
chmod +x "$M/.git/hooks/post-checkout"
rc=0
(cd "$W" && LAND_FOREGROUND=1 scripts/land >"$T/postcheckout/out" 2>&1) || rc=$?
[ ! -s "$T/postcheckout/hook.log" ] || bad "1: post-checkout fired in throwaway tree: $(cat "$T/postcheckout/hook.log")"
[ "$rc" = 0 ] || bad "1: land exited $rc: $(cat "$T/postcheckout/out")"

# 2. pre-rebase must not fire in the throwaway rebase tree and cause a false conflict.
mkrepo prerebase
printf '#!/bin/sh\nexit 1\n' >"$M/.git/hooks/pre-rebase"
chmod +x "$M/.git/hooks/pre-rebase"
rc=0
(cd "$W" && LAND_FOREGROUND=1 scripts/land >"$T/prerebase/out" 2>&1) || rc=$?
[ "$rc" = 0 ] || bad "2: pre-rebase caused land exit $rc: $(cat "$T/prerebase/out")"

# 3. commit.gpgsign=true in git config must not break the throwaway rebase as a false conflict.
mkrepo gpgsign
git -C "$M" config commit.gpgsign true
git -C "$M" config gpg.program /usr/bin/false
rc=0
(cd "$W" && LAND_FOREGROUND=1 scripts/land >"$T/gpgsign/out" 2>&1) || rc=$?
[ "$rc" = 0 ] || bad "3: commit.gpgsign=true caused land exit $rc: $(cat "$T/gpgsign/out")"

[ "$fails" = 0 ] || exit 1
echo "zz_rev_onecheck_hooks_test: ok"
