#!/usr/bin/env bash
# Reviewer test (round 1, land-runs-in-git): a line that already landed in editor:notes/land-runs.log
# must not be dropped by the next landing when the local shared log kaagaz-land-runs.log lacks it.
# Two cases:
#   1. shared-write-fail: landing 1 lands on editor (line in git) while kaagaz-land-runs.log is
#      read-only (write fails after fast-forward); once writable again, landing 2 must keep
#      landing 1's line in editor:notes/land-runs.log rather than overwriting git with the stale
#      local file.
#   2. pulled-landing: editor advances with a landing from another clone (in editor:notes/land-runs.log,
#      not in this machine's local kaagaz-land-runs.log); the next local landing must not erase it.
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

n=0
branch() {
	n=$((n + 1))
	git -C "$M" worktree add -q -b "$1" "$T/$1" editor
	(cd "$T/$1" && echo "$n" >"f$n" && git add "f$n" && git commit -q -m "$1")
}
land() { rc=0; out=$(cd "$T/$1" && scripts/land 2>&1) || rc=$?; }
tracked() { git -C "$M" show editor:notes/land-runs.log; }

# Seed both git and the shared log with an initial landing b0 (pre-create empty $RUNS so this
# test isolates the dropped-line bug from the first-land duplicate bug).
: >"$RUNS"
branch b0; land b0; [ $rc -eq 0 ] || { echo "SETUP FAIL b0: $out"; exit 1; }

# Case 1: shared log is read-only when b1 lands (fast-forward succeeds, log_run fails to append).
chmod 444 "$RUNS"
branch b1; land b1
chmod 644 "$RUNS"
[ $rc -eq 0 ] || { echo "SETUP FAIL b1: $out"; exit 1; }
tracked | awk -F'\t' '$3=="b1" && $4=="landed" {ok=1} END{exit !ok}' || { echo "SETUP FAIL: b1 not in git after landing 1"; exit 1; }

# Now b2 lands with the shared log healthy again: b1's line must NOT be lost from git.
branch b2; land b2
[ $rc -eq 0 ] || { echo "SETUP FAIL b2: $out"; exit 1; }
if ! tracked | awk -F'\t' '$3=="b1" && $4=="landed" {ok=1} END{exit !ok}'; then
	fail "1 (shared-write-fail): landing b2 dropped b1's landed line from editor:notes/land-runs.log: $(tracked | tr '\n' '|')"
fi
if ! tracked | awk -F'\t' '$3=="b2" && $4=="landed" {ok=1} END{exit !ok}'; then
	fail "1 (shared-write-fail): b2 missing from editor:notes/land-runs.log"
fi
if [ -n "$(tracked | sort | uniq -d)" ]; then
	fail "1 (shared-write-fail): duplicate line in editor:notes/land-runs.log"
fi

# Case 2: a landing made on another clone arrives on editor (e.g., via git pull), so it is in
# editor:notes/land-runs.log but not in this machine's local kaagaz-land-runs.log.
remote_line=$'2026-12-08T00:00:01+0530\t2026-12-08T00:00:10+0530\tb_remote\tlanded\t0\t9\t1'
(cd "$M" && printf '%s\n' "$remote_line" >>notes/land-runs.log && git commit -qam "CHECK fast: b_remote PASS on editor $(git rev-parse --short editor)")
branch b3; land b3
[ $rc -eq 0 ] || { echo "SETUP FAIL b3: $out"; exit 1; }
if ! tracked | awk -F'\t' '$3=="b_remote" && $4=="landed" {ok=1} END{exit !ok}'; then
	fail "2 (pulled-landing): local landing b3 erased b_remote's line from editor:notes/land-runs.log: $(tracked | tr '\n' '|')"
fi
if ! tracked | awk -F'\t' '$3=="b3" && $4=="landed" {ok=1} END{exit !ok}'; then
	fail "2 (pulled-landing): b3 missing from editor:notes/land-runs.log"
fi
if [ -n "$(tracked | sort | uniq -d)" ]; then
	fail "2 (pulled-landing): duplicate line in editor:notes/land-runs.log"
fi

[ $bad -eq 0 ] || exit 1
echo PASS
