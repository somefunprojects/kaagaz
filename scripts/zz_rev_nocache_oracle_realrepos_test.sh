#!/usr/bin/env bash
# Reviewer test (rev-nocache): review/changeset/zz_review3_oracle_test.go is marked
# `ok` in scripts/check.nocache for its `"../../../outside"` symlink string, but
# TestZZReview3Oracle_RealRepos in that same file does not skip under -short, reads
# `filepath.Join(wd, "..", "..", "refs")` and runs `exec.Command("cp", "-Rc", src, top)`
# on refs/golang_tools and refs/helix-editor_helix (separate git repos/modules).
# Go's test cache tracks only the os.Stat on refs/<name>/.git, not files inside
# refs/<name>/ copied by cp, causing a cached false green when refs/ changes.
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
mkdir -p "$R/scripts/internal" "$R/notes" "$R/review/changeset" "$R/refs/golang_tools/.git"
cp "$ROOT/scripts/check" "$R/scripts/"
cp "$ROOT/scripts/internal/lock.sh" "$ROOT/scripts/internal/gitenv.sh" "$R/scripts/internal/"
cd "$R"
git init -q -b editor .
printf '# CHECK\n' >notes/CHECK.md
printf 'module example.com/nco_%s\n\ngo 1.21\n' "$TAG" >go.mod
printf 'GOOD\n' >refs/golang_tools/file.txt
cat >review/changeset/zz_review3_oracle_test.go <<'EOF'
package changeset_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestZZReview3Oracle_RealRepos(t *testing.T) {
	wd, _ := os.Getwd()
	refs := filepath.Join(wd, "..", "..", "refs")
	src := filepath.Join(refs, "golang_tools")
	if _, err := os.Stat(filepath.Join(src, ".git")); err != nil {
		t.Skip("not present")
	}
	top := filepath.Join(t.TempDir(), "r")
	if out, err := exec.Command("cp", "-Rc", src, top).CombinedOutput(); err != nil {
		t.Fatalf("cp: %v: %s", err, out)
	}
	b, err := os.ReadFile(filepath.Join(top, "file.txt"))
	if err != nil || strings.Contains(string(b), "BROKEN") {
		t.Fatalf("refs copy broken: %q %v", b, err)
	}
}
EOF
gofmt -w review/changeset/zz_review3_oracle_test.go
# Mirror the repo's scripts/check.nocache exemption on zz_review3_oracle_test.go.
grep -E '^pkg review/changeset ' "$ROOT/scripts/check.nocache" >scripts/check.nocache
git add notes go.mod scripts review/changeset/zz_review3_oracle_test.go && git commit -q -m base
sleep 2.2

check() { local rc=0; out=$(scripts/check fast 2>&1) || rc=$?; return $rc; }

check || fail "initial run failed: $out"
# Mutate a file inside refs/golang_tools without changing refs/golang_tools/.git's own mtime.
printf 'BROKEN\n' >refs/golang_tools/file.txt
rc=0
check || rc=$?
[ $rc -ne 0 ] && grep -q 'TestZZReview3Oracle_RealRepos' <<<"$out" ||
	fail "scripts/check.nocache on this repo lets TestZZReview3Oracle_RealRepos pass from Go's cache after refs/ changes (exit $rc): $out"
echo "zz_rev_nocache_oracle_realrepos_test: ok"
