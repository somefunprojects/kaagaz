#!/usr/bin/env bash
# Reviewer test (BIG, false red and false green): scripts/unrun_test.sh hardcodes an unanchored
# `scripts/` prefix when scanning scripts/scans and compares `${dirs[$i]} = ${f%/*}` literally.
# Consequently: (1) a properly wired test in another directory (tools/a_test.sh), (2) a wired test
# at the repo root (./root_test.sh), and (3) a test matched by a directory glob (scripts/*/*_test.sh)
# all fail (false red); and (4) wiring tools/scripts/b_test.sh extracts the substring
# scripts/b_test.sh, rejecting the wired tools/scripts/b_test.sh while accepting an unwired
# scripts/b_test.sh (both false red and false green).
set -u
ROOT=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
. "$ROOT/scripts/internal/gitenv.sh" || exit 2
T=$(mktemp -d "${TMPDIR:-/tmp}/unrun-otherdir.XXXXXX") || exit 2
trap 'rm -rf "$T"' EXIT
export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_SYSTEM=/dev/null
export GIT_AUTHOR_NAME=t GIT_AUTHOR_EMAIL=t@x GIT_COMMITTER_NAME=t GIT_COMMITTER_EMAIL=t@x

fails=0
fail() { echo "FAIL: $*"; fails=$((fails + 1)); }
mk() { mkdir -p "$(dirname "$1")"; printf '#!/bin/sh\nexit 0\n' >"$1"; chmod +x "$1"; }

setup_repo() {
	local R=$1
	git init -q -b editor "$R" || exit 2
	mkdir -p "$R/scripts/internal"
	cp "$ROOT/scripts/unrun_test.sh" "$R/scripts/"
	cp "$ROOT/scripts/internal/gitenv.sh" "$ROOT/scripts/internal/absent.sh" "$R/scripts/internal/"
	: >"$R/scripts/scans.notrun"
}

# 1. Wired test in tools/ directory.
R="$T/tools"
setup_repo "$R"
cat >"$R/scripts/scans" <<'EOF'
has tools/a_test.sh && step toola tools/a_test.sh
step unrun scripts/unrun_test.sh
EOF
mk "$R/tools/a_test.sh"
(cd "$R" && git add -A && git commit -qm base) || exit 2
out=$(cd "$R" && scripts/unrun_test.sh 2>&1); rc=$?
[ "$rc" -eq 0 ] || fail "1 wired tools/a_test.sh failed ($rc): $out"

# 2. Wired test at repository root.
R="$T/rootfile"
setup_repo "$R"
cat >"$R/scripts/scans" <<'EOF'
has ./root_test.sh && step root ./root_test.sh
step unrun scripts/unrun_test.sh
EOF
mk "$R/root_test.sh"
(cd "$R" && git add -A && git commit -qm base) || exit 2
out=$(cd "$R" && scripts/unrun_test.sh 2>&1); rc=$?
[ "$rc" -eq 0 ] || fail "2 wired ./root_test.sh failed ($rc): $out"

# 3. Wired test matched by a directory glob (scripts/*/*_test.sh).
R="$T/dirglob"
setup_repo "$R"
cat >"$R/scripts/scans" <<'EOF'
for t in scripts/*/*_test.sh; do
	has "$t" && step sub "$t"
done
step unrun scripts/unrun_test.sh
EOF
mk "$R/scripts/sub/a_test.sh"
(cd "$R" && git add -A && git commit -qm base) || exit 2
out=$(cd "$R" && scripts/unrun_test.sh 2>&1); rc=$?
[ "$rc" -eq 0 ] || fail "3 wired scripts/*/*_test.sh failed ($rc): $out"

# 4. Wired tools/scripts/b_test.sh must pass, and an unwired scripts/b_test.sh must fail.
R="$T/substr"
setup_repo "$R"
cat >"$R/scripts/scans" <<'EOF'
has tools/scripts/b_test.sh && step sb tools/scripts/b_test.sh
step unrun scripts/unrun_test.sh
EOF
mk "$R/tools/scripts/b_test.sh"
mk "$R/scripts/b_test.sh"
(cd "$R" && git add -A && git commit -qm base) || exit 2
out=$(cd "$R" && scripts/unrun_test.sh 2>&1); rc=$?
if [ "$rc" -eq 0 ]; then
	fail "4 unwired scripts/b_test.sh passed via substring of tools/scripts/b_test.sh: $out"
else
	grep -q 'FAIL: scripts/b_test.sh is run by no step' <<<"$out" || fail "4 unwired scripts/b_test.sh was NOT flagged (false green): $out"
	! grep -q 'FAIL: tools/scripts/b_test.sh is run by no step' <<<"$out" || fail "4 wired tools/scripts/b_test.sh WAS flagged (false red): $out"
fi

[ "$fails" -eq 0 ] || exit 1
echo "zz_rev_unrun_other_dir_wired: ok"
