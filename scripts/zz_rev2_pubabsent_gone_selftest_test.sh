#!/usr/bin/env bash
# Reviewer test (mach/public-absent-scripts, round 2, SMALL):
# absent.sh's rule is "missing while editor has it is not absent: it runs and fails". scripts/scans
# applies it to private scripts and to listed reviewer tests, but its has() skips any other test it
# names when the file is gone or not executable ("scans: X is not in this tree: skipping it", or
# "... is not executable: skipping it") and scans passes, without asking editor. On a developer
# branch that deletes a public self-test editor has (or drops its x bit), scans is green: a false
# green with a line on stderr, where the same branch deleting a listed reviewer test fails.
# Wanted: scans fails (non-zero) in both cases, as it does for a listed test or a private script.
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
fails=0
bad() { echo "FAIL: $*"; fails=$((fails + 1)); }

# A repository whose editor has scans' own helpers and two passing self-tests scans names
# (claim_test.sh, hooks_test.sh); branch feat is cut from it.
R="$T/repo"
git init -q -b editor "$R"
mkdir -p "$R/scripts/internal" "$R/scripts/dropcheck" "$R/scripts/clockscan"
cp "$ROOT/scripts/scans" "$R/scripts/"
cp "$ROOT/scripts/internal/absent.sh" "$ROOT/scripts/internal/gitenv.sh" "$R/scripts/internal/"
printf 'module tmp.test/gone\n\ngo 1.21\n' >"$R/go.mod"
printf 'package main\nfunc main() {}\n' >"$R/scripts/dropcheck/main.go"
printf 'package main\nfunc main() {}\n' >"$R/scripts/clockscan/main.go"
for t in claim hooks; do printf '#!/bin/sh\necho %s_test: ok\n' "$t" >"$R/scripts/${t}_test.sh"; done
chmod +x "$R/scripts/scans" "$R/scripts/"*_test.sh
(cd "$R" && git add -A && git commit -qm base && git checkout -qb feat)

# The baseline: on feat as on editor, scans passes and runs both.
rc=0
(cd "$R" && scripts/scans) >"$T/out" 2>"$T/err" || rc=$?
if [ $rc != 0 ] || ! grep -q '^scans: claim .*ok' "$T/out" || ! grep -q '^scans: hooks .*ok' "$T/out"; then
	echo "FAIL: setup: scans on a branch as editor: exit $rc: $(cat "$T/out" "$T/err")"
	exit 1
fi

# a. the branch deletes claim_test.sh, which editor has
(cd "$R" && git rm -q scripts/claim_test.sh && git commit -qm "claim test gone")
rc=0
(cd "$R" && scripts/scans) >"$T/out" 2>"$T/err" || rc=$?
[ $rc != 0 ] || bad "a. scans passed (exit 0) with scripts/claim_test.sh deleted on a branch while editor has it; stderr: $(grep claim "$T/err")"

# b. the branch drops hooks_test.sh's x bit (editor's is executable)
(cd "$R" && git checkout -q editor -- scripts/claim_test.sh && chmod -x scripts/hooks_test.sh && git add -A && git commit -qm "hooks test not executable")
rc=0
(cd "$R" && scripts/scans) >"$T/out" 2>"$T/err" || rc=$?
[ $rc != 0 ] || bad "b. scans passed (exit 0) with scripts/hooks_test.sh not executable on a branch while editor's is; stderr: $(grep hooks "$T/err")"

[ $fails = 0 ] || exit 1
echo "zz_rev2_pubabsent_gone_selftest: ok"
