#!/usr/bin/env bash
# Self-contained test that scripts/check passes each `go test` invocation only the
# serial test names of the packages it runs:
#   - serial phase: one `go test` per serial package with only its own -run, so editing
#     scripts/check.serial for any package leaves every other package's serial result "(cached)";
#   - first phase: each sharded package gets only its own -skip and each chain gets only the
#     union of its packages' serial names, so editing scripts/check.serial for a sharded package
#     leaves every other shard AND every chain package "(cached)" in both phases.
# No GOCACHE is set.
set -eu
unset CHECK_LOCKED CHECK_NOLOCK LOCK KAAGAZ_CHECK_LOCK CHECK_NOCACHE CHECK_SHARD_PKGS CHECK_SHARDS CHECK_FAILFAST CHECK_JOBS CHECK_P
ROOT=$(cd "$(dirname "$0")/.." && pwd)
. "$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)/internal/gitenv.sh" || exit 2
REAL_GO=$(command -v go)
T=$(mktemp -d)
trap 'chmod -R u+w "$T" 2>/dev/null || :; rm -rf "$T" 2>/dev/null || :' EXIT
fail() { echo "FAIL: $*"; exit 1; }
export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_SYSTEM=/dev/null GIT_AUTHOR_NAME=t GIT_AUTHOR_EMAIL=t@x GIT_COMMITTER_NAME=t GIT_COMMITTER_EMAIL=t@x
export TMPDIR="$T/tmp" GOLOG="$T/go.log" GOOUT="$T/go.out" RUNS="$T/runs" REAL_GO CHECK_NOLOCK=1
mkdir -p "$TMPDIR" "$T/bin"

cat >"$T/bin/go" <<'SH'
#!/bin/sh
if [ "${1:-}" = test ]; then
	printf '%s\n' "$*" >>"$GOLOG"
	out=$(mktemp "${TMPDIR:-/tmp}/gout.XXXXXX")
	rc=0
	"$REAL_GO" "$@" >"$out" 2>&1 || rc=$?
	cat "$out"
	{ printf 'CMD: %s\n' "$*"; cat "$out"; } >>"$GOOUT"
	rm -f "$out"
	exit $rc
fi
exec "$REAL_GO" "$@"
SH
chmod +x "$T/bin/go"
export PATH="$T/bin:$PATH"

TAG=$(basename "$T" | tr -cd '[:alnum:]') # unique module path: no cache entry from another run
cd "$T"; git init -q -b editor repo; cd repo
mkdir -p scripts/internal notes a b c d
cp "$ROOT/scripts/check" scripts/
cp "$ROOT/scripts/internal/lock.sh" "$ROOT/scripts/internal/gitenv.sh" scripts/internal/
printf 'module example.com/sp_%s\n\ngo 1.21\n' "$TAG" >go.mod

cat >a/a_test.go <<'GO'
package a

import (
	"os"
	"testing"
)

