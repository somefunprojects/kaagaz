#!/usr/bin/env bash
# Review of mach/prequeue: prequeue's scans judge the working tree, untracked files included; a
# land checks the commit alone, and does not refuse untracked files. A reviewer test listed in
# scripts/public-private-tests.txt (committed) but never `git add`ed: prequeue says "scans ok" and
# nothing else; the same scans on the commit's own tree say "FAIL (listed, not here)", as the
# land's check would. Passes when prequeue fails it, or warns about the untracked file.
set -eu
ROOT=$(cd "$(dirname "$0")/.." && pwd)
. "$ROOT/scripts/internal/gitenv.sh" || exit 2
T=$(mktemp -d)
trap 'rm -rf "$T" 2>/dev/null || :' EXIT
fail() { echo "FAIL: $*"; exit 1; }
export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_SYSTEM=/dev/null GIT_AUTHOR_NAME=t GIT_AUTHOR_EMAIL=t@x GIT_COMMITTER_NAME=t GIT_COMMITTER_EMAIL=t@x
export TMPDIR="$T/tmp"
mkdir -p "$TMPDIR" "$T/bin" "$T/r/scripts/internal" "$T/r/notes"
printf '#!/bin/sh\nexit 0\n' >"$T/bin/go"
chmod +x "$T/bin/go"
export PATH="$T/bin:$PATH"
cd "$T/r"
git init -q -b editor .
cp "$ROOT/scripts/prequeue" "$ROOT/scripts/scans" scripts/
cp "$ROOT/scripts/internal/gitenv.sh" "$ROOT/scripts/internal/absent.sh" scripts/internal/
printf '#!/bin/sh\nexit 0\n' >scripts/check
printf '#!/bin/sh\nexit 0\n' >scripts/absent_test.sh
chmod +x scripts/check scripts/absent_test.sh
: >notes/NEXT.md
git add . && git commit -q -m base
git checkout -q -b feat
printf '# a reason\nscripts/zz_rev_x_test.sh\n' >scripts/public-private-tests.txt
git add scripts/public-private-tests.txt && git commit -q -m list
printf '#!/bin/sh\nexit 0\n' >scripts/zz_rev_x_test.sh # forgotten: never added
chmod +x scripts/zz_rev_x_test.sh

# control: the commit's own tree, which is all a land checks, is refused
git worktree add -q --detach "$T/land" HEAD
rc=0; out=$("$T/land/scripts/scans" --only nocache 2>&1) || rc=$?
[ $rc = 1 ] && grep -q 'zz_rev_x_test.sh FAIL (listed, not here' <<<"$out" || fail "control: the commit's tree passed: exit $rc: $out"

out=$(scripts/prequeue 2>&1) || :
if grep -qx 'prequeue: scans ok' <<<"$out" && ! grep -qiE 'untracked|uncommitted' <<<"$out"; then
	fail "prequeue says scans ok, with no warning, for a commit whose own tree fails them: $out"
fi
echo "zz_rev_prequeue_untracked_test: ok"
