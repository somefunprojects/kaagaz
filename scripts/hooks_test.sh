#!/usr/bin/env bash
# Self-contained test of the stash reference-transaction hook, scripts/hooks install,
# and scripts/land's pre-lock hook check. Runs entirely in a throwaway temp dir.
set -eu
unset CHECK_LOCKED CHECK_NOLOCK LOCK KAAGAZ_CHECK_LOCK KAAGAZ_LAND_LOG
ROOT=$(cd "$(dirname "$0")/.." && pwd)
. "$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)/internal/gitenv.sh" || exit 2
T=$(mktemp -d)
trap 'rm -rf "$T" 2>/dev/null || :' EXIT
fail() { echo "FAIL: $*"; exit 1; }
export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_SYSTEM=/dev/null GIT_AUTHOR_NAME=t GIT_AUTHOR_EMAIL=t@x GIT_COMMITTER_NAME=t GIT_COMMITTER_EMAIL=t@x
export TMPDIR="$T/tmp"; mkdir -p "$TMPDIR"
export KAAGAZ_CHECK_LOCK="$TMPDIR/kaagaz-check.lock"

WANT_MSG="refused: git stash is shared across worktrees (AGENTS.md); commit work in progress on your branch"
WANT_LAND_MSG="land: the stash hook is not installed (scripts/hooks install)"

M="$T/main"; W="$T/wt"; W_OLD="$T/wt-old"
git init -q -b editor "$M"
cd "$M"
printf 'one\n' >a.txt
git add a.txt && git commit -q -m pre-hooks
PRE_HOOKS=$(git rev-parse HEAD)

mkdir -p scripts/internal scripts/githooks sub
cp "$ROOT/scripts/land" "$ROOT/scripts/hooks" scripts/
cp "$ROOT/scripts/githooks/reference-transaction" scripts/githooks/
cp "$ROOT/scripts/internal/lock.sh" "$ROOT/scripts/internal/gitenv.sh" scripts/internal/
printf '#!/bin/sh\necho ran >"%s/check-ran"\nexit 0\n' "$T" >scripts/check
chmod +x scripts/check scripts/hooks scripts/land scripts/githooks/reference-transaction
printf 'sub\n' >sub/s.txt
git add . && git commit -q -m base

git worktree add -q -b feat "$W" editor
git worktree add -q -b oldfeat "$W_OLD" "$PRE_HOOKS"
(cd "$W" && printf 'two\n' >a.txt && git commit -q -am "edit a")

# 1. scripts/land refuses BEFORE taking the lock when core.hooksPath is unset.
before=$(git -C "$M" rev-parse editor)
mkdir "$KAAGAZ_CHECK_LOCK"; echo $$ >"$KAAGAZ_CHECK_LOCK/pid"
rc=0; out=$(cd "$W" && scripts/land 2>&1) || rc=$?
[ $rc -ne 0 ] || fail "unset hooksPath: land exited 0: $out"
printf '%s\n' "$out" | grep -Fqx "$WANT_LAND_MSG" || fail "unset hooksPath: got '$out', want '$WANT_LAND_MSG'"
[ ! -e "$T/check-ran" ] || fail "unset hooksPath: check ran"
[ "$(git -C "$M" rev-parse editor)" = "$before" ] || fail "unset hooksPath: editor moved"

# 1b. scripts/land also refuses BEFORE the lock when core.hooksPath points elsewhere.
git -C "$M" config --local core.hooksPath "$T/other-hooks"
rc=0; out=$(cd "$W" && scripts/land 2>&1) || rc=$?
[ $rc -ne 0 ] || fail "wrong hooksPath: land exited 0: $out"
printf '%s\n' "$out" | grep -Fqx "$WANT_LAND_MSG" || fail "wrong hooksPath: got '$out', want '$WANT_LAND_MSG'"
rm -rf "$KAAGAZ_CHECK_LOCK"

# 2. scripts/hooks install refuses to clobber an existing local core.hooksPath.
rc=0; out=$(cd "$M" && scripts/hooks install 2>&1) || rc=$?
[ $rc -ne 0 ] || fail "clobber local: hooks install exited 0: $out"
printf '%s\n' "$out" | grep -Fq 'refusing to clobber' || fail "clobber local: bad msg: $out"
[ "$(git -C "$M" config --local --get core.hooksPath)" = "$T/other-hooks" ] || fail "clobber local: config changed"
git -C "$M" config --local --unset core.hooksPath

