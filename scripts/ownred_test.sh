#!/usr/bin/env bash
# Self-test of scripts/internal/ownred.sh in a throwaway repository: the rule line for a failed test
# whose file the branch adds, edits or renames in; none for a same-named test in a package the branch
# did not touch, for an untouched file, or for a branch with no test files. Subtest names count.
set -u
ROOT=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
. "$ROOT/scripts/internal/gitenv.sh" || exit 2
. "$ROOT/scripts/internal/ownred.sh" || exit 2
T=$(mktemp -d "${TMPDIR:-/tmp}/ownred.XXXXXX") || exit 2
trap 'rm -rf "$T"' EXIT
export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_SYSTEM=/dev/null GIT_AUTHOR_NAME=t GIT_AUTHOR_EMAIL=t@x GIT_COMMITTER_NAME=t GIT_COMMITTER_EMAIL=t@x
fails=0
fail() { echo "FAIL: $*"; fails=$((fails + 1)); }
cd "$T" && git init -q -b editor r && cd r || exit 2
mkdir ui other
printf 'package ui\nfunc TestOld(t *testing.T) {}\n' >ui/a_test.go
printf 'package other\nfunc TestNew(t *testing.T) {}\n' >other/c_test.go
echo x >notes.md; git add -A && git commit -qm base; base=$(git rev-parse HEAD)
log() { printf '%s\n' "$@" >"$T/log"; }
M=github.com/x/k
# 1. A new test's subtest fails in its package: the line.
git checkout -qb b1; printf 'package ui\nfunc TestNew(t *testing.T) {}\n' >ui/b_test.go; git add -A; git commit -qm b1
log '--- FAIL: TestNew (0.1s)' '    --- FAIL: TestNew/sub (0.0s)' 'FAIL' "FAIL	$M/ui	1.0s"
out=$(ownred_lines "$base" HEAD "$T/log"); case $out in *"TestNew (ui/b_test.go) is in a test file this branch adds"*) ;; *) fail "1 no line: $out" ;; esac
[ "$(printf '%s\n' "$out" | grep -c .)" = 1 ] || fail "1 not one line: $out"
# 2. The same name fails in a package the branch did not touch: nothing.
log '--- FAIL: TestNew (0.1s)' "FAIL	$M/other	1.0s"
[ -z "$(ownred_lines "$base" HEAD "$T/log")" ] || fail "2 a line for other/: $(ownred_lines "$base" HEAD "$T/log")"
# 3. An untouched test in a touched package: nothing.
log '--- FAIL: TestOld (0.1s)' "FAIL	$M/ui	1.0s"
[ -z "$(ownred_lines "$base" HEAD "$T/log")" ] || fail "3 a line for TestOld"
# 4. A test file renamed into another package: the line, under its new path.
git checkout -qb b4 editor; mkdir -p view; git mv ui/a_test.go view/a_test.go; git commit -qm b4
log '--- FAIL: TestOld (0.1s)' "FAIL	$M/view	1.0s"
case $(ownred_lines "$base" HEAD "$T/log") in *"TestOld (view/a_test.go)"*) ;; *) fail "4 no line for the renamed file" ;; esac
# 5. A branch with no test files: nothing, and a missing log is no error.
git checkout -qb b5 editor; echo y >>notes.md; git commit -qam b5
log '--- FAIL: TestOld (0.1s)' "FAIL	$M/ui	1.0s"
[ -z "$(ownred_lines "$base" HEAD "$T/log")" ] || fail "5 a line with no test files"
ownred_lines "$base" HEAD "$T/nolog" || fail "5 non-zero"
[ $fails = 0 ] || exit 1
echo "ownred_test: ok"
