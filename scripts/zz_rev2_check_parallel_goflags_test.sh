#!/usr/bin/env bash
# Reviewer (guard-par6-xs, rev2, SMALL): scripts/check overrides a caller's -parallel in GOFLAGS
# with -parallel=6 whenever GOFLAGS uses valid Go GOFLAGS syntax other than an ASCII space before a
# bare flag token (tab-separated, or single-/double-quoted as accepted by Go's quoted.Split).
# Because scripts/check only matches literal " -parallel=" and appends " -parallel=6" at the end,
# Go's last-flag-wins rule replaces the caller's value with 6.
# Hermetic: temp Go module, own TMPDIR, no real repo or lock touched.
set -eu
unset CHECK_LOCKED CHECK_NOLOCK LOCK KAAGAZ_CHECK_LOCK KAAGAZ_LAND_LOG KAAGAZ_LAND_RUNS \
	CHECK_SHARDS CHECK_SHARD_PKGS CHECK_JOBS CHECK_P CHECK_SHARD_TIMEOUT CHECK_FAILFAST \
	CHECK_FAILFAST_GRACE CHECK_NOCACHE GOFLAGS
ROOT=$(cd "$(dirname "$0")/.." && pwd)
. "$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)/internal/gitenv.sh" || exit 2
export GOROOT="${GOROOT:-$(go env GOROOT)}"
T=$(mktemp -d)
trap 'rm -rf "$T" 2>/dev/null || :' EXIT
export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_SYSTEM=/dev/null GIT_AUTHOR_NAME=t GIT_AUTHOR_EMAIL=t@x GIT_COMMITTER_NAME=t GIT_COMMITTER_EMAIL=t@x
export TMPDIR="$T/tmp"; mkdir -p "$TMPDIR"
export KAAGAZ_CHECK_LOCK="$TMPDIR/kaagaz-check.lock" KAAGAZ_LAND_RUNS="$TMPDIR/land-runs.log"
fails=0
fail() { echo "FAIL: $*"; fails=$((fails + 1)); }

R="$T/repo"
git init -q -b editor "$R"
mkdir -p "$R/scripts/internal" "$R/notes" "$R/okpkg"
cp "$ROOT/scripts/check" "$R/scripts/"
cp "$ROOT/scripts/internal/lock.sh" "$ROOT/scripts/internal/gitenv.sh" "$R/scripts/internal/"
printf 'module sandbox\n\ngo 1.21\n' >"$R/go.mod"
cat >"$R/okpkg/par_test.go" <<EOF
package okpkg

import (
	"flag"
	"os"
	"testing"
)

func TestRecordParallel(t *testing.T) {
	f := flag.Lookup("test.parallel")
	if err := os.WriteFile("$T/par.txt", []byte(f.Value.String()), 0o644); err != nil {
		t.Fatal(err)
	}
}
EOF
git -C "$R" add . && git -C "$R" commit -q -m init

check_par() {
	local name=$1 want=$2 goflags=$3 rc=0 out got
	rm -f "$T/par.txt"
	out=$(cd "$R" && GOWORK=off GOFLAGS="$goflags" CHECK_NOCACHE=1 CHECK_NOLOCK=1 bash scripts/check fast ./okpkg 2>&1) || rc=$?
	if [ $rc -ne 0 ]; then
		fail "$name: scripts/check exited $rc: $out"
		return
	fi
	got=$(cat "$T/par.txt" 2>/dev/null || echo "<missing>")
	[ "$got" = "$want" ] || fail "$name: want -test.parallel=$want, got $got"
}

# Sanity: default adds -parallel=6, and space-separated caller -parallel=2 wins.
check_par "default empty GOFLAGS" 6 ""
check_par "space-separated -parallel=2" 2 "-trimpath -parallel=2"

# Bug: valid GOFLAGS syntax accepted by go test, but overridden by scripts/check's appended -parallel=6.
check_par "tab-separated -parallel=2" 2 $'-trimpath\t-parallel=2'
check_par "single-quoted '-parallel=2'" 2 "'-parallel=2'"
check_par "double-quoted \"-parallel=2\"" 2 '"-parallel=2"'

[ $fails = 0 ] || { echo "zz_rev2_check_parallel_goflags_test: FAIL ($fails)"; exit 1; }
echo "zz_rev2_check_parallel_goflags_test: PASS"
