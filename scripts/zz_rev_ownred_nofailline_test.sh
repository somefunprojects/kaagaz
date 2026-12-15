#!/usr/bin/env bash
# Reviewer test (BIG): ownred_lines on failed tests whose package block lacks a "FAIL<tab>import/path" line.
#
#   1. scripts/check stopmark/failmark (scripts/check:713,725) appends "FAIL<tab>ui (stopped)"
#      (or "(killed)") for a sharded package ("ui" or "embed") that printed "--- FAIL: TestNew"
#      before fail-fast stopped it. Because "ui/" does not match "*/ui/", ownred_lines prints
#      nothing for TestNew.
#   2. A killed/truncated package block that printed "--- FAIL: TestShared" without any "FAIL<tab>"
#      line leaks TestShared into the next failing package block ("FAIL<tab>.../ui"), falsely
#      blaming ui/b_test.go when TestShared there passed.
set -u
ROOT=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
. "$ROOT/scripts/internal/gitenv.sh" || exit 2
. "$ROOT/scripts/internal/ownred.sh" || exit 2
T=$(mktemp -d "${TMPDIR:-/tmp}/ownred-nofail.XXXXXX") || exit 2
trap 'rm -rf "$T"' EXIT
export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_SYSTEM=/dev/null GIT_AUTHOR_NAME=t GIT_AUTHOR_EMAIL=t@x GIT_COMMITTER_NAME=t GIT_COMMITTER_EMAIL=t@x
fails=0
fail() { echo "FAIL: $*"; fails=$((fails + 1)); }
log() { printf '%s\n' "$@" >"$T/log"; }
M=github.com/x/k

cd "$T" && git init -q -b editor r && cd r || exit 2
mkdir -p ui other
printf 'package ui\nfunc TestOld(t *testing.T) {}\n' >ui/a_test.go
printf 'package other\nfunc TestShared(t *testing.T) {}\n' >other/o_test.go
git add -A && git commit -qm base
base=$(git rev-parse HEAD)

git checkout -qb b1
printf 'package ui\nfunc TestNew(t *testing.T) {}\nfunc TestShared(t *testing.T) {}\n' >ui/b_test.go
git add -A && git commit -qm b1

# 1. Sharded ui stopped at fail-fast grace after TestNew failed: scripts/check writes "FAIL\tui (stopped)".
log \
	'--- FAIL: TestNew (0.10s)' \
	'    b_test.go:2: boom' \
	$'FAIL\tui (stopped)'
out=$(ownred_lines "$base" HEAD "$T/log")
case $out in *"TestNew (ui/b_test.go)"*) ;; *) fail "1 missing line for failmark-stopped ui shard: $out" ;; esac

# 2. Untouched package prints "--- FAIL: TestShared" and "FAIL" (no "FAIL<tab>pkg" line),
#    then ui fails untouched TestOld: TestShared leaks across "FAIL" into ui.
log \
	'--- FAIL: TestShared (0.10s)' \
	'FAIL' \
	'--- FAIL: TestOld (0.01s)' \
	'FAIL' \
	"FAIL	$M/ui	1.0s"
out=$(ownred_lines "$base" HEAD "$T/log")
[ -z "$out" ] || fail "2 unclosed package leaked TestShared across FAIL into ui: $out"

[ "$fails" = 0 ] || exit 1
echo "zz_rev_ownred_nofailline_test: ok"
