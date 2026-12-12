#!/usr/bin/env bash
# Reviewer test (small, false red + dropped skip messages): CRLF (\r\n) line endings in the display
# log leave a trailing \r in c=$3 on "=== RUN   TestName\r", while "--- SKIP: TestName (0.00s)\r"
# splits $3 as "TestName" without \r. Every lookup last[n] misses, turning valid ruled skips into
# NOT RUN and blanking the skip message of every skip in notes/CHECK.md.
set -eu
unset CHECK_LOCKED CHECK_NOLOCK LOCK KAAGAZ_CHECK_LOCK CHECK_SHARDS
ROOT=$(cd "$(dirname "$0")/.." && pwd)
. "$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)/internal/gitenv.sh" || exit 2
T=$(mktemp -d)
export KAAGAZ_MACVM_NAME="rev-guestskip-crlf-$$"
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
printf 'TestNativeRuled 2026-11-26 manager ruling: stand-in host\n' >scripts/check.ruled-skips # the name rule (round 2): only listed names are ruled
printf 'module example.com/t\n\ngo 1.21\n' >go.mod
printf 'package a\n\nimport "testing"\n\nfunc TestOne(t *testing.T) {}\n' >a/a_test.go
git add . && git commit -q -m x
OK=$(printf 'ok  \tgithub.com/x/backend/giosurface\t1.0s')

# Case 1: ruled skip with CRLF line endings must still PASS and list its message.
printf '%s\n' "=== RUN   TestDisplayOk
--- PASS: TestDisplayOk (0.00s)
=== RUN   TestNativeRuled
    zz_test.go:140: manager ruling 2026-11-26: stand-in host has no cursorUpdate: area
--- SKIP: TestNativeRuled (0.00s)
PASS
$OK" | sed 's/$/'"$(printf '\r')"'/' >"$FAKE_DISPLAY"
rc=0; out=$(CHECK_NOLOCK=1 scripts/check full 2>&1) || rc=$?
sec=$(awk '/^## macos-guest/{p=1; next} /^## /{p=0} p' notes/CHECK.md)
[ $rc -eq 0 ] || fail "crlf-ruled: exit $rc, want PASS: $sec"
echo "$sec" | grep -q '^- ruled skip: TestNativeRuled: manager ruling 2026-11-26: stand-in host' || fail "crlf-ruled: message lost: $sec"

# Case 2: unruled skip with CRLF line endings must stay NOT RUN and keep its message.
printf '%s\n' "=== RUN   TestDisplayOk
--- PASS: TestDisplayOk (0.00s)
=== RUN   TestDisplayUnruled
    view_test.go:21: no usable display (asleep or locked): NOT run
--- SKIP: TestDisplayUnruled (0.00s)
PASS
$OK" | sed 's/$/'"$(printf '\r')"'/' >"$FAKE_DISPLAY"
rc=0; out=$(CHECK_NOLOCK=1 scripts/check full 2>&1) || rc=$?
sec=$(awk '/^## macos-guest/{p=1; next} /^## /{p=0} p' notes/CHECK.md)
[ $rc -ne 0 ] || fail "crlf-unruled: exited 0, want NOT RUN: $sec"
echo "$sec" | grep -q '^- skip: TestDisplayUnruled: no usable display' || fail "crlf-unruled: message lost: $sec"

echo "ok: zz_rev_guestskip_crlf_test"
