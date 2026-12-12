#!/usr/bin/env bash
# Reviewer test (rev2-nocache): nocache_list's c(p) strips at most one leading
# "./" and one trailing "/". Thus:
#   1. "./  REASON" becomes empty "", silently caching the root package ".";
#   2. "sub//  REASON" becomes "sub/", so ipof produces ".../sub/" and fails to
#      match ulisted, silently caching "sub";
#   3. "././sub  REASON" becomes "./sub", which check runs uncached while scans
#      rejects.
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
mkdir -p "$R/scripts/internal" "$R/notes" "$R/sub" "$R/pkg"
cp "$ROOT/scripts/check" "$R/scripts/"
cp "$ROOT/scripts/scans" "$R/scripts/scans.copy"
cp "$ROOT/scripts/internal/lock.sh" "$ROOT/scripts/internal/gitenv.sh" "$R/scripts/internal/"
cd "$R"
git init -q -b editor .
printf '# CHECK\n' >notes/CHECK.md
printf 'module example.com/ncpc_%s\n\ngo 1.21\n' "$TAG" >go.mod
printf 'package pkg\n\nfunc Ok() {}\n' >pkg/ok.go
cat >sub/guard_test.go <<'EOF'
package sub

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestSubGuard(t *testing.T) {
	_ = t.TempDir()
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
gofmt -w sub/guard_test.go
printf 'sub//  go list ../pkg\n' >scripts/check.nocache
git add . && git commit -q -m base
sleep 2.2

if sout=$(bash scripts/scans.copy nocache 2>&1); then
	out=$(scripts/check fast 2>&1) || fail "initial check fast failed: $out"
	printf 'package pkg\n\nfunc Bad() { /* FORBIDDEN */ }\n' >pkg/bad.go
	rc=0
	out=$(scripts/check fast 2>&1) || rc=$?
	[ $rc -ne 0 ] && grep -q 'TestSubGuard' <<<"$out" ||
		fail "'sub//' passed scans ($sout) yet check fast ran sub cached (false green, exit $rc): $out"
fi

# ./ must normalize to "P ." (or be rejected), never emit empty "P ".
printf './  go list ./pkg\n' >scripts/check.nocache
if ncl=$(scripts/check nocache-list 2>&1); then
	grep -qx 'P \.' <<<"$ncl" || fail "'./' cleaned to empty/wrong record in nocache-list: $(printf '%q' "$ncl")"
fi
echo "zz_rev2_nocache_path_clean_test: ok"
