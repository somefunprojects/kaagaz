#!/usr/bin/env bash
# Reviewer test (SMALL, round 1): lostjob() (scripts/check:714) pipes `tail -n 5 "$f"` through
# macOS `sed 's/^/  | /'`, which does not emit a trailing newline when `$f` lacks one (a job killed
# mid-line). Line 718 then glues `check: job "..." lost: <why>` onto the end of the `  | ...` line:
#   1. long-partial: a >= 156-byte partial line pushes `check: job ... lost: ...` past awk's
#      160-char `substr(line, 1, 160)` cap (scripts/check:913), dropping the job name and signal
#      from `what failed`.
#   2. comma-partial: a short partial line with `, ` leaks `  | alpha, beta` into `what failed`
#      glued onto `check: job ...`, which scripts/land's `failed_names` (split on ", ") splits into
#      bogus failing test names.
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
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestU1(t *testing.T) {}

func TestU2(t *testing.T) {
	switch os.Getenv("PARTIAL_MODE") {
	case "long":
		fmt.Print(strings.Repeat("x", 170))
		os.Stdout.Sync()
		time.Sleep(150 * time.Millisecond)
		syscall.Kill(0, syscall.SIGKILL)
	case "comma":
		fmt.Print("alpha, beta")
		os.Stdout.Sync()
		time.Sleep(150 * time.Millisecond)
		syscall.Kill(0, syscall.SIGKILL)
	}
}

func TestU3(t *testing.T) {}
GO
printf 'package b\n\nimport "testing"\n\nfunc TestB(t *testing.T) {}\n' >b/b_test.go
gofmt -l . | grep . && { echo "rig not gofmt-clean"; exit 1; }
git add . && git commit -q -m init

runcheck() { rc=0; out=$(scripts/check fast 2>&1) || rc=$?; }
whatfailed() { printf '%s\n' "$out" | sed -n '/^what failed/,/^first failure:/p'; }

# 1. Long partial line without trailing newline must not truncate away `check: job ... lost:`
CASE=1-long-partial
(
	PARTIAL_MODE=long runcheck
	[ $rc = 1 ] || bad "exit $rc, want 1: $out"
	wf=$(whatfailed)
	grep -qE '^  check-job: no test named; last output: check: job "shard 0 [0-2]" of the first phase did not finish \(no done file: killed or its shell stopped early\)$' <<<"$wf" ||
		bad "long partial line truncated or polluted what failed:\n$wf"
	log=$(ls -t "$TMPDIR"/check-fast-*.log 2>/dev/null | head -n 1)
	[ -n "$log" ] && grep -qE '^check: job "shard 0 [0-2]" of the first phase did not finish \(no done file: killed or its shell stopped early\)$' "$log" ||
		bad "lost line glued onto quoted partial line in log: $(grep 'lost:' "$log" 2>/dev/null)"
) || bad "case crashed"

# 2. Short partial line with ", " must not glue onto `check: job ... lost:` and pollute land's parser
CASE=2-comma-partial
(
	PARTIAL_MODE=comma runcheck
	[ $rc = 1 ] || bad "exit $rc, want 1: $out"
	wf=$(whatfailed)
	grep -qE '^  check-job: no test named; last output: check: job "shard 0 [0-2]" of the first phase did not finish \(no done file: killed or its shell stopped early\)$' <<<"$wf" ||
		bad "comma partial line leaked into what failed:\n$wf"
) || bad "case crashed"

if [ -s "$T/failed" ]; then
	echo "zz_rev_lostjob_partial_line_test: FAIL ($(sort -u "$T/failed" | tr '\n' ' '))"
	exit 1
fi
echo "zz_rev_lostjob_partial_line_test: PASS"
