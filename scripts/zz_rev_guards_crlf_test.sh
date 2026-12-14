#!/usr/bin/env bash
# Reviewer test (SMALL): a CRLF (\r\n) guards.txt breaks two ways:
#   1. A valid entry `a TestA\r\n` keeps `\r` on `TestA\r`, failing the plain-name regex as missing.
#   2. A blank CRLF line `\r\n` leaves `pkg=$'\r'` with zero test names (`miss=""`), so guards
#      invokes btest on `./\r` with `^()$`.
set -u
ROOT=$(cd "$(dirname "$0")/.." && pwd)
T=$(cd "$(mktemp -d)" && pwd -P)
trap 'rm -rf "$T"' EXIT
fails=0
bad() { echo "FAIL [$CASE]: $*" >&2; fails=$((fails + 1)); }

mkdir -p "$T/scripts" "$T/a"
cp "$ROOT/scripts/guards" "$T/scripts/guards"
printf 'module example.com/t\n\ngo 1.22\n' >"$T/go.mod"
printf 'package a\nimport "testing"\nfunc TestA(t *testing.T) {}\n' >"$T/a/a_test.go"

cat >"$T/fakebtest" <<'EOF'
#!/usr/bin/env bash
printf '%s|%s|%s\n' "$(pwd -P)" "$1" "$2" >>"$CALLS"
printf 'ok  \texample.com/a\t0.004s\n'
exit 0
EOF
chmod +x "$T/fakebtest"
export GUARDS_BTEST="$T/fakebtest" CALLS="$T/calls"

CASE=crlf-guards-txt
printf '# comment\r\n\r\na TestA\r\n' >"$T/scripts/guards.txt"
: >"$CALLS"
out=$("$T/scripts/guards" 2>&1)
rc=$?
[ "$rc" -eq 0 ] || bad "CRLF guards.txt failed (rc=$rc): $out"
[ "$(wc -l <"$CALLS")" -eq 1 ] && grep -qxF "$T|./a|^(TestA)\$" "$CALLS" || bad "unexpected btest calls: $(cat -v "$CALLS")"

[ "$fails" -eq 0 ] || { echo "zz_rev_guards_crlf_test: $fails failed"; exit 1; }
echo "zz_rev_guards_crlf_test: PASS"
