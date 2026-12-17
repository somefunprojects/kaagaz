#!/usr/bin/env bash
# Self-test of scripts/land's side of the daily self-test pass (front 2026-12-16):
#   1 due     every land says it (one WARNING line before it queues), its check gets SCANS_NODAILY=1,
#             and a landing starts scripts/fulltier with FULLTIER_DAILY=1, detached, with INT, TERM and
#             HUP not ignored (land ignores them while it lands)
#   2 alive   a daily run already alive (daily.pid names a live scripts/fulltier): none started
#   3 stamped today's stamp: no line, none started
# Throwaway repository; stand-ins for scripts/check (records its env) and scripts/fulltier (records
# that it ran). Skipped from 00:00 to 04:00, when no daily is due.
set -u
unset CHECK_LOCKED CHECK_NOLOCK LOCK KAAGAZ_CHECK_LOCK KAAGAZ_LAND_LOG KAAGAZ_LAND_RUNS KAAGAZ_LAND_TREE KAAGAZ_FULLTIER_DIR FULLTIER_DAILY SCANS_NODAILY
ROOT=$(cd "$(dirname "$0")/.." && pwd)
. "$ROOT/scripts/internal/gitenv.sh" || exit 2
case $(date +%H) in 0[0-3]) echo "land_daily_test: skipped (before 04:00 no daily is due)"; exit 0 ;; esac
T=$(mktemp -d)
trap 'chmod -R u+w "$T" 2>/dev/null; rm -rf "$T" 2>/dev/null || :' EXIT
fails=0; bad() { echo "FAIL [$CASE]: $*"; fails=$((fails + 1)); }
export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_SYSTEM=/dev/null GIT_AUTHOR_NAME=t GIT_AUTHOR_EMAIL=t@x GIT_COMMITTER_NAME=t GIT_COMMITTER_EMAIL=t@x
export TMPDIR="$T/tmp" KAAGAZ_FULLTIER_DIR="$T/state"; mkdir -p "$TMPDIR" "$T/state"
export KAAGAZ_CHECK_LOCK="$TMPDIR/kaagaz-check.lock" LAND_FOREGROUND=1
M="$T/main"
git init -q -b editor "$M"
cd "$M"
mkdir -p scripts/internal notes
cp "$ROOT/scripts/land" scripts/; cp "$ROOT/scripts/internal/lock.sh" "$ROOT/scripts/internal/gitenv.sh" "$ROOT/scripts/internal/fullwarn.sh" scripts/internal/
printf '#!/bin/sh\necho "nodaily=${SCANS_NODAILY:-}" >>"%s/check.env"\nexit 0\n' "$T" >scripts/check
printf '#!/bin/sh\nperl -e '"'"'print join(" ", map { "$_=" . ($SIG{$_} || "default") } qw(INT TERM HUP)), "\\n"'"'"' >"%s/fulltier.sigs"\necho "daily=${FULLTIER_DAILY:-} pid=$$" >>"%s/fulltier.ran"\n' "$T" "$T" >scripts/fulltier
chmod +x scripts/check scripts/fulltier
git add . && git commit -q -m base
STAMP="$M/.git/kaagaz-scans-all.stamp"
n=0
landone() { # landone: a branch with one commit, landed from its worktree; output in $T/out
	n=$((n + 1)); git worktree add -q -b "b$n" "$T/b$n" editor
	(cd "$T/b$n" && echo "$n" >"f$n" && git add "f$n" && git commit -q -m "b$n" && scripts/land) >"$T/out" 2>&1 || bad "land $n failed: $(cat "$T/out")"
	i=0; while [ $i -lt 30 ] && [ ! -s "$T/fulltier.ran" ] && [ "${1:-}" = wait ]; do sleep 0.1; i=$((i + 1)); done
}

CASE=1-due
rm -f "$STAMP"
landone wait
grep -q 'land: WARNING: no green daily self-test pass today' "$T/out" || bad "no warning line: $(cat "$T/out")"
[ "$(grep -c 'no green daily self-test pass' "$T/out")" = 1 ] || bad "the line not once: $(cat "$T/out")"
grep -qx 'nodaily=1' "$T/check.env" || bad "the check did not get SCANS_NODAILY=1: $(cat "$T/check.env" 2>&1)"
grep -qx "daily=1 pid=$(cat "$T/state/daily.pid" 2>/dev/null)" "$T/fulltier.ran" 2>/dev/null || bad "no daily run started, or daily.pid not its pid: $(cat "$T/fulltier.ran" "$T/state/daily.pid" 2>&1)"
grep -qx 'INT=default TERM=default HUP=default' "$T/fulltier.sigs" 2>/dev/null || bad "the daily run does not take INT, TERM and HUP as usual (land ignores them while it lands; the pass's self-tests that stop children with TERM then hung to the 4500 s timeout, 2026-12-17): $(cat "$T/fulltier.sigs" 2>&1)"

CASE=2-alive
rm -f "$T/fulltier.ran"; (trap - EXIT; exec perl -e 'exec { "sleep" } "/x/scripts/fulltier", 60') & alive=$!; sleep 0.3; echo "$alive" >"$T/state/daily.pid" # a live run (its command names scripts/fulltier)
landone; sleep 1
[ ! -e "$T/fulltier.ran" ] || bad "started a second daily run"
kill "$alive"; wait "$alive" 2>/dev/null

CASE=3-stamped
date +%Y-%m-%d >"$STAMP"; rm -f "$T/fulltier.ran"
landone; sleep 1
grep -q 'no green daily' "$T/out" && bad "a warning with today's stamp"
[ ! -e "$T/fulltier.ran" ] || bad "started a daily run with today's stamp"
[ $fails = 0 ] || { echo "land_daily_test: $fails failed"; exit 1; }
echo "land_daily_test: ok"
