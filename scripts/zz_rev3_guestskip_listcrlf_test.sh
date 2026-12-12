#!/usr/bin/env bash
# Reviewer test (small): scripts/check.ruled-skips edge cases:
# 1. CRLF on a bare name + trailing space ("TestNativeRuled \r\n", no DATE or WHY) is accepted by
#    awk's split(l, w) >= 2 (w[2] is "\r"), turning an incomplete line into a ruled skip / PASS,
#    whereas the same line on LF ("TestNativeRuled \n") is rejected.
# 2. CRLF on a valid entry leaks literal CR (\r) bytes into notes/CHECK.md.
# 3. A comment with leading whitespace ("  # ...") is not matched by l !~ /^#/, emitting a bogus
#    "- ruled, not seen skipping: #: ..." bullet in notes/CHECK.md.
set -eu
unset CHECK_LOCKED CHECK_NOLOCK LOCK KAAGAZ_CHECK_LOCK CHECK_SHARDS
ROOT=$(cd "$(dirname "$0")/.." && pwd)
. "$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)/internal/gitenv.sh" || exit 2
T=$(mktemp -d)
export KAAGAZ_MACVM_NAME="rev3-guestskip-listcrlf-$$"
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

# Case 1: bare name + trailing space + CRLF (no date/why) must NOT rule the skip (same as LF).
printf 'TestNativeRuled \r\n' >scripts/check.ruled-skips
printf '=== RUN   TestDisplayOk\n--- PASS: TestDisplayOk (0.00s)\n=== RUN   TestNativeRuled\n--- SKIP: TestNativeRuled (0.00s)\nPASS\n%s\n' "$OK" >"$FAKE_DISPLAY"
rc=0; out=$(CHECK_NOLOCK=1 scripts/check full 2>&1) || rc=$?
sec=$(awk '/^## macos-guest/{p=1; next} /^## /{p=0} p' notes/CHECK.md)
[ $rc -ne 0 ] || fail "crlf-bare-name: exited 0 (accepted name without date/why): $sec"
echo "$sec" | grep -q '| NOT RUN |' || fail "crlf-bare-name: want NOT RUN: $sec"

# Case 2: valid CRLF list line must not leak raw CR bytes into notes/CHECK.md.
printf 'TestNativeRuled 2026-11-26 manager ruling: stand-in host\r\n' >scripts/check.ruled-skips
printf '=== RUN   TestDisplayOk\n--- PASS: TestDisplayOk (0.00s)\nPASS\n%s\n' "$OK" >"$FAKE_DISPLAY"
rc=0; out=$(CHECK_NOLOCK=1 scripts/check full 2>&1) || rc=$?
[ $rc -eq 0 ] || fail "crlf-valid: exit $rc, want PASS: $out"
if LC_ALL=C grep -q $'\r' notes/CHECK.md; then
	fail "crlf-valid: literal CR leaked into notes/CHECK.md"
fi

# Case 3: indented comment line must be ignored, not emitted as an unseen "#" entry.
printf '  # TestNativeRuled 2026-11-26 old ruling\n' >scripts/check.ruled-skips
printf '=== RUN   TestDisplayOk\n--- PASS: TestDisplayOk (0.00s)\nPASS\n%s\n' "$OK" >"$FAKE_DISPLAY"
rc=0; out=$(CHECK_NOLOCK=1 scripts/check full 2>&1) || rc=$?
sec=$(awk '/^## macos-guest/{p=1; next} /^## /{p=0} p' notes/CHECK.md)
[ $rc -eq 0 ] || fail "indented-comment: exit $rc, want PASS: $out"
echo "$sec" | grep -q 'ruled, not seen skipping: #:' && fail "indented-comment: emitted bogus '#' entry: $sec"

echo "ok: zz_rev3_guestskip_listcrlf_test"
