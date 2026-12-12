#!/usr/bin/env bash
# Reviewer test (mach/public-absent-scripts, round 3, SMALL):
# scripts/scans has() only fails on a present, non-executable test when editor has it executable
# (100755). Otherwise it logs "not executable, nor is editor's: skipping it" and returns 1 without
# setting rc=1, giving a false green:
#   a. On a branch of editor, a brand-new test added without +x (not on editor yet) is skipped and
#      scans exits 0.
#   b. In a public-shaped tree (no editor branch), a non-executable public test is skipped and
#      scans exits 0.
# Fix (deletion): delete the editor check and skip branch in has() for `[ -e "$1" ] || [ -L "$1" ]`
# so any present non-executable test always fails scans.
set -eu
unset CHECK_LOCKED CHECK_NOLOCK CHECK_LOCK_BAIL LOCK KAAGAZ_CHECK_LOCK KAAGAZ_BTEST_LOCK KAAGAZ_LAND_LOG KAAGAZ_LAND_RUNS KAAGAZ_LAND_TREE
ROOT=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
. "$ROOT/scripts/internal/gitenv.sh" || exit 2
T=$(mktemp -d)
trap 'chmod -R u+w "$T" 2>/dev/null || :; rm -rf "$T" 2>/dev/null || :' EXIT
export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_SYSTEM=/dev/null GIT_AUTHOR_NAME=t GIT_AUTHOR_EMAIL=t@x GIT_COMMITTER_NAME=t GIT_COMMITTER_EMAIL=t@x
export TMPDIR="$T/tmp" GOWORK=off; mkdir -p "$TMPDIR"
export KAAGAZ_CHECK_LOCK="$TMPDIR/kaagaz-check.lock" KAAGAZ_LAND_LOG="$T/fail.log" KAAGAZ_LAND_RUNS="$T/runs.log"
case " ${GOFLAGS:-} " in *" -trimpath "*) ;; *) export GOFLAGS="${GOFLAGS:+$GOFLAGS }-trimpath" ;; esac
[ -n "${GOROOT:-}" ] || export GOROOT="$(go env GOROOT)"
fails=0
bad() { echo "FAIL: $*"; fails=$((fails + 1)); }

mkrepo() {
	local dir=$1 branch=$2
	git init -q -b "$branch" "$dir"
	mkdir -p "$dir/scripts/internal" "$dir/scripts/dropcheck" "$dir/scripts/clockscan"
	cp "$ROOT/scripts/scans" "$dir/scripts/"
	cp "$ROOT/scripts/internal/absent.sh" "$ROOT/scripts/internal/gitenv.sh" "$dir/scripts/internal/"
	printf 'module tmp.test/nonexec\n\ngo 1.21\n' >"$dir/go.mod"
	printf 'package main\nfunc main() {}\n' >"$dir/scripts/dropcheck/main.go"
	printf 'package main\nfunc main() {}\n' >"$dir/scripts/clockscan/main.go"
	printf '#!/bin/sh\necho claim_test: ok\n' >"$dir/scripts/claim_test.sh"
	chmod +x "$dir/scripts/scans" "$dir/scripts/claim_test.sh"
	(cd "$dir" && git add -A && git commit -qm base)
}

# a. Brand-new non-executable test on a branch cut from editor (not on editor yet).
mkrepo "$T/a" editor
(
	cd "$T/a"
	git checkout -qb feat
	printf '#!/bin/sh\necho "should fail"\nexit 1\n' >scripts/zz_rev_bprobenarrow_new_test.sh
	chmod -x scripts/zz_rev_bprobenarrow_new_test.sh
	git add -A && git commit -qm "add non-executable test"
)
rc=0
(cd "$T/a" && scripts/scans) >"$T/a.out" 2>"$T/a.err" || rc=$?
[ "$rc" -ne 0 ] || bad "a. scans passed (exit 0) with a new non-executable test on a branch; stderr: $(grep bprobenarrow "$T/a.err" || true)"

# b. Public-shaped tree (no editor branch) with a present, non-executable public test.
mkrepo "$T/b" main
(cd "$T/b" && chmod -x scripts/claim_test.sh && git add -A && git commit -qm "drop x bit")
rc=0
(cd "$T/b" && scripts/scans) >"$T/b.out" 2>"$T/b.err" || rc=$?
[ "$rc" -ne 0 ] || bad "b. scans passed (exit 0) in a public tree with scripts/claim_test.sh not executable; stderr: $(grep claim "$T/b.err" || true)"

[ "$fails" -eq 0 ] || exit 1
echo "zz_rev3_pubabsent_nonexec_new_test: ok"
