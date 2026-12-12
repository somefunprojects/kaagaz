#!/usr/bin/env bash
# Reviewer test (round 3, mach/land-xs, SMALL): scripts/land removes the landed branch from
# notes/LAND-FIRST with `awk -v b="$branch" '{ t = $0; ... } t != b'`. In POSIX/BSD awk, `!=`
# compares numeric-looking strings numerically ("01" == "1", "1.0" == "1", "1e2" == "100"), unlike
# `grep -vxF` on editor. When branch `1` lands while distinct valid git branches `01` and `1.0`
# are also marked in notes/LAND-FIRST, landing `1` silently drops `01` and `1.0` too.
set -eu
unset CHECK_LOCKED CHECK_NOLOCK CHECK_LOCK_BAIL LOCK KAAGAZ_CHECK_LOCK KAAGAZ_LAND_LOG KAAGAZ_LAND_RUNS KAAGAZ_LAND_TREE LOCK_TICKET LOCK_ARRIVAL LAND_DETACHED LAND_FOREGROUND LAND_LOCK_POLL LAND_OUT LAND_WITHDRAW_WAIT CDPATH
ROOT=$(cd "$(dirname "$0")/.." && pwd)
. "$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)/internal/gitenv.sh" || exit 2
T=$(mktemp -d)
cleanup() { # kill only PIDs this test started
	local p
	for p in $(cat "$T/pids" $(find "$T" -path '*/kaagaz-land-out/*.pid') 2>/dev/null); do kill -KILL "$p" 2>/dev/null || :; done
	chmod -R u+w "$T" 2>/dev/null || :
	rm -rf "$T" 2>/dev/null || :
}
trap cleanup EXIT
export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_SYSTEM=/dev/null GIT_AUTHOR_NAME=t GIT_AUTHOR_EMAIL=t@x GIT_COMMITTER_NAME=t GIT_COMMITTER_EMAIL=t@x
export TMPDIR="$T/tmp" GOWORK=off; mkdir -p "$TMPDIR"

M="$T/main"
export KAAGAZ_CHECK_LOCK="$T/check.lock" KAAGAZ_LAND_RUNS="$T/runs.log" KAAGAZ_LAND_LOG="$T/fail.log"
git init -q -b editor "$M"
(
	cd "$M"
	mkdir -p scripts/internal notes
	cp "$ROOT/scripts/land" scripts/
	cp "$ROOT/scripts/internal/lock.sh" "$ROOT/scripts/internal/gitenv.sh" scripts/internal/
	printf '#!/bin/sh\nexit 0\n' >scripts/check
	chmod +x scripts/check
	printf '# NEXT\n' >notes/NEXT.md; printf '# CHECK\n' >notes/CHECK.md; echo base >a.txt
	printf '# LAND-FIRST\n01\n1\n1.0\n1e2\n100\n' >notes/LAND-FIRST
	git add . && git commit -q -m base
)
git -C "$M" worktree add -q -b 1 "$T/b1" editor
(cd "$T/b1" && echo one >one.txt && git add one.txt && git commit -q -m "branch 1")

rc=0; out=$(cd "$T/b1" && LAND_FOREGROUND=1 scripts/land 2>&1) || rc=$?
[ "$rc" = 0 ] || { echo "FAIL: branch 1 did not land ($rc): $out"; exit 1; }

lf=$(git -C "$M" show editor:notes/LAND-FIRST 2>/dev/null || :)
fails=0
bad() { echo "FAIL: $*"; fails=$((fails + 1)); }
printf '%s\n' "$lf" | grep -qxF '1' && bad "landed branch 1 is still in notes/LAND-FIRST: [$(printf '%s' "$lf" | tr '\n' '|')]"
for keep in 01 1.0 1e2 100; do
	printf '%s\n' "$lf" | grep -qxF "$keep" ||
		bad "distinct marked branch $keep was dropped from notes/LAND-FIRST when branch 1 landed: [$(printf '%s' "$lf" | tr '\n' '|')]"
done

[ "$fails" -eq 0 ] || exit 1
echo "PASS"
