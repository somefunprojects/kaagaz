#!/usr/bin/env bash
# Self-contained test that scripts/check fast applies -count=1 per package in its serial phase
# (scripts/check.serial), not per module:
#   1. a module with one nocache serial package (a) and one cacheable serial package (b):
#      a's serial go test gets -count=1 (and re-runs on a second check fast), while b's gets no
#      -count=1 (and is answered from Go's test cache on a second check fast); each keeps its own
#      per-package -run regex, flags, and -p 1;
#   2. with no nocache package, both ./a and ./b run per-package with no -count=1;
#   3. check full is unchanged (one go test per serial package, each with -count=1 and -p 1).
# A stand-in go wrapper records every `go test` invocation's args and delegates to the real go.
# No GOCACHE is set.
set -eu
unset CHECK_LOCKED CHECK_NOLOCK LOCK KAAGAZ_CHECK_LOCK CHECK_NOCACHE CHECK_SHARD_PKGS CHECK_SHARDS CHECK_FAILFAST
ROOT=$(cd "$(dirname "$0")/.." && pwd)
. "$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)/internal/gitenv.sh" || exit 2
REAL_GO=$(command -v go)
T=$(mktemp -d)
trap 'chmod -R u+w "$T" 2>/dev/null; rm -rf "$T" 2>/dev/null || :' EXIT
fail() { echo "FAIL: $*"; exit 1; }
export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_SYSTEM=/dev/null GIT_AUTHOR_NAME=t GIT_AUTHOR_EMAIL=t@x GIT_COMMITTER_NAME=t GIT_COMMITTER_EMAIL=t@x
export TMPDIR="$T/tmp" GOLOG="$T/go.log" RUNS="$T/runs" REAL_GO CHECK_NOLOCK=1
mkdir -p "$TMPDIR" "$T/bin"
cat >"$T/bin/go" <<'SH'
#!/bin/sh
if [ "${1:-}" = test ]; then
	printf '%s\n' "$*" >>"$GOLOG"
fi
exec "$REAL_GO" "$@"
SH
chmod +x "$T/bin/go"
export PATH="$T/bin:$PATH"

TAG=$(basename "$T" | tr -cd '[:alnum:]') # unique module path: no cache entry from another run
cd "$T"; git init -q -b editor repo; cd repo
mkdir -p scripts/internal notes a b
cp "$ROOT/scripts/check" scripts/
cp "$ROOT/scripts/internal/lock.sh" "$ROOT/scripts/internal/gitenv.sh" scripts/internal/
printf 'module example.com/sc_%s\n\ngo 1.21\n' "$TAG" >go.mod
cat >a/a_test.go <<'GO'
package a

import (
	"os"
	"testing"
)

func TestPlainA(t *testing.T) {}

