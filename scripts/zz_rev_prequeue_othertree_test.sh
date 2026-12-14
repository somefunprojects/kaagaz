#!/usr/bin/env bash
# Review of mach/prequeue: run from a branch's worktree by the path of another checkout's copy
# (say the main checkout's, on editor), prequeue checks that checkout instead of the branch you
# are on, and names neither. A badly formatted commit on the branch reads "gofmt ok". Passes when
# prequeue judges the branch it is run from, or refuses.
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
git worktree add -q -b feat "$T/wt"
cd "$T/wt"
printf 'package p\nfunc  Bad( ) {}\n' >bad.go
git add bad.go && git commit -q -m badfmt

# control: the branch's own copy fails gofmt
out=$(scripts/prequeue 2>&1) || :
grep -qx 'prequeue: gofmt FAIL' <<<"$out" || fail "control: own copy: $out"

out=$("$T/r/scripts/prequeue" 2>&1) || :
! grep -qx 'prequeue: gofmt ok' <<<"$out" || fail "on branch feat, another checkout's prequeue says gofmt ok: $out"
echo "zz_rev_prequeue_othertree_test: ok"