# 2b. scripts/hooks install refuses to clobber an existing global core.hooksPath.
printf '[core]\n\thooksPath = %s/global-hooks\n' "$T" >"$T/gitconfig"
rc=0; out=$(cd "$M" && GIT_CONFIG_GLOBAL="$T/gitconfig" scripts/hooks install 2>&1) || rc=$?
[ $rc -ne 0 ] || fail "clobber global: hooks install exited 0: $out"
printf '%s\n' "$out" | grep -Fq 'refusing to clobber' || fail "clobber global: bad msg: $out"
git -C "$M" config --local --get core.hooksPath >/dev/null 2>&1 && fail "clobber global: wrote local config"

# 3. scripts/hooks install succeeds and is idempotent from both main and a linked worktree.
MAIN_P=$(cd "$M" && pwd -P)
WANT_PATH="$MAIN_P/scripts/githooks"
(cd "$M" && scripts/hooks install >/dev/null) || fail "install failed"
[ "$(git -C "$M" config --local --get core.hooksPath)" = "$WANT_PATH" ] || fail "hooksPath mismatch"
(cd "$M" && scripts/hooks install >/dev/null) || fail "second install (main) not idempotent"
(cd "$W" && scripts/hooks install >/dev/null) || fail "third install (worktree) not idempotent"
[ "$(git -C "$M" config --local --get core.hooksPath)" = "$WANT_PATH" ] || fail "hooksPath changed after re-install"

# 4. git stash is refused in main checkout, linked worktree (incl. subdir), and pre-hooks worktree.
printf 'dirty-main\n' >"$M/a.txt"
rc=0; out=$(git -C "$M" stash push 2>&1) || rc=$?
[ $rc -ne 0 ] || fail "main stash push exited 0"
printf '%s\n' "$out" | grep -Fq "$WANT_MSG" || fail "main stash push msg: $out"
[ "$(cat "$M/a.txt")" = "dirty-main" ] || fail "main stash push clobbered edit"
git -C "$M" show-ref --verify --quiet refs/stash && fail "main stash created refs/stash"
git -C "$M" checkout -- a.txt

printf 'dirty-wt\n' >"$W/sub/s.txt"
rc=0; out=$(cd "$W/sub" && git stash 2>&1) || rc=$?
[ $rc -ne 0 ] || fail "wt stash exited 0"
printf '%s\n' "$out" | grep -Fq "$WANT_MSG" || fail "wt stash msg: $out"
[ "$(cat "$W/sub/s.txt")" = "dirty-wt" ] || fail "wt stash clobbered edit"
git -C "$W" checkout -- sub/s.txt

printf 'dirty-old\n' >"$W_OLD/a.txt"
rc=0; out=$(git -C "$W_OLD" stash push 2>&1) || rc=$?
[ $rc -ne 0 ] || fail "old wt stash exited 0"
printf '%s\n' "$out" | grep -Fq "$WANT_MSG" || fail "old wt stash msg: $out"
[ "$(cat "$W_OLD/a.txt")" = "dirty-old" ] || fail "old wt stash clobbered edit"
git -C "$W_OLD" checkout -- a.txt

# 4b. Direct refs/stash update and stash drop are also refused.
rc=0; out=$(git -C "$M" update-ref refs/stash HEAD 2>&1) || rc=$?
[ $rc -ne 0 ] || fail "update-ref refs/stash exited 0"
printf '%s\n' "$out" | grep -Fq "$WANT_MSG" || fail "update-ref refs/stash msg: $out"

# Pre-seed a stash bypassing the hook to check stash drop refusal AND pack-refs/gc allowance.
printf 'seeded\n' >"$M/a.txt"
git -C "$M" -c core.hooksPath=/dev/null stash push -q
SEED_SHA=$(git -C "$M" rev-parse refs/stash)
# git pack-refs --all and git gc must succeed with a pre-existing refs/stash (from main and linked wt).
git -C "$M" pack-refs --all || fail "pack-refs --all failed with pre-existing stash"
[ "$(git -C "$M" rev-parse refs/stash)" = "$SEED_SHA" ] || fail "pack-refs changed refs/stash sha"
git -C "$W" gc --quiet || fail "git gc failed from linked worktree with pre-existing packed stash"
[ "$(git -C "$M" rev-parse refs/stash)" = "$SEED_SHA" ] || fail "git gc changed refs/stash sha"
# After packing, stash push, stash drop, and update-ref refs/stash HEAD are still refused.
printf 'dirty-after-pack\n' >"$M/a.txt"
rc=0; out=$(git -C "$M" stash push 2>&1) || rc=$?
[ $rc -ne 0 ] || fail "stash push after pack exited 0"
printf '%s\n' "$out" | grep -Fq "$WANT_MSG" || fail "stash push after pack msg: $out"
git -C "$M" checkout -- a.txt
rc=0; out=$(git -C "$M" update-ref refs/stash HEAD 2>&1) || rc=$?
[ $rc -ne 0 ] || fail "update-ref after pack exited 0"
printf '%s\n' "$out" | grep -Fq "$WANT_MSG" || fail "update-ref after pack msg: $out"
rc=0; out=$(git -C "$M" stash drop 2>&1) || rc=$?
[ $rc -ne 0 ] || fail "stash drop exited 0"
printf '%s\n' "$out" | grep -Fq "$WANT_MSG" || fail "stash drop msg: $out"
git -C "$M" -c core.hooksPath=/dev/null update-ref -d refs/stash
rm -f "$M/.git/logs/refs/stash"

