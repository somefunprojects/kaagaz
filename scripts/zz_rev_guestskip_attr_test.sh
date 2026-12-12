#!/usr/bin/env bash
# Reviewer test (BIG, false green): Go 1.25+/1.26+ emits "=== ATTR  <test> <k> <v>" (t.Attr) and
# "=== ARTIFACTS <test> <dir>" (t.ArtifactDir) via chattyPrinter.Updatef, which switches Go's
# lastName to <test> so the next t.Log from <test> omits "=== NAME". Because scripts/check only
# updates c=$3 on RUN|CONT|NAME|PAUSE, another test's ruling log overwrites the previous test's
# unruled skip message, turning an unruled skip into a RULED SKIP / PASS.
set -eu
unset CHECK_LOCKED CHECK_NOLOCK LOCK KAAGAZ_CHECK_LOCK CHECK_SHARDS
ROOT=$(cd "$(dirname "$0")/.." && pwd)
. "$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)/internal/gitenv.sh" || exit 2
T=$(mktemp -d)
export KAAGAZ_MACVM_NAME="rev-guestskip-attr-$$"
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

# Case 1: sequential parent + subtest with t.Attr (Go 1.25+/1.26+). Subtest skips with no display
# (its --- SKIP is buffered in parent); parent calls t.Attr then logs a ruling note and passes.
run_notrun subtest-attr "=== RUN   TestDisplayParent
=== RUN   TestDisplayParent/sub
    view_test.go:21: no usable display (asleep or locked): NOT run
=== ATTR  TestDisplayParent env guest
    view_test.go:30: manager ruling 2026-11-26: parent note, not a skip
--- PASS: TestDisplayParent (0.00s)
    --- SKIP: TestDisplayParent/sub (0.00s)
PASS
$OK"

# Case 2: parallel tests with t.ArtifactDir (Go 1.26+). TestDisplayUnruled skips with no display;
# TestDisplayOther calls t.ArtifactDir() then logs a ruling note and passes.
run_notrun parallel-artifacts "=== RUN   TestDisplayUnruled
=== PAUSE TestDisplayUnruled
=== RUN   TestDisplayOther
=== PAUSE TestDisplayOther
=== CONT  TestDisplayOther
=== CONT  TestDisplayUnruled
    view_test.go:21: no usable display (asleep or locked): NOT run
=== ARTIFACTS TestDisplayOther /tmp/art-1
    other_test.go:10: manager ruling 2026-11-26: logged by passing test
--- PASS: TestDisplayOther (0.00s)
--- SKIP: TestDisplayUnruled (0.00s)
PASS
$OK"

echo "ok: zz_rev_guestskip_attr_test"
