#!/usr/bin/env bash
# Reviewer test (mach/public-absent-scripts, round 3, SMALL):
# absent_uses() in scripts/internal/absent.sh excludes `=` from the prefix class
# ([^-_.=a-zA-Z0-9$]), so an ordinary reviewer test that stores a private script's name in a
# variable (`S=nextrows; "$ROOT/scripts/$S" check`) slips past absent_uses and absent_test.sh
# case 5 while remaining off scripts/public-private-tests.txt.
# Fix (deletion): remove `=` from the prefix class in scripts/internal/absent.sh absent_uses().
set -eu
unset CHECK_LOCKED CHECK_NOLOCK CHECK_LOCK_BAIL LOCK KAAGAZ_CHECK_LOCK KAAGAZ_BTEST_LOCK KAAGAZ_LAND_LOG KAAGAZ_LAND_RUNS KAAGAZ_LAND_TREE
ROOT=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
. "$ROOT/scripts/internal/gitenv.sh" || exit 2
T=$(mktemp -d)
trap 'rm -rf "$T" 2>/dev/null || :' EXIT
export TMPDIR="$T/tmp"; mkdir -p "$TMPDIR"
export KAAGAZ_CHECK_LOCK="$TMPDIR/kaagaz-check.lock" KAAGAZ_LAND_LOG="$T/fail.log" KAAGAZ_LAND_RUNS="$T/runs.log"

PRIV=$(printf '%s%s' next rows)
cat >"$T/assign_test.sh" <<EOF
#!/usr/bin/env bash
ROOT=\$(cd "\$(dirname "\$0")/.." && pwd)
S=$PRIV
"\$ROOT/scripts/\$S" check editor HEAD
EOF

u=$(bash -c '. "$1/scripts/internal/absent.sh"; absent_uses "$2"' _ "$ROOT" "$T/assign_test.sh")
if [ "$u" != "$PRIV" ]; then
	echo "FAIL: absent_uses missed S=$PRIV; \"\$ROOT/scripts/\$S\" (printed '$u', want '$PRIV')"
	exit 1
fi
echo "zz_rev3_pubabsent_uses_assign_test: ok"
