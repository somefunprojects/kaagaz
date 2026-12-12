#!/usr/bin/env bash
# Self-contained test that scripts/land:
#  1. refuses before taking the lock when the main checkout has core.bare = true,
#     printing the exact error and leaving editor untouched;
#  2. prints git's actual error (not a guessed "dirty?" message) when the
#     fast-forward merge later fails, leaving editor untouched.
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
M="$T/main"; W="$T/wt"
git init -q -b editor "$M"
cd "$M"
mkdir -p scripts/internal notes
cp "$ROOT/scripts/land" scripts/
cp "$ROOT/scripts/internal/lock.sh" "$ROOT/scripts/internal/gitenv.sh" scripts/internal/
printf '#!/bin/sh\necho ran >"%s/check-ran"\nexit 0\n' "$T" >scripts/check
chmod +x scripts/check
printf 'one\n' >a.txt
git add . && git commit -q -m base
git worktree add -q -b feat "$W" editor
cd "$W"
printf 'two\n' >a.txt
git commit -q -am "edit a"
before=$(git -C "$M" rev-parse editor)

# 1. core.bare = true is refused BEFORE taking the lock.
mkdir "$KAAGAZ_CHECK_LOCK"; echo $$ >"$KAAGAZ_CHECK_LOCK/pid"
git -C "$M" config core.bare true
rc=0; out=$(scripts/land 2>&1) || rc=$?
[ $rc -ne 0 ] || fail "core.bare=true: land exited 0: $out"
want="land: the main checkout's core.bare is not false (git said: true); editor untouched"
printf '%s\n' "$out" | grep -Fqx "$want" || fail "core.bare=true: got '$out', want '$want'"
[ ! -e "$T/check-ran" ] || fail "core.bare=true: check ran"
[ "$(git -C "$M" rev-parse editor)" = "$before" ] || fail "core.bare=true: editor moved"

# 1b. Missing core.bare is also refused BEFORE taking the lock with git's output.
git -C "$M" config --unset core.bare
rc=0; out=$(scripts/land 2>&1) || rc=$?
[ $rc -ne 0 ] || fail "core.bare unset: land exited 0: $out"
want_unset="land: the main checkout's core.bare is not false (git said: <empty>); editor untouched"
printf '%s\n' "$out" | grep -Fqx "$want_unset" || fail "core.bare unset: got '$out', want '$want_unset'"
[ ! -e "$T/check-ran" ] || fail "core.bare unset: check ran"
[ "$(git -C "$M" rev-parse editor)" = "$before" ] || fail "core.bare unset: editor moved"
rm -rf "$KAAGAZ_CHECK_LOCK"
git -C "$M" config core.bare false

# 2. Fast-forward failure reports git's actual message rather than guessing.
printf 'dirty\n' >"$M/a.txt"
rc=0; out=$(scripts/land 2>&1) || rc=$?
[ $rc -ne 0 ] || fail "ff-fail: land exited 0: $out"
printf '%s\n' "$out" | grep -Fq 'is the main checkout dirty?' && fail "ff-fail: still guessed dirty?: $out"
printf '%s\n' "$out" | grep -Fq 'overwritten by merge' || fail "ff-fail: git's own error missing: $out"
printf '%s\n' "$out" | grep -Fq 'editor untouched' || fail "ff-fail: missing 'editor untouched': $out"
[ "$(git -C "$M" rev-parse editor)" = "$before" ] || fail "ff-fail: editor moved"
echo "land_bare_test: ok"