func TestSerialA(t *testing.T) {
	f, _ := os.OpenFile(os.Getenv("RUNS"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	f.WriteString("a\n")
	f.Close()
}
GO
cat >b/b_test.go <<'GO'
package b

import (
	"os"
	"testing"
)

func TestPlainB(t *testing.T) {}

func TestSerialB(t *testing.T) {
	f, _ := os.OpenFile(os.Getenv("RUNS"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	f.WriteString("b\n")
	f.Close()
}
GO
printf 'a TestSerialA\nb TestSerialB\n' >scripts/check.serial
printf 'pkg a  reads unseen inputs\n' >scripts/check.nocache
git add . && git commit -q -m base

serial_calls() { grep ' -p 1 -run ' "$GOLOG" || :; }

# 1. One nocache serial package (a) and one cacheable serial package (b): split into two go test runs.
: >"$GOLOG"; : >"$RUNS"
rc=0; out=$(scripts/check fast 2>&1) || rc=$?
[ $rc -eq 0 ] || fail "case 1 (first run): exit $rc: $out"
sc=$(serial_calls)
[ "$(printf '%s\n' "$sc" | grep -c .)" = 2 ] || fail "case 1: want 2 serial go test calls, got:\n$sc"
a_line=$(printf '%s\n' "$sc" | grep ' \./a$' || :)
b_line=$(printf '%s\n' "$sc" | grep ' \./b$' || :)
[ -n "$a_line" ] && [ -n "$b_line" ] || fail "case 1: expected separate ./a and ./b serial calls:\n$sc"
printf '%s\n' "$a_line" | grep -q ' -count=1 ' || fail "case 1: nocache pkg a missing -count=1: $a_line"
printf '%s\n' "$b_line" | grep -q ' -count=' && fail "case 1: cacheable pkg b got -count: $b_line"
printf '%s\n' "$a_line" | grep -q ' -short -timeout 10m -count=1 -p 1 -run \^(TestSerialA)\$ \./a$' || fail "case 1: unexpected a args: $a_line"
printf '%s\n' "$b_line" | grep -q ' -short -timeout 10m -p 1 -run \^(TestSerialB)\$ \./b$' || fail "case 1: unexpected b args: $b_line"
[ "$(grep -c '^a$' "$RUNS")" = 1 ] && [ "$(grep -c '^b$' "$RUNS")" = 1 ] || fail "case 1: first run counts: $(cat "$RUNS")"

# Second run: verify Go's test cache actually answers b while a re-runs uncached.
: >"$GOLOG"
rc=0; out=$(scripts/check fast 2>&1) || rc=$?
[ $rc -eq 0 ] || fail "case 1 (second run): exit $rc: $out"
sc2=$(serial_calls)
[ "$(printf '%s\n' "$sc2" | grep -c .)" = 2 ] || fail "case 1b: want 2 serial calls:\n$sc2"
[ "$(grep -c '^a$' "$RUNS")" = 2 ] || fail "case 1b: nocache pkg a did not re-run: $(cat "$RUNS")"
[ "$(grep -c '^b$' "$RUNS")" = 1 ] || fail "case 1b: cacheable pkg b was not answered from cache: $(cat "$RUNS")"

# 2. No nocache package: one serial go test call per package, each with its own -run and no -count=1.
: >scripts/check.nocache
git commit -qam "no nocache"
: >"$GOLOG"
rc=0; out=$(scripts/check fast 2>&1) || rc=$?
[ $rc -eq 0 ] || fail "case 2 (no nocache): exit $rc: $out"
sc=$(serial_calls)
[ "$(printf '%s\n' "$sc" | grep -c .)" = 2 ] || fail "case 2: want 2 per-pkg serial go test calls, got:\n$sc"
printf '%s\n' "$sc" | grep -q ' -count=' && fail "case 2: got -count with no nocache pkg: $sc"
printf '%s\n' "$sc" | grep -q ' -short -timeout 10m -p 1 -run \^(TestSerialA)\$ \./a$' || fail "case 2: unexpected a args: $sc"
printf '%s\n' "$sc" | grep -q ' -short -timeout 10m -p 1 -run \^(TestSerialB)\$ \./b$' || fail "case 2: unexpected b args: $sc"

# 3. Full tier unchanged: one go test per serial package, each with -count=1 and -p 1 (even with check.nocache populated).
printf 'pkg a  reads unseen inputs\n' >scripts/check.nocache
git commit -qam "restore nocache"
: >"$GOLOG"
rc=0; out=$(scripts/check full 2>&1) || rc=$?
[ $rc -eq 0 ] || fail "case 3 (full): exit $rc: $out"
sc=$(serial_calls)
[ "$(printf '%s\n' "$sc" | grep -c .)" = 2 ] || fail "case 3 (full): want 2 serial go test calls, got:\n$sc"
printf '%s\n' "$sc" | grep -q ' -count=1 -timeout 20m -p 1 -run \^(TestSerialA)\$ \./a$' || fail "case 3 (full): unexpected a args:\n$sc"
printf '%s\n' "$sc" | grep -q ' -count=1 -timeout 20m -p 1 -run \^(TestSerialB)\$ \./b$' || fail "case 3 (full): unexpected b args:\n$sc"

echo "ok: check_serial_cache_test"
