#!/usr/bin/env bash
# Self-contained test of the macOS guest stage of scripts/check full with fake guest logs: a fake
# scripts/macvm prints canned selftest and display logs, fake tart and uname make the stage run on
# any machine. A ruled skip (its name in scripts/check.ruled-skips) passes and is listed; a
# no-display skip, an unknown skip and an unlisted skip whose message claims a ruling are NOT RUN;
# a listed test that does not skip is said, not failed; a FAIL fails. A throwaway Go module of one passing test; no GOCACHE is set.
set -eu
unset CHECK_LOCKED CHECK_NOLOCK LOCK KAAGAZ_CHECK_LOCK CHECK_SHARDS
ROOT=$(cd "$(dirname "$0")/.." && pwd)
. "$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)/internal/gitenv.sh" || exit 2
T=$(mktemp -d)
export KAAGAZ_MACVM_NAME="guestskip-test-$$" # the stage keeps its logs under ~/.cache/doctalk-macvm/<name>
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
run) case $2 in *selftest*) printf 'PASS one\nSELFTEST 0 failures\n' ;; *" -v "*) cat "$FAKE_DISPLAY" ;; *) echo "fake macvm: display run without -v: $2"; exit 1 ;; esac ;;
esac
SH
chmod +x scripts/macvm
printf '# comment\nTestNativeRuled 2026-11-26 manager ruling: stand-in host\n' >scripts/check.ruled-skips
printf 'module example.com/t\n\ngo 1.21\n' >go.mod
printf 'package a\n\nimport "testing"\n\nfunc TestOne(t *testing.T) {}\n' >a/a_test.go
git add . && git commit -q -m x
OK=$(printf 'ok  \tgithub.com/x/backend/giosurface\t1.0s')
# run <name> <want: PASS|NOT RUN|FAIL> <"S SKIP / R RULED SKIP"> <display log>: runs check full,
# checks the exit, the result and the skip counts in the record
run() {
	printf '%s\n' "$4" >"$FAKE_DISPLAY"
	rc=0; out=$(CHECK_NOLOCK=1 scripts/check full 2>&1) || rc=$?
	sec=$(awk '/^## macos-guest/{p=1; next} /^## /{p=0} p' notes/CHECK.md)
	echo "$out" | grep -q 'too many arguments' && fail "$1: unquoted test: $out"
	echo "$sec" | grep -q "| $2 |" || fail "$1: want $2 in the record: $sec"
	echo "$sec" | grep -qF "/ $3 /" || fail "$1: want $3: $sec"
	echo "$sec" | grep -q -- '--- SKIP' && fail "$1: a skip listed without its message: $sec"
	if [ "$2" = PASS ]; then [ $rc -eq 0 ] || fail "$1: exit $rc: $out"; else [ $rc -ne 0 ] || fail "$1: exit 0, want $2"; fi
}
run ruled PASS "0 SKIP / 1 RULED SKIP" "=== RUN   TestDisplayOk
--- PASS: TestDisplayOk (0.00s)
=== RUN   TestNativeRuled
    zz_test.go:140: manager ruling 2026-11-26: stand-in host has no cursorUpdate: area
--- SKIP: TestNativeRuled (0.00s)
PASS
$OK"
echo "$sec" | grep -q '^- ruled skip: TestNativeRuled: manager ruling 2026-11-26: stand-in host' || fail "ruled skip not listed: $sec"
echo "$sec" | grep -q 'ruled, not seen' && fail "ruled: the listed test skipped: $sec"
run nodisplay "NOT RUN" "1 SKIP / 1 RULED SKIP" "=== RUN   TestDisplayOk
--- PASS: TestDisplayOk (0.00s)
=== RUN   TestNativeRuled
    zz_test.go:140: manager ruling 2026-11-26: stand-in host has no cursorUpdate: area
--- SKIP: TestNativeRuled (0.00s)
=== RUN   TestDisplayMoves
=== RUN   TestDisplayMoves/sub
    view_test.go:21: no usable display (asleep or locked): NOT run
--- PASS: TestDisplayMoves (0.00s)
    --- SKIP: TestDisplayMoves/sub (0.00s)
PASS
$OK"
echo "$sec" | grep -q '^- skip: TestDisplayMoves/sub: ' || fail "no-display skip not listed (a subtest's message is not beside its buffered SKIP line): $sec"
# unlisted skips are NOT RUN whatever they say: an unknown message, a bare t.Skip(), a skip
# message claiming a ruling (only the list rules); the listed test not skipping is said
run unknown "NOT RUN" "1 SKIP / 0 RULED SKIP" "=== RUN   TestDisplayOk
--- PASS: TestDisplayOk (0.00s)
=== RUN   TestDisplayOdd
    a_test.go:5: something else
