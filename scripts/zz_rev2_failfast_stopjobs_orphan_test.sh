#!/usr/bin/env bash
# Reviewer test (BIG, round 2): stopjobs() orphans surviving processes in a job's process group
# when scripts/check receives a signal during the 5 s TERM->KILL wait.
#
# Cause: stopjobs() (scripts/check:639) calls `stopgroups $(jobs -p)`. When a job's leader subshell
# dies on the first SIGTERM while a child/grandchild in that job's process group catches SIGTERM
# once (like cmd/kgz/window.go quitOnSignal) or ignores SIGTERM, bash reaps the job subshell on
# SIGCHLD and drops it from `jobs -p`. If SIGTERM/SIGINT/SIGHUP then arrives during stopgroups's
# 5 s TERM->KILL wait, the trap calls stopjobs() with an empty `$(jobs -p)`, exits without ever
# sending SIGKILL to the job's process group, and leaves the child orphaned under PID 1.
#
# Cases:
#   1. Locked `scripts/check fast` enters fail-fast grace stop (`CHECK_FAILFAST_GRACE=1`); the
#      running shard's subshell dies on stopgroups's SIGTERM while its termonce test process stays
#      alive during the 5 s wait. Sending SIGTERM to locked scripts/check interrupts stopgroups;
#      inner check runs stopjobs() with empty `jobs -p` and exits 143, outer wrapper only runs
#      `stopgroups $cpid`, and the termonce process survives orphaned under PID 1.
#   2. Unlocked `scripts/check fast` (`CHECK_NOLOCK=1`, no fail-fast failure yet) receives SIGTERM
#      (entering stopjobs; shard subshell dies while termonce survives the 5 s wait), then SIGINT
#      arrives 0.5 s later: the INT trap runs stopjobs() with empty `jobs -p`, exits 130, and
#      orphans the termonce process under PID 1.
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
	exit 0 ;;
vet)
	exit 0 ;;
