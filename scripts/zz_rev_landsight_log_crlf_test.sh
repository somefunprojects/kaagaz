#!/usr/bin/env bash
# Reviewer failing test for scripts/land sightings on a CRLF failure log (Question c):
# sightings does not strip trailing CR (\r) from lines in kaagaz-land-failures.log, so on a CRLF
# log the last (or only) test name in $6 retains \r and fails exact comparison `a[i] == n`.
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
	printf '| test | owner |\n|---|---|\n' >notes/FLAKES.md
	printf 'package p\nimport "testing"\nfunc TestOnly(t *testing.T) {}\nfunc TestSecond(t *testing.T) {}\n' >p/a_test.go
	git add -A && git commit -qm base
)
git -C "$M" worktree add -q -b feat "$W" editor
(cd "$W" && echo x >x.txt && git add x.txt && git commit -qm feat)

d2=$(date -v-2d +%Y-%m-%dT%H:%M:%S%z 2>/dev/null || date -d '2 days ago' +%Y-%m-%dT%H:%M:%S%z)
printf '%s\tcheck\tb_only\te\tload=3.5\tp:TestOnly\r\n' "$d2" >"$KAAGAZ_LAND_LOG"
printf '%s\tcheck\tb_two\te\tload=4.5\tp:TestFirst,p:TestSecond\r\n' "$d2" >>"$KAAGAZ_LAND_LOG"

printf '%s\n' \
	'what failed (2):' \
	'  p: TestOnly, TestSecond' \
	'first failure:' \
	'  boom' >"$SIGHT_OUT"

rc=0
out=$(cd "$W" && scripts/land 2>&1 </dev/null) || rc=$?
[ "$rc" = 1 ] || bad "land exited $rc, want 1: $out"

sl() { grep -F "land: sightings $1: " <<<"$out" || true; }

l=$(sl p:TestOnly)
[ -n "$l" ] || bad "missing sightings line for p:TestOnly"
if ! grep -qF "red 2 time(s) in 7 days" <<<"$l" || ! grep -qF "before: b_only load=3.5;" <<<"$l"; then
	bad "CRLF single-test line was missed: $l"
fi

l=$(sl p:TestSecond)
[ -n "$l" ] || bad "missing sightings line for p:TestSecond"
if ! grep -qF "red 2 time(s) in 7 days" <<<"$l" || ! grep -qF "before: b_two load=4.5;" <<<"$l"; then
	bad "CRLF last-test-in-list line was missed: $l"
fi

[ "$fails" = 0 ] || exit 1
echo "zz_rev_landsight_log_crlf_test: ok"
