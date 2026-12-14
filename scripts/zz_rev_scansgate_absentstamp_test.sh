#!/usr/bin/env bash
# Reviewer test (rev-scansgate): a run that skipped self-tests because they were "not in this tree,
# nor on editor" is not an all-run and must not write the daily stamp (attack 7: has() skipping
# absent tests). Here a tree with an editor branch and one self-test passes, 40-odd others are
# skipped by name, and the stamp says today's all-run is done.
set -u
ROOT=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
. "$ROOT/scripts/internal/gitenv.sh" || exit 2
T=$(mktemp -d); trap 'rm -rf "$T" 2>/dev/null || :' EXIT
fail() { echo "FAIL: $*"; exit 1; }
export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_SYSTEM=/dev/null GIT_AUTHOR_NAME=t GIT_AUTHOR_EMAIL=t@x GIT_COMMITTER_NAME=t GIT_COMMITTER_EMAIL=t@x
export TMPDIR="$T/tmp"; mkdir -p "$TMPDIR" "$T/bin"
printf '#!/bin/sh\nexit 0\n' >"$T/bin/go"; chmod +x "$T/bin/go"; export PATH="$T/bin:$PATH"
unset SCANS_ALL SCANS_NOW
R="$T/repo"; git init -q -b editor "$R"; cd "$R" || exit 2
mkdir -p scripts/internal
cp "$ROOT/scripts/scans" "$ROOT/scripts/check" scripts/; cp "$ROOT/scripts/internal/gitenv.sh" "$ROOT/scripts/internal/"*.sh scripts/internal/
printf '#!/bin/sh\nexit 0\n' >scripts/claim_test.sh; chmod +x scripts/*
echo 'package p' >prod.go; git add -A; git commit -qm base
STAMP="$R/.git/kaagaz-scans-all.stamp"
rm -f "$STAMP"
SCANS_NOW="2026-12-14 09:00" scripts/scans </dev/null >"$T/out" 2>"$T/err"; rc=$?
[ $rc = 0 ] || fail "setup: scans exit $rc: $(cat "$T/out" "$T/err")"
grep -q 'is not in this tree, nor on editor: skipping it' "$T/err" || fail "setup: nothing was skipped as absent: $(cat "$T/err")"
[ ! -e "$STAMP" ] || fail "a run that skipped self-tests as absent wrote the all-run stamp ($(cat "$STAMP")); $(grep -c 'skipping it' "$T/err") skipped"
echo "zz_rev_scansgate_absentstamp: ok"
