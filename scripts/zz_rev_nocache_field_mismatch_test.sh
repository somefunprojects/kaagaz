#!/usr/bin/env bash
# Reviewer test (rev-nocache): scripts/scans (nocachewire) and scripts/check disagree
# on a 1-field package line (`PKG` with no reason) in scripts/check.nocache.
# nocachewire puts `f[1]` into `pk` without checking NF >= 2 and exits 0, while
# scripts/check requires NF >= 2 (`NF >= 2 && $1 != "ok" && $2 !~ t`) and silently
# ignores the line, running the package cached (false green).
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
mkdir -p "$R/scripts/internal" "$R/notes" "$R/docs" "$R/p" "$R/sub"
cp "$ROOT/scripts/check" "$R/scripts/"
cp "$ROOT/scripts/scans" "$R/scripts/scans.copy"
cp "$ROOT/scripts/internal/lock.sh" "$ROOT/scripts/internal/gitenv.sh" "$R/scripts/internal/"
cd "$R"
git init -q -b editor .
printf '# CHECK\n' >notes/CHECK.md
printf 'module example.com/ncf_%s\n\ngo 1.21\n' "$TAG" >go.mod
printf 'package p\n\nimport "testing"\n\nfunc TestP(t *testing.T) {}\n' >p/p_test.go
printf 'GOOD\n' >docs/README.md
printf 'module example.com/ncf_%s/sub\n\ngo 1.21\n' "$TAG" >sub/go.mod
cat >sub/doc_test.go <<'EOF'
package sub

import (
	"os"
	"strings"
	"testing"
)

func TestDoc(t *testing.T) {
	b, err := os.ReadFile("../docs/README.md")
	if err != nil || strings.Contains(string(b), "BROKEN") {
		t.Fatalf("doc broken: %q %v", b, err)
	}
}
EOF
gofmt -w sub/doc_test.go
# A 1-field line (forgot reason): either scans must reject it or check must honour it.
printf 'sub\n' >scripts/check.nocache
git add . && git commit -q -m base
sleep 2.2

if sout=$(bash scripts/scans.copy nocache 2>&1); then
	# scans accepted the line; check fast must not run sub cached.
	out=$(scripts/check fast 2>&1) || fail "initial check fast failed: $out"
	printf 'BROKEN\n' >docs/README.md
	rc=0
	out=$(scripts/check fast 2>&1) || rc=$?
	[ $rc -ne 0 ] && grep -q 'TestDoc' <<<"$out" ||
		fail "scans nocache passed on 1-field 'sub' ($sout), yet check fast reused cached PASS after ../docs broke (exit $rc): $out"
fi
echo "zz_rev_nocache_field_mismatch_test: ok"
