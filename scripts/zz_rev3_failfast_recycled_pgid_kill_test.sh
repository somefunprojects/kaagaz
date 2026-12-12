#!/usr/bin/env bash
# Reviewer test (BIG, round 3): stopgroups() and stopjobs() send SIGKILL/SIGTERM to already-reaped
# process groups, where the PGID is free in the kernel and can be recycled to an unrelated group.
#
# Causes:
#   1. stopgroups() (scripts/check:96-106) unconditionally runs `for p; do kill -KILL -"$p"; done`
#      for every PGID it was given — even for a group whose leader and children already exited on
#      SIGTERM and were reaped by bash 3.2 up to 5 s earlier while another group kept the wait
#      loop running (or even at n=0 when `ps` already proved the group had no live members).
#   2. Round 3's stopjobs() (scripts/check:639) passes every recorded `${jpids[$id]}` lacking
#      `$sd/done-$id` to stopgroups(). A job that died earlier without writing `done-$id` (e.g.
#      killed externally, or already stopped and reaped at grace) is reaped by bash 3.2 immediately,
#      yet remains in `jpids` without `done-$id`; a later signal causes stopjobs() to send both
#      SIGTERM and SIGKILL to its already-reaped PGID.
#
# Method: intercepts `kill` via BASH_ENV (forwarding to `builtin kill`) and records whether any
# non-zombie process still belonged to the target PGID at the moment a lethal signal (-TERM/-KILL)
# was issued. No PID wraparound or CPU burn.
#
# Hermetic: stand-in `go`, own TMPDIR; kills only PIDs it recorded in cleanup.
set -eu
unset CHECK_LOCKED CHECK_NOLOCK LOCK KAAGAZ_CHECK_LOCK CHECK_SHARDS CHECK_JOBS CHECK_P CHECK_SHARD_TIMEOUT CHECK_FAILFAST CHECK_FAILFAST_GRACE BASH_ENV
ROOT=$(cd "$(dirname "$0")/.." && pwd)
. "$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)/internal/gitenv.sh" || exit 2
export GOROOT="${GOROOT:-$(go env GOROOT)}"
T=$(mktemp -d)
PIDLOG="$T/spawned_pids"
kill_recorded() {
	local p
	[ -f "$PIDLOG" ] || return 0
	for p in $(sort -u "$PIDLOG"); do
		builtin kill -9 "$p" 2>/dev/null || :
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

# BASH_ENV hook that logs lethal signals sent to negative PGIDs (-<pgid>) along with whether that
# PGID still has any non-zombie process in `ps`, then forwards unchanged to `builtin kill`.
cat >"$T/kill_hook.sh" <<'HOOK'
kill() {
	if [ -n "${KILL_LOG:-}" ]; then
		local sig="" prev="" a pg alive
		for a in "$@"; do
			if [ "$prev" = -s ]; then
				case "$a" in TERM | 15 | KILL | 9) sig="-$a" ;; esac
			else
				case "$a" in
				-TERM | -15 | -KILL | -9) sig=$a ;;
				-[0-9]*)
					if [ -n "$sig" ]; then
						pg=${a#-}
						if ps -A -o pgid= -o stat= | awk -v g="$pg" '$1 == g && $2 !~ /^Z/ { f = 1 } END { exit !f }'; then
							alive=alive
						else
							alive=reaped
						fi
						printf '%s\t%s\t%s\n' "$sig" "$pg" "$alive" >>"$KILL_LOG"
					fi ;;
				esac
			fi
			prev=$a
		done
	fi
	builtin kill "$@"
}
HOOK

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
	exit 0 ;;
vet)
	exit 0 ;;
test)
	is_list=0 run_pat="" prev=""
	for a in "$@"; do
		[ "$prev" = -run ] && run_pat=$a
		[ "$a" = -list ] && is_list=1
		prev=$a
	done
	if [ $is_list = 1 ]; then
		printf 'TestU0Fail\nTestU1FastDie\nTestU2SlowTerm\n'
		exit 0
	fi
	echo "$$" >>"$PIDLOG"
	pg=$(ps -o pgid= -p $$ | tr -d ' ')
	case "$run_pat" in
	*TestU0Fail*)
		if [ "${MODE:-}" = grace ]; then
			n=0; while { [ ! -f "$T/r1" ] || [ ! -f "$T/r2" ]; } && [ $n -lt 100 ]; do sleep 0.1; n=$((n + 1)); done
			printf -- '--- FAIL: TestU0Fail (0.01s)\n    boom\nFAIL\texample.com/t/ui\t0.010s\n'
			exit 1
		fi
		echo "$pg" >"$T/pg0"
		: >"$T/r0"
		sleep 30
		exit 0 ;;
	*TestU1FastDie*)
		echo "$pg" >"$T/pg1"
		: >"$T/r1"
		exec sleep 30 ;;
	*TestU2SlowTerm*)
		echo "$pg" >"$T/pg2"
		# Catch SIGTERM and hold for 2 s so stopgroups waits while FastDie is already reaped.
		python3 - "$T/r2" "$PIDLOG" <<'PY'
