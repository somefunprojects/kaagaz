#!/usr/bin/env bash
# Reviewer test (BIG): prepending all killed-* lines before $failed pushes a real failing test
# out of scripts/land's grep -A8 window.
#
# scripts/check:957 unconditionally puts every killed-* line ahead of $failed:
#   failed=$(cat "$sd"/killed-* 2>/dev/null; printf '%s\n' "$failed")
# scripts/land:765 displays a red check via:
#   grep -A8 -E 'what failed|^scans: .* FAIL|^stopped after first failure' "$keep" | cut -c1-300
# When a real test fails (b: TestB) and 8 shards are killed (ui defaults to 8 shards), all 8 kill
# lines occupy lines 1..8 after `what failed (9):`, pushing `b: TestB` (line 9) and `first failure:`
# completely out of land's -A8 red lines.
#
# Hermetic: throwaway module, stand-in `go`, own TMPDIR.
set -eu
unset CHECK_LOCKED CHECK_NOLOCK LOCK KAAGAZ_CHECK_LOCK CHECK_SHARDS CHECK_JOBS CHECK_P CHECK_SHARD_TIMEOUT CHECK_FAILFAST CHECK_FAILFAST_GRACE CHECK_SHARD_PKGS
ROOT=$(cd "$(dirname "$0")/.." && pwd)
. "$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)/internal/gitenv.sh" || exit 2
T=$(mktemp -d)
cleanup() { chmod -R u+w "$T" 2>/dev/null || :; rm -rf "$T" 2>/dev/null || :; }
trap cleanup EXIT

export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_SYSTEM=/dev/null GIT_AUTHOR_NAME=t GIT_AUTHOR_EMAIL=t@x GIT_COMMITTER_NAME=t GIT_COMMITTER_EMAIL=t@x
export TMPDIR="$T/tmp"
mkdir -p "$TMPDIR" "$T/bin"
REALGO=$(command -v go)
export REALGO GOROOT="${GOROOT:-$("$REALGO" env GOROOT)}"

cat >"$T/bin/go" <<'SH'
#!/usr/bin/env bash
if [ "${1:-}" = test ] && [ -n "${KILLGO:-}" ] && [[ " $* " =~ $KILLGO ]]; then
	kill -KILL $$
fi
exec "$REALGO" "$@"
SH
chmod +x "$T/bin/go"

export PATH="$T/bin:$PATH" CHECK_NOLOCK=1 CHECK_NOCACHE=1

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

import "testing"

func TestU1(t *testing.T) {}
func TestU2(t *testing.T) {}
func TestU3(t *testing.T) {}
func TestU4(t *testing.T) {}
func TestU5(t *testing.T) {}
func TestU6(t *testing.T) {}
func TestU7(t *testing.T) {}
func TestU8(t *testing.T) {}
GO
git add . && git commit -q -m x

landred() { grep -A8 -E 'what failed|^scans: .* FAIL|^stopped after first failure' <<<"$1" | cut -c1-300; }

# Setup check: plain red (no kills) shows b: TestB in land's -A8 window.
rm -f notes/CHECK.md
rc=0
setup_out=$(FAILB=1 CHECK_SHARD_PKGS=ui CHECK_SHARDS=8 CHECK_JOBS=9 CHECK_FAILFAST=0 scripts/check fast 2>&1) || rc=$?
if [ "$rc" != 1 ] || ! landred "$setup_out" | grep -q '^  b: TestB$'; then
	echo "SETUP FAIL: plain red did not show b: TestB in landred (rc=$rc): $setup_out"
	exit 2
fi
echo "setup check: PASS (plain red shows b: TestB in land -A8 window)"

# Bug check: b: TestB fails AND all 8 ui shards are killed; b: TestB is in full `what failed (9):`
# yet pushed out of land's -A8 window by the 8 prepended kill lines.
rm -f notes/CHECK.md
rc=0
out=$(FAILB=1 KILLGO=' -run \^\(TestU[1-8]\)\$ ' CHECK_SHARD_PKGS=ui CHECK_SHARDS=8 CHECK_JOBS=9 CHECK_FAILFAST=0 scripts/check fast 2>&1) || rc=$?
if [ "$rc" != 1 ] || ! grep -q '^  b: TestB$' <<<"$out"; then
	echo "SETUP FAIL: TestB did not fail in combined run (rc=$rc): $out"
	exit 2
fi
red=$(landred "$out")
if ! grep -q '^  b: TestB$' <<<"$red"; then
	echo "FAIL: real failing test 'b: TestB' was pushed out of land's -A8 window by kill lines:"
	printf '%s\n' "$red"
	echo "zz_rev_killnamed_land_window_test: FAIL"
	exit 1
fi
echo "zz_rev_killnamed_land_window_test: PASS"
