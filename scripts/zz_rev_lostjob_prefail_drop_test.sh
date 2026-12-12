#!/usr/bin/env bash
# Reviewer test (BIG, round 1): a lost job whose output file immediately precedes 2-lost-* and
# printed `--- FAIL:` or `panic:` before dying causes the `what failed` parser (scripts/check:878-914)
# to drop the `check: job "..." lost: <why>` message completely and misattribute the package's test
# failure or panic to `check-job`.
#
# Concrete scenario:
#   `ui` has 3 shards. Weights place TestU3Fail (or TestU3Panic) and TestU3Kill on the last shard
#   (shard 0 2, file 1-00-k00-2, sorting directly before 2-lost-*). Real `go test` streams
#   `--- FAIL: TestU3Fail (0.00s)` (or `panic: kaboom`) immediately, then TestU3Kill kills the job's
#   process group with SIGKILL before `go test` writes `FAIL\texample.com/t/ui`.
#   In `cat "$sd"/[0-9]-*`, 1-00-k00-2 has no ok/FAIL/? terminator, so awk carries TestU3Fail (n=1)
#   or pan="panic: kaboom" into 2-lost-*, skips `if (n == 0) add("no test named; last output: " last)`,
#   drops `check: job "shard 0 2" of the first phase did not finish (no done file: killed or its shell stopped early)`, and reports `check-job: TestU3Fail`
#   (or `check-job: panic: kaboom`).
#
# Hermetic: throwaway Go module in mktemp -d; CHECK_NOLOCK=1; no GOCACHE set.
set -eu
unset CHECK_LOCKED CHECK_NOLOCK LOCK KAAGAZ_CHECK_LOCK CHECK_SHARDS CHECK_JOBS CHECK_P CHECK_SHARD_TIMEOUT CHECK_FAILFAST CHECK_FAILFAST_GRACE CHECK_TEST_WAITPID
ROOT=$(cd "$(dirname "$0")/.." && pwd)
. "$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)/internal/gitenv.sh" || exit 2
export GOFLAGS="-v -trimpath"
[ -n "${GOROOT:-}" ] || export GOROOT="$(go env GOROOT)"
T=$(mktemp -d)
cleanup() { chmod -R u+w "$T" 2>/dev/null || :; rm -rf "$T" 2>/dev/null || :; }
trap cleanup EXIT
bad() { echo "FAIL [$CASE]: $*"; echo "$CASE" >>"$T/failed"; }

export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_SYSTEM=/dev/null GIT_AUTHOR_NAME=t GIT_AUTHOR_EMAIL=t@x GIT_COMMITTER_NAME=t GIT_COMMITTER_EMAIL=t@x
export TMPDIR="$T/tmp"
export CHECK_NOLOCK=1 CHECK_NOCACHE=1 CHECK_SHARD_PKGS=ui CHECK_SHARDS=3 CHECK_JOBS=2 CHECK_P=1
mkdir -p "$TMPDIR"

cd "$T"; git init -q -b editor repo; cd repo
mkdir -p scripts/internal notes ui b
cp "$ROOT/scripts/check" scripts/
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

func TestU1(t *testing.T) {}
func TestU2(t *testing.T) {}

func TestU3Fail(t *testing.T) {
	switch os.Getenv("MODE") {
	case "fail":
		t.Error("boom before kill")
	case "panic":
		fmt.Println("panic: kaboom before kill")
		os.Stdout.Sync()
		time.Sleep(150 * time.Millisecond)
		syscall.Kill(0, syscall.SIGKILL)
	}
}

func TestU3Kill(t *testing.T) {
	if os.Getenv("MODE") == "fail" {
		time.Sleep(150 * time.Millisecond)
		syscall.Kill(0, syscall.SIGKILL)
	}
}
GO
printf 'package b\n\nimport "testing"\n\nfunc TestB(t *testing.T) {}\n' >b/b_test.go
# Weights assign TestU1->shard 0 (100), TestU2->shard 1 (90), TestU3Fail+TestU3Kill->shard 2 (40+30=70).
cat >scripts/check.weights <<'W'
ui TestU1 100
ui TestU2 90
ui TestU3Fail 40
ui TestU3Kill 30
W
gofmt -l . | grep . && { echo "rig not gofmt-clean"; exit 1; }
git add . && git commit -q -m init

runcheck() { rc=0; out=$(scripts/check fast 2>&1) || rc=$?; }
whatfailed() { printf '%s\n' "$out" | sed -n '/^what failed/,/^first failure:/p'; }

# 1. Last shard prints `--- FAIL: TestU3Fail` then dies by SIGKILL
CASE=1-prefail
(
	MODE=fail runcheck
	[ $rc = 1 ] || bad "exit $rc, want 1: $out"
	wf=$(whatfailed)
	grep -q 'check: job "shard 0 2" of the first phase did not finish (no done file: killed or its shell stopped early)' <<<"$wf" ||
		bad "lost-job signal message dropped from what failed:\n$wf"
	! grep -qE '^  check-job:.*TestU3Fail' <<<"$wf" ||
		bad "ui test TestU3Fail misattributed to check-job:\n$wf"
) || bad "case crashed"

# 2. Last shard prints `panic: kaboom before kill` then dies by SIGKILL
CASE=2-prepanic
(
	MODE=panic runcheck
	[ $rc = 1 ] || bad "exit $rc, want 1: $out"
	wf=$(whatfailed)
	grep -q 'check: job "shard 0 2" of the first phase did not finish (no done file: killed or its shell stopped early)' <<<"$wf" ||
		bad "lost-job signal message dropped from what failed:\n$wf"
	! grep -qE '^  check-job:.*panic: kaboom' <<<"$wf" ||
		bad "ui panic misattributed to check-job:\n$wf"
) || bad "case crashed"

if [ -s "$T/failed" ]; then
	echo "zz_rev_lostjob_prefail_drop_test: FAIL ($(sort -u "$T/failed" | tr '\n' ' '))"
	exit 1
fi
echo "zz_rev_lostjob_prefail_drop_test: PASS"
