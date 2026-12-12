#!/usr/bin/env bash
# Reviewer test (BIG, round 3): removing `stopgroups $cpid` from the locked wrapper's INT/TERM/HUP
# traps (scripts/check:150-151) orphans processes and drops the check lock while tests still run.
#
# Cause: Round 3 replaced `kill -TERM -$cpid; wait $cpid; stopgroups $cpid; ...` with
# `kill -TERM -$cpid; wait $cpid; direct stopped; exit ...`. Outside the sharded queue window
# (lines 704-741) — specifically in the serial phase (scripts/check.serial, after `trap - INT TERM
# HUP` at line 741) and in unsharded runs (`CHECK_SHARDS=1` or part runs `scripts/check fast ./pkg`,
# lines 742-745) — the inner `scripts/check` has no signal trap and exits immediately on the single
# SIGTERM. `wait $cpid` returns at once, the outer wrapper drops the check lock and exits, and any
# child in `-$cpid` that catches SIGTERM once (like cmd/kgz/window.go quitOnSignal) survives as an
# orphan under PID 1 after the lock has already been released.
#
# Cases:
#   1. Locked `scripts/check fast` killed with SIGTERM during the serial phase (`scripts/check.serial`)
#      while a termonce test runs: lock is dropped and check exits while the test survives.
#   2. Locked `scripts/check fast` (`CHECK_SHARDS=1`, unsharded) killed with SIGTERM while a
#      termonce test runs: lock is dropped and check exits while the test survives.
#
# Hermetic: stand-in `go`, own TMPDIR and lock; kills only PIDs it recorded in cleanup.
set -eu
unset CHECK_LOCKED CHECK_NOLOCK LOCK KAAGAZ_CHECK_LOCK CHECK_SHARDS CHECK_JOBS CHECK_P CHECK_SHARD_TIMEOUT CHECK_FAILFAST CHECK_FAILFAST_GRACE
ROOT=$(cd "$(dirname "$0")/.." && pwd)
. "$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)/internal/gitenv.sh" || exit 2
export GOROOT="${GOROOT:-$(go env GOROOT)}"
T=$(mktemp -d)
PIDLOG="$T/spawned_pids"
kill_recorded() {
	local p
	[ -f "$PIDLOG" ] || return 0
	for p in $(sort -u "$PIDLOG"); do
		kill -9 "$p" 2>/dev/null || :
	done
}
cleanup() {
	kill_recorded
	chmod -R u+w "$T" 2>/dev/null || :
	rm -rf "$T" 2>/dev/null || :
}
trap cleanup EXIT
bad() { echo "FAIL [$CASE]: $*"; echo "$CASE" >>"$T/failed"; }

export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_SYSTEM=/dev/null GIT_AUTHOR_NAME=t GIT_AUTHOR_EMAIL=t@x GIT_COMMITTER_NAME=t GIT_COMMITTER_EMAIL=t@x
export TMPDIR="$T/tmp"
mkdir -p "$TMPDIR" "$T/bin"

cat >"$T/bin/go" <<'STUB'
#!/usr/bin/env bash
set -u
cmd=${1:-}
shift || true
case "$cmd" in
env)
	[ "${1:-}" = GOROOT ] && echo "$GOROOT"
	exit 0 ;;
list)
	echo "example.com/t/ui"
	echo "example.com/t/b"
	echo "example.com/t/c"
	exit 0 ;;
vet)
	exit 0 ;;