import os, signal, sys, time
ready, pidlog = sys.argv[1], sys.argv[2]
signal.signal(signal.SIGTERM, signal.SIG_IGN)
with open(pidlog, "a") as f:
    f.write(f"{os.getpid()}\n")
open(ready, "w").close()
time.sleep(30)
PY
		exit 0 ;;
	*)
		printf 'ok  \texample.com/t/ui\t0.010s\n'
		exit 0 ;;
	esac ;;
esac
STUB
chmod +x "$T/bin/go"
export PATH="$T/bin:$PATH"

R="$T/repo"
git init -q -b editor "$R"
cd "$R"
mkdir -p scripts/internal notes ui
cp "$ROOT/scripts/check" scripts/
cp "$ROOT/scripts/internal/lock.sh" "$ROOT/scripts/internal/gitenv.sh" scripts/internal/
printf 'module example.com/t\n\ngo 1.21\n' >go.mod
printf 'package ui\n' >ui/ui.go
printf 'ui TestU0Fail 100\nui TestU1FastDie 90\nui TestU2SlowTerm 80\n' >scripts/check.weights
git add . && git commit -q -m init

# 1. stopgroups sends SIGKILL to TestU1FastDie's PGID 5 s after TestU1FastDie already died on
#    SIGTERM and was reaped by bash 3.2 (while TestU2SlowTerm ignored SIGTERM for the 5 s wait).
CASE=1-stopgroups-kills-reaped-pgid
(
	rm -f "$T/r0" "$T/r1" "$T/r2" "$T/pg0" "$T/pg1" "$T/pg2" "$T/kill1.log" notes/CHECK.md
	rc=0
	out=$(T="$T" PIDLOG="$PIDLOG" MODE=grace BASH_ENV="$T/kill_hook.sh" KILL_LOG="$T/kill1.log" \
		CHECK_NOLOCK=1 CHECK_SHARD_PKGS=ui CHECK_SHARDS=3 CHECK_JOBS=5 CHECK_FAILFAST_GRACE=1 \
		scripts/check fast 2>&1) || rc=$?
	[ $rc = 1 ] || bad "exit $rc, want 1"
	[ -s "$T/pg1" ] || bad "TestU1FastDie never ran: $out"
	pg1=$(cat "$T/pg1")
	if grep -qE "^(-KILL|-9)	${pg1}	reaped$" "$T/kill1.log"; then
		bad "stopgroups sent SIGKILL to already-reaped PGID $pg1 after 5 s wait (log: $(tr '\n' '; ' <"$T/kill1.log"))"
	fi
	kill_recorded
) || bad "case crashed"

# 2. stopjobs sends SIGTERM and SIGKILL to a job PGID that died externally (no done-$id) and was
#    already completely reaped before SIGTERM arrived at scripts/check.
CASE=2-stopjobs-signals-reaped-job-pgid
(
	rm -f "$T/r0" "$T/r1" "$T/r2" "$T/pg0" "$T/pg1" "$T/pg2" "$T/kill2.log" notes/CHECK.md
	T="$T" PIDLOG="$PIDLOG" MODE=extkill BASH_ENV="$T/kill_hook.sh" KILL_LOG="$T/kill2.log" \
		CHECK_NOLOCK=1 CHECK_SHARD_PKGS=ui CHECK_SHARDS=3 CHECK_JOBS=5 \
		scripts/check fast >"$T/out2" 2>&1 &
	cpid=$!
	echo "$cpid" >>"$PIDLOG"
	n=0; while { [ ! -f "$T/r0" ] || [ ! -f "$T/r1" ]; } && [ $n -lt 100 ]; do sleep 0.1; n=$((n + 1)); done
	[ -s "$T/pg0" ] || { bad "TestU0 never ran"; exit 0; }
	pg0=$(cat "$T/pg0")
	# Kill TestU0's entire group externally (simulating OOM/external kill; no done-$id written).
	builtin kill -9 -"$pg0" 2>/dev/null || :
	# Wait until bash 3.2 has reaped pg0 completely (zero processes with pgid=pg0).
	n=0
	while ps -A -o pgid= | awk -v g="$pg0" '$1 == g { f = 1 } END { exit !f }' && [ $n -lt 50 ]; do
		sleep 0.1
		n=$((n + 1))
	done
	sleep 0.3
	builtin kill -TERM "$cpid" 2>/dev/null || :
	wait "$cpid" 2>/dev/null || :
	if grep -qE "^(-TERM|-15|-KILL|-9)	${pg0}	reaped$" "$T/kill2.log"; then
		bad "stopjobs signaled already-reaped PGID $pg0: $(grep "	${pg0}	" "$T/kill2.log" | tr '\n' '; ')"
	fi
	kill_recorded
) || bad "case crashed"

if [ -s "$T/failed" ]; then
	echo "zz_rev3_failfast_recycled_pgid_kill_test: FAIL ($(sort -u "$T/failed" | tr '\n' ' '))"
	exit 1
fi
echo "zz_rev3_failfast_recycled_pgid_kill_test: PASS"
