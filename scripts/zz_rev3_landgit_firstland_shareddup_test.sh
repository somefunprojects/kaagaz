#!/usr/bin/env bash
# Reviewer test (round 3, land-runs-in-git): runs_merge() uses
# `awk 'NR == FNR { s[$0] = 1; print; next } !($0 in s) { s[$0] = 1; print }' "$1" "$2"`.
# On the first landing when editor has no notes/land-runs.log yet, $1 ($rl.ed) is empty (0 bytes),
# so awk enters $2 ($runlog) with NR == 0 and NR == FNR stays true for every line of $runlog.
# Duplicate lines already in $runlog (e.g. two fast stopped runs in the same second before the
# first landing) are therefore NOT deduplicated into editor:notes/land-runs.log, and persist across
# subsequent landings because NR == FNR never deduplicates $1 either.
set -eu
unset CHECK_LOCKED CHECK_NOLOCK LOCK KAAGAZ_CHECK_LOCK KAAGAZ_LAND_LOG KAAGAZ_LAND_RUNS KAAGAZ_LAND_TREE
ROOT=$(cd "$(dirname "$0")/.." && pwd)
. "$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)/internal/gitenv.sh" || exit 2
T=$(mktemp -d)
trap 'chmod -R u+w "$T" 2>/dev/null; rm -rf "$T" 2>/dev/null || :' EXIT
bad=0
fail() { echo "FAIL: $*"; bad=1; }
export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_SYSTEM=/dev/null GIT_AUTHOR_NAME=t GIT_AUTHOR_EMAIL=t@x GIT_COMMITTER_NAME=t GIT_COMMITTER_EMAIL=t@x
export TMPDIR="$T/tmp"; mkdir -p "$TMPDIR"
export KAAGAZ_CHECK_LOCK="$TMPDIR/kaagaz-check.lock"

M="$T/main"
RUNS="$M/.git/kaagaz-land-runs.log"
git init -q -b editor "$M"; cd "$M"
mkdir -p scripts/internal notes
cp "$ROOT/scripts/land" scripts/
cp "$ROOT/scripts/internal/lock.sh" "$ROOT/scripts/internal/gitenv.sh" scripts/internal/
cp "$ROOT/.gitattributes" .
printf '#!/bin/sh\nexit 0\n' >scripts/check; chmod +x scripts/check
printf '# NEXT\n' >notes/NEXT.md; echo a >a; git add . && git commit -q -m base

git -C "$M" worktree add -q -b b1 "$T/b1" editor
(cd "$T/b1" && echo 1 >f1 && git add f1 && git commit -q -m b1)

# Two byte-identical lines in kaagaz-land-runs.log BEFORE any landing has created
# editor:notes/land-runs.log, as two stopped runs of b1 in one wall-clock second write them. Made
# without the clock (Machinery 2026-12-13, as zz_rev2_landgit_dup_samesecond: racing two lands into
# one second failed this setup about 1 run in 3 under load): one stopped run (a plain directory at
# KAAGAZ_LAND_TREE makes prep fail fast after the run-log trap is armed), then its line written again.
mkdir -p "$T/blocked-lt"
(cd "$T/b1" && KAAGAZ_LAND_TREE="$T/blocked-lt" scripts/land >/dev/null 2>&1 || true)
[ -s "$RUNS" ] || { echo "SETUP FAIL: the stopped run wrote no run-log line"; exit 1; }
tail -n 1 "$RUNS" >>"$RUNS"
[ -n "$(sort "$RUNS" | uniq -d)" ] || { echo "SETUP FAIL: no identical lines: $(cat "$RUNS")"; exit 1; }

# First landing (editor:notes/land-runs.log does not exist yet): duplicates in $RUNS must be dropped.
rc=0; out=$(cd "$T/b1" && scripts/land 2>&1) || rc=$?
[ $rc -eq 0 ] || { echo "SETUP FAIL b1: exit $rc: $out"; exit 1; }

dups1=$(git -C "$M" show editor:notes/land-runs.log | sort | uniq -d)
if [ -n "$dups1" ]; then
	fail "after 1st landing: duplicate line(s) in editor:notes/land-runs.log: $(tr '\n' '|' <<<"$dups1")"
fi
sdups1=$(sort "$RUNS" | uniq -d)
if [ -n "$sdups1" ]; then
	fail "after 1st landing: duplicate line(s) in shared log: $(tr '\n' '|' <<<"$sdups1")"
fi

# Second landing: duplicates must not persist in editor:notes/land-runs.log either.
git -C "$M" worktree add -q -b b2 "$T/b2" editor
(cd "$T/b2" && echo 2 >f2 && git add f2 && git commit -q -m b2)
rc=0; out=$(cd "$T/b2" && scripts/land 2>&1) || rc=$?
[ $rc -eq 0 ] || { echo "SETUP FAIL b2: exit $rc: $out"; exit 1; }

dups2=$(git -C "$M" show editor:notes/land-runs.log | sort | uniq -d)
if [ -n "$dups2" ]; then
	fail "after 2nd landing: duplicate line(s) persist in editor:notes/land-runs.log: $(tr '\n' '|' <<<"$dups2")"
fi

[ $bad -eq 0 ] || exit 1
echo PASS
