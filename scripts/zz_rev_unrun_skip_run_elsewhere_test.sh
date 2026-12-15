#!/usr/bin/env bash
# Reviewer test (BIG, false red): scripts/unrun_test.sh collects case-skipped names globally by
# basename and rejects them before checking any other step or directory.
# (1) A test skipped in a generic glob loop so a dedicated step can run it (with its own env/flags)
# fails unrun_test.sh even though scripts/scans runs it.
# (2) A test in scripts/sub2/a_test.sh fails when scripts/sub1/a_test.sh is skipped by */a_test.sh.
set -u
ROOT=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
. "$ROOT/scripts/internal/gitenv.sh" || exit 2
T=$(mktemp -d "${TMPDIR:-/tmp}/unrun-skipelsewhere.XXXXXX") || exit 2
trap 'rm -rf "$T"' EXIT
export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_SYSTEM=/dev/null
export GIT_AUTHOR_NAME=t GIT_AUTHOR_EMAIL=t@x GIT_COMMITTER_NAME=t GIT_COMMITTER_EMAIL=t@x

fails=0
fail() { echo "FAIL: $*"; fails=$((fails + 1)); }
mk() { mkdir -p "$(dirname "$1")"; printf '#!/bin/sh\nexit 0\n' >"$1"; chmod +x "$1"; }

# 1. Skipped in a glob loop, run explicitly by another step right below.
R="$T/elsewhere"
git init -q -b editor "$R" || exit 2
mkdir -p "$R/scripts/internal"
cp "$ROOT/scripts/unrun_test.sh" "$R/scripts/"
cp "$ROOT/scripts/internal/gitenv.sh" "$ROOT/scripts/internal/absent.sh" "$R/scripts/internal/"
cat >"$R/scripts/scans" <<'EOF'
step unrun scripts/unrun_test.sh
for t in scripts/zz_rev*_x_*_test.sh; do
	case $t in */zz_rev_x_special_test.sh) continue ;; esac
	has "$t" && step x "$t"
done
has scripts/zz_rev_x_special_test.sh && step xspec env FOO=1 scripts/zz_rev_x_special_test.sh
EOF
: >"$R/scripts/scans.notrun"
mk "$R/scripts/zz_rev_x_one_test.sh"
mk "$R/scripts/zz_rev_x_special_test.sh"
(cd "$R" && git add -A && git commit -qm base) || exit 2
out=$(cd "$R" && scripts/unrun_test.sh 2>&1); rc=$?
[ "$rc" -eq 0 ] || fail "1 test skipped in glob loop but run by explicit step failed ($rc): $out"

# 2. Same basename in two subdirectories: sub1/a_test.sh skipped (and listed in scans.notrun),
# sub2/a_test.sh run by its own step.
R="$T/samebase"
git init -q -b editor "$R" || exit 2
mkdir -p "$R/scripts/internal"
cp "$ROOT/scripts/unrun_test.sh" "$R/scripts/"
cp "$ROOT/scripts/internal/gitenv.sh" "$ROOT/scripts/internal/absent.sh" "$R/scripts/internal/"
cat >"$R/scripts/scans" <<'EOF'
step unrun scripts/unrun_test.sh
for t in scripts/sub1/*_test.sh; do
	case $t in */a_test.sh) continue ;; esac
	has "$t" && step sub1 "$t"
done
has scripts/sub2/a_test.sh && step sub2 scripts/sub2/a_test.sh
EOF
printf 'scripts/sub1/a_test.sh\n' >"$R/scripts/scans.notrun"
mk "$R/scripts/sub1/a_test.sh"
mk "$R/scripts/sub1/b_test.sh"
mk "$R/scripts/sub2/a_test.sh"
(cd "$R" && git add -A && git commit -qm base) || exit 2
out=$(cd "$R" && scripts/unrun_test.sh 2>&1); rc=$?
[ "$rc" -eq 0 ] || fail "2 scripts/sub2/a_test.sh failed because sub1 skipped */a_test.sh ($rc): $out"

[ "$fails" -eq 0 ] || exit 1
echo "zz_rev_unrun_skip_run_elsewhere: ok"
