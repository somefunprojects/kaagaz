#!/usr/bin/env bash
# Reviewer test (SMALL, round 2): a lost job's process group is never stopped. The bare wait
# (scripts/check:766) reaps only the job's own shell; when that shell dies alone (killed by pid,
# not by group), its go test and test binary run on in the job's group. The lost loop
# (scripts/check:767-775) quotes and failmarks an output file that is still being written, and
# nothing signals the group (stopgroups runs only for fail-fast stops and INT/TERM/HUP), so
# the orphaned go test outlives the check: it runs beside the serial phase and keeps running
# after the check ends and the lock is dropped, beside the next land's check.
#   ui sharded in 3: TestU2 records its group, kills only its job's shell (the group leader,
#   by pid), then sleeps 4 s and writes a marker. The rest pass.
# Want: the check FAILs naming the lost job, and 5 s after it ends no process of that job's
# group is alive and the marker was never written (the group was stopped, as a fail-fast stop
# stops it).
#
# Hermetic: throwaway Go module in mktemp -d; CHECK_NOLOCK=1; no GOCACHE set; no lock touched.
# Cleanup kills only the group the test binary recorded.
set -eu
unset CHECK_LOCKED CHECK_NOLOCK LOCK KAAGAZ_CHECK_LOCK CHECK_SHARDS CHECK_JOBS CHECK_P CHECK_SHARD_TIMEOUT CHECK_FAILFAST CHECK_FAILFAST_GRACE
ROOT=$(cd "$(dirname "$0")/.." && pwd)
. "$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)/internal/gitenv.sh" || exit 2
T=$(mktemp -d)
cleanup() {
	local g
	g=$(cat "$T/pgid" 2>/dev/null || :)
	case $g in '' | *[!0-9]*) ;; *) [ "$g" -gt 1 ] && kill -KILL -"$g" 2>/dev/null || : ;; esac
	chmod -R u+w "$T" 2>/dev/null || :; rm -rf "$T" 2>/dev/null || :
}
trap cleanup EXIT
export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_SYSTEM=/dev/null GIT_AUTHOR_NAME=t GIT_AUTHOR_EMAIL=t@x GIT_COMMITTER_NAME=t GIT_COMMITTER_EMAIL=t@x
export TMPDIR="$T/tmp" KAAGAZ_CHECK_LOCK="$T/check.lock"
export CHECK_NOLOCK=1 CHECK_NOCACHE=1 CHECK_SHARD_PKGS=ui CHECK_SHARDS=3 CHECK_JOBS=2 CHECK_P=1
export ORPHAN_DIR="$T"
mkdir -p "$TMPDIR"
cd "$T"; git init -q -b editor repo; cd repo
mkdir -p scripts/internal notes ui b
cp "$ROOT/scripts/check" scripts/; cp "$ROOT/scripts/internal/lock.sh" "$ROOT/scripts/internal/gitenv.sh" scripts/internal/
printf 'module example.com/t\n\ngo 1.21\n' >go.mod
cat >ui/ui_test.go <<'GO'
package ui

import (
	"os"
	"path/filepath"
	"strconv"
	"syscall"
	"testing"
	"time"
)

func TestU1(t *testing.T) {}

// TestU2 kills only its job's shell (its group's leader), then runs on as an orphan.
func TestU2(t *testing.T) {
	d := os.Getenv("ORPHAN_DIR")
	g := syscall.Getpgrp()
	os.WriteFile(filepath.Join(d, "pgid"), []byte(strconv.Itoa(g)), 0o644)
	syscall.Kill(g, syscall.SIGKILL) // the pid, not the group
	time.Sleep(4 * time.Second)
	os.WriteFile(filepath.Join(d, "marker"), []byte("orphan ran on\n"), 0o644)
}

func TestU3(t *testing.T) {}
GO
printf 'package b\n\nimport "testing"\n\nfunc TestB(t *testing.T) {}\n' >b/b_test.go
gofmt -l . | grep . && { echo "rig not gofmt-clean"; exit 1; }
git add . && git commit -q -m init

rc=0; out=$(scripts/check fast 2>&1) || rc=$?
fail=0
[ $rc = 1 ] || { echo "FAIL: check exit $rc, want 1: $out"; fail=1; }
grep -q 'check-job' <<<"$out" || { echo "FAIL: no lost job reported: $out"; fail=1; }
g=$(cat "$T/pgid" 2>/dev/null || :)
[ -n "$g" ] || { echo "FAIL: rig: TestU2 recorded no group"; fail=1; }
sleep 5
if [ -n "$g" ] && ps -A -o pgid= -o stat= -o command= | awk -v g="$g" '$1 == g && $2 !~ /^Z/' | grep -q .; then
	echo "FAIL: the lost job's group $g is still alive after the check ended:"
	ps -A -o pgid= -o pid= -o stat= -o command= | awk -v g="$g" '$1 == g' | sed 's/^/  /'
	fail=1
fi
[ ! -e "$T/marker" ] || { echo "FAIL: the lost job's orphaned test ran on after the check ended"; fail=1; }
[ $fail = 0 ] || { echo "zz_rev2_lostjob_orphan_test: FAIL"; exit 1; }
echo "zz_rev2_lostjob_orphan_test: PASS"
