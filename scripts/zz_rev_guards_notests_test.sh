#!/usr/bin/env bash
# Reviewer test (BIG, false ok): `go test -short -count=1 ./pkg -run ...` exits 0 with
# `[no tests to run]` when zero tests match. scripts/guards checks only btest's exit status, so it
# prints `guards: a ok` and exits 0 even though no test ran.
# Uses a GUARDS_BTEST stand-in (no real go test) that prints real go test's non-verbose and verbose
# no-tests-to-run outputs with exit 0, alongside a passing package b that must still run.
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
./a)
	if [ "${MODE:-plain}" = verbose ]; then
		printf 'testing: warning: no tests to run\nPASS\nok  \texample.com/a\t0.004s [no tests to run]\n'
	else
		printf 'ok  \texample.com/a\t0.004s [no tests to run]\n'
	fi
	exit 0
	;;
./b)
	printf 'ok  \texample.com/b\t0.004s\n'
	exit 0
	;;
esac
exit 1
EOF
chmod +x "$T/fakebtest"
export GUARDS_BTEST="$T/fakebtest" CALLS="$T/calls"
printf 'a TestA\nb TestB\n' >"$T/scripts/guards.txt"

CASE=plain-notests
: >"$CALLS"
out=$(MODE=plain "$T/scripts/guards" 2>&1)
rc=$?
[ "$rc" -ne 0 ] || bad "exit 0 on [no tests to run]: $out"
grep -q '^guards: a ok$' <<<"$out" && bad "reported 'guards: a ok' on [no tests to run]: $out"
grep -q '^guards: b ok$' <<<"$out" || bad "package b did not run after a: $out"

CASE=verbose-notests
: >"$CALLS"
out=$(MODE=verbose "$T/scripts/guards" 2>&1)
rc=$?
[ "$rc" -ne 0 ] || bad "exit 0 on warning: no tests to run: $out"
grep -q '^guards: a ok$' <<<"$out" && bad "reported 'guards: a ok' on warning: no tests to run: $out"
grep -q '^guards: b ok$' <<<"$out" || bad "package b did not run after a: $out"

[ "$fails" -eq 0 ] || { echo "zz_rev_guards_notests_test: $fails failed"; exit 1; }
echo "zz_rev_guards_notests_test: PASS"
