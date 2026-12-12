#!/usr/bin/env bash
# Reviewer test (rev3-nocache): BIG (false green on Unicode filename).
# Both scripts/check (`nocache_list`) and scripts/scans (`nocachewire`) invoke
# `git ls-files -co` without `-c core.quotepath=false` (whereas `testfiles()` uses `-z`,
# which disables quoting). With git's default `core.quotepath=true`, a non-ASCII test file
# such as `guard/café_test.go` is emitted quoted (`"guard/caf\303\251_test.go"`):
#   1. `scripts/scans nocache` fails to open the quoted path and exits 0 (misses the hole),
#      letting `scripts/check fast` return a cached false green when `../pkg` breaks;
#   2. `scripts/check nocache-list` rejects `test guard TestGuard  reason` and
#      `ok guard/café_test.go  reason` because its lookup tables hold the quoted path.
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
mkdir -p "$R/scripts/internal" "$R/notes" "$R/guard" "$R/pkg"
cp "$ROOT/scripts/check" "$R/scripts/"
cp "$ROOT/scripts/scans" "$R/scripts/scans.copy"
cp "$ROOT/scripts/internal/lock.sh" "$ROOT/scripts/internal/gitenv.sh" "$R/scripts/internal/"
cd "$R"
git init -q -b editor .
printf '# CHECK\n' >notes/CHECK.md
printf 'module example.com/ncu8_%s\n\ngo 1.21\n' "$TAG" >go.mod
printf 'package pkg\n\nfunc Ok() {}\n' >pkg/ok.go
cat >'guard/café_test.go' <<'EOF'
package guard

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestGuard(t *testing.T) {
	out, err := exec.Command("go", "list", "-f", "{{.Dir}}:{{join .GoFiles \",\"}}", "../pkg/...").Output()
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		dir, files, _ := strings.Cut(line, ":")
		for _, f := range strings.Split(files, ",") {
			b, err := os.ReadFile(filepath.Join(dir, f))
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(string(b), "FORBIDDEN") {
				t.Fatalf("forbidden in %s", f)
			}
		}
	}
}
EOF
gofmt -w 'guard/café_test.go'
: >scripts/check.nocache
git add . && git commit -q -m base
sleep 2.2

# 1. Unlisted guard/café_test.go must be caught by the tripwire, not silently missed.
if sout=$(bash scripts/scans.copy nocache 2>&1); then
	out=$(scripts/check fast 2>&1) || fail "initial check fast failed: $out"
	printf 'package pkg\n\nfunc Bad() { /* FORBIDDEN */ }\n' >pkg/bad.go
	rc=0
	out=$(scripts/check fast 2>&1) || rc=$?
	[ $rc -ne 0 ] && grep -q 'TestGuard' <<<"$out" ||
		fail "tripwire silently missed guard/café_test.go ($sout) and check fast returned cached false green (exit $rc): $out"
fi

# 2. Even when listed, nocache-list must find TestGuard inside guard/café_test.go.
printf 'ok guard/café_test.go  go list ../pkg\n' >scripts/check.nocache
ncl=$(scripts/check nocache-list 2>&1) || fail "nocache-list rejected TestGuard in guard/café_test.go: $ncl"
grep -qx 'O guard/café_test.go' <<<"$ncl" || fail "unexpected nocache-list output: $ncl"
echo "zz_rev3_nocache_unicode_path_test: ok"
