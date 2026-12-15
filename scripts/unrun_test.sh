#!/usr/bin/env bash
# Every shell test in the tree (*_test.sh, tracked or not, any directory) is executable, and is run
# by a step of scripts/scans or named in scripts/scans.notrun (the only exception list). Front
# 2026-12-14, after mach/unwired found 55 tests no step ran. What scans runs is read from a dry run
# of it (SCANS_DRYRUN: every step's arguments to a file, nothing run, every gate open), not from its
# text: a path in a comment, a string or a gate whose step is gone runs nothing, and a loop's own
# skips are its own. About 4 s, so it is a self-test, not a tree step; prequeue runs it.
set -u
ROOT=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
cd "$ROOT" || exit 2
. scripts/internal/gitenv.sh || exit 2
[ -f scripts/scans ] || { echo "unrun: no scripts/scans here"; exit 2; }
T=$(mktemp -d "${TMPDIR:-/tmp}/unrun.XXXXXX") || exit 2
trap 'rm -rf "$T"' EXIT
: >"$T/ran"
# A copy of scans in a test's throwaway repository may call step and has without defining them.
SCANS_DRYRUN="$T/ran" SCANS_ALL=1 bash -c 'step() { shift; printf "%s\n" "$@" >>"$SCANS_DRYRUN"; }; has() { [ -x "$1" ]; }; . "$0"' scripts/scans </dev/null >/dev/null 2>&1
git -c core.quotepath=false ls-files -z --cached --others --exclude-standard -- '*_test.sh' >"$T/all" || { echo "unrun: git ls-files failed"; exit 2; }
nl=$'\n'
ran=$nl$(sed 's|^\./||; s|^'"$ROOT"'/||' "$T/ran")$nl
notrun=$(grep -vE '^[[:space:]]*(#|$)' scripts/scans.notrun 2>/dev/null)
has_editor() { git rev-parse -q --verify editor >/dev/null || git rev-parse -q --verify origin/editor >/dev/null; }
bad=0 n=0
while IFS= read -r -d '' f; do
	[ -e "$f" ] || continue # deleted in the worktree, not yet committed
	n=$((n + 1))
	[ -x "$f" ] || { echo "FAIL: $f is not executable (git update-index --chmod=+x, and chmod +x)"; bad=1; }
	run=0; case $ran in *"$nl$f$nl"*) run=1 ;; esac
	listed=0; case $nl$notrun$nl in *"$nl$f$nl"*) listed=1 ;; esac
	if [ $run = 0 ] && [ $listed = 0 ]; then
		echo "FAIL: $f is run by no step of scripts/scans: wire it there, or name it in scripts/scans.notrun with why"
		bad=1
	elif [ $run = 1 ] && [ $listed = 1 ]; then
		echo "FAIL: $f is named in scripts/scans.notrun but scripts/scans runs it: take it off the list"
		bad=1
	fi
done <"$T/all"
[ $n -gt 0 ] || { echo "unrun: no shell tests found (git ls-files)"; exit 2; }
while IFS= read -r f; do
	[ -n "$f" ] && [ ! -e "$f" ] || continue
	# kept out of the public tree with its private script; where editor is here, a FAIL (as absent.sh)
	grep -qxF "$f" scripts/public-private-tests.txt 2>/dev/null && ! has_editor && continue
	echo "FAIL: scripts/scans.notrun names $f, which is not here"; bad=1
done <<<"$notrun"
[ $bad = 0 ] || exit 1
echo "unrun: ok: $n shell tests, each run by scripts/scans or named in scripts/scans.notrun"
