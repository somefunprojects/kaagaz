#!/usr/bin/env bash
# Reviewer test (BIG, false ok): `while read -ra w; do` silently drops the last line of guards.txt
# when it lacks a trailing newline. A missing or failing guard on the last line is never checked
# or run, and scripts/guards prints `all ok` and exits 0.
set -u
ROOT=$(cd "$(dirname "$0")/.." && pwd)
T=$(cd "$(mktemp -d)" && pwd -P)
trap 'rm -rf "$T"' EXIT
fails=0
bad() { echo "FAIL [$CASE]: $*" >&2; fails=$((fails + 1)); }

mkdir -p "$T/scripts" "$T/a" "$T/b"
cp "$ROOT/scripts/guards" "$T/scripts/guards"
printf 'module example.com/t\n\ngo 1.22\n' >"$T/go.mod"
printf 'package a\nimport "testing"\nfunc TestA(t *testing.T) {}\n' >"$T/a/a_test.go"
printf 'package b\nimport "testing"\nfunc TestB(t *testing.T) {}\n' >"$T/b/b_test.go"

cat >"$T/fakebtest" <<'EOF'
#!/usr/bin/env bash
echo "$(pwd -P)|$1|$2" >>"$CALLS"
case "$1" in
./b) echo "--- FAIL: TestB"; exit 1 ;;
*) printf 'ok  \texample.com/%s\t0.004s\n' "${1#./}"; exit 0 ;;
esac
EOF
chmod +x "$T/fakebtest"
export GUARDS_BTEST="$T/fakebtest" CALLS="$T/calls"

CASE=failing-last-line-no-newline
printf 'a TestA\nb TestB' >"$T/scripts/guards.txt"
: >"$CALLS"
out=$("$T/scripts/guards" 2>&1)
rc=$?
[ "$rc" -ne 0 ] || bad "exit 0 though last line (b TestB) fails and had no trailing newline: $out"
grep -q '|./b|' "$CALLS" || bad "last line b was silently skipped: calls=$(cat "$CALLS")"

CASE=missing-last-line-no-newline
printf 'a TestA\nb TestGone' >"$T/scripts/guards.txt"
: >"$CALLS"
out=$("$T/scripts/guards" 2>&1)
rc=$?
[ "$rc" -ne 0 ] || bad "exit 0 though last line (b TestGone) is missing and had no trailing newline: $out"
grep -q 'TestGone' <<<"$out" || bad "TestGone was silently skipped: $out"

[ "$fails" -eq 0 ] || { echo "zz_rev_guards_noeofnl_test: $fails failed"; exit 1; }
echo "zz_rev_guards_noeofnl_test: PASS"
