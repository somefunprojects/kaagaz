#!/usr/bin/env bash
# Reviewer test (mach/land-xs-rev1, SMALL): scripts/land writes and compares `ps -o lstart=` under
# LC_ALL=C, but calls `ps -o command=` without LC_ALL=C (lines 82 and 255). On macOS, a worktree
# path containing a non-ASCII character (e.g. "café") formats differently in ps -o command= under
# en_US.UTF-8 vs C ("café" vs "cafM-CM-)"), so `scripts/land --withdraw BRANCH` run under a
# different locale fails to match the live land and leaves it running.
set -eu
unset CHECK_LOCKED CHECK_NOLOCK CHECK_LOCK_BAIL LOCK KAAGAZ_CHECK_LOCK KAAGAZ_LAND_LOG KAAGAZ_LAND_RUNS KAAGAZ_LAND_TREE LOCK_TICKET LOCK_ARRIVAL LAND_DETACHED LAND_FOREGROUND LAND_LOCK_POLL LAND_OUT LAND_WITHDRAW_WAIT
ROOT=$(cd "$(dirname "$0")/.." && pwd)
. "$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)/internal/gitenv.sh" || exit 2
T=$(mktemp -d)
cleanup() { # kill only PIDs this test started
	local p
	for p in $(cat "$T/pids" $(find "$T" -path '*/kaagaz-land-out/*.pid') 2>/dev/null); do kill -KILL "$p" 2>/dev/null || :; done
	chmod -R u+w "$T" 2>/dev/null || :
	rm -rf "$T" 2>/dev/null || :
}
trap cleanup EXIT
export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_SYSTEM=/dev/null GIT_AUTHOR_NAME=t GIT_AUTHOR_EMAIL=t@x GIT_COMMITTER_NAME=t GIT_COMMITTER_EMAIL=t@x
export TMPDIR="$T/tmp" GOWORK=off LAND_WITHDRAW_WAIT=10; mkdir -p "$TMPDIR"

M="$T/café/main"
export RAN="$T/ran" GATE="$T/gate" KAAGAZ_CHECK_LOCK="$T/check.lock" KAAGAZ_LAND_RUNS="$T/runs.log" KAAGAZ_LAND_LOG="$T/fail.log"
Q="$KAAGAZ_CHECK_LOCK.q"
mkdir -p "$GATE" "$T/café"; : >"$RAN"
git init -q -b editor "$M"
(
	cd "$M"
	mkdir -p scripts/internal notes
	cp "$ROOT/scripts/land" scripts/
	cp "$ROOT/scripts/internal/lock.sh" "$ROOT/scripts/internal/gitenv.sh" scripts/internal/
	printf '#!/bin/sh\necho "full $WHO" >>"$RAN"\nwhile [ ! -e "$GATE/$WHO" ] && kill -0 $PPID 2>/dev/null; do sleep 0.1; done\nexit 0\n' >scripts/check
	chmod +x scripts/check
	printf '# NEXT\n' >notes/NEXT.md; printf '# CHECK\n' >notes/CHECK.md; echo a >a.txt
	git add . && git commit -q -m base
)
git -C "$M" worktree add -q -b A "$T/café/A" editor
(cd "$T/café/A" && echo A >own.txt && git add own.txt && git commit -q -m A)

until_() { local n=$(($1 * 10)); shift; while [ $n -gt 0 ]; do "$@" && return 0; sleep 0.1; n=$((n - 1)); done; return 1; }

sleep 300 & holder=$!; echo "$holder" >>"$T/pids"
mkdir "$KAAGAZ_CHECK_LOCK"; echo "$holder" >"$KAAGAZ_CHECK_LOCK/pid"

(cd "$T/café/A" && LC_ALL=en_US.UTF-8 WHO=A LAND_LOCK_POLL=0.1 exec scripts/land) >"$T/A.out" 2>&1 &
caller=$!; echo "$caller" >>"$T/pids"
lpid() { cat "$M/.git/kaagaz-land-out/A.$caller.pid" 2>/dev/null | head -1; }
until_ 10 eval 'p=$(lpid) && [ -n "$p" ] && ls "$Q" 2>/dev/null | grep -qE "^[012][0-9]{19}\.$p$"' || { echo "SETUP FAIL: A did not queue"; exit 1; }
lp=$(lpid)

wrc=0; wout=$(cd "$M" && LC_ALL=C scripts/land --withdraw A 2>&1) || wrc=$?
rm -rf "$KAAGAZ_CHECK_LOCK"; kill "$holder" 2>/dev/null || :; wait "$holder" 2>/dev/null || :
if [ "$wrc" -ne 0 ]; then
	kill -TERM "$lp" 2>/dev/null || :
	wait "$caller" 2>/dev/null || :
	echo "FAIL: LC_ALL=C --withdraw A in non-ASCII path exited $wrc (want 0): $wout"
	exit 1
fi
wait "$caller" 2>/dev/null || :
echo "PASS"