test)
	is_list=0 run_pat="" pkg=""
	for a in "$@"; do
		case "$a" in
		-list) is_list=1 ;;
		^*) run_pat=$a ;;
		./* | .) pkg=$a ;;
		esac
	done
	if [ $is_list = 1 ]; then
		[ "$pkg" = "./ui" ] && printf 'TestU1Fail\nTestU2TermOnce\nTestU3\n'
		exit 0
	fi
	[ "$pkg" = "./b" ] && { printf 'ok  \texample.com/t/b\t0.010s\n'; exit 0; }
	if [ "$pkg" = "./ui" ]; then
		echo "$$" >>"$PIDLOG"
		case "$run_pat" in
		*TestU1Fail*)
			if [ "${DO_FAIL:-1}" = 1 ]; then
				n=0; while [ ! -f "$READY" ] && [ $n -lt 100 ]; do sleep 0.1; n=$((n + 1)); done
				printf -- '--- FAIL: TestU1Fail (0.01s)\n    boom\nFAIL\texample.com/t/ui\t0.010s\n'
				exit 1
			fi
			printf 'ok  \texample.com/t/ui\t0.010s\n'
			exit 0 ;;
		*TestU2TermOnce*)
			# Parent dies immediately on SIGTERM (like `go test` and the job subshell), while
			# its child test binary in the same process group catches the first SIGTERM once
			# (like cmd/kgz/window.go quitOnSignal).
			python3 - "$READY" "$PARPID" "$CHILDPID" "$PIDLOG" <<'PY'
import os, subprocess, sys, time
ready, parpidf, childpidf, pidlog = sys.argv[1], sys.argv[2], sys.argv[3], sys.argv[4]
child = subprocess.Popen([
    "python3", "-c",
    "import os, signal, sys, time; "
    "signal.signal(signal.SIGTERM, lambda s, f: signal.signal(signal.SIGTERM, signal.SIG_DFL)); "
    "open(sys.argv[1], 'w').write(f'{os.getpid()}\\n'); "
    "open(sys.argv[2], 'a').write(f'{os.getpid()}\\n'); "
    "open(sys.argv[3], 'w').close(); "
    "time.sleep(30)",
    childpidf, pidlog, ready,
])
with open(parpidf, "w") as f:
    f.write(f"{os.getpid()}\n")
with open(pidlog, "a") as f:
    f.write(f"{os.getpid()}\n{child.pid}\n")
time.sleep(30)
PY
			exit 0 ;;
		*)
			printf 'ok  \texample.com/t/ui\t0.010s\n'
			exit 0 ;;
		esac
	fi
	exit 0 ;;
esac
STUB
chmod +x "$T/bin/go"
export PATH="$T/bin:$PATH"

R="$T/repo"
git init -q -b editor "$R"
cd "$R"
mkdir -p scripts/internal notes ui b
cp "$ROOT/scripts/check" scripts/
cp "$ROOT/scripts/internal/lock.sh" "$ROOT/scripts/internal/gitenv.sh" scripts/internal/
printf 'module example.com/t\n\ngo 1.21\n' >go.mod
printf 'package ui\n' >ui/ui.go
printf 'package b\n' >b/b.go
printf 'ui TestU1Fail 100\nui TestU2TermOnce 90\nui TestU3 1\n' >scripts/check.weights
git add . && git commit -q -m init

reset_case() {
	rm -f "$T/ready" "$T/parpid" "$T/childpid" "$T/runs.log" notes/CHECK.md
	rm -rf "$T/lock" "$T/lock.q"
}

# 1. Locked `scripts/check fast` killed with SIGTERM during fail-fast stopgroups's 5 s wait.
CASE=1-sigterm-during-grace-stop
(
	reset_case
	PIDLOG="$PIDLOG" DO_FAIL=1 READY="$T/ready" PARPID="$T/parpid" CHILDPID="$T/childpid" \
		KAAGAZ_CHECK_LOCK="$T/lock" KAAGAZ_LAND_RUNS="$T/runs.log" \
		CHECK_SHARD_PKGS=ui CHECK_SHARDS=3 CHECK_JOBS=2 CHECK_FAILFAST_GRACE=1 \
		scripts/check fast >"$T/out1" 2>&1 &
	opid=$!
	echo "$opid" >>"$PIDLOG"
	n=0; while [ ! -f "$T/ready" ] && [ $n -lt 100 ]; do sleep 0.1; n=$((n + 1)); done
	[ -s "$T/parpid" ] && [ -s "$T/childpid" ] || bad "test processes never started"
	parpid=$(cat "$T/parpid")
	childpid=$(cat "$T/childpid")
	# Wait until fail-fast grace stop sends SIGTERM and kills parpid (entering the 5 s wait).
	n=0; while kill -0 "$parpid" 2>/dev/null && [ $n -lt 100 ]; do sleep 0.1; n=$((n + 1)); done
	sleep 0.3
	kill -TERM "$opid" 2>/dev/null || :
	wait "$opid" 2>/dev/null || :
	sleep 0.5
	if kill -0 "$childpid" 2>/dev/null; then
		bad "termonce child $childpid survived SIGTERM during fail-fast grace stop as an orphan under PID 1"
	fi
	kill_recorded
) || bad "case crashed"

# 2. Normal unlocked run (no fail-fast failure): SIGTERM enters stopjobs, then SIGINT arrives
#    during the 5 s wait after the job leader died and left `jobs -p`.
CASE=2-sigterm-then-sigint-in-stopjobs
(
	reset_case
	PIDLOG="$PIDLOG" DO_FAIL=0 READY="$T/ready" PARPID="$T/parpid" CHILDPID="$T/childpid" \
		CHECK_NOLOCK=1 CHECK_SHARD_PKGS=ui CHECK_SHARDS=3 CHECK_JOBS=2 \
		perl -e '$SIG{INT}="DEFAULT"; $SIG{TERM}="DEFAULT"; exec @ARGV' scripts/check fast >"$T/out2" 2>&1 &
	cpid=$!
	echo "$cpid" >>"$PIDLOG"
	n=0; while [ ! -f "$T/ready" ] && [ $n -lt 100 ]; do sleep 0.1; n=$((n + 1)); done
	[ -s "$T/parpid" ] && [ -s "$T/childpid" ] || bad "test processes never started"
	parpid=$(cat "$T/parpid")
	childpid=$(cat "$T/childpid")
	kill -TERM "$cpid" 2>/dev/null || :
	n=0; while kill -0 "$parpid" 2>/dev/null && [ $n -lt 100 ]; do sleep 0.1; n=$((n + 1)); done
	sleep 0.3
	kill -INT "$cpid" 2>/dev/null || :
	wait "$cpid" 2>/dev/null || :
	sleep 0.5
	if kill -0 "$childpid" 2>/dev/null; then
		bad "termonce child $childpid survived SIGTERM+SIGINT during stopjobs as an orphan under PID 1"
	fi
	kill_recorded
) || bad "case crashed"

if [ -s "$T/failed" ]; then
	echo "zz_rev2_failfast_stopjobs_orphan_test: FAIL ($(sort -u "$T/failed" | tr '\n' ' '))"
	exit 1
fi
echo "zz_rev2_failfast_stopjobs_orphan_test: PASS"
