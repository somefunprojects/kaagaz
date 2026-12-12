#!/usr/bin/env bash
# Self-contained test of the run log scripts/land appends to: one line per land run, failed or
# landed. A throwaway repository, a stub scripts/check, a TMPDIR and lock of its own.
set -eu
unset CHECK_LOCKED CHECK_NOLOCK LOCK KAAGAZ_CHECK_LOCK KAAGAZ_LAND_LOG KAAGAZ_LAND_RUNS
ROOT=$(cd "$(dirname "$0")/.." && pwd)
. "$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)/internal/gitenv.sh" || exit 2
T=$(mktemp -d)
trap 'chmod -R u+w "$T" 2>/dev/null; rm -rf "$T" 2>/dev/null || :' EXIT
fail() { echo "FAIL: $*"; exit 1; }
export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_SYSTEM=/dev/null GIT_AUTHOR_NAME=t GIT_AUTHOR_EMAIL=t@x GIT_COMMITTER_NAME=t GIT_COMMITTER_EMAIL=t@x
export TMPDIR="$T/tmp"; mkdir -p "$TMPDIR"
export KAAGAZ_CHECK_LOCK="$TMPDIR/kaagaz-check.lock"
M="$T/main"; W="$T/wt"
RUNS="$M/.git/kaagaz-land-runs.log"
git init -q -b editor "$M"; cd "$M"
mkdir -p scripts/internal notes
cp "$ROOT/scripts/land" scripts/; cp "$ROOT/scripts/internal/lock.sh" "$ROOT/scripts/internal/gitenv.sh" scripts/internal/
printf '#!/bin/sh\necho "what failed (1):"\necho "  p: TestA"\nexit 1\n' >scripts/check; chmod +x scripts/check
printf '# NEXT\n' >notes/NEXT.md; echo a >a; git add . && git commit -q -m base
git worktree add -q -b feat "$W" editor; cd "$W"; echo b >b; git add b; git commit -q -m b
iso='^20[0-9][0-9]-[0-9][0-9]-[0-9][0-9]T[0-9:]{8}[+-][0-9]{4}$'

# 1. a failed check: one line, outcome check, one check run
rc=0; out=$(scripts/land 2>&1) || rc=$?
[ $rc -eq 1 ] || fail "check fail: exit $rc: $out"
[ "$(wc -l <"$RUNS" | tr -d ' ')" = 1 ] || fail "not one line: $(cat "$RUNS" 2>&1)"
IFS=$'\t' read -r s e br oc lw held n <"$RUNS"
[[ $s =~ $iso && $e =~ $iso ]] || fail "times: $s $e"
[ "$br" = feat ] && [ "$oc" = check ] && [ "$n" = 1 ] || fail "fields: $br $oc $n"
[[ $lw =~ ^[0-9]+$ && $held =~ ^[0-9]+$ ]] || fail "seconds: $lw $held"

# 2. a rebase conflict: outcome conflict, no check run
cd "$M"; echo x >c; git add c; git commit -q -m "editor c"
git worktree add -q -b clash "$T/wt2" HEAD~1; (cd "$T/wt2" && echo y >c && git add c && git commit -q -m "clash c")
rc=0; out=$(cd "$T/wt2" && scripts/land 2>&1) || rc=$?
[ $rc -eq 1 ] || fail "conflict: exit $rc: $out"
tail -n 1 "$RUNS" | awk -F'\t' '$3=="clash" && $4=="conflict" && $7=="0" {ok=1} END{exit !ok}' || fail "conflict line: $(tail -n 1 "$RUNS")"

# 3. a landing: outcome landed, exactly one line for the run
printf '#!/bin/sh\nexit 0\n' >"$M/scripts/check"; (cd "$M" && git commit -qam "check passes")
before=$(wc -l <"$RUNS")
rc=0; out=$(cd "$W" && scripts/land 2>&1) || rc=$?
[ $rc -eq 0 ] || fail "land: exit $rc: $out"
[ "$(wc -l <"$RUNS")" -eq $((before + 1)) ] || fail "land: not one new line: $(cat "$RUNS")"
tail -n 1 "$RUNS" | awk -F'\t' '$3=="feat" && $4=="landed" && $7=="1" {ok=1} END{exit !ok}' || fail "landed line: $(tail -n 1 "$RUNS")"

# 4. an unwritable run log: warning only, the exit status unchanged
export KAAGAZ_LAND_RUNS="$T/nodir/sub/log"
cd "$M"; echo z >z; git add z; git commit -q -m z
git worktree add -q -b f2 "$T/wt3" editor; (cd "$T/wt3" && echo q >q && git add q && git commit -q -m q)
rc=0; out=$(cd "$T/wt3" && scripts/land 2>&1) || rc=$?
[ $rc -eq 0 ] || fail "unwritable: exit $rc: $out"
grep -q 'warning: could not write the run log' <<<"$out" || fail "unwritable: no warning: $out"
echo PASS