--- SKIP: TestDisplayOdd (0.00s)
PASS
$OK"
echo "$sec" | grep -q '^- skip: TestDisplayOdd: something else$' || fail "unknown skip not listed: $sec"
echo "$sec" | grep -q '^- ruled, not seen skipping: TestNativeRuled: 2026-11-26 manager ruling: stand-in host$' || fail "unseen listed test not said: $sec"
run bare "NOT RUN" "1 SKIP / 0 RULED SKIP" "=== RUN   TestDisplayOk
--- PASS: TestDisplayOk (0.00s)
=== RUN   TestDisplayBare
    a_test.go:5: 
--- SKIP: TestDisplayBare (0.00s)
PASS
$OK"
echo "$sec" | grep -q '^- skip: TestDisplayBare: $' || fail "bare skip not listed: $sec"
run claims "NOT RUN" "1 SKIP / 0 RULED SKIP" "=== RUN   TestDisplayOk
--- PASS: TestDisplayOk (0.00s)
=== RUN   TestDisplayClaims
    a_test.go:6: manager ruling 2026-11-26: not on the list
--- SKIP: TestDisplayClaims (0.00s)
PASS
$OK"
echo "$sec" | grep -q '^- skip: TestDisplayClaims: manager ruling 2026-11-26: not on the list$' || fail "claiming skip not listed: $sec"
# the listed test passing: said, not failed; a listed name matches whole (TestNativeRuledX is not it)
run passes PASS "0 SKIP / 0 RULED SKIP" "=== RUN   TestNativeRuled
--- PASS: TestNativeRuled (0.00s)
PASS
$OK"
echo "$sec" | grep -q '^- ruled, not seen skipping: TestNativeRuled: ' || fail "passing listed test not said: $sec"
run prefix "NOT RUN" "1 SKIP / 0 RULED SKIP" "=== RUN   TestNativeRuledX
    a_test.go:6: no usable display (asleep or locked): NOT run
--- SKIP: TestNativeRuledX (0.00s)
PASS
$OK"
# the list's why is shown when the log line before the skip is no message
run listwhy PASS "0 SKIP / 1 RULED SKIP" "=== RUN   TestDisplayOk
--- PASS: TestDisplayOk (0.00s)
=== RUN   TestNativeRuled
--- SKIP: TestNativeRuled (0.00s)
PASS
$OK"
echo "$sec" | grep -q '^- ruled skip: TestNativeRuled: 2026-11-26 manager ruling: stand-in host$' || fail "list's why not shown: $sec"
run fail FAIL "0 SKIP / 1 RULED SKIP" "=== RUN   TestDisplayOk
--- PASS: TestDisplayOk (0.00s)
=== RUN   TestNativeRuled
    zz_test.go:140: manager ruling 2026-11-26: stand-in host has no cursorUpdate: area
--- SKIP: TestNativeRuled (0.00s)
=== RUN   TestDisplayBad
    a_test.go:9: wrong
--- FAIL: TestDisplayBad (0.00s)
FAIL
FAIL	github.com/x/backend/giosurface	1.0s"
echo "$sec" | grep -q '^- --- FAIL: TestDisplayBad' || fail "FAIL not listed: $sec"
# a parse that fails (an awk that dies reading the list, as macOS awk did on non-UTF-8 bytes)
# is NOT RUN, never PASS, though no skip was read
printf '#!/bin/sh\ncase "$*" in *ruled-skips*) echo "awk: towc: multibyte conversion failure" >&2; exit 2 ;; esac\nexec /usr/bin/awk "$@"\n' >"$T/bin/awk"
chmod +x "$T/bin/awk"
run parsefail "NOT RUN" "0 SKIP / 0 RULED SKIP" "=== RUN   TestDisplayOk
--- PASS: TestDisplayOk (0.00s)
=== RUN   TestDisplayUnruled
    a_test.go:5: no usable display (asleep or locked): NOT run
--- SKIP: TestDisplayUnruled (0.00s)
PASS
$OK"
echo "$sec" | grep -q 'skips not read (1 SKIP lines, 0 ruled + 0 parsed)' || fail "parsefail: cross-check not said: $sec"
rm "$T/bin/awk"
# the fake refuses a display run without -v (the skip lines come only with -v): a FAIL, never a PASS
sed -i.bak 's/ -v / /' scripts/check && rm scripts/check.bak && git commit -qam "no -v"
run nov FAIL "0 SKIP / 0 RULED SKIP" "=== RUN   TestNativeRuled
--- SKIP: TestNativeRuled (0.00s)
PASS
$OK"
echo "ok: check_guest_skip_test"
