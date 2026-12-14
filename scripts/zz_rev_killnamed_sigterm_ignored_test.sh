#!/usr/bin/env bash
# Reviewer test (SMALL): when scripts/check is invoked with SIGTERM ignored (trap '' TERM),
# check's own fail-fast stopgroups kills `go test` with signal 15 while the job shell survives
# (POSIX shells cannot override inherited SIG_IGN) and writes killed-*, naming check's own stop
# as "go test killed (signal 15; ...)" ahead of the real failing test.
#
# Hermetic: throwaway module, real `go test`, own TMPDIR; cleans up recorded PIDs safely.
set -eu
unset CHECK_LOCKED CHECK_NOLOCK LOCK KAAGAZ_CHECK_LOCK CHECK_SHARDS CHECK_JOBS CHECK_P CHECK_SHARD_TIMEOUT CHECK_FAILFAST CHECK_FAILFAST_GRACE CHECK_SHARD_PKGS
ROOT=$(cd "$(dirname "$0")/.." && pwd)
. "$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)/internal/gitenv.sh" || exit 2
T=$(mktemp -d)
cleanup() {
	local f p ls cmd
	for f in "$T"/pid-*; do
		[ -f "$f" ] || continue
		IFS=$'\t' read -r p ls cmd <"$f" || continue
		[ -n "$p" ] && [ "$(LC_ALL=C ps -o lstart= -p "$p" 2>/dev/null)" = "$ls" ] &&
			[ "$(LC_ALL=C ps -o command= -p "$p" 2>/dev/null)" = "$cmd" ] &&
			kill -KILL "$p" 2>/dev/null || :
	done
	chmod -R u+w "$T" 2>/dev/null || :
	rm -rf "$T" 2>/dev/null || :
}
trap cleanup EXIT

export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_SYSTEM=/dev/null GIT_AUTHOR_NAME=t GIT_AUTHOR_EMAIL=t@x GIT_COMMITTER_NAME=t GIT_COMMITTER_EMAIL=t@x
export TMPDIR="$T/tmp" PIDS="$T"
mkdir -p "$TMPDIR"
REALGO=$(command -v go)
export GOROOT="${GOROOT:-$("$REALGO" env GOROOT)}"
export CHECK_NOLOCK=1 CHECK_NOCACHE=1

cd "$T"
git init -q -b editor repo
cd repo
mkdir -p scripts/internal notes b ui
cp "$ROOT/scripts/check" scripts/
cp "$ROOT/scripts/internal/lock.sh" "$ROOT/scripts/internal/gitenv.sh" scripts/internal/
printf 'module example.com/t\n\ngo 1.21\n' >go.mod
cat >b/b_test.go <<'GO'
package b

import (
	"os"
	"testing"
)

func TestB(t *testing.T) {
	if os.Getenv("FAILB") == "1" {
		t.Fatal("TestB fails")
	}
}
GO
cat >ui/ui_test.go <<'GO'
package ui

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func run(t *testing.T) {
	if os.Getenv("HANGU") == "1" {
		pid := fmt.Sprint(os.Getpid())
		ls, _ := exec.Command("env", "LC_ALL=C", "ps", "-o", "lstart=", "-p", pid).Output()
		cmd, _ := exec.Command("env", "LC_ALL=C", "ps", "-o", "command=", "-p", pid).Output()
		rec := pid + "\t" + strings.TrimSpace(string(ls)) + "\t" + strings.TrimSpace(string(cmd)) + "\n"
		os.WriteFile(filepath.Join(os.Getenv("PIDS"), "pid-"+t.Name()), []byte(rec), 0o644)
		time.Sleep(time.Minute)
	}
}

func TestU1(t *testing.T) { run(t) }

func TestU2(t *testing.T) { run(t) }
GO
git add . && git commit -q -m x

# Setup check: with normal SIGTERM disposition, check's fail-fast stop is NOT named as a kill.
rm -f notes/CHECK.md "$T"/pid-*
rc=0
setup_out=$(FAILB=1 HANGU=1 CHECK_SHARD_PKGS=ui CHECK_SHARDS=2 CHECK_JOBS=4 CHECK_FAILFAST_GRACE=1 scripts/check fast 2>&1) || rc=$?
if [ "$rc" != 1 ] || ! grep -q '^  b: TestB$' <<<"$setup_out" || grep -q 'go test killed' <<<"$setup_out"; then
	echo "SETUP FAIL: normal fail-fast stop unexpected (rc=$rc): $setup_out"
	exit 2
fi
echo "setup check: PASS (normal SIGTERM disposition: fail-fast stop not named as kill)"

# Bug check: under inherited SIG_IGN for TERM, stopgroups' kill -TERM -$p kills go test (signal 15)
# while the job shell survives and writes killed-*, falsely naming check's own stop in what failed.
rm -f notes/CHECK.md "$T"/pid-*
rc=0
out=$(
	trap '' TERM
	FAILB=1 HANGU=1 CHECK_SHARD_PKGS=ui CHECK_SHARDS=2 CHECK_JOBS=4 CHECK_FAILFAST_GRACE=1 scripts/check fast 2>&1
) || rc=$?
if [ "$rc" != 1 ] || ! grep -q '^  b: TestB$' <<<"$out" || ! grep -qE '^stopped after first failure.*ui shard [01] \(stopped after' <<<"$out"; then
	echo "SETUP FAIL: fail-fast under ignored TERM did not stop shards after TestB (rc=$rc): $out"
	exit 2
fi
if grep -q 'go test killed' <<<"$out"; then
	echo "FAIL: check's own fail-fast stop was named as a killed go test under ignored SIGTERM:"
	grep -A5 '^what failed' <<<"$out"
	echo "zz_rev_killnamed_sigterm_ignored_test: FAIL"
	exit 1
fi
echo "zz_rev_killnamed_sigterm_ignored_test: PASS"
