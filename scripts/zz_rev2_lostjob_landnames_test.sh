#!/usr/bin/env bash
# Reviewer test (SMALL, round 2): the lost-job message (lostjob, scripts/check:711) now reads
# "... did not finish (no done file: killed, or its shell stopped early)". Its ", " reaches
# scripts/land's failed_names (scripts/land:167), which splits each "what failed" item on ", ",
# so one lost job is logged as two failing tests in kaagaz-land-failures.log:
#   check-job:no test named; last output: check: job "shard 0 N" of ... (no done file: killed
#   check-job:or its shell stopped early)
# and scripts/scorecard --flaky counts a bogus test "check-job:or its shell stopped early)" once per
# lost-job land. Round 1's zz_rev_lostjob_partial_line case 2 guarded the same parser against ", ".
# Want: exactly one check-job name per lost job, none starting "check-job:or ".
#
# Hermetic: throwaway Go module in mktemp -d; CHECK_NOLOCK=1; no GOCACHE set; no lock touched.
set -eu
unset CHECK_LOCKED CHECK_NOLOCK LOCK KAAGAZ_CHECK_LOCK CHECK_SHARDS CHECK_JOBS CHECK_P CHECK_SHARD_TIMEOUT CHECK_FAILFAST CHECK_FAILFAST_GRACE
ROOT=$(cd "$(dirname "$0")/.." && pwd)
. "$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)/internal/gitenv.sh" || exit 2
T=$(mktemp -d)
cleanup() { chmod -R u+w "$T" 2>/dev/null || :; rm -rf "$T" 2>/dev/null || :; }
trap cleanup EXIT
export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_SYSTEM=/dev/null GIT_AUTHOR_NAME=t GIT_AUTHOR_EMAIL=t@x GIT_COMMITTER_NAME=t GIT_COMMITTER_EMAIL=t@x
export TMPDIR="$T/tmp" KAAGAZ_CHECK_LOCK="$T/check.lock"
export CHECK_NOLOCK=1 CHECK_NOCACHE=1 CHECK_SHARD_PKGS=ui CHECK_SHARDS=3 CHECK_JOBS=2 CHECK_P=1
mkdir -p "$TMPDIR"
cd "$T"; git init -q -b editor repo; cd repo
mkdir -p scripts/internal notes ui b
cp "$ROOT/scripts/check" scripts/; cp "$ROOT/scripts/internal/lock.sh" "$ROOT/scripts/internal/gitenv.sh" scripts/internal/
printf 'module example.com/t\n\ngo 1.21\n' >go.mod
cat >ui/ui_test.go <<'GO'
package ui

import (
	"syscall"
	"testing"
)

func TestU1(t *testing.T) {}

// TestU2 kills its own process group: its job's shell dies before its done file.
func TestU2(t *testing.T) { syscall.Kill(0, syscall.SIGKILL) }

func TestU3(t *testing.T) {}
GO
printf 'package b\n\nimport "testing"\n\nfunc TestB(t *testing.T) {}\n' >b/b_test.go
gofmt -l . | grep . && { echo "rig not gofmt-clean"; exit 1; }
git add . && git commit -q -m init

rc=0; scripts/check fast >"$T/out" 2>&1 || rc=$?
fail=0
[ $rc = 1 ] || { echo "FAIL: check exit $rc, want 1: $(cat "$T/out")"; fail=1; }
grep -q 'check-job' "$T/out" || { echo "FAIL: no lost job reported: $(cat "$T/out")"; fail=1; }
# land's own failed_names, taken from scripts/land as it stands
eval "$(sed -n '/^failed_names() {/,/^}/p' "$ROOT/scripts/land")"
type failed_names >/dev/null 2>&1 || { echo "FAIL: failed_names not found in scripts/land"; exit 1; }
names=$(failed_names "$T/out")
jobnames=$(printf '%s\n' "$names" | tr ',' '\n' | grep '^check-job:' || :)
n=$(printf '%s' "$jobnames" | grep -c . || :)
[ "$n" = 1 ] || { echo "FAIL: one lost job is $n failing tests in land's failure log:"; printf '  %s\n' "$jobnames"; fail=1; }
if printf '%s\n' "$jobnames" | grep -q '^check-job:or '; then echo "FAIL: bogus test name from the message's \", \""; fail=1; fi
[ $fail = 0 ] || { echo "zz_rev2_lostjob_landnames_test: FAIL"; exit 1; }
echo "zz_rev2_lostjob_landnames_test: PASS"
