#!/usr/bin/env bash
# Self-contained test of scripts/scans' failfast step in a throwaway repository: stand-in
# reviewer tests (zz_rev*_failfast_*) run, in turn and without the caller's lock and land
# variables, only when scripts/check or the tests differ from editor; the known-open
# chain_attribution test is never run; a failing one fails scans. A stand-in go and
# scripts/check keep the other steps of scans quick.
set -eu
unset SCANS_ALL SCANS_NOW
ROOT=$(cd "$(dirname "$0")/.." && pwd)
. "$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)/internal/gitenv.sh" || exit 2
T=$(mktemp -d)
trap 'rm -rf "$T" 2>/dev/null || :' EXIT # cleanup never decides the verdict
fail() { echo "FAIL: $*"; exit 1; }
export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_SYSTEM=/dev/null GIT_AUTHOR_NAME=t GIT_AUTHOR_EMAIL=t@x GIT_COMMITTER_NAME=t GIT_COMMITTER_EMAIL=t@x
export TMPDIR="$T/tmp"
mkdir -p "$TMPDIR" "$T/bin" "$T/r/scripts/internal"
printf '#!/bin/sh\nexit 0\n' >"$T/bin/go" && chmod +x "$T/bin/go"
export PATH="$T/bin:$PATH"
cd "$T/r"
git init -q -b editor .
cp "$ROOT/scripts/scans" scripts/scans
cp "$ROOT/scripts/internal/gitenv.sh" scripts/internal/
printf '#!/bin/sh\nexit 0\n' >scripts/check
stub() { # stub NAME: a reviewer test that logs its name, lock variables and stdin, and fails when $T/fail-NAME exists
	cat >"scripts/$1_test.sh" <<EOF
#!/bin/sh
echo "$1 locked=\${CHECK_LOCKED:-} detached=\${LAND_DETACHED:-} stdin=\$(cat)" >>"$T/ran"
[ ! -f "$T/fail-$1" ]
EOF
}
stub zz_rev_failfast_a
stub zz_rev2_failfast_b
stub zz_rev3_failfast_chain_attribution
chmod +x scripts/*
git add . && git commit -q -m base

scans() { rc=0; rm -f "$T/ran"; out=$(CHECK_LOCKED=1 LAND_DETACHED=1 scripts/scans </dev/null 2>&1) || rc=$?; }

# 1. scripts/check and the tests as on editor (with a current daily stamp): skipped, nothing run.
date +%Y-%m-%d >"$T/r/.git/kaagaz-scans-all.stamp"
scans
grep -q '^scans: shell self-tests skipped' <<<"$out" || fail "1: no skipped line: $out"
[ ! -f "$T/ran" ] || fail "1: a test ran with scripts/check as on editor: $(cat "$T/ran")"

# 2. scripts/check edited (not committed): each test runs once, chain_attribution never, without
# the caller's CHECK_LOCKED and LAND_DETACHED, stdin closed.
echo '# edited' >>scripts/check
scans
[ $rc = 0 ] || fail "2: scans exit $rc: $out"
grep -q '^scans: ff-a      ok' <<<"$out" && grep -q '^scans: ff-b      ok' <<<"$out" || fail "2: steps not run: $out"
grep -q failfast_chain "$T/ran" && fail "2: the known-open chain_attribution test ran"
[ "$(grep -c . "$T/ran")" = 2 ] || fail "2: want two runs: $(cat "$T/ran")"
grep -q 'locked= detached= stdin=$' "$T/ran" || fail "2: lock or land variables or stdin passed on: $(cat "$T/ran")"
git checkout -q scripts/check

# 3. Only a fail-fast test differs (committed on a branch): the step runs.
git checkout -q -b br
echo '# edited' >>scripts/zz_rev2_failfast_b_test.sh && git commit -q -am "test edited"
scans
grep -q '^scans: ff-b      ok' <<<"$out" || fail "3: an edited test did not run the step: $out"

# 4. A failing test fails scans.
touch "$T/fail-zz_rev_failfast_a"
scans
[ $rc = 1 ] && grep -q '^scans: ff-a      FAIL' <<<"$out" || fail "4: a failing test: exit $rc: $out"
echo "scans_failfast_test: ok"