# 5. Normal git operations (commit, branch, rebase, worktree add/remove, fetch, land) still work.
git -C "$M" branch scratch-br editor
git -C "$M" branch -d scratch-br >/dev/null
git -C "$M" worktree add -q -b wt-tmp "$T/wt-tmp" editor
(cd "$T/wt-tmp" && printf 'x\n' >x.txt && git add x.txt && git commit -q -m x)
(cd "$M" && printf 'm\n' >m.txt && git add m.txt && git commit -q -m m)
(cd "$T/wt-tmp" && git rebase -q editor)
git -C "$M" worktree remove --force "$T/wt-tmp"
git -C "$M" branch -D wt-tmp >/dev/null

# Fetch from a local bare remote.
git clone -q --bare "$M" "$T/remote.git"
git -C "$M" remote add origin "$T/remote.git"
git -C "$M" fetch -q origin

# 5b. extensions.worktreeConfig override in ANY linked worktree is refused by both hooks install and land, naming the worktree.
git -C "$M" config --local extensions.worktreeConfig true
git -C "$M" worktree add -q -b wt-override "$T/wt-override" editor
git -C "$T/wt-override" config --worktree core.hooksPath /dev/null
rc=0; out=$(cd "$M" && scripts/hooks install 2>&1) || rc=$?
[ $rc -ne 0 ] || fail "worktree override: hooks install exited 0: $out"
printf '%s\n' "$out" | grep -Fq 'wt-override' || fail "worktree override: hooks install did not name worktree: $out"
mkdir "$KAAGAZ_CHECK_LOCK"; echo $$ >"$KAAGAZ_CHECK_LOCK/pid"
(cd "$T/wt-override" && printf 'ov\n' >ov.txt && git add ov.txt && git commit -q -m ov)
rc=0; out=$(cd "$T/wt-override" && scripts/land 2>&1) || rc=$?
[ $rc -ne 0 ] || fail "worktree override: land exited 0: $out"
printf '%s\n' "$out" | grep -Fq 'wt-override' || fail "worktree override: land did not name worktree: $out"
# Even landing from another clean worktree refuses while any linked worktree overrides core.hooksPath.
rc=0; out=$(cd "$W" && scripts/land 2>&1) || rc=$?
[ $rc -ne 0 ] || fail "worktree override from clean wt: land exited 0: $out"
printf '%s\n' "$out" | grep -Fq 'wt-override' || fail "worktree override from clean wt: land did not name worktree: $out"
rm -rf "$KAAGAZ_CHECK_LOCK"
git -C "$T/wt-override" config --worktree --unset core.hooksPath
git -C "$M" worktree remove --force "$T/wt-override"
git -C "$M" branch -D wt-override >/dev/null
git -C "$M" config --local --unset extensions.worktreeConfig

# scripts/land now succeeds.
rc=0; out=$(cd "$W" && scripts/land 2>&1) || rc=$?
[ $rc -eq 0 ] || fail "land after install failed ($rc): $out"
[ "$(git -C "$M" rev-parse editor)" = "$(git -C "$W" rev-parse HEAD)" ] || fail "editor did not advance"

# 6. Hook does NOT apply inside refs/ clones or separate test fixtures.
mkdir -p "$M/refs"
git clone -q "$T/remote.git" "$M/refs/sample"
printf 'ref-edit\n' >"$M/refs/sample/a.txt"
git -C "$M/refs/sample" stash push -q || fail "refs/ clone stash was blocked"

git init -q -b main "$T/fixture"
(cd "$T/fixture" && printf 'f\n' >f.txt && git add f.txt && git commit -q -m init && printf 'f2\n' >f.txt && git stash push -q) || fail "fixture stash was blocked"

echo "hooks_test: ok"
