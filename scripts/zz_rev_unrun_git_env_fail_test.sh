#!/usr/bin/env bash
# Reviewer test (SMALL, false green): scripts/unrun_test.sh does not clear inherited GIT_* variables
# (scripts/internal/gitenv.sh) and discards `git ls-files` errors via `< <(... 2>/dev/null)`.
# When invoked with an inherited GIT_DIR (e.g. from a git hook or outer repo) or in a non-git tree
# (e.g. an exported source archive) containing an unwired test, it silently reports 0 shell tests
# and exits 0 instead of failing.
set -u
ROOT=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
. "$ROOT/scripts/internal/gitenv.sh" || exit 2
T=$(mktemp -d "${TMPDIR:-/tmp}/unrun-gitenv.XXXXXX") || exit 2
trap 'rm -rf "$T"' EXIT
export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_SYSTEM=/dev/null
export GIT_AUTHOR_NAME=t GIT_AUTHOR_EMAIL=t@x GIT_COMMITTER_NAME=t GIT_COMMITTER_EMAIL=t@x

fails=0
fail() { echo "FAIL: $*"; fails=$((fails + 1)); }
mk() { mkdir -p "$(dirname "$1")"; printf '#!/bin/sh\nexit 0\n' >"$1"; chmod +x "$1"; }

# 1. Valid git repo with an unwired test, invoked with inherited GIT_DIR pointing nowhere.
R="$T/repo"
git init -q -b editor "$R" || exit 2
mkdir -p "$R/scripts/internal"
cp "$ROOT/scripts/unrun_test.sh" "$R/scripts/"
cp "$ROOT/scripts/internal/gitenv.sh" "$ROOT/scripts/internal/absent.sh" "$R/scripts/internal/"
cat >"$R/scripts/scans" <<'EOF'
step unrun scripts/unrun_test.sh
EOF
: >"$R/scripts/scans.notrun"
mk "$R/scripts/unwired_test.sh"
(cd "$R" && git add -A && git commit -qm base) || exit 2

# Sanity: without bogus GIT_DIR it catches the unwired test.
out=$(cd "$R" && scripts/unrun_test.sh 2>&1); rc=$?
[ "$rc" -eq 1 ] || fail "0 sanity failed: expected exit 1 without GIT_DIR, got $rc: $out"

out=$(cd "$R" && GIT_DIR="$T/nonexistent.git" scripts/unrun_test.sh 2>&1); rc=$?
if [ "$rc" -eq 0 ]; then
	fail "1 inherited bogus GIT_DIR caused silent false green (exit 0): $out"
fi

# 2. Non-git directory tree with an unwired test: must not silently pass with 0 shell tests.
NG="$T/nongit"
mkdir -p "$NG/scripts/internal"
cp "$ROOT/scripts/unrun_test.sh" "$NG/scripts/"
cp "$ROOT/scripts/internal/gitenv.sh" "$ROOT/scripts/internal/absent.sh" "$NG/scripts/internal/"
cat >"$NG/scripts/scans" <<'EOF'
step unrun scripts/unrun_test.sh
EOF
: >"$NG/scripts/scans.notrun"
mk "$NG/scripts/unwired_test.sh"

out=$(cd "$NG" && scripts/unrun_test.sh 2>&1); rc=$?
if [ "$rc" -eq 0 ]; then
	fail "2 non-git tree with unwired test caused silent false green (exit 0): $out"
fi

[ "$fails" -eq 0 ] || exit 1
echo "zz_rev_unrun_git_env_fail: ok"
