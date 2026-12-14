#!/usr/bin/env bash
# Review of mach/prequeue: scans --only calls a known step "unknown" (and exits 2) when has()
# kept it from running: its test is not executable (a FAIL, exit 1 without --only), or is neither
# here nor on editor (skipped, exit 0 without --only; so prequeue fails a branch for nothing).
set -eu
ROOT=$(cd "$(dirname "$0")/.." && pwd)
. "$ROOT/scripts/internal/gitenv.sh" || exit 2
T=$(mktemp -d)
trap 'rm -rf "$T" 2>/dev/null || :' EXIT
fails=0
bad() { echo "FAIL: $*"; fails=1; }
export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_SYSTEM=/dev/null GIT_AUTHOR_NAME=t GIT_AUTHOR_EMAIL=t@x GIT_COMMITTER_NAME=t GIT_COMMITTER_EMAIL=t@x
export TMPDIR="$T/tmp"
mkdir -p "$TMPDIR" "$T/r/scripts/internal" "$T/r/notes"
cd "$T/r"
git init -q -b editor .
cp "$ROOT/scripts/scans" scripts/
cp "$ROOT/scripts/internal/gitenv.sh" "$ROOT/scripts/internal/absent.sh" scripts/internal/
printf '#!/bin/sh\nexit 0\n' >scripts/check
chmod +x scripts/check
: >notes/NEXT.md
git add . && git commit -q -m base # no absent_test.sh anywhere

rc=0; out=$(scripts/scans --only nocache,absent 2>&1) || rc=$?
grep -q 'unknown step' <<<"$out" && bad "absent here and on editor: exit $rc: $out"

printf '#!/bin/sh\nexit 0\n' >scripts/absent_test.sh # here, not executable
rc=0; out=$(scripts/scans --only nocache,absent 2>&1) || rc=$?
grep -q 'absent_test.sh FAIL (not executable)' <<<"$out" || bad "not executable: no FAIL line: $out"
[ $rc = 1 ] && ! grep -q 'unknown step' <<<"$out" || bad "not executable: exit $rc, want 1 and no unknown step: $out"

[ $fails = 0 ] || exit 1
echo "zz_rev_prequeue_unknownstep_test: ok"