test)
	is_list=0 run_pat="" prev="" pkgs=""
	for a in "$@"; do
		if [ "$prev" = -run ]; then
			run_pat=$a
		else
			case "$a" in
			-list) is_list=1 ;;
			./* | . | example.com/*) pkgs="$pkgs $a" ;;
			esac
		fi
		prev=$a
	done
	if [ $is_list = 1 ]; then
		printf 'TestU1\nTestU2\n'
		exit 0
	fi
	echo "$$" >>"$PIDLOG"
	# Spawn a termonce process when running the target phase (serial TestSerialC, or unsharded ./b).
	if { [ "${TARGET:-}" = serial ] && [[ "$run_pat" == *TestSerialC* ]]; } ||
		{ [ "${TARGET:-}" = unsharded ] && [[ " $pkgs " == *" ./b "* || " $pkgs " == *" example.com/t/b "* || " $pkgs " == *" ./... "* ]]; }; then
		python3 - "$READY" "$CHILDPID" "$PIDLOG" <<'PY'
import os, signal, sys, time
ready, childpidf, pidlog = sys.argv[1], sys.argv[2], sys.argv[3]
signal.signal(signal.SIGTERM, lambda s, f: signal.signal(signal.SIGTERM, signal.SIG_DFL))
with open(childpidf, "w") as f:
    f.write(f"{os.getpid()}\n")
with open(pidlog, "a") as f:
    f.write(f"{os.getpid()}\n")
open(ready, "w").close()
time.sleep(30)
PY
		exit 0
	fi
	for p in $pkgs; do
		case "$p" in
		./ui) p="example.com/t/ui" ;;
		./b) p="example.com/t/b" ;;
		./c) p="example.com/t/c" ;;
		esac
		printf 'ok  \t%s\t0.010s\n' "$p"
	done
	exit 0 ;;
esac
STUB
chmod +x "$T/bin/go"
export PATH="$T/bin:$PATH"

R="$T/repo"
git init -q -b editor "$R"
cd "$R"
mkdir -p scripts/internal notes ui b c
cp "$ROOT/scripts/check" scripts/
cp "$ROOT/scripts/internal/lock.sh" "$ROOT/scripts/internal/gitenv.sh" scripts/internal/
printf 'module example.com/t\n\ngo 1.21\n' >go.mod
printf 'package ui\n' >ui/ui.go
printf 'package b\n' >b/b.go
printf 'package c\n' >c/c.go
printf 'package c\n\nimport "testing"\n\nfunc TestSerialC(t *testing.T) {}\n' >c/c_test.go
printf '# wall-clock tests\nc TestSerialC a budget in real time\n' >scripts/check.serial
git add . && git commit -q -m init

reset_case() {
	rm -f "$T/ready" "$T/childpid" "$T/runs.log" notes/CHECK.md
	rm -rf "$T/lock" "$T/lock.q"
}

run_case() {
	local target=$1 shards=$2
	reset_case
	PIDLOG="$PIDLOG" TARGET="$target" READY="$T/ready" CHILDPID="$T/childpid" \
		KAAGAZ_CHECK_LOCK="$T/lock" KAAGAZ_LAND_RUNS="$T/runs.log" \
		CHECK_SHARD_PKGS=ui CHECK_SHARDS="$shards" CHECK_JOBS=2 \
		scripts/check fast >"$T/out-$CASE" 2>&1 &
	opid=$!
	echo "$opid" >>"$PIDLOG"
	n=0; while [ ! -f "$T/ready" ] && [ $n -lt 100 ]; do sleep 0.1; n=$((n + 1)); done
	[ -s "$T/childpid" ] || { bad "termonce test never started (out: $(cat "$T/out-$CASE"))"; return; }
	childpid=$(cat "$T/childpid")
	kill -TERM "$opid" 2>/dev/null || :
	wait "$opid" 2>/dev/null || :
	sleep 0.3
	if kill -0 "$childpid" 2>/dev/null; then
		lock_state="still held"
		[ -d "$T/lock" ] || lock_state="ALREADY DROPPED"
		bad "termonce child $childpid survived SIGTERM to locked scripts/check fast (lock: $lock_state)"
	fi
	kill_recorded
}

# 1. Serial phase (after sharded queue clears its signal trap at scripts/check:741).
CASE=1-serial-phase-termonce-orphan
( run_case serial 2 ) || bad "case crashed"

# 2. Unsharded fast run (CHECK_SHARDS=1, runs the else branch at scripts/check:742-745).
CASE=2-unsharded-termonce-orphan
( run_case unsharded 1 ) || bad "case crashed"

if [ -s "$T/failed" ]; then
	echo "zz_rev3_failfast_wrapper_orphan_test: FAIL ($(sort -u "$T/failed" | tr '\n' ' '))"
	exit 1
fi
echo "zz_rev3_failfast_wrapper_orphan_test: PASS"
