#!/usr/bin/env bash
# Reviewer test (rev-gatedup, SMALL): an untracked executable narrow-gated test file (here
# scripts/zz_rev_failfast_untracked_test.sh) opens scripts/scans' outer gate via `git ls-files -o`
# (line 162, printing "running all shell self-tests"), yet its narrow gate (line 322) checks only
# `git diff --quiet editor -- ...`, which ignores untracked files. So the failing untracked test
# never runs and scripts/scans exits 0 (false green on a local uncommitted test).
set -eu
unset CHECK_LOCKED CHECK_NOLOCK CHECK_LOCK_BAIL LOCK KAAGAZ_CHECK_LOCK SCANS_ALL SCANS_NOW FULLTIER_WT FULLTIER_SHA FULLTIER_DEADLINE FULLTIER_POLL CHECK_KNOWN_SKIP
ROOT=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
. "$ROOT/scripts/internal/gitenv.sh" || exit 2
T=$(mktemp -d)
trap 'chmod -R u+w "$T" 2>/dev/null || :; rm -rf "$T" 2>/dev/null || :' EXIT
export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_SYSTEM=/dev/null GIT_AUTHOR_NAME=t GIT_AUTHOR_EMAIL=t@x GIT_COMMITTER_NAME=t GIT_COMMITTER_EMAIL=t@x
export TMPDIR="$T/tmp"; mkdir -p "$TMPDIR" "$T/bin"
printf '#!/bin/sh\nexit 0\n' >"$T/bin/go"; chmod +x "$T/bin/go"
export PATH="$T/bin:$PATH"

R="$T/repo"
git init -q -b editor "$R"
cd "$R"
mkdir -p scripts/internal notes
cp "$ROOT/scripts/scans" "$ROOT/scripts/check" scripts/
cp "$ROOT/scripts/internal/gitenv.sh" "$ROOT/scripts/internal/lock.sh" scripts/internal/
for t in $(grep -oE 'scripts/[A-Za-z0-9_]+_test\.sh' "$ROOT/scripts/scans" | sort -u) \
	scripts/zz_nightlyrev3_fetchcap_test.sh scripts/zz_nightlyrev3_knownmask_test.sh scripts/zz_rev_landgit_a_test.sh; do
	printf '#!/bin/sh\nexit 0\n' >"$t"
done
chmod +x scripts/* scripts/internal/*
printf 'package p\n' >prod.go
git add -A && git commit -q -m base

git checkout -q -b rev-local editor
printf '2026-12-14\n' >"$R/.git/kaagaz-scans-all.stamp"
cat >scripts/zz_rev_failfast_untracked_test.sh <<EOF
#!/bin/sh
echo "ran" >>"$T/ran"
echo "planted failure"
exit 1
EOF
chmod +x scripts/zz_rev_failfast_untracked_test.sh

rc=0
SCANS_NOW="2026-12-14 08:30" scripts/scans </dev/null >"$T/out" 2>"$T/err" || rc=$?
if [ "$rc" = 0 ] || [ ! -f "$T/ran" ]; then
	echo "FAIL: untracked failing narrow-gated test opened outer gate ($(grep '^scans:' "$T/err" | tr '\n' '|')) but did not run (exit $rc)"
	exit 1
fi
echo "zz_rev_mech_gatedup_untracked_narrow_test: ok"
