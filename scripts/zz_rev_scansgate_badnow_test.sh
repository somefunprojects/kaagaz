#!/usr/bin/env bash
# Reviewer test (rev-scansgate): a SCANS_NOW that is not "YYYY-MM-DD HH:MM" or "@epoch".
#   1. must not be written into the daily stamp (a passing all-run stamped "garbage").
#   2. must not shut the gate: "12/14/2026 02:00" parses by character offset as 02:00 and, with
#      yesterday's stamp, skips the self-tests. A bad value should open the gate, or exit 2.
# Throwaway repository and stand-in go; nothing real runs.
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
cp "$ROOT/scripts/scans" "$ROOT/scripts/check" scripts/; cp "$ROOT/scripts/internal/gitenv.sh" "$ROOT/scripts/internal/lock.sh" scripts/internal/
printf '#!/bin/sh\necho claim >>"%s/ran"\n' "$T" >scripts/claim_test.sh; chmod +x scripts/*
echo 'package p' >prod.go; git add -A; git commit -qm base
STAMP="$R/.git/kaagaz-scans-all.stamp"

bad=0
rm -f "$STAMP" "$T/ran"
SCANS_NOW=garbage scripts/scans </dev/null >"$T/out" 2>"$T/err"; rc=$?
if [ -e "$STAMP" ] && ! grep -qE '^[0-9]{4}-[0-9]{2}-[0-9]{2}$' "$STAMP"; then
	echo "FAIL: 1 SCANS_NOW=garbage (exit $rc) wrote a non-date stamp: $(cat "$STAMP")"; bad=1
fi

printf '2026-12-13\n' >"$STAMP"; rm -f "$T/ran"
SCANS_NOW="12/14/2026 02:00" scripts/scans </dev/null >"$T/out" 2>"$T/err"; rc=$?
if [ $rc = 0 ] && [ ! -f "$T/ran" ]; then
	echo "FAIL: 2 SCANS_NOW='12/14/2026 02:00' with a stale stamp shut the gate (self-tests skipped, exit 0): $(grep 'self-tests' "$T/err")"; bad=1
fi
[ $bad = 0 ] || exit 1
echo "zz_rev_scansgate_badnow: ok"
