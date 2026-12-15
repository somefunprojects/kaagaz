#!/usr/bin/env bash
# Self-test of scripts/unrun_test.sh in a throwaway repository: a test no step runs, one in a new
# directory, a renamed one, a non-executable one, one a case line skips, the list's own errors.
set -u
ROOT=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
. "$ROOT/scripts/internal/gitenv.sh"
T=$(mktemp -d "${TMPDIR:-/tmp}/unrun-rig.XXXXXX") || exit 2
trap 'rm -rf "$T"' EXIT
fails=0
fail() { echo "FAIL: $*"; fails=$((fails + 1)); }
R="$T/repo"
git init -q -b editor "$R" && cd "$R" || exit 2
mkdir -p scripts/internal
cp "$ROOT/scripts/unrun_test.sh" scripts/
cp "$ROOT/scripts/internal/gitenv.sh" scripts/internal/
cat >scripts/scans <<'EOF'
has scripts/a_test.sh && step a scripts/a_test.sh
step unrun scripts/unrun_test.sh
for t in scripts/zz_rev*_x_*_test.sh scripts/zz_rev_{p,q}_test.sh; do
	case $t in */zz_rev_x_skip_test.sh) continue ;; esac
	step x "$t"
done
# scripts/commented_test.sh in a comment runs nothing
EOF
printf '# why\nscripts/zz_rev_x_skip_test.sh\n' >scripts/scans.notrun
mk() { mkdir -p "$(dirname "$1")"; printf '#!/bin/sh\nexit 0\n' >"$1"; chmod +x "$1"; }
mk scripts/a_test.sh; mk scripts/zz_rev_x_one_test.sh; mk scripts/zz_rev2_x_two_test.sh
mk scripts/zz_rev_p_test.sh; mk scripts/zz_rev_q_test.sh; mk scripts/zz_rev_x_skip_test.sh
git add -A && git commit -q -m base
g() { out=$(scripts/unrun_test.sh 2>&1); rc=$?; }
reset() { git reset -q --hard && git clean -qfdx; }

g; [ $rc = 0 ] || fail "0 the base fails: $out"
# 1. A new test no step runs (untracked, then tracked).
mk scripts/b_test.sh; g; [ $rc = 1 ] && grep -q 'scripts/b_test.sh is run by no step' <<<"$out" || fail "1 untracked b passed ($rc): $out"
git add -A; g; [ $rc = 1 ] || fail "1 tracked b passed: $out"; reset
# 2. A test in a new directory, though a scans glob would match its name.
mk scripts/sub/zz_rev_x_new_test.sh; g; [ $rc = 1 ] && grep -q 'scripts/sub/zz_rev_x_new_test.sh is run by no step' <<<"$out" || fail "2 sub/ passed ($rc): $out"; reset
mk tools/a_test.sh; g; [ $rc = 1 ] && grep -q 'tools/a_test.sh' <<<"$out" || fail "2 tools/ passed ($rc): $out"; reset
# 3. A renamed test that no longer fits the step's name or glob.
git mv scripts/a_test.sh scripts/a2_test.sh; g; [ $rc = 1 ] && grep -q 'a2_test.sh is run by no step' <<<"$out" || fail "3 rename passed ($rc): $out"; reset
git mv scripts/zz_rev_x_one_test.sh scripts/zz_rev_y_one_test.sh; g; [ $rc = 1 ] || fail "3 rename out of the glob passed: $out"; reset
# 4. A non-executable test.
chmod -x scripts/a_test.sh; g; [ $rc = 1 ] && grep -q 'a_test.sh is not executable' <<<"$out" || fail "4 non-executable passed ($rc): $out"; reset
# 5. A test a case line skips, not on the list; a listed test that scans runs; a listed path not here.
printf '' >scripts/scans.notrun; g; [ $rc = 1 ] && grep -q 'zz_rev_x_skip_test.sh is run by no step' <<<"$out" || fail "5 skipped test passed unlisted ($rc): $out"; reset
printf 'scripts/a_test.sh\nscripts/zz_rev_x_skip_test.sh\n' >scripts/scans.notrun; g; [ $rc = 1 ] && grep -q 'take it off the list' <<<"$out" || fail "5 listed-and-run passed ($rc): $out"; reset
printf 'scripts/zz_rev_x_skip_test.sh\nscripts/gone_test.sh\n' >scripts/scans.notrun; g; [ $rc = 1 ] && grep -q 'gone_test.sh, which is not here' <<<"$out" || fail "5 missing listed path passed ($rc): $out"; reset
# 6. A name only in a comment of scans is not run; a brace pattern is.
mk scripts/commented_test.sh; g; [ $rc = 1 ] && grep -q 'commented_test.sh is run by no step' <<<"$out" || fail "6 comment counted as a step ($rc): $out"; reset
rm scripts/zz_rev_q_test.sh; g; [ $rc = 0 ] || fail "6 base without q fails: $out"; reset
# 7. A dry run of the real scans never passes (an inherited SCANS_DRYRUN is a red, not a green).
for a in "--only absent" ""; do
	rc=0; (cd "$ROOT" && SCANS_DRYRUN=/dev/null scripts/scans $a </dev/null >/dev/null 2>&1) || rc=$?
	[ $rc = 3 ] || fail "7 a dry run of scans ${a:-(all)} exited $rc, not 3"
done
[ $fails = 0 ] || exit 1
echo "unrun_rig_test: ok"
