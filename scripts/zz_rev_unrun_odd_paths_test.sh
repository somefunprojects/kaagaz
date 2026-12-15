#!/usr/bin/env bash
# Reviewer test (SMALL, false red and false green): paths containing spaces or valid filename
# characters like `+` break scripts/unrun_test.sh:
# (1) a wired test with a space in its name fails (regex rejects spaces),
# (2) a wired test with `+` in its name fails (regex omits `+`),
# (3) a test with a space in its name cannot be exempted in scripts/scans.notrun (awk '{print $1}'
# truncates at whitespace and reports the first word as missing),
# (4) a glob-matched test with a space skipped via `case` passes unlisted (false green).
set -u
ROOT=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
. "$ROOT/scripts/internal/gitenv.sh" || exit 2
T=$(mktemp -d "${TMPDIR:-/tmp}/unrun-oddpaths.XXXXXX") || exit 2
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

# 1. Wired test with a space in its path.
R="$T/space_wired"
setup_repo "$R"
cat >"$R/scripts/scans" <<'EOF'
step unrun scripts/unrun_test.sh
has "scripts/my foo_test.sh" && step myfoo "scripts/my foo_test.sh"
EOF
mk "$R/scripts/my foo_test.sh"
(cd "$R" && git add -A && git commit -qm base) || exit 2
out=$(cd "$R" && scripts/unrun_test.sh 2>&1); rc=$?
[ "$rc" -eq 0 ] || fail "1 wired test with space failed ($rc): $out"

# 2. Wired test with `+` in its name.
R="$T/plus_wired"
setup_repo "$R"
cat >"$R/scripts/scans" <<'EOF'
step unrun scripts/unrun_test.sh
has scripts/a+b_test.sh && step aplusb scripts/a+b_test.sh
EOF
mk "$R/scripts/a+b_test.sh"
(cd "$R" && git add -A && git commit -qm base) || exit 2
out=$(cd "$R" && scripts/unrun_test.sh 2>&1); rc=$?
[ "$rc" -eq 0 ] || fail "2 wired test with '+' failed ($rc): $out"

# 3. Exempted test with a space in scripts/scans.notrun.
R="$T/space_notrun"
setup_repo "$R"
cat >"$R/scripts/scans" <<'EOF'
step unrun scripts/unrun_test.sh
EOF
printf 'scripts/my foo_test.sh\n' >"$R/scripts/scans.notrun"
mk "$R/scripts/my foo_test.sh"
(cd "$R" && git add -A && git commit -qm base) || exit 2
out=$(cd "$R" && scripts/unrun_test.sh 2>&1); rc=$?
[ "$rc" -eq 0 ] || fail "3 space path in scans.notrun failed ($rc): $out"

# 4. Glob-matched test with a space skipped by case, NOT in scans.notrun: must FAIL.
R="$T/space_skip"
setup_repo "$R"
cat >"$R/scripts/scans" <<'EOF'
step unrun scripts/unrun_test.sh
for t in scripts/zz_rev*_x_*_test.sh; do
	case $t in */"zz_rev_x_my skip_test.sh") continue ;; esac
	has "$t" && step x "$t"
done
EOF
mk "$R/scripts/zz_rev_x_keep_test.sh"
mk "$R/scripts/zz_rev_x_my skip_test.sh"
(cd "$R" && git add -A && git commit -qm base) || exit 2
out=$(cd "$R" && scripts/unrun_test.sh 2>&1); rc=$?
if [ "$rc" -eq 0 ]; then
	fail "4 skipped space-path test passed unlisted (false green): $out"
elif ! grep -q 'zz_rev_x_my skip_test.sh is run by no step' <<<"$out"; then
	fail "4 failed for wrong reason ($rc): $out"
fi

[ "$fails" -eq 0 ] || exit 1
echo "zz_rev_unrun_odd_paths: ok"
