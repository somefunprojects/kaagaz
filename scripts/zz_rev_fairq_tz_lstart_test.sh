#!/usr/bin/env bash
# Reviewer test (round 1, mach/fair-queue): lock.sh compares `LC_ALL=C ps -o lstart=` without
# fixing TZ=UTC. A class-2 waiter in a different timezone (e.g. local TZ vs TZ=UTC) sees a
# different formatted lstart for a live class-0 (LAND-FIRST) waiter, deletes its live ticket,
# and takes the lock ahead of it.
set -eu
unset CHECK_LOCKED CHECK_NOLOCK LOCK KAAGAZ_CHECK_LOCK KAAGAZ_LAND_LOG KAAGAZ_LAND_RUNS KAAGAZ_LAND_TREE LOCK_TICKET LOCK_ARRIVAL LAND_DETACHED LAND_FOREGROUND
ROOT=$(cd "$(dirname "$0")/.." && pwd)
. "$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)/internal/gitenv.sh" || exit 2
T=$(mktemp -d)
PIDS=""
cleanup() {
	local p
	for p in $PIDS $(find "$T" -path '*/kaagaz-land-out/*.pid' -exec cat {} + 2>/dev/null); do
		kill -KILL "$p" 2>/dev/null || :
	done
	chmod -R u+w "$T" 2>/dev/null || :
	rm -rf "$T" 2>/dev/null || :
}
trap cleanup EXIT
export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_SYSTEM=/dev/null GIT_AUTHOR_NAME=t GIT_AUTHOR_EMAIL=t@x GIT_COMMITTER_NAME=t GIT_COMMITTER_EMAIL=t@x
export TMPDIR="$T/tmp"; mkdir -p "$TMPDIR"
export KAAGAZ_CHECK_LOCK="$T/check.lock"
export RAN="$T/ran"
Q="$KAAGAZ_CHECK_LOCK.q"

M="$T/main"
git init -q -b editor "$M"
(
	cd "$M"
	mkdir -p scripts/internal notes
	cp "$ROOT/scripts/land" scripts/
	cp "$ROOT/scripts/internal/lock.sh" "$ROOT/scripts/internal/gitenv.sh" scripts/internal/
	printf '#!/bin/sh\necho "$WHO" >>"$RAN"\nexit 0\n' >scripts/check
	chmod +x scripts/check
	printf '# NEXT\n' >notes/NEXT.md; printf '# CHECK\n' >notes/CHECK.md
	printf 'X\n' >notes/LAND-FIRST
	echo a >a.txt
	git add . && git commit -q -m base
)
git -C "$M" worktree add -q -b X "$T/X" editor
git -C "$M" worktree add -q -b F "$T/F" editor
(cd "$T/X" && echo x >x.txt && git add x.txt && git commit -q -m X)
(cd "$T/F" && echo f >f.txt && git add f.txt && git commit -q -m F)
: >"$RAN"

# Hold the lock so both waiters queue first.
sleep 300 &
holder=$!
PIDS="$PIDS $holder"
mkdir "$KAAGAZ_CHECK_LOCK"
echo "$holder" >"$KAAGAZ_CHECK_LOCK/pid"

# X (class 0, LAND-FIRST) queues under TZ=UTC with a slow poll (2s).
(cd "$T/X" && TZ=UTC WHO=X LAND_LOCK_POLL=2 exec scripts/land) >"$T/X.out" 2>&1 &
pid_X=$!; PIDS="$PIDS $pid_X"

until_ticket() {
	local br=$1 p
	for _ in $(seq 1 100); do
		p=$(cat "$M/.git/kaagaz-land-out/$br.$(eval echo \$pid_$br).pid" 2>/dev/null || true)
		if [ -n "$p" ] && ls "$Q" 2>/dev/null | grep -qE "^[012][0-9]{19}\.$p\$"; then return 0; fi
		sleep 0.1
	done
	return 1
}
until_ticket X || { echo "SETUP FAIL: X has no ticket"; exit 1; }

# F (class 2) queues under TZ=Asia/Kolkata with a fast poll (0.1s).
(cd "$T/F" && TZ=Asia/Kolkata WHO=F LAND_LOCK_POLL=0.1 exec scripts/land) >"$T/F.out" 2>&1 &
pid_F=$!; PIDS="$PIDS $pid_F"
until_ticket F || { echo "SETUP FAIL: F has no ticket"; exit 1; }

# Give F one poll cycle to inspect X's ticket, then release the lock.
sleep 0.3
rm -rf "$KAAGAZ_CHECK_LOCK"
kill -KILL "$holder" 2>/dev/null || :
wait "$holder" 2>/dev/null || :

wait "$pid_X" || { echo "FAIL: X failed: $(cat "$T/X.out")"; exit 1; }
wait "$pid_F" || { echo "FAIL: F failed: $(cat "$T/F.out")"; exit 1; }

order=$(tr '\n' ',' <"$RAN")
if [ "$order" != "X,F," ]; then
	echo "FAIL: class-2 waiter F (TZ=Asia/Kolkata) jumped ahead of class-0 LAND-FIRST waiter X (TZ=UTC): order=$order"
	exit 1
fi
echo PASS
