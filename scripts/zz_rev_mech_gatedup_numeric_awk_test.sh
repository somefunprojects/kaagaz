#!/usr/bin/env bash
# Reviewer test (rev-gatedup, SMALL): scripts/land line 218 checks for a live land of the same
# branch with `awk -F'\t' -v b="$branch" '$2 == b {print $1; exit}'`. In POSIX/BSD awk, `==`
# compares numeric-looking strings numerically ("01" == "1", "1.0" == "1"). While a land of valid
# git branch `01` is queued, landing distinct branches `1` and `1.0` is falsely refused (exit 2)
# with a suggestion to run `scripts/land --withdraw 1`, which exits 1 (`no land of 1 is running`)
# because withdraw compares branch names as strings.
set -eu
unset CHECK_LOCKED CHECK_NOLOCK CHECK_LOCK_BAIL LOCK KAAGAZ_CHECK_LOCK KAAGAZ_LAND_LOG KAAGAZ_LAND_RUNS KAAGAZ_LAND_TREE LOCK_TICKET LOCK_ARRIVAL LAND_DETACHED LAND_FOREGROUND LAND_LOCK_POLL LAND_OUT LAND_WITHDRAW_WAIT CDPATH
ROOT=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
. "$ROOT/scripts/internal/gitenv.sh" || exit 2
T=$(mktemp -d)
M="$T/main"
cleanup() { # kill only PIDs this test started
	local p
	for p in $(cat "$T/pids" "$M/.git/kaagaz-land-out/"*.pid 2>/dev/null); do kill -KILL "$p" 2>/dev/null || :; done
	chmod -R u+w "$T" 2>/dev/null || :
	rm -rf "$T" 2>/dev/null || :
}
trap cleanup EXIT
export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_SYSTEM=/dev/null GIT_AUTHOR_NAME=t GIT_AUTHOR_EMAIL=t@x GIT_COMMITTER_NAME=t GIT_COMMITTER_EMAIL=t@x
export TMPDIR="$T/tmp" GOWORK=off; mkdir -p "$TMPDIR"

export KAAGAZ_CHECK_LOCK="$T/check.lock" KAAGAZ_LAND_RUNS="$T/runs.log" KAAGAZ_LAND_LOG="$T/fail.log"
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
for b in 01 1 1.0; do
	k=${b//./D}
	git -C "$M" worktree add -q -b "$b" "$T/wt-$k" editor
	(cd "$T/wt-$k" && echo "$b" >"f-$k.txt" && git add . && git commit -q -m "branch $b")
done

# Hold the check lock and queue a live land of branch "01".
sleep 300 & holder=$!; echo "$holder" >>"$T/pids"
mkdir "$KAAGAZ_CHECK_LOCK"; echo "$holder" >"$KAAGAZ_CHECK_LOCK/pid"

(cd "$T/wt-01" && LAND_LOCK_POLL=0.1 exec scripts/land) >"$T/01.out" 2>&1 &
c01=$!; echo "$c01" >>"$T/pids"
until_() { local n=$(($1 * 10)); shift; while [ $n -gt 0 ]; do "$@" && return 0; sleep 0.1; n=$((n - 1)); done; return 1; }
until_ 10 eval 'grep -q "	01	" "$M/.git/kaagaz-land-out/"*.who 2>/dev/null' || { echo "SETUP FAIL: branch 01 did not write .who"; exit 1; }

# Distinct branches "1" and "1.0" must queue rather than be refused as duplicates of "01".
fails=0
bad() { echo "FAIL: $*"; fails=$((fails + 1)); }
for b in 1 1.0; do
	k=${b//./D}
	(cd "$T/wt-$k" && LAND_FOREGROUND=1 LAND_LOCK_POLL=0.1 exec scripts/land) >"$T/$k.out" 2>&1 &
	p=$!; echo "$p" >>"$T/pids"
	queued=0
	for _ in $(seq 1 30); do
		if grep -q "	$b	" "$M/.git/kaagaz-land-out/"*.who 2>/dev/null; then
			queued=1; break
		fi
		if ! kill -0 "$p" 2>/dev/null || ps -o stat= -p "$p" 2>/dev/null | grep -q Z; then
			break
		fi
		sleep 0.1
	done
	if [ "$queued" = 1 ]; then
		kill -TERM "$p" 2>/dev/null || :; wait "$p" 2>/dev/null || :
	else
		rc=0; wait "$p" 2>/dev/null || rc=$?
		bad "distinct branch $b was refused while 01 was live (exit $rc): $(cat "$T/$k.out")"
	fi
done

[ "$fails" -eq 0 ] || exit 1
echo "zz_rev_mech_gatedup_numeric_awk: ok"
