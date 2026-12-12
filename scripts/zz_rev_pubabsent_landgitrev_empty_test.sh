#!/usr/bin/env bash
# Reviewer test (mach/public-absent-scripts, round 1, SMALL):
# In scripts/scans, landgitrev() loops over `scripts/zz_rev*_landgit_*_test.sh`, skips missing or
# non-executable entries via `has "$t" || continue`, and unconditionally echoes "reviewer tests pass"
# and exits 0. When zero landgit reviewer tests exist to run, scans still prints
# `scans: landgitrev ok (reviewer tests pass)`.
set -eu
unset CHECK_LOCKED CHECK_NOLOCK CHECK_LOCK_BAIL LOCK KAAGAZ_CHECK_LOCK KAAGAZ_BTEST_LOCK KAAGAZ_LAND_LOG KAAGAZ_LAND_RUNS KAAGAZ_LAND_TREE
ROOT=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
. "$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)/internal/gitenv.sh" || exit 2
T=$(mktemp -d)
trap 'chmod -R u+w "$T" 2>/dev/null || :; rm -rf "$T" 2>/dev/null || :' EXIT
export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_SYSTEM=/dev/null GIT_AUTHOR_NAME=t GIT_AUTHOR_EMAIL=t@x GIT_COMMITTER_NAME=t GIT_COMMITTER_EMAIL=t@x
export TMPDIR="$T/tmp" GOWORK=off; mkdir -p "$TMPDIR"
export KAAGAZ_CHECK_LOCK="$TMPDIR/kaagaz-check.lock" KAAGAZ_LAND_LOG="$T/fail.log" KAAGAZ_LAND_RUNS="$T/runs.log"
case " ${GOFLAGS:-} " in *" -trimpath "*) ;; *) export GOFLAGS="${GOFLAGS:+$GOFLAGS }-trimpath" ;; esac
[ -n "${GOROOT:-}" ] || export GOROOT="$(go env GOROOT)"

R="$T/repo"
git init -q -b main "$R"
mkdir -p "$R/scripts/internal" "$R/scripts/dropcheck" "$R/scripts/clockscan"
cp "$ROOT/scripts/scans" "$R/scripts/"
cp "$ROOT/scripts/internal/absent.sh" "$ROOT/scripts/internal/gitenv.sh" "$R/scripts/internal/"
printf 'module tmp.test/emptyrev\n\ngo 1.21\n' >"$R/go.mod"
printf 'package main\nfunc main() {}\n' >"$R/scripts/dropcheck/main.go"
printf 'package main\nfunc main() {}\n' >"$R/scripts/clockscan/main.go"
chmod +x "$R/scripts/scans"
(cd "$R" && git add -A && git commit -qm base)

rc=0
(cd "$R" && scripts/scans) >"$T/out" 2>"$T/err" || rc=$?
[ "$rc" -eq 0 ] || { echo "FAIL: scans exited $rc: $(cat "$T/out")"; exit 1; }
if grep -q '^scans: landgitrev ok (reviewer tests pass)' "$T/out"; then
	echo "FAIL: scans reported 'landgitrev ok (reviewer tests pass)' when zero landgit reviewer tests existed:"
	grep 'landgitrev' "$T/out"
	exit 1
fi
echo "zz_rev_pubabsent_landgitrev_empty_test: ok"
