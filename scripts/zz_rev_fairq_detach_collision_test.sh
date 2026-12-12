#!/usr/bin/env bash
# Reviewer test (round 1, mach/fair-queue): a stale kaagaz-land-out/<branch>.<pid>.rc left by an
# earlier run within the 7-day retention window must not cause a new scripts/land run (whose caller
# PID collides on PID reuse, or across branches like a/b and a_b) to exit 0 immediately on a
# failing land (false green).
set -eu
unset CHECK_LOCKED CHECK_NOLOCK LOCK KAAGAZ_CHECK_LOCK KAAGAZ_LAND_LOG KAAGAZ_LAND_RUNS KAAGAZ_LAND_TREE LOCK_TICKET LOCK_ARRIVAL LAND_DETACHED LAND_FOREGROUND
ROOT=$(cd "$(dirname "$0")/.." && pwd)
. "$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)/internal/gitenv.sh" || exit 2
T=$(mktemp -d)
cleanup() {
	local p
	for p in $(find "$T" -path '*/kaagaz-land-out/*.pid' -exec cat {} + 2>/dev/null); do
		kill -KILL "$p" 2>/dev/null || :
	done
	chmod -R u+w "$T" 2>/dev/null || :
	rm -rf "$T" 2>/dev/null || :
}
trap cleanup EXIT
export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_SYSTEM=/dev/null GIT_AUTHOR_NAME=t GIT_AUTHOR_EMAIL=t@x GIT_COMMITTER_NAME=t GIT_COMMITTER_EMAIL=t@x
export TMPDIR="$T/tmp"; mkdir -p "$TMPDIR"
export KAAGAZ_CHECK_LOCK="$T/check.lock"

M="$T/main"
git init -q -b editor "$M"
(
	cd "$M"
	mkdir -p scripts/internal notes
	cp "$ROOT/scripts/land" scripts/
	cp "$ROOT/scripts/internal/lock.sh" "$ROOT/scripts/internal/gitenv.sh" scripts/internal/
	# Fake check that always fails after a brief delay.
	printf '#!/bin/sh\nsleep 0.2\necho "what failed (1):"\necho "  p: TestBroken"\nexit 1\n' >scripts/check
	chmod +x scripts/check
	printf '# NEXT\n' >notes/NEXT.md; printf '# CHECK\n' >notes/CHECK.md; echo a >a.txt
	git add . && git commit -q -m base
)
git -C "$M" worktree add -q -b feat "$T/feat" editor
(cd "$T/feat" && echo broken >b.txt && git add b.txt && git commit -q -m "feat change")

before_editor=$(git -C "$M" rev-parse editor)

# Pre-plant a stale .rc/.out for the exact caller PID (exec keeps $$), simulating PID reuse
# within kaagaz-land-out's 7-day retention window after an earlier successful landing.
rc=0
out=$(
	cd "$T/feat"
	mkdir -p "$M/.git/kaagaz-land-out"
	sh -c '
		o="$1/feat.$$"
		printf "0\n" >"$o.rc"
		printf "land: editor is now oldsha (feat landed)\n" >"$o.out"
		exec scripts/land
	' sh "$M/.git/kaagaz-land-out" 2>&1
) || rc=$?

# Wait briefly so any detached child writes its .pid before cleanup runs.
sleep 0.5
after_editor=$(git -C "$M" rev-parse editor)

if [ "$rc" -eq 0 ]; then
	echo "FAIL: scripts/land exited 0 (false green) on a failing check because stale kaagaz-land-out/feat.<pid>.rc existed (editor before=$before_editor after=$after_editor; output: $out)"
	exit 1
fi
if grep -q 'oldsha (feat landed)' <<<"$out"; then
	echo "FAIL: scripts/land printed stale output from an earlier run: $out"
	exit 1
fi
echo PASS
