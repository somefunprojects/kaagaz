#!/usr/bin/env bash
# Reviewer test (round 2, land-runs-in-git): when the shared run log is unreadable (chmod 000),
# scripts/land copies $rl.ed to $rl without appending run_line landed (and skips updating $runlog),
# so this run's landed line is recorded nowhere -- not even in editor:notes/land-runs.log. And on
# a first landing with no notes/land-runs.log on editor yet, it commits a 0-byte empty file.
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

# Case 1: first landing when editor has no notes/land-runs.log yet and shared log is unreadable.
: >"$RUNS"
chmod 000 "$RUNS"
git -C "$M" worktree add -q -b b1 "$T/b1" editor
(cd "$T/b1" && echo 1 >f1 && git add f1 && git commit -q -m b1)
rc=0; out=$(cd "$T/b1" && scripts/land 2>&1) || rc=$?
chmod 644 "$RUNS"
[ $rc -eq 0 ] || { echo "SETUP FAIL b1: exit $rc: $out"; exit 1; }
if ! git -C "$M" show editor:notes/land-runs.log | awk -F'\t' '$3=="b1" && $4=="landed" {ok=1} END{exit !ok}'; then
	fail "1 (no prior file): b1 landed line missing from editor:notes/land-runs.log: $(git -C "$M" show editor:notes/land-runs.log | tr '\n' '|')"
fi

# Case 2: editor already has notes/land-runs.log (land b2 normally, then make $RUNS unreadable for b3).
git -C "$M" worktree add -q -b b2 "$T/b2" editor
(cd "$T/b2" && echo 2 >f2 && git add f2 && git commit -q -m b2 && scripts/land >/dev/null 2>&1) || { echo "SETUP FAIL b2"; exit 1; }

chmod 000 "$RUNS"
git -C "$M" worktree add -q -b b3 "$T/b3" editor
(cd "$T/b3" && echo 3 >f3 && git add f3 && git commit -q -m b3)
rc=0; out=$(cd "$T/b3" && scripts/land 2>&1) || rc=$?
chmod 644 "$RUNS"
[ $rc -eq 0 ] || { echo "SETUP FAIL b3: exit $rc: $out"; exit 1; }
if ! git -C "$M" show editor:notes/land-runs.log | awk -F'\t' '$3=="b3" && $4=="landed" {ok=1} END{exit !ok}'; then
	fail "2 (prior file exists): b3 landed line missing from editor:notes/land-runs.log: $(git -C "$M" show editor:notes/land-runs.log | tr '\n' '|')"
fi
if ! git -C "$M" show editor:notes/land-runs.log | awk -F'\t' '$3=="b2" && $4=="landed" {ok=1} END{exit !ok}'; then
	fail "2 (prior file exists): b2 landed line dropped from editor:notes/land-runs.log"
fi

[ $bad -eq 0 ] || exit 1
echo PASS
