#!/usr/bin/env bash
# Reviewer test (mach/land-xs-rev1, BIG): land_rec_dir() runs
# `cd "$(git rev-parse --git-common-dir 2>/dev/null)" 2>/dev/null && pwd -P` without clearing
# CDPATH and without checking whether git rev-parse succeeded.
#   1 cdpath-dot   with CDPATH=.:/tmp at the main checkout root (where --git-common-dir returns
#                  relative ".git"), `cd .git` prints the path before `pwd -P`, yielding a two-line
#                  directory path so `scripts/land --withdraw BRANCH` finds no .who files and exits
#                  1 while the land stays queued.
#   2 outside-git  from a directory outside any git repo that happens to contain kaagaz-land-out/,
#                  `cd ""` stays in $PWD, so `--withdraw` reads and acts on $PWD/kaagaz-land-out/
#                  instead of failing as not in a git repository.
set -eu
unset CHECK_LOCKED CHECK_NOLOCK CHECK_LOCK_BAIL LOCK KAAGAZ_CHECK_LOCK KAAGAZ_LAND_LOG KAAGAZ_LAND_RUNS KAAGAZ_LAND_TREE LOCK_TICKET LOCK_ARRIVAL LAND_DETACHED LAND_FOREGROUND LAND_LOCK_POLL LAND_OUT LAND_WITHDRAW_WAIT CDPATH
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

M="$T/main"
export RAN="$T/ran" GATE="$T/gate" KAAGAZ_CHECK_LOCK="$T/check.lock" KAAGAZ_LAND_RUNS="$T/runs.log" KAAGAZ_LAND_LOG="$T/fail.log"
Q="$KAAGAZ_CHECK_LOCK.q"
mkdir -p "$GATE"; : >"$RAN"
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
git -C "$M" worktree add -q -b A "$T/A" editor
(cd "$T/A" && echo A >own.txt && git add own.txt && git commit -q -m A)

until_() { local n=$(($1 * 10)); shift; while [ $n -gt 0 ]; do "$@" && return 0; sleep 0.1; n=$((n - 1)); done; return 1; }
fails=0
bad() { echo "FAIL: $*"; fails=$((fails + 1)); }

# Hold the check lock and queue a land of A.
sleep 300 & holder=$!; echo "$holder" >>"$T/pids"
mkdir "$KAAGAZ_CHECK_LOCK"; echo "$holder" >"$KAAGAZ_CHECK_LOCK/pid"

(cd "$T/A" && WHO=A LAND_LOCK_POLL=0.1 exec scripts/land) >"$T/A.out" 2>&1 &
caller=$!; echo "$caller" >>"$T/pids"
lpid() { cat "$M/.git/kaagaz-land-out/A.$caller.pid" 2>/dev/null | head -1; }
until_ 10 eval 'p=$(lpid) && [ -n "$p" ] && ls "$Q" 2>/dev/null | grep -qE "^[012][0-9]{19}\.$p$"' || { echo "SETUP FAIL: A did not queue"; exit 1; }
lp=$(lpid)

# 1. With CDPATH=.:/tmp in the main checkout root, --withdraw A must still find and stop A.
wrc=0; wout=$(cd "$M" && export CDPATH=".:/tmp" && scripts/land --withdraw A 2>&1) || wrc=$?
if [ "$wrc" -ne 0 ]; then
	bad "1 (CDPATH=.:/tmp): --withdraw A exited $wrc instead of 0: $wout"
fi
if kill -0 "$lp" 2>/dev/null && ! ps -o stat= -p "$lp" 2>/dev/null | grep -q Z; then
	bad "1 (CDPATH=.:/tmp): land pid $lp is still alive after --withdraw A"
	kill -TERM "$lp" 2>/dev/null || :
fi
wait "$caller" 2>/dev/null || :

# 2. Outside any git repository, --withdraw must not read $PWD/kaagaz-land-out/.
nogit="$T/nogit"
mkdir -p "$nogit/kaagaz-land-out"
sleep 300 & bystander=$!; echo "$bystander" >>"$T/pids"
printf '%s\t%s\t%s\t%s\n' "$bystander" "$(LC_ALL=C TZ=UTC ps -o lstart= -p "$bystander")" A "$(ps -o command= -p "$bystander")" >"$nogit/kaagaz-land-out/A.1.aaaaaa.who"
orc=0; oout=$(cd "$nogit" && "$M/scripts/land" --withdraw A 2>&1) || orc=$?
if [ "$orc" -ne 2 ]; then
	bad "2 (outside-git): --withdraw outside git exited $orc (want 2): $oout"
fi
if ! kill -0 "$bystander" 2>/dev/null || [ -e "$nogit/kaagaz-land-out/A.1.aaaaaa.gate" ]; then
	bad "2 (outside-git): --withdraw outside git acted on \$PWD/kaagaz-land-out (bystander killed or gate written)"
fi
kill "$bystander" 2>/dev/null || :; wait "$bystander" 2>/dev/null || :

rm -rf "$KAAGAZ_CHECK_LOCK"; kill "$holder" 2>/dev/null || :; wait "$holder" 2>/dev/null || :

[ "$fails" = 0 ] || exit 1
echo "PASS"
