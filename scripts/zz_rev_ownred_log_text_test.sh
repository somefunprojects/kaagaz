#!/usr/bin/env bash
# Reviewer test (SMALL): ownred_lines treats "--- FAIL:" text inside a test's own log (and in a
# preceding passing package) as a failed test of the failing package.
#
#   1. Untouched TestOther fails and logs multiline t.Errorf text containing
#      "--- FAIL: TestNew (0.00s)" (indented 8 spaces in go test output) while TestNew passed.
#   2. A passing package ("ok<tab>...") emits a "--- FAIL: TestNew (0.00s)" line before "ok",
#      which leaks into the next failing package because awk never resets on "ok" / "?".
set -u
ROOT=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
. "$ROOT/scripts/internal/gitenv.sh" || exit 2
. "$ROOT/scripts/internal/ownred.sh" || exit 2
T=$(mktemp -d "${TMPDIR:-/tmp}/ownred-logtext.XXXXXX") || exit 2
trap 'rm -rf "$T"' EXIT
export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_SYSTEM=/dev/null GIT_AUTHOR_NAME=t GIT_AUTHOR_EMAIL=t@x GIT_COMMITTER_NAME=t GIT_COMMITTER_EMAIL=t@x
fails=0
fail() { echo "FAIL: $*"; fails=$((fails + 1)); }
log() { printf '%s\n' "$@" >"$T/log"; }
M=github.com/x/k

cd "$T" && git init -q -b editor r && cd r || exit 2
mkdir -p ui other
printf 'package ui\nfunc TestOther(t *testing.T) {}\n' >ui/old_test.go
printf 'package other\nfunc TestPass(t *testing.T) {}\n' >other/p_test.go
git add -A && git commit -qm base
base=$(git rev-parse HEAD)

git checkout -qb b1
printf 'package ui\nfunc TestNew(t *testing.T) {}\n' >ui/new_test.go
git add -A && git commit -qm b1

# 1. Multiline t.Errorf output in untouched TestOther quotes "--- FAIL: TestNew (0.00s)" at 8 spaces.
log \
	'--- FAIL: TestOther (0.01s)' \
	'    old_test.go:10: got:' \
	'        --- FAIL: TestNew (0.00s)' \
	'FAIL' \
	"FAIL	$M/ui	1.0s"
out=$(ownred_lines "$base" HEAD "$T/log")
[ -z "$out" ] || fail "1 log text inside TestOther falsely blamed TestNew: $out"

# 2. A passing package logs "--- FAIL: TestNew (0.00s)" before ok<tab>, then ui fails TestOther.
log \
	'--- FAIL: TestNew (0.00s)' \
	"ok  	$M/other	0.2s" \
	'--- FAIL: TestOther (0.01s)' \
	'FAIL' \
	"FAIL	$M/ui	1.0s"
out=$(ownred_lines "$base" HEAD "$T/log")
[ -z "$out" ] || fail "2 passing package leaked TestNew across ok line into ui: $out"

[ "$fails" = 0 ] || exit 1
echo "zz_rev_ownred_log_text_test: ok"
