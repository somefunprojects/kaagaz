#!/usr/bin/env bash
# Reviewer test (round 3, mach/land-xs, SMALL): land_rec_live opens "$1" with
# `IFS=$'\t' read -r p s b c <"$1" 2>/dev/null`, where `<"$1"` is evaluated left-to-right BEFORE
# `2>/dev/null`. Because rec_clean now deletes $rec.who on exit, every normal `scripts/land
# --withdraw BRANCH` of a queued land hits ENOENT at withdraw lines 139 and 142 and leaks two
# `scripts/land: line 82: ...who: No such file or directory` bash errors to stderr.
set -eu
unset CHECK_LOCKED CHECK_NOLOCK CHECK_LOCK_BAIL LOCK KAAGAZ_CHECK_LOCK KAAGAZ_LAND_LOG KAAGAZ_LAND_RUNS KAAGAZ_LAND_TREE LOCK_TICKET LOCK_ARRIVAL LAND_DETACHED LAND_FOREGROUND LAND_LOCK_POLL LAND_OUT LAND_WITHDRAW_WAIT CDPATH
ROOT=$(cd "$(dirname "$0")/.." && pwd)
. "$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)/internal/gitenv.sh" || exit 2
T=$(cd "$(mktemp -d)" && pwd -P)
cleanup() { # kill only PIDs this test started
	local p
	for p in $(cat "$T/pids" $(find "$T" -path '*/kaagaz-land-out/*.pid') 2>/dev/null); do kill -KILL "$p" 2>/dev/null || :; done
	chmod -R u+w "$T" 2>/dev/null || :
	rm -rf "$T" 2>/dev/null || :
}
trap cleanup EXIT
export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_SYSTEM=/dev/null GIT_AUTHOR_NAME=t GIT_AUTHOR_EMAIL=t@x GIT_COMMITTER_NAME=t GIT_COMMITTER_EMAIL=t@x
export TMPDIR="$T/tmp" GOWORK=off LAND_WITHDRAW_WAIT=10; mkdir -p "$TMPDIR"

M="$T/main"
export KAAGAZ_CHECK_LOCK="$T/check.lock" KAAGAZ_LAND_RUNS="$T/runs.log" KAAGAZ_LAND_LOG="$T/fail.log"
Q="$KAAGAZ_CHECK_LOCK.q"
git init -q -b editor "$M"
(
	cd "$M"
	mkdir -p scripts/internal notes
	cp "$ROOT/scripts/land" scripts/
	cp "$ROOT/scripts/internal/lock.sh" "$ROOT/scripts/internal/gitenv.sh" scripts/internal/
	printf '#!/bin/sh\nexit 0\n' >scripts/check
	chmod +x scripts/check
	printf '# NEXT\n' >notes/NEXT.md; printf '# CHECK\n' >notes/CHECK.md; echo base >a.txt
	git add . && git commit -q -m base
)
git -C "$M" worktree add -q -b A "$T/A" editor
(cd "$T/A" && echo A >own.txt && git add own.txt && git commit -q -m A)

until_() { local n=$(($1 * 10)); shift; while [ $n -gt 0 ]; do "$@" && return 0; sleep 0.1; n=$((n - 1)); done; return 1; }

sleep 300 & holder=$!; echo "$holder" >>"$T/pids"
mkdir "$KAAGAZ_CHECK_LOCK"; echo "$holder" >"$KAAGAZ_CHECK_LOCK/pid"

(cd "$T/A" && LAND_LOCK_POLL=0.1 exec scripts/land) >"$T/A.out" 2>&1 &
caller=$!; echo "$caller" >>"$T/pids"
until_ 10 eval 'ls "$Q" 2>/dev/null | grep -qE "^[012][0-9]{19}\.[0-9]+$"' || { echo "SETUP FAIL: A did not queue"; exit 1; }

wrc=0; wout=$(cd "$M" && scripts/land --withdraw A 2>&1) || wrc=$?
rm -rf "$KAAGAZ_CHECK_LOCK"; kill "$holder" 2>/dev/null || :; wait "$holder" 2>/dev/null || :
wait "$caller" 2>/dev/null || :

[ "$wrc" = 0 ] || { echo "FAIL: --withdraw A exited $wrc: $wout"; exit 1; }
if printf '%s\n' "$wout" | grep -q 'No such file or directory'; then
	echo "FAIL: --withdraw A leaked bash ENOENT error(s) on stderr: $wout"
	exit 1
fi
echo "PASS"
