#!/usr/bin/env bash
# Reviewer test (rev-nocache): scripts/check fast with flags (such as `-v ./guard`
# or `-run TestGuard ./guard`) sets verbatim=1 and leaves listed="", bypassing
# scripts/check.nocache so listed tests run cached and return a false green.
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
cp "$ROOT/scripts/internal/lock.sh" "$ROOT/scripts/internal/gitenv.sh" "$R/scripts/internal/"
cd "$R"
git init -q -b editor .
printf '# CHECK\n' >notes/CHECK.md
printf 'module example.com/ncp_%s\n\ngo 1.21\n' "$TAG" >go.mod
printf 'package pkg\n\nfunc Ok() {}\n' >pkg/ok.go
cat >guard/guard_test.go <<'EOF'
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
gofmt -w guard/guard_test.go
printf 'pkg guard  go list ../pkg\n' >scripts/check.nocache
git add . && git commit -q -m base
sleep 2.2

out=$(scripts/check fast -v ./guard 2>&1) || fail "initial part run failed: $out"
printf 'package pkg\n\nfunc Bad() { /* FORBIDDEN */ }\n' >pkg/bad.go
rc=0
out=$(scripts/check fast -v ./guard 2>&1) || rc=$?
[ $rc -ne 0 ] && grep -q 'TestGuard' <<<"$out" ||
	fail "scripts/check fast -v ./guard reused cached PASS on broken pkg/bad.go (exit $rc): $out"
echo "zz_rev_nocache_part_flags_test: ok"
