#!/usr/bin/env bash
# Reviewer test (BIG, false green): scripts/unrun_test.sh extracts any scripts/*_test.sh token from
# any non-comment line of scripts/scans, so a test that scripts/scans does NOT run still passes when
# its path appears only in: (1) an inline # comment on a code line, (2) a git diff gate whose body
# no longer runs it (as in scripts/scans' gated blocks), (3) a [ ! -e ... ] check (as in
# scripts/scans' data-list case), or (4) an echo string.
set -u
ROOT=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
. "$ROOT/scripts/internal/gitenv.sh" || exit 2
T=$(mktemp -d "${TMPDIR:-/tmp}/unrun-nonrun.XXXXXX") || exit 2
trap 'rm -rf "$T"' EXIT
export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_SYSTEM=/dev/null
export GIT_AUTHOR_NAME=t GIT_AUTHOR_EMAIL=t@x GIT_COMMITTER_NAME=t GIT_COMMITTER_EMAIL=t@x

fails=0
fail() { echo "FAIL: $*"; fails=$((fails + 1)); }
mk() { mkdir -p "$(dirname "$1")"; printf '#!/bin/sh\nexit 0\n' >"$1"; chmod +x "$1"; }

run_case() {
	local name=$1 scans_body=$2 R="$T/$1" out rc
	git init -q -b editor "$R" || exit 2
	mkdir -p "$R/scripts/internal"
	cp "$ROOT/scripts/unrun_test.sh" "$R/scripts/"
	cp "$ROOT/scripts/internal/gitenv.sh" "$ROOT/scripts/internal/absent.sh" "$R/scripts/internal/"
	printf '%s\n' "$scans_body" >"$R/scripts/scans"
	: >"$R/scripts/scans.notrun"
	mk "$R/scripts/a_test.sh"
	mk "$R/scripts/b_test.sh"
	(cd "$R" && git add -A && git commit -qm base) || exit 2
	out=$(cd "$R" && scripts/unrun_test.sh 2>&1); rc=$?
	if [ "$rc" -eq 0 ]; then
		fail "$name: scripts/b_test.sh is never run and not in scans.notrun, but unrun_test.sh passed: $out"
	elif ! grep -q 'scripts/b_test.sh is run by no step' <<<"$out"; then
		fail "$name: failed for wrong reason ($rc): $out"
	fi
}

# 1. Inline comment on a code line mentioning scripts/b_test.sh.
run_case inline_comment 'has scripts/a_test.sh && step a scripts/a_test.sh # replaces scripts/b_test.sh
step unrun scripts/unrun_test.sh'

# 2. A git diff gate mentions scripts/b_test.sh, but its step line was removed/commented out.
run_case git_diff_gate 'if [ "${noeditor:-1}" = 1 ] || ! git diff --quiet editor -- scripts/a_test.sh scripts/b_test.sh 2>/dev/null; then
	has scripts/a_test.sh && step a scripts/a_test.sh
	# has scripts/b_test.sh && step b scripts/b_test.sh
fi
step unrun scripts/unrun_test.sh'

# 3. A [ ! -e ... ] existence check mentions scripts/b_test.sh without running it.
run_case test_exists 'has scripts/a_test.sh && step a scripts/a_test.sh
[ ! -e scripts/b_test.sh ] || dl=b
step unrun scripts/unrun_test.sh'

# 4. A string in echo mentions scripts/b_test.sh without running it.
run_case echo_string 'has scripts/a_test.sh && step a scripts/a_test.sh
echo "note: scripts/b_test.sh is disabled" >&2
step unrun scripts/unrun_test.sh'

[ "$fails" -eq 0 ] || exit 1
echo "zz_rev_unrun_nonrun_lines: ok"
