#!/usr/bin/env bash
# Reviewer test (BIG, round 1): orphaned test/helper processes on mach/fail-fast.
#
# Cases:
#   1. Fail-fast grace stop (`CHECK_FAILFAST_GRACE=1`): killtree queries `ps` one level at a time
#      and sends SIGTERM to the parent before recursing to its children. A running test that has
#      a child helper reading stdin (like testrig/fakeacp -helper, which spawns sleep and exits on
#      stdin EOF) sees stdin close when the parent dies, so the helper exits before killtree checks
#      its children and its grandchild sleep survives reparented to PID 1 as an orphan.
#   2. Process catching SIGTERM once (like cmd/kgz/window.go:318 quitOnSignal, which resets after
#      the first SIGTERM): killtree sends only one SIGTERM (no SIGKILL fallback) and check waits
#      only on jpids, so the process survives as an orphan after scripts/check exits.
#   3. Killing scripts/check mid-run after a failure:
#      3a. With CHECK_NOLOCK=1, SIGTERM during grace wait runs stopjobs -> killtree, which
#          orphans the same stdin-EOF grandchild.
#      3b. Without CHECK_NOLOCK=1 (normal locked `scripts/check fast`), outer scripts/check blocks
#          synchronously on `CHECK_LOCKED=1 "$0"` without forwarding SIGTERM, so SIGTERM does not
#          stop the check or its test processes during grace wait.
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
	if [ "${1:-}" = GOROOT ]; then echo "$GOROOT"; fi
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
		if [ "$pkg" = "./ui" ]; then
			printf 'TestU1Fail\nTestU2Helper\nTestU3\nTestU4\nTestU5\n'
		fi
		exit 0
	fi
	if [ "$pkg" = "./b" ]; then
		printf 'ok  \texample.com/t/b\t0.010s\n'
		exit 0
	fi
	if [ "$pkg" = "./ui" ]; then
		# Record the CHECK_LOCKED/check shell pid ancestors for safe cleanup if needed.
		if [ -n "${PIDLOG:-}" ]; then
			echo "$$" >>"$PIDLOG"
		fi
		case "$run_pat" in
		*TestU1Fail*)
			# Wait until TestU2Helper has started its helper + grandchild.
			n=0
			while [ ! -s "$READY_FILE" ] && [ $n -lt 100 ]; do sleep 0.1; n=$((n + 1)); done
			printf -- '--- FAIL: TestU1Fail (0.01s)\n    boom\nFAIL\texample.com/t/ui\t0.010s\n'
			exit 1 ;;
		*TestU2Helper*)
			if [ "${MODE:-eof}" = eof ]; then
				# Parent keeps pipe open to helper (like Go test -> fakeacp -helper). When killtree
				# sends SIGTERM to parent before checking helper's children, helper sees EOF and
				# exits immediately before killtree runs `ps`, reparenting grandchild sleep to PID 1.
				python3 - "$READY_FILE" "$HPIDF" "$PIDLOG" <<'PY'
import os, subprocess, sys, time
ready, hpidf, pidlog = sys.argv[1], sys.argv[2], sys.argv[3]
helper = subprocess.Popen(
    [
        "/bin/sh",
        "-c",
        'sleep 30 </dev/null >/dev/null 2>&1 & gc=$!; echo "$$ $gc" >"$1"; printf "%s\\n%s\\n" "$$" "$gc" >>"$2"; : >"$3"; read _; exit 0',
        "sh",
        hpidf,
        pidlog,
        ready,
    ],
    stdin=subprocess.PIPE,
)
with open(pidlog, "a") as f:
    f.write(f"{os.getpid()}\n{helper.pid}\n")
time.sleep(30)
PY
			elif [ "${MODE:-}" = termonce ]; then
				# Ignore the first SIGTERM (like cmd/kgz/window.go quitOnSignal before reset/stuck quit).
				python3 - "$READY_FILE" "$HPIDF" "$PIDLOG" <<'PY'
import os, signal, sys, time
ready, hpidf, pidlog = sys.argv[1], sys.argv[2], sys.argv[3]
def on_term(sig, frame):
    signal.signal(signal.SIGTERM, signal.SIG_DFL)
signal.signal(signal.SIGTERM, on_term)
with open(hpidf, "w") as f:
    f.write(f"{os.getpid()}\n")
with open(pidlog, "a") as f:
    f.write(f"{os.getpid()}\n")
open(ready, "w").close()
time.sleep(30)
PY
			fi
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
printf 'ui TestU1Fail 100\nui TestU2Helper 90\nui TestU3 1\nui TestU4 1\nui TestU5 1\n' >scripts/check.weights
git add . && git commit -q -m init

reset_case() {
	rm -f "$T/ready" "$T/hpids" notes/CHECK.md
}

