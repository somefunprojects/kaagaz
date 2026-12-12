#!/usr/bin/env bash
# Reviewer test (rev2-nocache): a package line in scripts/check.nocache whose
# REASON starts with an English word matching /^(Test|Example|Fuzz)[[:alnum:]_]*$/
# (such as "Testing", "Tests", "Examples", "Fuzzing") is misclassified by
# `scripts/check nocache-list` as a single-test record `T PKG Testing` instead of
# `P PKG`. Neither `scripts/check` nor `scripts/scans` rejects it, and `check fast`
# runs the package cached (false green) when inputs outside its binary break.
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
mkdir -p "$R/scripts/internal" "$R/notes" "$R/agentpkg" "$R/extpkg"
cp "$ROOT/scripts/check" "$R/scripts/"
cp "$ROOT/scripts/scans" "$R/scripts/scans.copy"
cp "$ROOT/scripts/internal/lock.sh" "$ROOT/scripts/internal/gitenv.sh" "$R/scripts/internal/"
cd "$R"
git init -q -b editor .
printf '# CHECK\n' >notes/CHECK.md
printf 'module example.com/nctw_%s\n\ngo 1.21\n' "$TAG" >go.mod
printf 'package extpkg\n\nfunc Ok() {}\n' >extpkg/ok.go
cat >agentpkg/agent_test.go <<'EOF'
package agentpkg

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestAgentBuild(t *testing.T) {
	out, err := exec.Command("go", "list", "-f", "{{.Dir}}:{{join .GoFiles \",\"}}", "../extpkg/...").Output()
	if err != nil {
		t.Fatal(err)
	}
	_ = t.TempDir()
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
gofmt -w agentpkg/agent_test.go
# Package-level entry whose REASON begins with "Testing" (not a Go test name).
printf 'agentpkg  Testing build of extpkg\n' >scripts/check.nocache
git add . && git commit -q -m base
sleep 2.2

if sout=$(bash scripts/scans.copy nocache 2>&1); then
	# scans accepted the entry; check fast must run agentpkg uncached.
	out=$(scripts/check fast 2>&1) || fail "initial check fast failed: $out"
	printf 'package extpkg\n\nfunc Bad() { /* FORBIDDEN */ }\n' >extpkg/bad.go
	rc=0
	out=$(scripts/check fast 2>&1) || rc=$?
	[ $rc -ne 0 ] && grep -q 'TestAgentBuild' <<<"$out" ||
		fail "scans nocache passed ($sout) on 'agentpkg  Testing ...', yet check fast reused cached PASS after extpkg broke (exit $rc): $out"
fi
echo "zz_rev2_nocache_reason_testword_test: ok"
