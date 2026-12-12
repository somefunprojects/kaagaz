#!/usr/bin/env bash
# Reviewer test (round 2, land-runs-in-git): two fast runs of scripts/land on the same branch in
# the same second (e.g., stopped or conflict) produce byte-identical lines in kaagaz-land-runs.log.
# Because runs_merge() only inserts editor's lines (NR == FNR) into its seen set and never inserts
# lines from $runlog, the next landing copies BOTH identical lines into editor:notes/land-runs.log,
# violating "with no line twice".
set -eu
unset CHECK_LOCKED CHECK_NOLOCK LOCK KAAGAZ_CHECK_LOCK KAAGAZ_LAND_LOG KAAGAZ_LAND_RUNS KAAGAZ_LAND_TREE
ROOT=$(cd "$(dirname "$0")/.." && pwd)
. "$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)/internal/gitenv.sh" || exit 2
T=$(mktemp -d)
trap 'chmod -R u+w "$T" 2>/dev/null; rm -rf "$T" 2>/dev/null || :' EXIT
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

git -C "$M" worktree add -q -b b0 "$T/b0" editor
(cd "$T/b0" && echo 0 >f0 && git add f0 && git commit -q -m b0 && scripts/land >/dev/null 2>&1) || { echo "SETUP FAIL b0"; exit 1; }

git -C "$M" worktree add -q -b b1 "$T/b1" editor
(cd "$T/b1" && echo 1 >f1 && git add f1 && git commit -q -m b1)

# Two byte-identical lines in kaagaz-land-runs.log, as two stopped runs of b1 in one wall-clock
# second write them. Made without the clock (Machinery 2026-12-12: racing two lands into one second
# failed under load): one stopped run (a plain directory at KAAGAZ_LAND_TREE makes prep fail fast
# after the run-log trap is armed), then its line written again.
mkdir -p "$T/blocked-lt"
(cd "$T/b1" && KAAGAZ_LAND_TREE="$T/blocked-lt" scripts/land >/dev/null 2>&1 || true)
[ -s "$RUNS" ] || { echo "SETUP FAIL: the stopped run wrote no run-log line"; exit 1; }
tail -n 1 "$RUNS" >>"$RUNS"
[ -n "$(sort "$RUNS" | uniq -d)" ] || { echo "SETUP FAIL: no identical lines: $(cat "$RUNS")"; exit 1; }

# Land another branch b2; editor:notes/land-runs.log must have no duplicate lines.
git -C "$M" worktree add -q -b b2 "$T/b2" editor
(cd "$T/b2" && echo 2 >f2 && git add f2 && git commit -q -m b2)
rc=0; out=$(cd "$T/b2" && scripts/land 2>&1) || rc=$?
[ $rc -eq 0 ] || { echo "SETUP FAIL b2: exit $rc: $out"; exit 1; }

dups=$(git -C "$M" show editor:notes/land-runs.log | sort | uniq -d)
if [ -n "$dups" ]; then
	echo "FAIL: duplicate line(s) in editor:notes/land-runs.log: $(tr '\n' '|' <<<"$dups")"
	exit 1
fi
echo PASS
