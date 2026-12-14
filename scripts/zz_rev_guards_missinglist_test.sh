#!/usr/bin/env bash
# Reviewer test (BIG, false ok): scripts/guards runs with `set -u` (not `set -e`) and reads
# `$here/guards.txt` via redirection on the `while` loop without checking if the file exists or
# opened. When guards.txt is missing, bash prints a redirection error, skips the loop, and
# scripts/guards prints `guards: 0 packages run, all ok` and exits 0.
set -u
ROOT=$(cd "$(dirname "$0")/.." && pwd)
T=$(cd "$(mktemp -d)" && pwd -P)
trap 'rm -rf "$T"' EXIT
fails=0
bad() { echo "FAIL [$CASE]: $*" >&2; fails=$((fails + 1)); }

mkdir -p "$T/scripts"
cp "$ROOT/scripts/guards" "$T/scripts/guards"
printf '#!/usr/bin/env bash\nexit 0\n' >"$T/fakebtest"
chmod +x "$T/fakebtest"
export GUARDS_BTEST="$T/fakebtest"

CASE=missing-guards-txt
rm -f "$T/scripts/guards.txt"
out=$("$T/scripts/guards" 2>&1)
rc=$?
[ "$rc" -ne 0 ] || bad "exit 0 when scripts/guards.txt is missing: $out"
grep -q 'all ok' <<<"$out" && bad "printed 'all ok' when scripts/guards.txt is missing: $out"

[ "$fails" -eq 0 ] || { echo "zz_rev_guards_missinglist_test: $fails failed"; exit 1; }
echo "zz_rev_guards_missinglist_test: PASS"
