#!/usr/bin/env bash
# Reviewer failing test for scripts/land sightings FLAKES.md matching (Question d):
# 1. `notes/FLAKES.md` starts with header `| test | owner | flake or product | seen |`. Because
#    sightings scans all rows (including the header) and extracts `t=${t%% *}` = "test" from a real
#    scripts/check timeout line (`  p: test timed out after 10m0s (running: TestNeverFlaked)`),
#    every test timeout in any package falsely prints `FLAKES row: yes`.
# 2. Because `split($2, w, /[^A-Za-z0-9_]+/)` splits on `/`, a FLAKES row naming a subtest
#    `| p TestParent/TestChild |` falsely prints `FLAKES row: yes` for an unrelated top-level test
#    `p:TestChild`.
set -eu
unset CHECK_LOCKED CHECK_NOLOCK CHECK_LOCK_BAIL LOCK KAAGAZ_CHECK_LOCK KAAGAZ_BTEST_LOCK KAAGAZ_LAND_LOG KAAGAZ_LAND_RUNS KAAGAZ_LAND_TREE LOCK_TICKET LOCK_ARRIVAL LAND_FOREGROUND LAND_DETACHED
ROOT=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
. "$ROOT/scripts/internal/gitenv.sh" || exit 2
T=$(mktemp -d)
trap 'chmod -R u+w "$T" 2>/dev/null; rm -rf "$T" 2>/dev/null || :' EXIT
export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_SYSTEM=/dev/null GIT_AUTHOR_NAME=t GIT_AUTHOR_EMAIL=t@x GIT_COMMITTER_NAME=t GIT_COMMITTER_EMAIL=t@x
export TMPDIR="$T/tmp"; mkdir -p "$TMPDIR"
export KAAGAZ_CHECK_LOCK="$T/check.lock" KAAGAZ_LAND_LOG="$T/fail.log" KAAGAZ_LAND_RUNS="$T/runs.log" KAAGAZ_LAND_TREE="$T/landtree"
export SIGHT_OUT="$T/out"

fails=0
bad() { echo "FAIL: $*"; fails=$((fails + 1)); }

M="$T/main" W="$T/wt"
git init -q -b editor "$M"
(
	cd "$M"
	mkdir -p scripts/internal notes p
	cp "$ROOT/scripts/land" scripts/
	cp "$ROOT/scripts/internal/lock.sh" "$ROOT/scripts/internal/gitenv.sh" scripts/internal/
	printf '#!/bin/sh\ncat "$SIGHT_OUT"\nexit 1\n' >scripts/check
	chmod +x scripts/check
	printf '# NEXT\n' >notes/NEXT.md
	cat <<'EOF' >notes/FLAKES.md
# Reds that pass alone

| test | owner | flake or product | seen |
|---|---|---|---|
| p TestParent/TestChild | Machinery | subtest only; unrelated to top-level TestChild | 2026-12-13 |
EOF
	printf 'package p\nimport "testing"\nfunc TestNeverFlaked(t *testing.T) {}\nfunc TestChild(t *testing.T) {}\n' >p/a_test.go
	git add -A && git commit -qm base
)
git -C "$M" worktree add -q -b feat "$W" editor
(cd "$W" && echo x >x.txt && git add x.txt && git commit -qm feat)

printf '%s\n' \
	'what failed (2):' \
	'  p: test timed out after 10m0s (running: TestNeverFlaked), TestChild' \
	'first failure:' \
	'  panic: test timed out after 10m0s' >"$SIGHT_OUT"

rc=0
out=$(cd "$W" && scripts/land 2>&1 </dev/null) || rc=$?
[ "$rc" = 1 ] || bad "land exited $rc, want 1: $out"

# Case 1: timeout for TestNeverFlaked must not say `FLAKES row: yes` by matching the `| test |` header.
lt=$(grep -F "land: sightings p:test timed out" <<<"$out" || true)
if [ -n "$lt" ] && grep -qF "FLAKES row: yes" <<<"$lt"; then
	bad "timeout line matched FLAKES.md header '| test |' and reported FLAKES row: yes: $lt"
fi

# Case 2: top-level p:TestChild must not match `| p TestParent/TestChild |`.
lc=$(grep -F "land: sightings p:TestChild: " <<<"$out" || true)
[ -n "$lc" ] || bad "missing sightings line for p:TestChild: $out"
if ! grep -qF "FLAKES row: no" <<<"$lc"; then
	bad "top-level TestChild matched subtest segment in '| p TestParent/TestChild |': $lc"
fi

[ "$fails" = 0 ] || exit 1
echo "zz_rev_landsight_flakes_match_test: ok"
