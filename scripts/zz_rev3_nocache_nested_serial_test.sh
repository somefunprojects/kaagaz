#!/usr/bin/env bash
# Reviewer test (rev3-nocache): BIG (false green).
# In scripts/check, line 420 stores module-relative paths (`relof`) into userial[$j]
# (e.g. "./subpkg" for repo dir "sub/subpkg" in nested module "sub"). Line 582 then
# passes those module-relative paths to `ipof "$i" "$d"`, which calls `relof` a second
# time; `relof` strips `"$d"` without a "/" boundary (`p=${p#"$d"}`), turning "./subpkg"
# into "./pkg" and "./sub" into ".". `ipof` therefore misses `ncip`, drops `-count=1`,
# and the serial phase runs the `pkg`-listed package's serial test CACHED (false green).
set -eu
unset CHECK_LOCKED CHECK_NOLOCK LOCK KAAGAZ_CHECK_LOCK CHECK_NOCACHE CHECK_SHARD_PKGS CHECK_SHARDS
ROOT=$(cd "$(dirname "$0")/.." && pwd)
. "$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)/internal/gitenv.sh" || exit 2
T=$(mktemp -d)
trap 'chmod -R u+w "$T" 2>/dev/null; rm -rf "$T" 2>/dev/null || :' EXIT
fail() { echo "FAIL: $*"; exit 1; }
export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_SYSTEM=/dev/null GIT_AUTHOR_NAME=t GIT_AUTHOR_EMAIL=t@x GIT_COMMITTER_NAME=t GIT_COMMITTER_EMAIL=t@x
export TMPDIR="$T/tmp"; mkdir -p "$TMPDIR"
export KAAGAZ_CHECK_LOCK="$TMPDIR/kaagaz-check.lock" CHECK_NOLOCK=1
TAG=$(basename "$T" | tr -cd '[:alnum:]')
R="$T/r"
mkdir -p "$R/scripts/internal" "$R/notes" "$R/docs" "$R/p" "$R/sub/subpkg"
cp "$ROOT/scripts/check" "$R/scripts/"
cp "$ROOT/scripts/scans" "$R/scripts/scans.copy"
cp "$ROOT/scripts/internal/lock.sh" "$ROOT/scripts/internal/gitenv.sh" "$R/scripts/internal/"
cd "$R"
git init -q -b editor .
printf '# CHECK\n' >notes/CHECK.md
printf 'module example.com/ncns_%s\n\ngo 1.21\n' "$TAG" >go.mod
printf 'package p\n\nimport "testing"\n\nfunc TestP(t *testing.T) {}\n' >p/p_test.go
printf 'GOOD\n' >docs/README.md
printf 'module example.com/ncns_%s/sub\n\ngo 1.21\n' "$TAG" >sub/go.mod
cat >sub/subpkg/doc_test.go <<'EOF'
package subpkg

import (
	"os"
	"strings"
	"testing"
)

func TestSerialDoc(t *testing.T) {
	b, err := os.ReadFile("../../docs/README.md")
	if err != nil || strings.Contains(string(b), "BROKEN") {
		t.Fatalf("doc broken: %q %v", b, err)
	}
}
EOF
gofmt -w sub/subpkg/doc_test.go
# TestSerialDoc is in check.serial, so nocache_list requires listing its package with `pkg`.
printf 'sub/subpkg TestSerialDoc\n' >scripts/check.serial
printf 'pkg sub/subpkg  reads ../../docs/README.md outside module sub\n' >scripts/check.nocache
git add . && git commit -q -m base
sleep 2.2

sout=$(bash scripts/scans.copy nocache 2>&1) || fail "scans nocache rejected valid pkg+serial config: $sout"
out=$(scripts/check fast 2>&1) || fail "initial check fast failed: $out"

printf 'BROKEN\n' >docs/README.md
rc=0
out=$(scripts/check fast 2>&1) || rc=$?
[ $rc -ne 0 ] && grep -q 'TestSerialDoc' <<<"$out" ||
	fail "nested module subpackage serial test (sub/subpkg) ran cached despite 'pkg sub/subpkg' in check.nocache (false green, exit $rc): $out"
echo "zz_rev3_nocache_nested_serial_test: ok"
