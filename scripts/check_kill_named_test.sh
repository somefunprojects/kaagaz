#!/usr/bin/env bash
# Self-test of scripts/check fast naming a go test killed by a signal (runin, memnow): on
# 2026-12-13 a land went red with "what failed (0)" and a blank first failure, check's go test
# SIGKILLed. A throwaway module (a, b; ui sharded in case 2) and a stand-in go that, when KILLGO
# matches its arguments, kills itself with KILL before running go test; anything else runs the real
# go. Every case runs; every failure is named.
#   1 chain    the root module's go test killed: FAIL, "what failed (1)" names "root module: go
#              test killed (signal 9", the memory line beside it, in land's red lines and
#              CHECK.md
#   2 shard    a ui shard's go test killed: named as "ui shard N"
#   3 red      a plain failed test reads as before: named by its test, nothing about a kill
#   4 green    nothing new: no kill line, PASS
#   5 stopped  fail fast stops a hanging shard after a real failure: that kill is check's own and
#              not named; the real failure is
set -eu
unset CHECK_LOCKED CHECK_NOLOCK LOCK KAAGAZ_CHECK_LOCK CHECK_SHARDS CHECK_JOBS CHECK_P CHECK_SHARD_TIMEOUT CHECK_FAILFAST CHECK_FAILFAST_GRACE CHECK_SHARD_PKGS
ROOT=$(cd "$(dirname "$0")/.." && pwd)
. "$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)/internal/gitenv.sh" || exit 2
T=$(mktemp -d)
cleanup() { # a hanging test left by a failed case is killed by the pid it wrote
	local p
	for p in $(cat "$T"/pid-* 2>/dev/null); do kill -KILL "$p" 2>/dev/null || :; done
	chmod -R u+w "$T" 2>/dev/null; rm -rf "$T" 2>/dev/null || :
}
trap cleanup EXIT
export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_SYSTEM=/dev/null GIT_AUTHOR_NAME=t GIT_AUTHOR_EMAIL=t@x GIT_COMMITTER_NAME=t GIT_COMMITTER_EMAIL=t@x
export TMPDIR="$T/tmp" PIDS="$T" REALGO KILLGO="" FAILB="" HANGU=""
REALGO=$(command -v go)
[ -n "${GOROOT:-}" ] || export GOROOT="$("$REALGO" env GOROOT)"
mkdir -p "$TMPDIR" "$T/bin"
cat >"$T/bin/go" <<'SH'
#!/usr/bin/env bash
# stand-in go: "go test" whose arguments match the regexp KILLGO kills itself with KILL
if [ "${1:-}" = test ] && [ -n "$KILLGO" ] && [[ " $* " =~ $KILLGO ]]; then kill -KILL $$; fi
exec "$REALGO" "$@"
SH
chmod +x "$T/bin/go"
export PATH="$T/bin:$PATH" CHECK_NOLOCK=1 CHECK_NOCACHE=1
fails=0
bad() { echo "FAIL [$CASE]: $*"; fails=$((fails + 1)); }
cd "$T"; git init -q -b editor repo; cd repo
mkdir -p scripts/internal notes a b ui
cp "$ROOT/scripts/check" scripts/; cp "$ROOT/scripts/internal/lock.sh" "$ROOT/scripts/internal/gitenv.sh" scripts/internal/
printf 'module example.com/t\n\ngo 1.21\n' >go.mod
printf 'package a\n\nimport "testing"\n\nfunc TestA(t *testing.T) {}\n' >a/a_test.go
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
	"path/filepath"
	"testing"
	"time"
)

func run(t *testing.T) {
	if os.Getenv("HANGU") == "1" {
		os.WriteFile(filepath.Join(os.Getenv("PIDS"), "pid-"+t.Name()), []byte(fmt.Sprint(os.Getpid())), 0o644)
		time.Sleep(time.Minute)
	}
}

func TestU1(t *testing.T) { run(t) }

func TestU2(t *testing.T) { run(t) }
GO
gofmt -l . | grep . && { echo "rig not gofmt-clean"; exit 1; }
git add . && git commit -q -m x
runcheck() { rm -f notes/CHECK.md; rc=0; out=$(scripts/check fast 2>&1) || rc=$?; }
landred() { grep -A8 -E 'what failed|^scans: .* FAIL|^stopped after first failure' <<<"$out" | cut -c1-300; } # as scripts/land shows a red check
memre='top resident [0-9]+ MB pid [0-9]+'
[ "$(uname -s)" = Darwin ] && memre="memory free [0-9]+%; $memre"

CASE=1-chain
KILLGO=' \./\.\.\. ' CHECK_SHARD_PKGS="" runcheck
[ $rc = 1 ] || bad "exit $rc, want 1: $out"
grep -q '^what failed (1):$' <<<"$out" || bad "want what failed (1): $out"
grep -qE "^  root module: go test killed \(signal 9; $memre [^)]*\)$" <<<"$out" || bad "kill not named with the memory line: $out"
landred | grep -q 'root module: go test killed (signal 9' || bad "not in land's red lines: $(landred)"
grep -q 'root module: go test killed (signal 9' notes/CHECK.md || bad "not in CHECK.md: $(cat notes/CHECK.md)"

CASE=2-shard
KILLGO=' -run \^\(TestU1\)\$ ' CHECK_SHARD_PKGS=ui CHECK_SHARDS=2 CHECK_JOBS=2 runcheck
[ $rc = 1 ] || bad "exit $rc, want 1: $out"
grep -qE "^  ui shard [01]: go test killed \(signal 9; $memre" <<<"$out" || bad "shard kill not named: $out"
[ "$(grep -c 'go test killed' <<<"$out")" = 1 ] || bad "want the kill once, in what failed: $out"

CASE=3-red
FAILB=1 CHECK_SHARD_PKGS="" runcheck
[ $rc = 1 ] || bad "exit $rc, want 1: $out"
grep -q '^what failed (1):$' <<<"$out" && grep -q '^  b: TestB$' <<<"$out" || bad "red test not named as before: $out"
grep -qE 'killed|memory free|top resident' <<<"$out" && bad "a kill said on a plain red: $out"

CASE=4-green
CHECK_SHARD_PKGS=ui CHECK_SHARDS=2 runcheck
[ $rc = 0 ] || bad "exit $rc, want 0: $out"
grep -qE 'killed|memory free|top resident' <<<"$out" && bad "a kill said on a green run: $out"

CASE=5-stopped
FAILB=1 HANGU=1 CHECK_SHARD_PKGS=ui CHECK_SHARDS=2 CHECK_JOBS=4 CHECK_FAILFAST_GRACE=1 runcheck
[ $rc = 1 ] || bad "exit $rc, want 1: $out"
grep -qE '^stopped after first failure.*ui shard [01] \(stopped after' <<<"$out" || bad "fail fast did not stop a shard: $out"
grep -q '^  b: TestB$' <<<"$out" || bad "the real failure not named: $out"
grep -q 'go test killed' <<<"$out" && bad "check's own stop named as a kill: $out"

if [ $fails -gt 0 ]; then
	echo "check_kill_named_test: FAIL ($fails)"
	exit 1
fi
echo "check_kill_named_test: PASS"