func rec(name string) {
	f, _ := os.OpenFile(os.Getenv("RUNS"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	f.WriteString(name + "\n")
	f.Close()
}

func TestPlainA(t *testing.T)   { rec("PlainA") }
func TestSerialA(t *testing.T)  { rec("SerialA") }
func TestSerialA2(t *testing.T) { rec("SerialA2") }
func TestSerialA3(t *testing.T) { rec("SerialA3") }
GO

cat >b/b_test.go <<'GO'
package b

import (
	"os"
	"testing"
)

func rec(name string) {
	f, _ := os.OpenFile(os.Getenv("RUNS"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	f.WriteString(name + "\n")
	f.Close()
}

func TestPlainB(t *testing.T)  { rec("PlainB") }
func TestSerialB(t *testing.T) { rec("SerialB") }
GO

cat >c/c_test.go <<'GO'
package c

import (
	"os"
	"testing"
)

func rec(name string) {
	f, _ := os.OpenFile(os.Getenv("RUNS"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	f.WriteString(name + "\n")
	f.Close()
}

func TestPlainC(t *testing.T)  { rec("PlainC") }
func TestQuaranC(t *testing.T) { rec("QuaranC") }
GO

cat >d/d_test.go <<'GO'
package d

import (
	"os"
	"testing"
)

func rec(name string) {
	f, _ := os.OpenFile(os.Getenv("RUNS"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	f.WriteString(name + "\n")
	f.Close()
}

func TestPlainD(t *testing.T)  { rec("PlainD") }
func TestSerialD(t *testing.T) { rec("SerialD") }
GO

gofmt -w a/a_test.go b/b_test.go c/c_test.go d/d_test.go
printf 'a TestSerialA\nb TestSerialB\nd TestSerialD\n' >scripts/check.serial
printf 'c TestQuaranC\n' >scripts/check.quarantine
git add . && git commit -q -m base

count() { grep -cxF "$1" "$RUNS" 2>/dev/null || true; }
cached_count() { grep -cE "^ok[[:space:]]+example\.com/sp_${TAG}/$1[[:space:]]+\(cached\)" "$GOOUT" || true; }

# 1. Unsharded chain: warm the cache, then edit check.serial for chain package A only.
#    A's serial re-runs and the shared chain's first phase re-runs; B's and D's serial stay (cached).
: >"$GOLOG"; : >"$GOOUT"; : >"$RUNS"
rc=0; out=$(scripts/check fast 2>&1) || rc=$?
[ $rc -eq 0 ] || fail "case 1 (run 1): exit $rc: $out"
for name in PlainA SerialA SerialA2 SerialA3 PlainB SerialB PlainC PlainD SerialD; do
	[ "$(count "$name")" = 1 ] || fail "case 1 (run 1): $name ran $(count "$name") time(s), want 1"
done
[ "$(count QuaranC)" = 0 ] || fail "case 1 (run 1): quarantined TestQuaranC ran"

printf 'a TestSerialA\na TestSerialA2\nb TestSerialB\nd TestSerialD\n' >scripts/check.serial
git commit -qam "edit a serial only"
: >"$GOLOG"; : >"$GOOUT"; : >"$RUNS"
rc=0; out=$(scripts/check fast 2>&1) || rc=$?
[ $rc -eq 0 ] || fail "case 1 (run 2): exit $rc: $out"

[ "$(cached_count b)" = 1 ] || fail "case 1 (run 2): want 1 (cached) result for b (serial), got $(cached_count b):\n$(cat "$GOOUT")"
[ "$(cached_count d)" = 1 ] || fail "case 1 (run 2): want 1 (cached) result for d (serial), got $(cached_count d):\n$(cat "$GOOUT")"
[ "$(cached_count a)" = 0 ] || fail "case 1 (run 2): expected a to re-run (0 cached), got $(cached_count a):\n$(cat "$GOOUT")"
[ "$(count SerialB)" = 0 ] && [ "$(count SerialD)" = 0 ] || fail "case 1 (run 2): b or d serial re-ran: $(cat "$RUNS")"
[ "$(count SerialA)" = 1 ] && [ "$(count SerialA2)" = 1 ] || fail "case 1 (run 2): a serial did not re-run: $(cat "$RUNS")"
[ "$(count QuaranC)" = 0 ] || fail "case 1 (run 2): quarantined TestQuaranC ran"
grep ' ./b$' "$GOLOG" | grep -q 'TestSerialA' && fail "case 1: b's serial args mentioned TestSerialA:\n$(cat "$GOLOG")"
grep ' ./a$' "$GOLOG" | grep -q 'TestSerialB' && fail "case 1: a's serial args mentioned TestSerialB:\n$(cat "$GOLOG")"

# 2. Sharded A and B beside chain C and D: warm cache, then edit check.serial for sharded A only.
#    B's shards + serial, C's first phase, and D's first phase + serial all stay (cached); A re-runs.
: >"$GOLOG"; : >"$GOOUT"; : >"$RUNS"
rc=0; out=$(CHECK_SHARD_PKGS="a b" CHECK_SHARDS=2 CHECK_JOBS=2 scripts/check fast 2>&1) || rc=$?
[ $rc -eq 0 ] || fail "case 2 (run 1): exit $rc: $out"

printf 'a TestSerialA\na TestSerialA2\na TestSerialA3\nb TestSerialB\nd TestSerialD\n' >scripts/check.serial
git commit -qam "edit sharded a serial only"
: >"$GOLOG"; : >"$GOOUT"; : >"$RUNS"
rc=0; out=$(CHECK_SHARD_PKGS="a b" CHECK_SHARDS=2 CHECK_JOBS=2 scripts/check fast 2>&1) || rc=$?
[ $rc -eq 0 ] || fail "case 2 (run 2): exit $rc: $out"

[ "$(cached_count b)" -ge 2 ] || fail "case 2 (run 2): want >=2 (cached) results for sharded b (shard + serial), got $(cached_count b):\n$(cat "$GOOUT")"
[ "$(cached_count c)" = 1 ] || fail "case 2 (run 2): want 1 (cached) result for chain pkg c, got $(cached_count c):\n$(cat "$GOOUT")"
[ "$(cached_count d)" = 2 ] || fail "case 2 (run 2): want 2 (cached) results for chain pkg d (first phase + serial), got $(cached_count d):\n$(cat "$GOOUT")"
[ "$(cached_count a)" = 0 ] || fail "case 2 (run 2): expected sharded a to re-run (0 cached), got $(cached_count a):\n$(cat "$GOOUT")"
[ "$(count PlainB)" = 0 ] && [ "$(count SerialB)" = 0 ] || fail "case 2 (run 2): sharded b re-ran: $(cat "$RUNS")"
[ "$(count PlainC)" = 0 ] || fail "case 2 (run 2): chain pkg c re-ran: $(cat "$RUNS")"
[ "$(count PlainD)" = 0 ] && [ "$(count SerialD)" = 0 ] || fail "case 2 (run 2): chain pkg d re-ran: $(cat "$RUNS")"
[ "$(count PlainA)" = 1 ] && [ "$(count SerialA)" = 1 ] && [ "$(count SerialA2)" = 1 ] && [ "$(count SerialA3)" = 1 ] || fail "case 2 (run 2): sharded a did not re-run: $(cat "$RUNS")"
[ "$(count QuaranC)" = 0 ] || fail "case 2 (run 2): quarantined TestQuaranC ran"

# Chain's first-phase -skip must carry only chain serial names (TestSerialD) + quarantine, not sharded A/B.
chain_line=$(grep "example\.com/sp_${TAG}/c" "$GOLOG" || :)
[ -n "$chain_line" ] || fail "case 2: missing chain call:\n$(cat "$GOLOG")"
printf '%s\n' "$chain_line" | grep -q 'TestSerialD' || fail "case 2: chain -skip missing TestSerialD: $chain_line"
printf '%s\n' "$chain_line" | grep -qE 'TestSerialA|TestSerialB' && fail "case 2: chain -skip leaked sharded serial name: $chain_line"

echo "ok: check_serial_perpkg_test"
