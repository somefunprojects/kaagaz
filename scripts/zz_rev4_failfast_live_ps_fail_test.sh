#!/usr/bin/env bash
# Reviewer test (BIG, round 4): live() (scripts/check:96) ignores ps's exit status, so when ps
# fails stopgroups() sends neither SIGTERM nor SIGKILL.
#
# Cause: Round 4 replaced the unconditional `for p; do kill -TERM/-KILL -"$p"; done` loops in
# stopgroups() with `for p in $(live "$@"); do ...`, where
#   live() { ps -A -o pgid= -o stat= | awk ...; }
# discards ps's exit code. If ps fails (exits non-zero with empty stdout, e.g. under RLIMIT_NPROC
# / fork pressure or transient sysctl/proc error), live() prints nothing and returns 0:
#   1. In the locked outer wrapper's INT/TERM/HUP trap (scripts/check:151-152), after `wait $cpid`
#      reaps the inner check (serial or unsharded phase), stopgroups $cpid skips both SIGTERM and
#      SIGKILL, `wait $cpid` returns immediately, and lock_drop releases the check lock and exits
#      143 while stray termonce/SIG_IGN children in -$cpid are still running.
#   2. In the fail-fast grace stop (scripts/check:728), line 724's builtin `kill -0 -pgid` sees
#      the running job and calls stopgroups(), which skips both SIGTERM and SIGKILL and then
#      blocks in `wait "$p"` until the un-signaled job finishes on its own (defeating fail-fast).
#
# Hermetic: stand-in `go` and gated stand-in `ps`, own TMPDIR and lock; kills only recorded PIDs.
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

cat >"$T/bin/ps" <<'PSSTUB'
#!/usr/bin/env bash
if [ -n "${FAIL_PS:-}" ] && [ -f "$FAIL_PS" ]; then
	exit 1
fi
exec /bin/ps "$@"
PSSTUB
chmod +x "$T/bin/ps"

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
		printf 'TestU0Fail\nTestU1Hang\n'
		exit 0
	fi
	echo "$$" >>"$PIDLOG"
	if [ "${MODE:-}" = wrapper ] && [[ "$run_pat" == *TestSerialC* ]]; then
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
	if [ "${MODE:-}" = grace ]; then
		case "$run_pat" in
		*TestU0Fail*)
			n=0; while [ ! -f "$READY" ] && [ $n -lt 100 ]; do sleep 0.1; n=$((n + 1)); done
			: >"$FAIL_PS"
			printf -- '--- FAIL: TestU0Fail (0.01s)\n    boom\nFAIL\texample.com/t/ui\t0.010s\n'
			exit 1 ;;
		*TestU1Hang*)
			: >"$READY"
			sleep 4
			: >"$SURVIVED"
			printf 'ok  \texample.com/t/ui\t4.000s\n'
			exit 0 ;;
		esac
	fi
	for p in $pkgs; do
		case "$p" in
		./ui) p="example.com/t/ui" ;;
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
mkdir -p scripts/internal notes ui c
cp "$ROOT/scripts/check" scripts/
cp "$ROOT/scripts/internal/lock.sh" "$ROOT/scripts/internal/gitenv.sh" scripts/internal/
printf 'module example.com/t\n\ngo 1.21\n' >go.mod
printf 'package ui\n' >ui/ui.go
printf 'package c\n' >c/c.go
printf 'package c\n\nimport "testing"\n\nfunc TestSerialC(t *testing.T) {}\n' >c/c_test.go
printf '# wall-clock tests\nc TestSerialC a budget in real time\n' >scripts/check.serial
printf 'ui TestU0Fail 100\nui TestU1Hang 90\n' >scripts/check.weights
git add . && git commit -q -m init

# 1. Locked outer wrapper SIGTERM during serial phase when ps fails: lock is dropped and check
#    exits while the termonce child in -$cpid is still running.
CASE=1-wrapper-ps-fail-drops-lock-with-stray
(
	rm -f "$T/ready" "$T/childpid" "$T/fail_ps" "$T/runs.log" notes/CHECK.md
	rm -rf "$T/lock" "$T/lock.q"
	PIDLOG="$PIDLOG" MODE=wrapper READY="$T/ready" CHILDPID="$T/childpid" FAIL_PS="$T/fail_ps" \
		KAAGAZ_CHECK_LOCK="$T/lock" KAAGAZ_LAND_RUNS="$T/runs.log" \
		CHECK_SHARD_PKGS=ui CHECK_SHARDS=2 CHECK_JOBS=2 \
		scripts/check fast >"$T/out1" 2>&1 &
	opid=$!
	echo "$opid" >>"$PIDLOG"
	n=0; while [ ! -f "$T/ready" ] && [ $n -lt 100 ]; do sleep 0.1; n=$((n + 1)); done
	[ -s "$T/childpid" ] || { bad "termonce child never started: $(cat "$T/out1")"; exit 0; }
	childpid=$(cat "$T/childpid")
	: >"$T/fail_ps"
	kill -TERM "$opid" 2>/dev/null || :
	wait "$opid" 2>/dev/null || :
	sleep 0.2
	if kill -0 "$childpid" 2>/dev/null; then
		lock_state="still held"
		[ -d "$T/lock" ] || lock_state="ALREADY DROPPED"
		bad "ps failure made stopgroups skip killing child $childpid (lock: $lock_state)"
	fi
	kill_recorded
) || bad "case crashed"

# 2. Fail-fast grace stop when ps fails: stopgroups sends no SIGTERM/SIGKILL to TestU1Hang and
#    blocks in wait until TestU1Hang finishes its full sleep un-signaled.
CASE=2-grace-ps-fail-skips-stop
(
	rm -f "$T/ready" "$T/fail_ps" "$T/survived" notes/CHECK.md
	rc=0
	out=$(PIDLOG="$PIDLOG" MODE=grace READY="$T/ready" FAIL_PS="$T/fail_ps" SURVIVED="$T/survived" \
		CHECK_NOLOCK=1 CHECK_SHARD_PKGS=ui CHECK_SHARDS=2 CHECK_JOBS=4 CHECK_FAILFAST_GRACE=1 \
		scripts/check fast 2>&1) || rc=$?
	[ $rc = 1 ] || bad "exit $rc, want 1 ($out)"
	if [ -f "$T/survived" ]; then
		bad "ps failure made stopgroups skip signaling TestU1Hang; it ran to completion instead of stopping at grace"
	fi
	kill_recorded
) || bad "case crashed"

if [ -s "$T/failed" ]; then
	echo "zz_rev4_failfast_live_ps_fail_test: FAIL ($(sort -u "$T/failed" | tr '\n' ' '))"
	exit 1
fi
echo "zz_rev4_failfast_live_ps_fail_test: PASS"
