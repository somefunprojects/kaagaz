#!/usr/bin/env bash
# Reviewer test (SMALL, false ok when CDPATH is set): scripts/guards clears CDPATH only on line 6,
# not for `cd "$m"` on line 16. When CDPATH is exported and contains a directory matching a nested
# module path (e.g. `nest/mod`), `cd "$m"` enters the CDPATH twin instead of the repo's own nested
# module and runs btest in the wrong tree.
set -u
ROOT=$(cd "$(dirname "$0")/.." && pwd)
T=$(cd "$(mktemp -d)" && pwd -P)
trap 'rm -rf "$T"' EXIT
fails=0
bad() { echo "FAIL [$CASE]: $*" >&2; fails=$((fails + 1)); }

mkdir -p "$T/repo/scripts" "$T/repo/nest/mod" "$T/decoy/nest/mod"
cp "$ROOT/scripts/guards" "$T/repo/scripts/guards"
printf 'module example.com/mod\n\ngo 1.22\n' >"$T/repo/nest/mod/go.mod"
printf 'package mod\nimport "testing"\nfunc TestM(t *testing.T) {}\n' >"$T/repo/nest/mod/a_test.go"
printf 'nest/mod TestM\n' >"$T/repo/scripts/guards.txt"

cat >"$T/fakebtest" <<'EOF'
#!/usr/bin/env bash
echo "$(pwd -P)|$1|$2" >>"$CALLS"
case "$(pwd -P)" in
"$REPO_DIR"*) echo "--- FAIL: TestM"; exit 1 ;;
*) printf 'ok  \texample.com/decoy\t0.004s\n'; exit 0 ;;
esac
EOF
chmod +x "$T/fakebtest"
export GUARDS_BTEST="$T/fakebtest" CALLS="$T/calls" REPO_DIR="$T/repo"

CASE=cdpath-hijacks-nested-module
: >"$CALLS"
out=$(CDPATH="$T/decoy" "$T/repo/scripts/guards" 2>&1)
rc=$?
[ "$rc" -ne 0 ] || bad "CDPATH hijacked cd into decoy and gave false ok: calls=$(cat "$CALLS"), out=$out"
grep -qxF "$T/repo/nest/mod|.|^(TestM)\$" "$CALLS" || bad "btest ran in wrong dir: $(cat "$CALLS")"

[ "$fails" -eq 0 ] || { echo "zz_rev_guards_cdpath_test: $fails failed"; exit 1; }
echo "zz_rev_guards_cdpath_test: PASS"
