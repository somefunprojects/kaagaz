#!/usr/bin/env bash
# Reviewer test (mach/public-absent-scripts, round 1, SMALL):
# scripts/absent_test.sh resolves ROOT with `ROOT=$(cd "$(dirname "$0")/.." && pwd)` without
# clearing CDPATH. When CDPATH is set (e.g. `CDPATH=.` or `CDPATH=$DECOY:.` where $DECOY/scripts
# exists), invoking `scripts/absent_test.sh` from the repo root prints the resolved path before pwd,
# putting a newline in ROOT and failing with exit 2.
set -eu
unset CHECK_LOCKED CHECK_NOLOCK CHECK_LOCK_BAIL LOCK KAAGAZ_CHECK_LOCK KAAGAZ_BTEST_LOCK KAAGAZ_LAND_LOG KAAGAZ_LAND_RUNS KAAGAZ_LAND_TREE
ROOT=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
. "$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)/internal/gitenv.sh" || exit 2
T=$(mktemp -d)
trap 'chmod -R u+w "$T" 2>/dev/null || :; rm -rf "$T" 2>/dev/null || :' EXIT
export TMPDIR="$T/tmp"; mkdir -p "$TMPDIR"
export KAAGAZ_CHECK_LOCK="$TMPDIR/kaagaz-check.lock" KAAGAZ_LAND_LOG="$T/fail.log" KAAGAZ_LAND_RUNS="$T/runs.log"

fails=0
bad() { echo "FAIL: $*"; fails=$((fails + 1)); }

# 1. CDPATH=. from repo root.
rc=0
(cd "$ROOT" && CDPATH=. scripts/absent_test.sh) >"$T/1.out" 2>"$T/1.err" || rc=$?
[ "$rc" -eq 0 ] || bad "CDPATH=. scripts/absent_test.sh exited $rc: $(cat "$T/1.out") $(cat "$T/1.err")"

# 2. CDPATH=$DECOY:. where $DECOY/scripts exists.
mkdir -p "$T/decoy/scripts"
rc=0
(cd "$ROOT" && CDPATH="$T/decoy:." scripts/absent_test.sh) >"$T/2.out" 2>"$T/2.err" || rc=$?
[ "$rc" -eq 0 ] || bad "CDPATH=\$DECOY:. scripts/absent_test.sh exited $rc: $(cat "$T/2.out") $(cat "$T/2.err")"

[ "$fails" -eq 0 ] || exit 1
echo "zz_rev_pubabsent_cdpath_test: ok"
