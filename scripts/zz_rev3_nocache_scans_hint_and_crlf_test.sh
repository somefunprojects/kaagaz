#!/usr/bin/env bash
# Reviewer test (rev3-nocache): SMALL contract bugs:
#   1. scripts/scans:66 remediation message still tells the user to add `"DIR  REASON"`
#      (or `"DIR TestName  REASON"`), the old pre-round-2 syntax that `scripts/check
#      nocache-list` and `scripts/scans nocache` now reject.
#   2. `scripts/check nocache-list` accepts CRLF lines with NO reason (`pkg sub \r\n`,
#      `test guard TestGuard \r\n`, `ok guard/guard_test.go \r\n`), because BSD awk's
#      default FS=" " does not treat `\r` as whitespace (`$3="\r"` satisfies `NF >= 3`).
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
mkdir -p "$R/scripts/internal" "$R/notes" "$R/docs" "$R/sub" "$R/guard"
cp "$ROOT/scripts/check" "$R/scripts/"
cp "$ROOT/scripts/scans" "$R/scripts/scans.copy"
cp "$ROOT/scripts/internal/lock.sh" "$ROOT/scripts/internal/gitenv.sh" "$R/scripts/internal/"
cd "$R"
git init -q -b editor .
printf '# CHECK\n' >notes/CHECK.md
printf 'module example.com/ncsc_%s\n\ngo 1.21\n' "$TAG" >go.mod
printf 'GOOD\n' >docs/README.md
printf 'module example.com/ncsc_%s/sub\n\ngo 1.21\n' "$TAG" >sub/go.mod
cat >sub/doc_test.go <<'EOF'
package sub

import (
	"os"
	"testing"
)

func TestDoc(t *testing.T) { _, _ = os.ReadFile("../docs/README.md") }
EOF
cat >guard/guard_test.go <<'EOF'
package guard

import "testing"

func TestGuard(t *testing.T) {}
EOF
: >scripts/check.nocache
git add . && git commit -q -m base

# 1. Following scripts/scans's own suggested line format must be accepted by nocache-list.
errs=""
rc=0
sout=$(bash scripts/scans.copy nocache 2>&1) || rc=$?
[ $rc -eq 1 ] || fail "expected scans nocache to fail on unlisted sub/doc_test.go: $sout"
hint=$(printf '%s\n' "$sout" | sed -nE 's/.*add "([^"]+)".*/\1/p' | head -1)
[ -n "$hint" ] || fail "scans nocache gave no add \"...\" hint: $sout"
printf '%s\n' "$hint" >scripts/check.nocache
if ! ncl=$(scripts/check nocache-list 2>&1); then
	errs="${errs}scripts/scans suggested '$hint', which scripts/check nocache-list rejects: $ncl\n"
fi

# 2. CRLF lines with no reason must be rejected by nocache-list.
for bad in $'pkg sub \r' $'test guard TestGuard \r' $'ok guard/guard_test.go \r'; do
	printf '%s\n' "$bad" >scripts/check.nocache
	if ncl=$(scripts/check nocache-list 2>&1); then
		errs="${errs}CRLF line with no reason ($(printf '%q' "$bad")) was accepted by nocache-list as: $ncl\n"
	fi
done
[ -z "$errs" ] || fail "$(printf '%b' "$errs")"
echo "zz_rev3_nocache_scans_hint_and_crlf_test: ok"
