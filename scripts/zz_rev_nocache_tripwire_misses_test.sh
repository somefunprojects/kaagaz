#!/usr/bin/env bash
# Reviewer test (rev-nocache): tripwire (scripts/scans nocache) misses beyond the
# written misses in scripts/check.nocache:
#   1. exec.CommandContext(t.Context(), "go", ...) — only literal `ctx` is matched
#   2. filepath.Join(".", "..", "..", ...) — Join regex requires ".." as 1st arg
#   3. filepath.Abs("") + filepath.Dir in a nested module — only "." is matched
#   4. raw backtick string `../docs/README.md` in a nested module — only "..." matched
# Also checks zero false red on today's tree.
set -eu
ROOT=$(cd "$(dirname "$0")/.." && pwd)
. "$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)/internal/gitenv.sh" || exit 2
fail() { echo "FAIL: $*"; exit 1; }

# No false red on today's tree.
(cd "$ROOT" && bash scripts/scans nocache >/dev/null) || fail "false red on today's tree"

T=$(mktemp -d)
trap 'rm -rf "$T" 2>/dev/null || :' EXIT
export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_SYSTEM=/dev/null GIT_AUTHOR_NAME=t GIT_AUTHOR_EMAIL=t@x GIT_COMMITTER_NAME=t GIT_COMMITTER_EMAIL=t@x
R="$T/r"
mkdir -p "$R/scripts/internal" "$R/p" "$R/sub" "$R/sub2" "$R/sub3"
cp "$ROOT/scripts/scans" "$R/scripts/"
cp "$ROOT/scripts/internal/gitenv.sh" "$R/scripts/internal/"
cd "$R"
git init -q -b editor .
: >scripts/check.nocache
printf 'module example.com/tw\n\ngo 1.21\n' >go.mod
printf 'module example.com/tw/sub\n\ngo 1.21\n' >sub/go.mod
printf 'module example.com/tw/sub2\n\ngo 1.21\n' >sub2/go.mod
printf 'module example.com/tw/sub3\n\ngo 1.21\n' >sub3/go.mod

cat >p/ctx_test.go <<'EOF'
package p

import (
	"os/exec"
	"testing"
)

func TestTContext(t *testing.T) {
	_ = exec.CommandContext(t.Context(), "go", "list", "../other").Run()
}
EOF

cat >p/join_test.go <<'EOF'
package p

import (
	"os"
	"path/filepath"
	"testing"
)

func TestJoinClimbing(t *testing.T) {
	_, _ = os.ReadFile(filepath.Join(".", "..", "..", "outside.txt"))
}
EOF

cat >sub2/abs_empty_test.go <<'EOF'
package sub2

import (
	"os"
	"path/filepath"
	"testing"
)

func TestAbsEmpty(t *testing.T) {
	here, _ := filepath.Abs("")
	_, _ = os.ReadFile(filepath.Join(filepath.Dir(here), "outside.txt"))
}
EOF

cat >sub3/raw_backtick_test.go <<'EOF'
package sub3

import (
	"os"
	"testing"
)

func TestRawLiteral(t *testing.T) {
	_, _ = os.ReadFile(`../outside.txt`)
}
EOF

git add . && git commit -q -m base

rc=0
sout=$(bash scripts/scans nocache 2>&1) || rc=$?
missed=""
for f in p/ctx_test.go p/join_test.go sub2/abs_empty_test.go sub3/raw_backtick_test.go; do
	grep -q "^$f: " <<<"$sout" || missed="${missed:+$missed, }$f"
done
[ -z "$missed" ] || fail "tripwire missed: $missed (exit $rc): $sout"
echo "zz_rev_nocache_tripwire_misses_test: ok"
