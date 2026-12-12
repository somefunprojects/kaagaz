#!/usr/bin/env bash
# Reviewer test (rev3-nocache): BIG (false green + TestMain run twice).
# nocache_list (`index(l, "func " n "(") == 1` with `/^(Test|Example|Fuzz)[[:alnum:]_]*$/`)
# and scripts/scans accept non-test functions that Go's `-run`/`-skip` never treat as tests:
#   1. `TestMain(m *testing.M)`: `-skip '^(TestMain)$'` skips nothing (real tests in the file
#      run cached -> false green), while `ncphase` runs `TestMain` a second time with
#      `[no tests to run]`, and `scripts/scans` sets `cov=1` for the whole file.
#   2. Lowercase `Testhelper` (not a Go test) and `func TestFake(` inside a raw string literal:
#      both are accepted by nocache-list and silence `scripts/scans` while running zero tests.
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
printf 'module example.com/ncnt_%s\n\ngo 1.21\n' "$TAG" >go.mod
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

const rawFixture = `
func TestInRawString(t *testing.T) {}
`

func Testhelper() {}

func TestMain(m *testing.M) {
	if p := os.Getenv("TESTMAIN_LOG"); p != "" {
		f, _ := os.OpenFile(p, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
		if f != nil {
			_, _ = f.WriteString("ran\n")
			_ = f.Close()
		}
	}
	os.Exit(m.Run())
}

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
git add . && git commit -q -m base
sleep 2.2

# 1. TestMain must be refused (or must not both run twice and leave TestGuard cached).
errs=""
printf 'test guard TestMain  go list ../pkg\n' >scripts/check.nocache
if sout=$(bash scripts/scans.copy nocache 2>&1); then
	log="$T/testmain.log"
	out=$(TESTMAIN_LOG="$log" scripts/check fast 2>&1) || fail "initial check fast failed: $out"
	runs=$(wc -l <"$log" | tr -d ' ')
	[ "$runs" -eq 1 ] || errs="${errs}TestMain accepted by scans ($sout) and ran $runs times (want 1)\n"
	printf 'package pkg\n\nfunc Bad() { /* FORBIDDEN */ }\n' >pkg/bad.go
	rc=0
	out=$(scripts/check fast 2>&1) || rc=$?
	[ $rc -ne 0 ] && grep -q 'TestGuard' <<<"$out" ||
		errs="${errs}test guard TestMain passed scans ($sout) yet TestGuard ran cached (false green, exit $rc)\n"
fi

# 2. Lowercase Testhelper and raw-string func TestInRawString are not runnable Go tests.
rm -f pkg/bad.go
for bad in 'test guard Testhelper  not a Go test' 'test guard TestInRawString  inside backtick string'; do
	printf '%s\n' "$bad" >scripts/check.nocache
	if ncl=$(scripts/check nocache-list 2>&1); then
		errs="${errs}non-test entry '$bad' was accepted by nocache-list as: $ncl\n"
	fi
done
[ -z "$errs" ] || fail "$(printf '%b' "$errs")"
echo "zz_rev3_nocache_non_test_func_test: ok"
