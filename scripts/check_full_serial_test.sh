#!/usr/bin/env bash
# Self-contained test that scripts/check full runs the wall-clock tests of scripts/check.serial
# in its serial phase, alone, as check fast does, and that every test still runs exactly once.
# A throwaway Go module of two packages: b's TestBusy holds a marker file for 3 s; a's TestSerial
# (named in scripts/check.serial) fails if the marker is there when it runs, and a's TestOnce
# counts its runs. In one parallel phase TestSerial meets the marker; after it, it never does.
# Real go test, in a throwaway module with its own go.mod; no GOCACHE is set, nothing else runs.
set -eu
unset CHECK_LOCKED CHECK_NOLOCK LOCK KAAGAZ_CHECK_LOCK CHECK_SHARDS
ROOT=$(cd "$(dirname "$0")/.." && pwd)
. "$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)/internal/gitenv.sh" || exit 2
T=$(mktemp -d)
trap 'chmod -R u+w "$T" 2>/dev/null; rm -rf "$T" 2>/dev/null || :' EXIT
fail() { echo "FAIL: $*"; exit 1; }
export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_SYSTEM=/dev/null GIT_AUTHOR_NAME=t GIT_AUTHOR_EMAIL=t@x GIT_COMMITTER_NAME=t GIT_COMMITTER_EMAIL=t@x
export TMPDIR="$T/tmp"; mkdir -p "$TMPDIR"
export MARK="$T/marker" COUNT="$T/count"
cd "$T"; git init -q -b editor repo; cd repo
mkdir -p scripts/internal a b
cp "$ROOT/scripts/check" scripts/; cp "$ROOT/scripts/internal/lock.sh" "$ROOT/scripts/internal/gitenv.sh" scripts/internal/
printf 'a TestSerial\n' >scripts/check.serial
printf 'module example.com/t\n\ngo 1.21\n' >go.mod
cat >b/b_test.go <<'GO'
package b

import (
	"os"
	"testing"
	"time"
)

func TestBusy(t *testing.T) {
	os.WriteFile(os.Getenv("MARK"), nil, 0o644)
	time.Sleep(3 * time.Second)
	os.Remove(os.Getenv("MARK"))
}
GO
cat >a/a_test.go <<'GO'
package a

import (
	"os"
	"testing"
	"time"
)

func TestSerial(t *testing.T) {
	time.Sleep(time.Second)
	if _, err := os.Stat(os.Getenv("MARK")); err == nil {
		t.Fatal("TestSerial ran while TestBusy was running: not alone")
	}
	f, _ := os.OpenFile(os.Getenv("COUNT"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	f.WriteString("serial\n")
	f.Close()
}

func TestOnce(t *testing.T) {
	f, _ := os.OpenFile(os.Getenv("COUNT"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	f.WriteString("once\n")
	f.Close()
	_ = time.Now
}
GO
git add . && git commit -q -m x
rc=0; out=$(CHECK_NOLOCK=1 scripts/check full 2>&1) || rc=$?
[ $rc -eq 0 ] || fail "full exit $rc: $out"
[ "$(grep -c '^serial$' "$COUNT")" = 1 ] && [ "$(grep -c '^once$' "$COUNT")" = 1 ] || fail "a test did not run exactly once: $(cat "$COUNT")"
# the same run with the serial line removed (one parallel phase) meets the marker: the test is able to fail
: >scripts/check.serial; git commit -qam "no serial"; rm -f "$COUNT"
rc=0; out=$(CHECK_NOLOCK=1 scripts/check full 2>&1) || rc=$?
[ $rc -ne 0 ] && echo "$out" | grep -q 'not alone' || fail "control: without the serial line the test should meet the marker ($rc): $out"
echo "ok: check_full_serial_test"
