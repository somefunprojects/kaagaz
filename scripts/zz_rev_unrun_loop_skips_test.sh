#!/usr/bin/env bash
# Reviewer test (BIG, false green): scripts/unrun_test.sh parses skips only via
# `grep -E '\)[[:space:]]*continue' | grep -oE '\*/[A-Za-z0-9_.-]+_test\.sh'`.
# A test matched by a glob in scripts/scans but skipped inside the loop by any other valid bash
# shape passes unlisted (not in scripts/scans.notrun):
# (1) multi-line case, (2) case with a statement before continue, (3) case without continue
# (empty arm + *), (4) case with a glob pattern (like scripts/scans' own *_failfast_*),
# (5) case matching scripts/NAME_test.sh without */, (6) if/grep filter in the loop.
set -u
ROOT=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
. "$ROOT/scripts/internal/gitenv.sh" || exit 2
T=$(mktemp -d "${TMPDIR:-/tmp}/unrun-loopskips.XXXXXX") || exit 2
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
	mk "$R/scripts/zz_rev_x_keep_test.sh"
	mk "$R/scripts/zz_rev_x_skip_test.sh"
	(cd "$R" && git add -A && git commit -qm base) || exit 2
	out=$(cd "$R" && scripts/unrun_test.sh 2>&1); rc=$?
	if [ "$rc" -eq 0 ]; then
		fail "$name: skipped zz_rev_x_skip_test.sh passed unlisted (false green): $out"
	elif ! grep -q 'zz_rev_x_skip_test.sh is run by no step' <<<"$out"; then
		fail "$name: failed for wrong reason ($rc): $out"
	fi
}

# 1. Multi-line case arm.
run_case multiline_case 'step unrun scripts/unrun_test.sh
for t in scripts/zz_rev*_x_*_test.sh; do
	case $t in
		*/zz_rev_x_skip_test.sh)
			continue
			;;
	esac
	has "$t" && step x "$t"
done'

# 2. Case arm logs before continue.
run_case case_echo_continue 'step unrun scripts/unrun_test.sh
for t in scripts/zz_rev*_x_*_test.sh; do
	case $t in */zz_rev_x_skip_test.sh) echo "skip $t" >&2; continue ;; esac
	has "$t" && step x "$t"
done'

# 3. Case without continue (empty skip arm, run in default arm).
run_case case_no_continue 'step unrun scripts/unrun_test.sh
for t in scripts/zz_rev*_x_*_test.sh; do
	case $t in
		*/zz_rev_x_skip_test.sh) ;;
		*) has "$t" && step x "$t" ;;
	esac
done'

# 4. Case with a glob pattern (as scripts/scans already uses *_failfast_*).
run_case case_glob 'step unrun scripts/unrun_test.sh
for t in scripts/zz_rev*_x_*_test.sh; do
	case $t in *_skip_*) continue ;; esac
	has "$t" && step x "$t"
done'

# 5. Case matching scripts/NAME_test.sh without leading */.
run_case case_explicit_path 'step unrun scripts/unrun_test.sh
for t in scripts/zz_rev*_x_*_test.sh; do
	case $t in scripts/zz_rev_x_skip_test.sh) continue ;; esac
	has "$t" && step x "$t"
done'

# 6. Loop skipping via if / grep filter.
run_case if_filter 'step unrun scripts/unrun_test.sh
for t in scripts/zz_rev*_x_*_test.sh; do
	if [ "$t" = scripts/zz_rev_x_skip_test.sh ]; then continue; fi
	has "$t" && step x "$t"
done'

run_case grep_filter 'step unrun scripts/unrun_test.sh
for t in scripts/zz_rev*_x_*_test.sh; do
	printf "%s\n" "$t" | grep -q "_skip_" && continue
	has "$t" && step x "$t"
done'

[ "$fails" -eq 0 ] || exit 1
echo "zz_rev_unrun_loop_skips: ok"
