#!/usr/bin/env bash
# Reviewer test (round 2 of fulltier's known reds), SMALL: CHECK_KNOWN_SKIP is fulltier's word to check
# full, but scripts/check reads it in every tier, from any caller, unchecked: a shell (or a job) that has
# it exported runs check fast (and so land's gate) with those tests skipped, and any regex goes in
# ('Test.*' skips every test). Real scripts/check fast on a throwaway module: a failing TestA with
# CHECK_KNOWN_SKIP=TestA must still FAIL fast.
set -eu
unset CHECK_LOCKED CHECK_NOLOCK LOCK KAAGAZ_CHECK_LOCK CHECK_SHARDS CHECK_JOBS CHECK_P CHECK_SHARD_TIMEOUT CHECK_FAILFAST CHECK_FAILFAST_GRACE CHECK_KNOWN_SKIP KAAGAZ_LAND_LOG KAAGAZ_LAND_RUNS KAAGAZ_LAND_TREE
ROOT=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
. "$ROOT/scripts/internal/gitenv.sh" || exit 2
T=$(mktemp -d)
trap 'chmod -R u+w "$T" 2>/dev/null; rm -rf "$T" 2>/dev/null || :' EXIT
fail() { echo "FAIL: $*"; exit 1; }
export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_SYSTEM=/dev/null GIT_AUTHOR_NAME=t GIT_AUTHOR_EMAIL=t@x GIT_COMMITTER_NAME=t GIT_COMMITTER_EMAIL=t@x
export TMPDIR="$T/tmp" CHECK_NOLOCK=1 CHECK_NOCACHE=1 KAAGAZ_MACVM_NAME="absent-ftknown-fast-$$"
mkdir -p "$TMPDIR"
git init -q -b editor "$T/repo"; cd "$T/repo"
mkdir -p scripts/internal notes a
cp "$ROOT/scripts/check" scripts/; cp "$ROOT/scripts/internal/lock.sh" "$ROOT/scripts/internal/gitenv.sh" scripts/internal/
printf 'module example.com/ftfast\n\ngo 1.24\n' >go.mod
printf 'package a\n\nimport "testing"\n\nfunc TestA(t *testing.T) { t.Fatal("red") }\nfunc TestB(t *testing.T) {}\n' >a/a_test.go
git add . && git commit -qm base
# setup: without the variable, check fast fails on TestA
rc=0; out=$(scripts/check fast 2>&1) || rc=$?
[ $rc != 0 ] || fail "setup: check fast passed a failing TestA: $out"
rc=0; out=$(CHECK_KNOWN_SKIP=TestA scripts/check fast 2>&1) || rc=$?
[ $rc != 0 ] || fail "check fast with CHECK_KNOWN_SKIP=TestA in its environment skipped the red TestA and passed (exit 0)"
echo "ok: zz_rev2_ftknown_fast_skip_test"
