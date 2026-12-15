#!/usr/bin/env bash
# Reviewer test (BIG): ownred_lines misses a test in a branch-added/edited file when it fails by
# timing out ("panic: test timed out after ... \n\trunning tests:\n\t\tTestSlow (...)") because
# go test does not print a "--- FAIL: TestSlow" line on timeout.
set -u
ROOT=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
. "$ROOT/scripts/internal/gitenv.sh" || exit 2
. "$ROOT/scripts/internal/ownred.sh" || exit 2
T=$(mktemp -d "${TMPDIR:-/tmp}/ownred-timeout.XXXXXX") || exit 2
trap 'rm -rf "$T"' EXIT
export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_SYSTEM=/dev/null GIT_AUTHOR_NAME=t GIT_AUTHOR_EMAIL=t@x GIT_COMMITTER_NAME=t GIT_COMMITTER_EMAIL=t@x
fails=0
fail() { echo "FAIL: $*"; fails=$((fails + 1)); }
log() { printf '%s\n' "$@" >"$T/log"; }
M=github.com/x/k

cd "$T" && git init -q -b editor r && cd r || exit 2
mkdir -p ui
printf 'package ui\nfunc TestOld(t *testing.T) {}\n' >ui/a_test.go
git add -A && git commit -qm base
base=$(git rev-parse HEAD)

git checkout -qb b1
printf 'package ui\nfunc TestSlow(t *testing.T) {}\n' >ui/b_test.go
git add -A && git commit -qm b1

log \
	'panic: test timed out after 10m0s' \
	$'\trunning tests:' \
	$'\t\tTestSlow (9m59s)' \
	$'\t\tTestSlow/sub (9m59s)' \
	'' \
	'goroutine 17 [running]:' \
	'testing.(*M).startAlarm.func1()' \
	"FAIL	$M/ui	600.012s"
out=$(ownred_lines "$base" HEAD "$T/log")
case $out in *"TestSlow (ui/b_test.go)"*) ;; *) fail "missing line for timed-out TestSlow: $out" ;; esac

[ "$fails" = 0 ] || exit 1
echo "zz_rev_ownred_timeout_test: ok"
