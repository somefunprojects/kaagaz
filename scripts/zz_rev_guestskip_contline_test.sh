#!/usr/bin/env bash
# Reviewer test (BIG, false green): a continuation line of a multi-line skip message that begins
# with "<file>.go:<line>: manager ruling YYYY-MM-DD: ..." (indented 8+ spaces, as Go's testing
# package prints for multi-line t.Skip / t.Skipf("child skipped:\n%s", out)) must NOT overwrite
# the test's first skip line and turn an unruled skip into a RULED SKIP / PASS.
set -eu
unset CHECK_LOCKED CHECK_NOLOCK LOCK KAAGAZ_CHECK_LOCK CHECK_SHARDS
ROOT=$(cd "$(dirname "$0")/.." && pwd)
. "$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)/internal/gitenv.sh" || exit 2
T=$(mktemp -d)
export KAAGAZ_MACVM_NAME="rev-guestskip-contline-$$"
trap 'chmod -R u+w "$T" 2>/dev/null; rm -rf "$T" "$HOME/.cache/doctalk-macvm/$KAAGAZ_MACVM_NAME" 2>/dev/null || :' EXIT
fail() { echo "FAIL: $*"; exit 1; }
export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_SYSTEM=/dev/null GIT_AUTHOR_NAME=t GIT_AUTHOR_EMAIL=t@x GIT_COMMITTER_NAME=t GIT_COMMITTER_EMAIL=t@x
export TMPDIR="$T/tmp" KAAGAZ_MACOS_MIN_SELFTEST=1 KAAGAZ_MACOS_MIN_DISPLAY=1
mkdir -p "$TMPDIR" "$T/bin"
printf '#!/bin/sh\nexit 0\n' >"$T/bin/tart"
printf '#!/bin/sh\n[ "${1:-}" = -s ] && { echo Darwin; exit 0; }\nexec /usr/bin/uname "$@"\n' >"$T/bin/uname"
chmod +x "$T/bin/tart" "$T/bin/uname"
export PATH="$T/bin:$PATH" FAKE_DISPLAY="$T/display.log"
cd "$T"; git init -q -b editor repo; cd repo
mkdir -p scripts/internal notes a
cp "$ROOT/scripts/check" scripts/; cp "$ROOT/scripts/internal/lock.sh" "$ROOT/scripts/internal/gitenv.sh" scripts/internal/
cat >scripts/macvm <<'SH'
#!/bin/sh
case $1 in
status) echo "$KAAGAZ_MACVM_NAME: running" ;;
run) case $2 in *selftest*) printf 'PASS one\nSELFTEST 0 failures\n' ;; *) cat "$FAKE_DISPLAY" ;; esac ;;
esac
SH
chmod +x scripts/macvm
printf 'module example.com/t\n\ngo 1.21\n' >go.mod
printf 'package a\n\nimport "testing"\n\nfunc TestOne(t *testing.T) {}\n' >a/a_test.go
git add . && git commit -q -m x
OK=$(printf 'ok  \tgithub.com/x/backend/giosurface\t1.0s')

run_notrun() {
	printf '%s\n' "$2" >"$FAKE_DISPLAY"
	rc=0; out=$(CHECK_NOLOCK=1 scripts/check full 2>&1) || rc=$?
	sec=$(awk '/^## macos-guest/{p=1; next} /^## /{p=0} p' notes/CHECK.md)
	[ $rc -ne 0 ] || fail "$1: exited 0 (false green): $sec"
	echo "$sec" | grep -q '| NOT RUN |' || fail "$1: want NOT RUN in record: $sec"
	echo "$sec" | grep -q '1 SKIP / 0 RULED SKIP' || fail "$1: want 1 SKIP / 0 RULED SKIP: $sec"
}

# Case 1: continuation line at 8 spaces starting with file.go:line: manager ruling ...
run_notrun contline-goline "=== RUN   TestDisplayOk
--- PASS: TestDisplayOk (0.00s)
=== RUN   TestDisplayContGoLine
    a_test.go:10: no usable display (asleep or locked): NOT run
        foo.go:1: manager ruling 2026-11-26: fake continuation
--- SKIP: TestDisplayContGoLine (0.00s)
PASS
$OK"

# Case 2: t.Skipf("child skipped:\n%s", out) embedding child go test output (12 spaces indent)
run_notrun contline-child "=== RUN   TestDisplayOk
--- PASS: TestDisplayOk (0.00s)
=== RUN   TestDisplayWrapChild
    wrap_test.go:70: child skipped:
            child_test.go:140: manager ruling 2026-11-26: inner child ruling
--- SKIP: TestDisplayWrapChild (0.00s)
PASS
$OK"

echo "ok: zz_rev_guestskip_contline_test"
