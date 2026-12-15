#!/usr/bin/env bash
# Reviewer test (SMALL, false green): scripts/unrun_test.sh exempts any missing scripts/scans.notrun
# entry that appears in scripts/public-private-tests.txt unconditionally, without checking whether
# `editor` (or `origin/editor`) exists. In a private repo (with `editor`), deleting a listed test
# leaves a stale entry in scripts/scans.notrun that unrun_test.sh silently passes instead of failing.
# In a public export (no `editor` / `origin/editor`), the missing private test should still pass.
set -u
ROOT=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
. "$ROOT/scripts/internal/gitenv.sh" || exit 2
T=$(mktemp -d "${TMPDIR:-/tmp}/unrun-publist.XXXXXX") || exit 2
trap 'rm -rf "$T"' EXIT
export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_SYSTEM=/dev/null
export GIT_AUTHOR_NAME=t GIT_AUTHOR_EMAIL=t@x GIT_COMMITTER_NAME=t GIT_COMMITTER_EMAIL=t@x

fails=0
fail() { echo "FAIL: $*"; fails=$((fails + 1)); }
mk() { mkdir -p "$(dirname "$1")"; printf '#!/bin/sh\nexit 0\n' >"$1"; chmod +x "$1"; }

R="$T/repo"
git init -q -b editor "$R" || exit 2
mkdir -p "$R/scripts/internal"
cp "$ROOT/scripts/unrun_test.sh" "$R/scripts/"
cp "$ROOT/scripts/internal/gitenv.sh" "$ROOT/scripts/internal/absent.sh" "$R/scripts/internal/"
cat >"$R/scripts/scans" <<'EOF'
step unrun scripts/unrun_test.sh
has scripts/a_test.sh && step a scripts/a_test.sh
EOF
printf 'scripts/zz_rev_priv_skip_test.sh\n' >"$R/scripts/scans.notrun"
printf 'scripts/zz_rev_priv_skip_test.sh\n' >"$R/scripts/public-private-tests.txt"
mk "$R/scripts/a_test.sh"
mk "$R/scripts/zz_rev_priv_skip_test.sh"
(cd "$R" && git add -A && git commit -qm base) || exit 2

# Sanity: base passes.
out=$(cd "$R" && scripts/unrun_test.sh 2>&1); rc=$?
[ "$rc" -eq 0 ] || fail "0 base failed ($rc): $out"

# 1. Private branch deletes the test while editor still has it: must FAIL.
(cd "$R" && git checkout -qb del && git rm -q scripts/zz_rev_priv_skip_test.sh && git commit -qm del) || exit 2
out=$(cd "$R" && scripts/unrun_test.sh 2>&1); rc=$?
if [ "$rc" -eq 0 ]; then
	fail "1 deleted scans.notrun test passed while local editor branch exists (false green): $out"
elif ! grep -q 'zz_rev_priv_skip_test.sh' <<<"$out"; then
	fail "1 failed for wrong reason ($rc): $out"
fi

# 2. Same when only origin/editor exists (no local editor branch).
(cd "$R" && git update-ref refs/remotes/origin/editor refs/heads/editor && git branch -q -D editor) || exit 2
out=$(cd "$R" && scripts/unrun_test.sh 2>&1); rc=$?
if [ "$rc" -eq 0 ]; then
	fail "2 deleted scans.notrun test passed while origin/editor exists (false green): $out"
elif ! grep -q 'zz_rev_priv_skip_test.sh' <<<"$out"; then
	fail "2 failed for wrong reason ($rc): $out"
fi

# 3. Public tree (neither editor nor origin/editor exists): missing private test must PASS.
(cd "$R" && git update-ref -d refs/remotes/origin/editor) || exit 2
out=$(cd "$R" && scripts/unrun_test.sh 2>&1); rc=$?
[ "$rc" -eq 0 ] || fail "3 public tree without editor failed on dropped private test ($rc): $out"

[ "$fails" -eq 0 ] || exit 1
echo "zz_rev_unrun_publist_with_editor: ok"