# 1. Fail-fast grace stop kills TestU2Helper, closing stdin to helper -> grandchild sleep orphaned.
CASE=1-grace-grandchild-orphan
(
	reset_case
	rc=0
	out=$(PIDLOG="$PIDLOG" MODE=eof READY_FILE="$T/ready" HPIDF="$T/hpids" \
		CHECK_NOLOCK=1 CHECK_SHARD_PKGS=ui CHECK_SHARDS=5 CHECK_JOBS=2 CHECK_FAILFAST_GRACE=1 \
		scripts/check fast 2>&1) || rc=$?
	[ -s "$T/hpids" ] || bad "helper pids never written: $out"
	read -r hp gc <"$T/hpids"
	sleep 0.5
	if kill -0 "$gc" 2>/dev/null; then
		bad "grandchild process $gc survived fail-fast grace killtree as an orphan (helper=$hp)"
	fi
	kill_recorded
) || bad "case crashed"

# 2. Process catching SIGTERM once survives killtree forever after check exits.
CASE=2-termonce-orphan
(
	reset_case
	rc=0
	out=$(PIDLOG="$PIDLOG" MODE=termonce READY_FILE="$T/ready" HPIDF="$T/hpids" \
		CHECK_NOLOCK=1 CHECK_SHARD_PKGS=ui CHECK_SHARDS=5 CHECK_JOBS=2 CHECK_FAILFAST_GRACE=1 \
		scripts/check fast 2>&1) || rc=$?
	[ -s "$T/hpids" ] || bad "test pid never written: $out"
	read -r tp <"$T/hpids"
	sleep 0.5
	if kill -0 "$tp" 2>/dev/null; then
		bad "SIGTERM-catching test process $tp survived fail-fast grace killtree after scripts/check exited"
	fi
	kill_recorded
) || bad "case crashed"

# 3a. Killing check (CHECK_NOLOCK=1) mid-run after failure leaves stdin-EOF grandchild orphan.
CASE=3a-killed-midrun-grandchild-orphan
(
	reset_case
	PIDLOG="$PIDLOG" MODE=eof READY_FILE="$T/ready" HPIDF="$T/hpids" \
		CHECK_NOLOCK=1 CHECK_SHARD_PKGS=ui CHECK_SHARDS=5 CHECK_JOBS=2 CHECK_FAILFAST_GRACE=20 \
		scripts/check fast >"$T/out3a" 2>&1 &
	cpid=$!
	echo "$cpid" >>"$PIDLOG"
	n=0; until [ -s "$T/hpids" ]; do sleep 0.1; n=$((n + 1)); [ $n -lt 100 ] || break; done
	# Wait briefly so TestU1Fail triggers fail-fast and check enters grace wait.
	sleep 0.8
	kill -TERM "$cpid" 2>/dev/null || :
	wait "$cpid" 2>/dev/null || :
	read -r hp gc <"$T/hpids"
	sleep 0.5
	if kill -0 "$gc" 2>/dev/null; then
		bad "grandchild process $gc survived SIGTERM to scripts/check mid-grace (helper=$hp)"
	fi
	kill_recorded
) || bad "case crashed"

# 3b. Normal locked `scripts/check fast` killed with SIGTERM mid-grace ignores SIGTERM.
CASE=3b-locked-check-ignores-sigterm
(
	reset_case
	PIDLOG="$PIDLOG" MODE=eof READY_FILE="$T/ready" HPIDF="$T/hpids" \
		KAAGAZ_CHECK_LOCK="$T/lock" CHECK_SHARD_PKGS=ui CHECK_SHARDS=5 CHECK_JOBS=2 CHECK_FAILFAST_GRACE=20 \
		scripts/check fast >"$T/out3b" 2>&1 &
	opid=$!
	echo "$opid" >>"$PIDLOG"
	n=0; until [ -s "$T/hpids" ]; do sleep 0.1; n=$((n + 1)); [ $n -lt 100 ] || break; done
	sleep 0.8
	# Record inner CHECK_LOCKED=1 shell pid (child of opid) for cleanup.
	ip=$(ps -A -o pid= -o ppid= | awk -v p="$opid" '$2 == p { print $1 }')
	[ -n "$ip" ] && echo "$ip" >>"$PIDLOG"
	kill -TERM "$opid" 2>/dev/null || :
	sleep 1.5
	if kill -0 "$opid" 2>/dev/null; then
		bad "locked scripts/check fast (pid $opid) ignored SIGTERM mid-grace and kept running"
	fi
	kill_recorded
) || bad "case crashed"

if [ -s "$T/failed" ]; then
	echo "zz_rev_failfast_orphans_test: FAIL ($(sort -u "$T/failed" | tr '\n' ' '))"
	exit 1
fi
echo "zz_rev_failfast_orphans_test: PASS"
