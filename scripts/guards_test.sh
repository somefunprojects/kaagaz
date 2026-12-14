#!/usr/bin/env bash
# Self-test of scripts/guards (Machinery lead, 2026-12-13). A copy of guards in a scratch tree with
# scratch packages and its own guards.txt; a stand-in btest (GUARDS_BTEST) records where it ran and
# with what, and fails or refuses on cue. The real list is never run here.
#   1 missing   a listed name with no top-level func fails, by name, and its package is not run
#   2 failrest  a failing package makes the exit non-zero; the packages after it still run
#   3 anchored  TestFoo runs as ^(TestFoo)$: TestFooBar does not match
#   4 comments  comment and blank lines (indented too) are skipped; a list of only those is a FAIL
#   5 limit     a package over btest's max is a loud FAIL (not split: btest refuses it); the real
#               guards.txt has no package over btest's max
#   6 nested    a package in a nested module runs from that module's directory, as . or ./sub
#   7 regex     a name with regex characters is refused before btest runs
set -u
ROOT=$(cd "$(dirname "$0")/.." && pwd)
. "$ROOT/scripts/internal/btestrule.sh" || exit 2 # btest_max
T=$(cd "$(mktemp -d)" && pwd -P)
trap 'rm -rf "$T"' EXIT
fails=0
bad() { echo "FAIL [$CASE]: $*" >&2; fails=$((fails + 1)); }
mkdir -p "$T/scripts"
cp "$ROOT/scripts/guards" "$T/scripts/guards"
cat >"$T/fakebtest" <<'EOF'
#!/usr/bin/env bash
echo "$(pwd -P)|$1|$2" >>"$CALLS"
case "$(pwd -P)/$1" in *"${FAKE_FAIL:-//none}"*) echo "--- FAIL: TestBroken"; exit 1 ;; esac
[ "$(printf '%s' "$2" | tr '|' '\n' | wc -l)" -lt "${BTEST_MAX:-20}" ] || { echo "btest: -run matches too many tests; at most ${BTEST_MAX:-20} beside a check"; exit 2; }
EOF
chmod +x "$T/fakebtest"
export GUARDS_BTEST="$T/fakebtest" CALLS="$T/calls"
pkg() { # pkg DIR NAME...: a Go package dir whose _test.go declares each NAME
	mkdir -p "$T/$1"
	{ printf 'package p\nimport "testing"\n'; for n in "${@:2}"; do printf 'func %s(t *testing.T) {}\n' "$n"; done; } >"$T/$1/a_test.go"
}
run() { # run LIST-LINES...: guards over that list; sets out, rc; calls in $CALLS
	printf '%s\n' "$@" >"$T/scripts/guards.txt"
	: >"$CALLS"
	out=$("$T/scripts/guards" 2>&1)
	rc=$?
}
pkg a TestA TestA2
pkg b TestB
pkg pre TestFoo TestFooBar
pkg big $(seq -f 'TestN%g' 1 21)
pkg nest/mod/sub TestS
pkg nest/mod TestM
printf 'module x\n' >"$T/nest/mod/go.mod"
printf 'module y\n' >"$T/go.mod" # guards asks go list for the files Go builds

CASE=missing
run "a TestA TestGone" "b TestB"
[ $rc != 0 ] || bad "exit 0 with a missing name"
grep -q '^guards: a missing.* TestGone$' <<<"$out" || bad "TestGone not named: $out"
grep -q "|./a|" "$CALLS" && bad "package a ran though a name is missing"
grep -q "|./b|" "$CALLS" || bad "package b did not run"

CASE=failrest
FAKE_FAIL=/a run "a TestA" "b TestB"
[ $rc != 0 ] || bad "exit 0 with a failing package"
grep -q '^guards: a FAIL$' <<<"$out" && grep -q 'TestBroken' <<<"$out" || bad "a's FAIL or its output not shown: $out"
grep -q '^guards: b ok$' <<<"$out" || bad "b did not run after a failed: $out"
grep -q '^guards: 2 packages run, FAIL ([0-9]* s)$' <<<"$out" || bad "total line: $out"

CASE=anchored
run "pre TestFoo"
re=$(cut -d'|' -f3- "$CALLS")
[ "$re" = '^(TestFoo)$' ] || bad "regex $re"
grep -qE "$re" <<<TestFooBar && bad "$re matches TestFooBar"
grep -q '^guards: 1 packages run, all ok' <<<"$out" && [ $rc = 0 ] || bad "a passing run: rc $rc: $out"

CASE=comments
run "# a comment" "#tight TestA" "" "   # indented" "	" "a TestA TestA2"
[ "$(wc -l <"$CALLS")" -eq 1 ] && grep -qxF "$T|./a|^(TestA|TestA2)\$" "$CALLS" || bad "calls: $(cat "$CALLS")"
[ $rc = 0 ] && ! grep -q missing <<<"$out" || bad "rc $rc: $out"
run "# only comments" ""
[ $rc != 0 ] && grep -q '^guards: 0 packages run, FAIL' <<<"$out" || bad "a list with no package passed: rc $rc: $out"

CASE=limit
run "big $(seq -f 'TestN%g' 1 21 | tr '\n' ' ')"
[ $rc != 0 ] && grep -q '^guards: big FAIL$' <<<"$out" || bad "21 names not a FAIL: rc $rc: $out"
worst=$(grep -vE '^[[:space:]]*(#|$)' "$ROOT/scripts/guards.txt" | awk '{ if (NF - 1 > w) w = NF - 1 } END { print w + 0 }')
[ "$worst" -le "$(btest_max)" ] || bad "scripts/guards.txt has a package of $worst names, over btest's max $(btest_max): split it into two lines"

CASE=nested
run "nest/mod TestM" "nest/mod/sub TestS" "a TestA"
grep -qxF "$T/nest/mod|.|^(TestM)\$" "$CALLS" || bad "nest/mod: $(cat "$CALLS")"
grep -qxF "$T/nest/mod|./sub|^(TestS)\$" "$CALLS" || bad "nest/mod/sub: $(cat "$CALLS")"
grep -qxF "$T|./a|^(TestA)\$" "$CALLS" || bad "a, from the root: $(cat "$CALLS")"

CASE=regex
for n in 'TestA.*' 'TestA|TestB' 'Test[A]' 'TestA$'; do
	run "a $n"
	[ $rc != 0 ] && [ ! -s "$CALLS" ] && grep -qF "$n" <<<"$out" || bad "'$n' not refused: rc $rc, calls $(cat "$CALLS"): $out"
done

[ $fails = 0 ] || { echo "guards_test: $fails failed"; exit 1; }
echo "guards_test: 7 cases pass"
