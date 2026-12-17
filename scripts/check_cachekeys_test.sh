#!/usr/bin/env bash
# Self-contained test of scripts/check's cache-key and shard-binning fixes:
#  1. go vet runs once, without -trimpath (restated 2026-12-17, mach/vet-untrimmed: was (d), vet kept -trimpath; under it
#     the cgo output came from the shared cache naming a removed checkout, three false reds);
#  2. (b) serialre, quarre, and shard -run order are byte-identical across locales (LC_ALL=C vs en_US.UTF-8);
#  4. (e) serial tests are filtered out before shard binning (heavy serial weight does not skew shards),
#         and a sharded package containing only serial tests runs cleanly in the serial phase.
set -eu
unset CHECK_LOCKED CHECK_NOLOCK LOCK KAAGAZ_CHECK_LOCK CHECK_NOCACHE CHECK_SHARD_PKGS CHECK_SHARDS CHECK_FAILFAST CHECK_JOBS CHECK_P
ROOT=$(cd "$(dirname "$0")/.." && pwd)
. "$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)/internal/gitenv.sh" || exit 2
REAL_GO=$(command -v go)
T=$(mktemp -d)
trap 'chmod -R u+w "$T" 2>/dev/null || :; rm -rf "$T" 2>/dev/null || :' EXIT
fail() { echo "FAIL: $*"; exit 1; }

export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_SYSTEM=/dev/null GIT_AUTHOR_NAME=t GIT_AUTHOR_EMAIL=t@x GIT_COMMITTER_NAME=t GIT_COMMITTER_EMAIL=t@x
export HOME="$T/home"
export TMPDIR="$T/caller-tmp"
export GOLOG="$T/go.log"
export REAL_GO
mkdir -p "$HOME" "$TMPDIR" "$T/bin"

cat >"$T/bin/go" <<'SH'
#!/bin/sh
if [ "${1:-}" = test ] || [ "${1:-}" = vet ]; then
	printf '%s\tTMP=%s\tGOFLAGS=%s\tARGS=%s\n' "$1" "${TMPDIR:-}" "${GOFLAGS:-}" "$*" >>"$GOLOG"
fi
exec "$REAL_GO" "$@"
SH
chmod +x "$T/bin/go"
export PATH="$T/bin:$PATH"

TAG=$(basename "$T" | tr -cd '[:alnum:]')
R="$T/repo"
git init -q -b editor "$R"
cd "$R" || exit 2
mkdir -p scripts/internal notes ui embed ok
cp "$ROOT/scripts/check" scripts/
cp "$ROOT/scripts/internal/lock.sh" "$ROOT/scripts/internal/gitenv.sh" scripts/internal/
printf 'module example.com/ck_%s\n\ngo 1.21\n' "$TAG" >go.mod

cat >ui/ui_test.go <<'GO'
package ui

import "testing"

func TestHeavySerial(t *testing.T) {}
func TestP1(t *testing.T)          {}
func TestP2(t *testing.T)          {}
func Test_a(t *testing.T)          {}
func TestB(t *testing.T)           {}
GO

cat >embed/embed_test.go <<'GO'
package embed

import "testing"

func TestOnlySerial1(t *testing.T) {}
func TestOnlySerial2(t *testing.T) {}
GO

cat >ok/ok_test.go <<'GO'
package ok

import (
	"os"
	"testing"
)

func TestOk(t *testing.T) {}
func TestFailWhenAsked(t *testing.T) {
	if os.Getenv("FAIL_OK") != "" {
		t.Fatal("asked")
	}
}
GO

cat >scripts/check.serial <<'S'
ui TestHeavySerial
ui Test_a
ui TestB
embed TestOnlySerial1
embed TestOnlySerial2
S

cat >scripts/check.quarantine <<'Q'
ok TestQ_a
ok TestQB
Q

cat >scripts/check.weights <<'W'
ui TestHeavySerial 104.8
ui TestP1 1.0
ui TestP2 1.0
ui Test_a 1.0
ui TestB 1.0
W

gofmt -w ui/ui_test.go embed/embed_test.go ok/ok_test.go
git add . && git commit -q -m base

# 1 + 4. Locked run (CHECK_LOCKED=1, no CHECK_NOLOCK/KAAGAZ_CHECK_LOCK):
#        - runs go vet without -trimpath
#        - filters serial tests before binning (TestHeavySerial absent; TestP1 and TestP2 in separate shards)
#        - embed with only serial tests runs cleanly in serial phase with no whole-shard job
: >"$GOLOG"
rc=0
out=$(CHECK_LOCKED=1 CHECK_SHARD_PKGS="ui embed" CHECK_SHARDS=2 CHECK_JOBS=2 CHECK_NOCACHE=1 scripts/check fast 2>&1) || rc=$?
[ $rc -eq 0 ] || fail "1: locked run failed ($rc): $out"

vet_line=$(grep '^vet	' "$GOLOG" | head -1)
[ -n "$vet_line" ] || fail "1: go vet did not run: $(cat "$GOLOG")"
printf '%s\n' "$vet_line" | grep -q 'trimpath' && fail "1: go vet ran with -trimpath: $vet_line"

ui_shards=$(grep '^test	.* ./ui$' "$GOLOG" | grep ' -run ' | grep -v ' -p 1 ' || :)
[ "$(printf '%s\n' "$ui_shards" | grep -c .)" = 2 ] || fail "4: expected 2 ui shards (1 test each), got:\n$ui_shards"
printf '%s\n' "$ui_shards" | sed 's/.* -run //' | grep -q 'TestHeavySerial' && fail "4: serial test leaked into shard -run: $ui_shards"
s1=$(printf '%s\n' "$ui_shards" | sed -n '1p')
s2=$(printf '%s\n' "$ui_shards" | sed -n '2p')
{ printf '%s\n' "$s1" | grep -q '\^(TestP1)\$' && printf '%s\n' "$s2" | grep -q '\^(TestP2)\$'; } ||
	{ printf '%s\n' "$s1" | grep -q '\^(TestP2)\$' && printf '%s\n' "$s2" | grep -q '\^(TestP1)\$'; } ||
	fail "4: heavy serial weight skewed shards (expected 1 test per shard):\n$ui_shards"
grep '^test	.* ./embed$' "$GOLOG" | grep -v ' -list ' | grep -qv ' -run \^(' && fail "4: serial-only embed ran a whole-package shard:\n$(cat "$GOLOG")"
grep -q '^test	.* -p 1 -run \^(' "$GOLOG" || fail "4: serial phase did not run:\n$(cat "$GOLOG")"
rm -f notes/CHECK.md

# 2. Locale invariance: shard -run and serial -run are byte-identical under C and en_US.UTF-8.
run_locale() {
	: >"$GOLOG"
	LC_ALL="$1" CHECK_NOLOCK=1 CHECK_SHARD_PKGS=ui CHECK_SHARDS=2 CHECK_JOBS=2 CHECK_NOCACHE=1 scripts/check fast >/dev/null 2>&1 || fail "2 ($1): check failed"
	rm -f notes/CHECK.md
	grep '^test	.* -run ' "$GOLOG" | sed 's/.*ARGS=//' | sort
}
args_c=$(run_locale C)
args_utf8=$(run_locale en_US.UTF-8)
[ "$args_c" = "$args_utf8" ] || fail "2: locale changed go test args:\n--- C ---\n$args_c\n--- en_US.UTF-8 ---\n$args_utf8"

echo "ok: check_cachekeys_test"
