#!/usr/bin/env bash
# Reviewer test (BIG, false ok): a line in guards.txt with a package dir and zero test names (`a`)
# runs the `for t in "${w[@]:1}"` loop zero times, leaves `miss=""`, and calls btest with `^()$`.
# Real btest accepts `^()$` and exits 0 (`[no tests to run]`), so guards prints `guards: a ok`
# and exits 0 even though zero tests were named or run.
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
echo "$(pwd -P)|$1|$2" >>"$CALLS"
printf 'ok  \texample.com/a\t0.004s [no tests to run]\n'
exit 0
EOF
chmod +x "$T/fakebtest"
export GUARDS_BTEST="$T/fakebtest" CALLS="$T/calls"

CASE=pkg-only-line
printf 'a\n' >"$T/scripts/guards.txt"
: >"$CALLS"
out=$("$T/scripts/guards" 2>&1)
rc=$?
[ "$rc" -ne 0 ] || bad "exit 0 on package line with zero test names: $out"
[ ! -s "$CALLS" ] || bad "btest was called for a line with zero test names: $(cat "$CALLS")"
grep -q '^guards: a ok$' <<<"$out" && bad "reported 'guards: a ok' with zero test names: $out"

CASE=missing-dir-no-names
printf 'noexist\n' >"$T/scripts/guards.txt"
: >"$CALLS"
out=$("$T/scripts/guards" 2>&1)
rc=$?
[ "$rc" -ne 0 ] || bad "exit 0 on non-existent dir with zero test names: $out"
[ ! -s "$CALLS" ] || bad "btest was called for non-existent dir with zero test names: $(cat "$CALLS")"

[ "$fails" -eq 0 ] || { echo "zz_rev_guards_notestnames_test: $fails failed"; exit 1; }
echo "zz_rev_guards_notestnames_test: PASS"
