#!/usr/bin/env bash
# Reviewer test (BIG, round 1): CHECK_TEST_WAITPID leaks from the environment into `scripts/land`
# and skips waiting on real jobs when failfast=0 (`CHECK_FAILFAST=0` or sharded part runs).
#
# Cases:
#   1. land-leak: `CHECK_TEST_WAITPID=1` exported in caller's env leaks through `scripts/land`
#      (scripts/land:475) into `scripts/check fast`, causing a real SIGKILLed shard to be reported
#      as "its exit status is unknown (wait said 127: bash had forgotten it)" instead of
#      "killed by signal KILL".
#   2. nofailfast-part: in `scripts/check fast` with `CHECK_FAILFAST=0` or a sharded part run
#      (`scripts/check fast ./ui`, where failfast=0), the fail-fast poll loop (scripts/check:755)
#      does not run, so `wait "${CHECK_TEST_WAITPID:-${jpids[$id]}}"` (scripts/check:778) returns
#      127 immediately while every shard is still running — turning a passing run into a false red
#      and leaving orphaned `go test` processes behind after `$sd` is removed.
#
# Hermetic: own TMPDIR, private KAAGAZ_CHECK_LOCK/LAND logs/tree; kills only PIDs it recorded.
set -eu
unset CHECK_LOCKED CHECK_NOLOCK CHECK_LOCK_BAIL LOCK KAAGAZ_CHECK_LOCK KAAGAZ_LAND_LOG KAAGAZ_LAND_RUNS KAAGAZ_LAND_TREE \
	LAND_DETACHED LAND_FOREGROUND LAND_LOCK_POLL CHECK_SHARDS CHECK_JOBS CHECK_P CHECK_SHARD_TIMEOUT \
	CHECK_FAILFAST CHECK_FAILFAST_GRACE CHECK_TEST_WAITPID
ROOT=$(cd "$(dirname "$0")/.." && pwd)
. "$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)/internal/gitenv.sh" || exit 2
export GOFLAGS="${GOFLAGS:+$GOFLAGS }-trimpath"
[ -n "${GOROOT:-}" ] || export GOROOT="$(go env GOROOT)"
T=$(mktemp -d)
PIDLOG="$T/pids"
cleanup() {
	local p
	if [ -f "$PIDLOG" ]; then
		for p in $(sort -u "$PIDLOG"); do kill -9 "$p" 2>/dev/null || :; done
	fi
	chmod -R u+w "$T" 2>/dev/null || :
	rm -rf "$T" 2>/dev/null || :
}
trap cleanup EXIT
bad() { echo "FAIL [$CASE]: $*"; echo "$CASE" >>"$T/failed"; }

export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_SYSTEM=/dev/null GIT_AUTHOR_NAME=t GIT_AUTHOR_EMAIL=t@x GIT_COMMITTER_NAME=t GIT_COMMITTER_EMAIL=t@x
export TMPDIR="$T/tmp"
mkdir -p "$TMPDIR"

M="$T/main"
W="$T/wt"
git init -q -b editor "$M"
cd "$M"
mkdir -p scripts/internal notes ui b
cp "$ROOT/scripts/check" "$ROOT/scripts/land" scripts/
cp "$ROOT/scripts/internal/lock.sh" "$ROOT/scripts/internal/gitenv.sh" scripts/internal/
printf 'module example.com/t\n\ngo 1.21\n' >go.mod
cat >ui/ui_test.go <<'GO'
package ui

import (
	"fmt"
	"os"
	"syscall"
	"testing"
	"time"
)

func recordPID() {
	if p := os.Getenv("PIDLOG"); p != "" {
		f, err := os.OpenFile(p, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
		if err == nil {
			fmt.Fprintf(f, "%d\n", os.Getpid())
			f.Close()
		}
	}
}

func run(t *testing.T) {
	recordPID()
	if os.Getenv("SLOW") == "1" {
		time.Sleep(1500 * time.Millisecond)
	}
	if t.Name() == os.Getenv("KILLTEST") {
		syscall.Kill(0, syscall.SIGKILL)
	}
}

func TestU1(t *testing.T) { run(t) }
func TestU2(t *testing.T) { run(t) }
func TestU3(t *testing.T) { run(t) }
GO
printf 'package b\n\nimport "testing"\n\nfunc TestB(t *testing.T) {}\n' >b/b_test.go
printf '# NEXT\n' >notes/NEXT.md
gofmt -l . | grep . && { echo "rig not gofmt-clean"; exit 1; }
git add . && git commit -q -m base
git worktree add -q -b feat "$W" editor
(cd "$W" && printf '\n// change\n' >>b/b_test.go && gofmt -w b/b_test.go && git add b/b_test.go && git commit -q -m feat)

# 1. CHECK_TEST_WAITPID=1 in caller's env must not leak into scripts/land's check fast
CASE=1-land-leak
(
	cd "$W"
	rc=0
	out=$(
		KAAGAZ_CHECK_LOCK="$T/lock" \
		KAAGAZ_LAND_LOG="$T/land-fail.log" \
		KAAGAZ_LAND_RUNS="$T/land-runs.log" \
		KAAGAZ_LAND_TREE="$T/land-tree" \
		LAND_FOREGROUND=1 \
		CHECK_NOCACHE=1 CHECK_SHARD_PKGS=ui CHECK_SHARDS=3 CHECK_JOBS=2 CHECK_P=1 \
		KILLTEST=TestU2 CHECK_TEST_WAITPID=1 PIDLOG="$PIDLOG" \
		scripts/land 2>&1
	) || rc=$?
	[ $rc = 1 ] || bad "land exit $rc, want 1: $out"
	grep -q 'did not finish (no done file: killed' <<<"$out" ||
		bad "CHECK_TEST_WAITPID=1 leaked into scripts/land and hid SIGKILL:\n$out"
	! grep -q 'wait said 127' <<<"$out" ||
		bad "CHECK_TEST_WAITPID=1 leaked into scripts/land (reported wait said 127):\n$out"
) || bad "case crashed"

# 2. CHECK_TEST_WAITPID=1 with CHECK_FAILFAST=0 and on a sharded part run must still wait for jobs
CASE=2-nofailfast-part
(
	cd "$M"
	rc=0
	out=$(
		CHECK_NOLOCK=1 CHECK_NOCACHE=1 CHECK_SHARD_PKGS=ui CHECK_SHARDS=3 CHECK_JOBS=2 CHECK_P=1 \
		CHECK_FAILFAST=0 CHECK_TEST_WAITPID=1 SLOW=1 PIDLOG="$PIDLOG" \
		scripts/check fast 2>&1
	) || rc=$?
	[ $rc = 0 ] || bad "CHECK_FAILFAST=0 CHECK_TEST_WAITPID=1 exited $rc (skipped waiting for running jobs):\n$out"

	rc=0
	out=$(
		CHECK_NOLOCK=1 CHECK_NOCACHE=1 CHECK_SHARD_PKGS=ui CHECK_SHARDS=3 CHECK_JOBS=2 CHECK_P=1 \
		CHECK_TEST_WAITPID=1 SLOW=1 PIDLOG="$PIDLOG" \
		scripts/check fast ./ui 2>&1
	) || rc=$?
	[ $rc = 0 ] || bad "part run CHECK_TEST_WAITPID=1 exited $rc (skipped waiting for running jobs):\n$out"
) || bad "case crashed"

if [ -s "$T/failed" ]; then
	echo "zz_rev_lostjob_waitpid_leak_test: FAIL ($(sort -u "$T/failed" | tr '\n' ' '))"
	exit 1
fi
echo "zz_rev_lostjob_waitpid_leak_test: PASS"
