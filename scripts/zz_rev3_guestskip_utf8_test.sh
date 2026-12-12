#!/usr/bin/env bash
# Reviewer test (BIG, false green): under a UTF-8 locale (LC_CTYPE=UTF-8, the macOS terminal
# default), macOS BSD awk aborts with "awk: towc: multibyte conversion failure" (exit 2) on any
# non-UTF-8 byte in the guest display log or in scripts/check.ruled-skips. Because scripts/check
# runs awk without LC_ALL=C and ignores awk's exit status (set -u without set -e), skips is empty,
# ds becomes 0, and an unruled display skip silently yields PASS (exit 0).
set -eu
unset CHECK_LOCKED CHECK_NOLOCK LOCK KAAGAZ_CHECK_LOCK CHECK_SHARDS
ROOT=$(cd "$(dirname "$0")/.." && pwd)
. "$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)/internal/gitenv.sh" || exit 2
T=$(mktemp -d)
export KAAGAZ_MACVM_NAME="rev3-guestskip-utf8-$$"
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
	rc=0; out=$(LC_ALL= LC_CTYPE=UTF-8 CHECK_NOLOCK=1 scripts/check full 2>&1) || rc=$?
	sec=$(awk '/^## macos-guest/{p=1; next} /^## /{p=0} p' notes/CHECK.md)
	[ $rc -ne 0 ] || fail "$1: exited 0 (false green): $sec"
	echo "$sec" | grep -q '| NOT RUN |' || fail "$1: want NOT RUN in record: $sec"
	echo "$sec" | grep -q '1 SKIP / 0 RULED SKIP' || fail "$1: want 1 SKIP / 0 RULED SKIP: $sec"
}

# Case 1: a non-UTF-8 byte in a passing test's log output before an unruled display skip.
printf 'TestNativeRuled 2026-11-26 manager ruling: stand-in host\n' >scripts/check.ruled-skips
printf '=== RUN   TestDisplayOk\n    a_test.go:10: raw byte=\377\n--- PASS: TestDisplayOk (0.00s)\n=== RUN   TestDisplayUnruled\n    view_test.go:21: no usable display (asleep or locked): NOT run\n--- SKIP: TestDisplayUnruled (0.00s)\nPASS\n%s\n' "$OK" >"$FAKE_DISPLAY"
run_notrun nonutf8-display-log

# Case 2: a non-UTF-8 byte in scripts/check.ruled-skips (e.g. a comment) before an unruled skip.
printf '# comment with non-utf8 byte \377\nTestNativeRuled 2026-11-26 manager ruling: stand-in host\n' >scripts/check.ruled-skips
printf '=== RUN   TestDisplayOk\n--- PASS: TestDisplayOk (0.00s)\n=== RUN   TestDisplayUnruled\n    view_test.go:21: no usable display (asleep or locked): NOT run\n--- SKIP: TestDisplayUnruled (0.00s)\nPASS\n%s\n' "$OK" >"$FAKE_DISPLAY"
run_notrun nonutf8-ruled-list

echo "ok: zz_rev3_guestskip_utf8_test"
