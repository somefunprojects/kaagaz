#!/usr/bin/env bash
# Reviewer test (mach/queue-trio, Piece 3): scripts/bprobe now invokes git via lock_runline() in
# scripts/internal/lock.sh, but bprobe does not source scripts/internal/gitenv.sh. An inherited
# GIT_DIR pointing to another repository hijacks lock_runline's git calls, logging the wrong
# repository's branch name (and, on the default shared log, writing to the wrong repository's log).
set -eu
unset CHECK_LOCKED CHECK_NOLOCK CHECK_LOCK_BAIL LOCK KAAGAZ_CHECK_LOCK KAAGAZ_BTEST_LOCK KAAGAZ_LAND_LOG KAAGAZ_LAND_RUNS KAAGAZ_LAND_TREE LOCK_TICKET LOCK_ARRIVAL
ROOT=$(cd "$(dirname "$0")/.." && pwd)
. "$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)/internal/gitenv.sh" || exit 2
T=$(mktemp -d)
cleanup() { chmod -R u+w "$T" 2>/dev/null || :; rm -rf "$T" 2>/dev/null || :; }
trap cleanup EXIT
export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_SYSTEM=/dev/null GIT_AUTHOR_NAME=t GIT_AUTHOR_EMAIL=t@x GIT_COMMITTER_NAME=t GIT_COMMITTER_EMAIL=t@x
export TMPDIR="$T/tmp" GOWORK=off; mkdir -p "$TMPDIR"

R1="$T/real-repo"
R2="$T/other-repo"
git init -q -b real-branch "$R1"
(
	cd "$R1"
	printf 'module tmp.test/bpge\n\ngo 1.21\n' >go.mod
	printf 'package bpge\n\nimport "testing"\n\nfunc TestAlpha(t *testing.T) {}\n' >a_test.go
	git add . && git commit -q -m real
)
git init -q -b wrong-branch "$R2"
(cd "$R2" && echo x >x.txt && git add x.txt && git commit -q -m other)

RUNS="$T/runs.log"
(
	cd "$R1"
	GIT_DIR="$R2/.git" \
		KAAGAZ_CHECK_LOCK="$T/check.lock" \
		KAAGAZ_BTEST_LOCK="$T/btest.lock" \
		KAAGAZ_LAND_RUNS="$RUNS" \
		"$ROOT/scripts/bprobe" . TestAlpha -count=2
) >"$T/bp.out" 2>&1 || { echo "SETUP FAIL: bprobe exited non-zero: $(cat "$T/bp.out")"; exit 1; }

line=$(sed -n '1p' "$RUNS" 2>/dev/null || true)
br=$(printf '%s\n' "$line" | cut -f4)
if [ "$br" != "real-branch" ]; then
	echo "FAIL: bprobe with inherited GIT_DIR logged branch '$br' instead of 'real-branch': $line"
	exit 1
fi
echo PASS
