#!/usr/bin/env bash
# Reviewer test (round 3 of fulltier's known reds), BIG, not caused by this piece (same on editor): the
# front's ruling is that no environment variable may turn land's gate green. GOFLAGS is one: scripts/check
# keeps a caller's GOFLAGS and only adds -trimpath and -parallel=6 (scripts/land keeps it too and runs
# check fast under it), and go test reads test flags from GOFLAGS. Where check passes no flag of its own
# (it passes -skip for check.serial, so a -skip in GOFLAGS loses), GOFLAGS=-run=^TestB$ runs only TestB,
# and GOFLAGS=-exec=/usr/bin/true runs no test binary at all, each reported "ok". Real scripts/check fast
# on a throwaway module shaped like the repository (a check.serial line): a red TestA must FAIL fast.
set -eu
unset CHECK_LOCKED CHECK_NOLOCK LOCK KAAGAZ_CHECK_LOCK CHECK_SHARDS CHECK_JOBS CHECK_P CHECK_SHARD_TIMEOUT CHECK_FAILFAST CHECK_FAILFAST_GRACE CHECK_KNOWN_SKIP KAAGAZ_LAND_LOG KAAGAZ_LAND_RUNS KAAGAZ_LAND_TREE GOFLAGS
ROOT=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
. "$ROOT/scripts/internal/gitenv.sh" || exit 2
T=$(mktemp -d)
trap 'chmod -R u+w "$T" 2>/dev/null; rm -rf "$T" 2>/dev/null || :' EXIT
fail() { echo "FAIL: $*"; exit 1; }
export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_SYSTEM=/dev/null GIT_AUTHOR_NAME=t GIT_AUTHOR_EMAIL=t@x GIT_COMMITTER_NAME=t GIT_COMMITTER_EMAIL=t@x
export TMPDIR="$T/tmp" CHECK_NOLOCK=1 CHECK_NOCACHE=1 KAAGAZ_MACVM_NAME="absent-ftknown-goflags-$$"
mkdir -p "$TMPDIR"
git init -q -b editor "$T/repo"; cd "$T/repo"
mkdir -p scripts/internal notes a
cp "$ROOT/scripts/check" scripts/; cp "$ROOT/scripts/internal/lock.sh" "$ROOT/scripts/internal/gitenv.sh" scripts/internal/
printf 'module example.com/ftgoflags\n\ngo 1.24\n' >go.mod
printf 'package a\n\nimport "testing"\n\nfunc TestA(t *testing.T) { t.Fatal("red") }\nfunc TestB(t *testing.T) {}\nfunc TestS(t *testing.T) {}\n' >a/a_test.go
printf 'a TestS wall clock (as the repository has lines here)\n' >scripts/check.serial
git add . && git commit -qm base
# setup: without GOFLAGS, check fast fails on TestA
rc=0; out=$(scripts/check fast 2>&1) || rc=$?
[ $rc != 0 ] || fail "setup: check fast passed a failing TestA: $out"
echo "setup ok: check fast FAILs on the red TestA"
bad=""
for g in '-run=^TestB$' '-exec=/usr/bin/true'; do
	rc=0; out=$(GOFLAGS="$g" scripts/check fast 2>&1) || rc=$?
	[ $rc != 0 ] || bad="$bad GOFLAGS=$g passed ($(grep -m1 '^fast ' <<<"$out"));"
done
[ -z "$bad" ] || fail "check fast went green over the red TestA from the environment alone:$bad"
echo "ok: zz_rev3_ftknown_goflags_test"
