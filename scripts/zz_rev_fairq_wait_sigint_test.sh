#!/usr/bin/env bash
# Reviewer test (round 1, mach/fair-queue): scripts/check fast and scripts/bprobe take queue
# tickets with only `trap 'lock_unqueue' EXIT` and no INT trap while waiting. On macOS bash 3.2,
# SIGINT sent to a waiting check or bprobe is ignored during `sleep 5`, so the process does not
# stop and its ticket stays in the queue.
set -eu
unset CHECK_LOCKED CHECK_NOLOCK LOCK KAAGAZ_CHECK_LOCK KAAGAZ_BTEST_LOCK KAAGAZ_LAND_LOG KAAGAZ_LAND_RUNS KAAGAZ_LAND_TREE LOCK_TICKET LOCK_ARRIVAL
ROOT=$(cd "$(dirname "$0")/.." && pwd)
. "$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)/internal/gitenv.sh" || exit 2
T=$(mktemp -d)
PIDS=""
cleanup() {
	local p
	for p in $PIDS; do kill -KILL "$p" 2>/dev/null || :; done
	chmod -R u+w "$T" 2>/dev/null || :
	rm -rf "$T" 2>/dev/null || :
}
trap cleanup EXIT
export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_SYSTEM=/dev/null GIT_AUTHOR_NAME=t GIT_AUTHOR_EMAIL=t@x GIT_COMMITTER_NAME=t GIT_COMMITTER_EMAIL=t@x
export TMPDIR="$T/tmp"; mkdir -p "$TMPDIR"
export KAAGAZ_CHECK_LOCK="$T/check.lock"
export KAAGAZ_BTEST_LOCK="$T/btest.lock"
Q="$KAAGAZ_CHECK_LOCK.q"

M="$T/main"
git init -q -b editor "$M"
(
	cd "$M"
	mkdir -p scripts/internal
	cp "$ROOT/scripts/check" "$ROOT/scripts/bprobe" scripts/
	cp "$ROOT/scripts/internal/lock.sh" "$ROOT/scripts/internal/gitenv.sh" scripts/internal/
	git add . && git commit -q -m base
)

# Hold the check lock for the whole test so neither check nor bprobe ever runs Go tests.
sleep 300 &
holder=$!
PIDS="$PIDS $holder"
mkdir "$KAAGAZ_CHECK_LOCK"
echo "$holder" >"$KAAGAZ_CHECK_LOCK/pid"

bad=0
check_sigint() {
	local name=$1; shift
	# Reset SIGINT to DEFAULT (as in a foreground invocation) before execing the script.
	(cd "$M" && exec perl -e '$SIG{INT} = "DEFAULT"; exec @ARGV' "$@") >"$T/$name.out" 2>&1 &
	local p=$!
	PIDS="$PIDS $p"
	local got=0
	for _ in $(seq 1 50); do
		if ls "$Q" 2>/dev/null | grep -qE "^2[0-9]{19}\.$p\$"; then got=1; break; fi
		sleep 0.1
	done
	if [ "$got" = 0 ]; then
		echo "SETUP FAIL: $name (pid $p) did not queue a ticket"
		bad=1
		return
	fi
	kill -INT "$p"
	# Wait past one full 5s sleep cycle.
	local dead=0
	for _ in $(seq 1 65); do
		if ! kill -0 "$p" 2>/dev/null; then dead=1; break; fi
		sleep 0.1
	done
	if [ "$dead" = 0 ]; then
		echo "FAIL: waiting $name (pid $p) ignored SIGINT and kept its ticket ($(ls "$Q" | grep "\.$p\$" || echo none))"
		kill -KILL "$p" 2>/dev/null || :
		wait "$p" 2>/dev/null || :
		bad=1
		return
	fi
	wait "$p" 2>/dev/null || :
	if ls "$Q" 2>/dev/null | grep -qE "\.$p\$"; then
		echo "FAIL: stopped $name (pid $p) left its ticket behind"
		bad=1
	fi
}

check_sigint check scripts/check fast
check_sigint bprobe scripts/bprobe ./p TestNone

[ "$bad" -eq 0 ] || exit 1
echo PASS
