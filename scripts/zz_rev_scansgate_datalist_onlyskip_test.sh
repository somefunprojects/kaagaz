#!/usr/bin/env bash
# Reviewer test (rev-datalist, SMALL): when only scripts/check.nocache differs from editor,
# scripts/scans sets only=nocache_oracle_realrepos (a loop-generated step name at line 395, not a
# literal `step <name>` line). If has() skips scripts/zz_rev_nocache_oracle_realrepos_test.sh
# (e.g. absent from both the tree and editor, as in a trimmed tree), step() never records it in
# $seen, and the end-of-script check (line 397) greps scripts/scans for literal `step <name>` and
# fails with `scans: unknown step: nocache_oracle_realrepos` (exit 2), unlike `linuxsweep` or
# `guards` which have literal `step` lines.
# Throwaway repository and stand-in `go`; nothing real runs.
set -eu
unset CHECK_LOCKED CHECK_NOLOCK LOCK KAAGAZ_CHECK_LOCK SCANS_ALL SCANS_NOW FULLTIER_WT FULLTIER_SHA FULLTIER_DEADLINE FULLTIER_POLL CHECK_KNOWN_SKIP
ROOT=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
. "$ROOT/scripts/internal/gitenv.sh" || exit 2
T=$(mktemp -d)
trap 'chmod -R u+w "$T" 2>/dev/null || :; rm -rf "$T" 2>/dev/null || :' EXIT
fail() { echo "FAIL: $*"; exit 1; }
export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_SYSTEM=/dev/null GIT_AUTHOR_NAME=t GIT_AUTHOR_EMAIL=t@x GIT_COMMITTER_NAME=t GIT_COMMITTER_EMAIL=t@x
export TMPDIR="$T/tmp"
mkdir -p "$TMPDIR" "$T/bin"
printf '#!/bin/sh\nexit 0\n' >"$T/bin/go"
chmod +x "$T/bin/go"
export PATH="$T/bin:$PATH"

R="$T/repo"
git init -q -b editor "$R"
cd "$R"
mkdir -p scripts/internal sub
cp "$ROOT/scripts/scans" "$ROOT/scripts/check" scripts/
cp "$ROOT/scripts/internal/gitenv.sh" "$ROOT/scripts/internal/lock.sh" scripts/internal/
printf 'package sub\n' >sub/a.go
printf 'pkg sub  base\n' >scripts/check.nocache
chmod +x scripts/scans scripts/check
git add -A && git commit -q -m base

git checkout -q -b feat editor
printf '# edit\n' >>scripts/check.nocache
git add -A && git commit -q -m "edit check.nocache"
printf '2026-12-14\n' >"$R/.git/kaagaz-scans-all.stamp"

rc=0
SCANS_NOW="2026-12-14 08:30" scripts/scans </dev/null >"$T/out" 2>"$T/err" || rc=$?
if [ "$rc" != 0 ] || grep -q 'unknown step:' "$T/err"; then
	fail "scripts/check.nocache diff with skipped zz_rev_nocache_oracle_realrepos_test.sh exited $rc: $(cat "$T/err")"
fi
echo "zz_rev_scansgate_datalist_onlyskip_test: ok"
