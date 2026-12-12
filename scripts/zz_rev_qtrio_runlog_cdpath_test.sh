#!/usr/bin/env bash
# Reviewer test (mach/queue-trio, Piece 3): lock_runline() resolves the shared git dir with
# `c=$(cd "$c" && pwd -P)` without clearing CDPATH. At a repository root, `git rev-parse
# --git-common-dir` returns relative `.git`:
#   1 cdpath-dot    with CDPATH=., `cd .git` prints the path to stdout before `pwd -P`, putting a
#                   newline in the log file path so the write fails and the run line is lost.
#   2 cdpath-other  with CDPATH="$OTHER:." where $OTHER/.git exists, `cd .git` enters $OTHER/.git
#                   and writes into the wrong repository's log (or fails with a newline).
# Calls lock_runline() directly inside throwaway repos (never touches /tmp/kaagaz-check.lock or
# the real kaagaz run log).
set -eu
unset CHECK_LOCKED CHECK_NOLOCK CHECK_LOCK_BAIL LOCK KAAGAZ_CHECK_LOCK KAAGAZ_BTEST_LOCK KAAGAZ_LAND_LOG KAAGAZ_LAND_RUNS KAAGAZ_LAND_TREE LOCK_TICKET LOCK_ARRIVAL
ROOT=$(cd "$(dirname "$0")/.." && pwd)
. "$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)/internal/gitenv.sh" || exit 2
T=$(mktemp -d)
cleanup() { chmod -R u+w "$T" 2>/dev/null || :; rm -rf "$T" 2>/dev/null || :; }
trap cleanup EXIT
export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_SYSTEM=/dev/null GIT_AUTHOR_NAME=t GIT_AUTHOR_EMAIL=t@x GIT_COMMITTER_NAME=t GIT_COMMITTER_EMAIL=t@x
export TMPDIR="$T/tmp"; mkdir -p "$TMPDIR"

R1="$T/repo1"
R2="$T/repo2"
git init -q -b br1 "$R1"
(cd "$R1" && echo a >a.txt && git add a.txt && git commit -q -m r1)
git init -q -b br2 "$R2"
(cd "$R2" && echo b >b.txt && git add b.txt && git commit -q -m r2)

fails=0
bad() { echo "FAIL: $*"; fails=$((fails + 1)); }
now=$(date +%s)

# 1. CDPATH=. at repo root: line must land in $R1/.git/kaagaz-land-runs.log, not be lost.
out=$(
	cd "$R1"
	export CDPATH=.
	. "$ROOT/scripts/internal/lock.sh"
	lock_runline tidy --trim-cache "$now" "$now" 2>&1
)
if [ ! -s "$R1/.git/kaagaz-land-runs.log" ]; then
	bad "1 (CDPATH=.): run line was lost (stderr/out: $out)"
fi

# 2. CDPATH=$R2:.: line must land in $R1/.git/kaagaz-land-runs.log, never in $R2/.git.
rm -f "$R1/.git/kaagaz-land-runs.log" "$R2/.git/kaagaz-land-runs.log"
out=$(
	cd "$R1"
	export CDPATH="$R2:."
	. "$ROOT/scripts/internal/lock.sh"
	lock_runline tidy --trim-cache "$now" "$now" 2>&1
)
if [ -e "$R2/.git/kaagaz-land-runs.log" ]; then
	bad "2 (CDPATH=\$R2:.): wrote run line into wrong repo $R2"
fi
if [ ! -s "$R1/.git/kaagaz-land-runs.log" ]; then
	bad "2 (CDPATH=\$R2:.): run line missing from $R1/.git/kaagaz-land-runs.log (out: $out)"
fi

[ $fails = 0 ] || exit 1
echo PASS
