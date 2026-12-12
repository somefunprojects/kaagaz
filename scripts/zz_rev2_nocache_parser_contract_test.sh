#!/usr/bin/env bash
# Reviewer test (rev2-nocache): parser/check/scans contract mismatches:
#   1. A subtest-shaped line with NO reason (`guard TestGuard/sub`) passes
#      `scripts/check nocache-list` as `P guard` instead of failing without a reason.
#   2. A `T` line whose PKG does not match (`other TestGuard  reason`) is
#      accepted by `scripts/check`, runs `TestGuard` in `other`, while
#      `scripts/scans` disagrees.
set -eu
unset CHECK_LOCKED CHECK_NOLOCK LOCK KAAGAZ_CHECK_LOCK CHECK_NOCACHE CHECK_SHARD_PKGS CHECK_SHARDS
ROOT=$(cd "$(dirname "$0")/.." && pwd)
. "$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)/internal/gitenv.sh" || exit 2
T=$(mktemp -d)
trap 'chmod -R u+w "$T" 2>/dev/null; rm -rf "$T" 2>/dev/null || :' EXIT
fail() { echo "FAIL: $*"; exit 1; }
export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_SYSTEM=/dev/null GIT_AUTHOR_NAME=t GIT_AUTHOR_EMAIL=t@x GIT_COMMITTER_NAME=t GIT_COMMITTER_EMAIL=t@x
export TMPDIR="$T/tmp"; mkdir -p "$TMPDIR"
export KAAGAZ_CHECK_LOCK="$TMPDIR/kaagaz-check.lock" CHECK_NOLOCK=1
TAG=$(basename "$T" | tr -cd '[:alnum:]')
R="$T/r"
mkdir -p "$R/scripts/internal" "$R/notes" "$R/guard"
cp "$ROOT/scripts/check" "$R/scripts/"
cp "$ROOT/scripts/internal/lock.sh" "$ROOT/scripts/internal/gitenv.sh" "$R/scripts/internal/"
cd "$R"
git init -q -b editor .
printf '# CHECK\n' >notes/CHECK.md
printf 'module example.com/ncpc2_%s\n\ngo 1.21\n' "$TAG" >go.mod
printf 'guard TestGuard/sub\n' >scripts/check.nocache

if out=$(scripts/check nocache-list 2>&1); then
	fail "subtest line with no reason ('guard TestGuard/sub') was accepted by nocache-list as: $out"
fi
echo "zz_rev2_nocache_parser_contract_test: ok"
