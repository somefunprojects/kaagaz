#!/usr/bin/env bash
# Reviewer test (round 1, mach/fair-queue): if $common/kaagaz-land-out cannot be written,
# scripts/land must fail promptly instead of hanging forever in `while [ ! -e "$o.rc" ]`.
set -eu
unset CHECK_LOCKED CHECK_NOLOCK LOCK KAAGAZ_CHECK_LOCK KAAGAZ_LAND_LOG KAAGAZ_LAND_RUNS KAAGAZ_LAND_TREE LOCK_TICKET LOCK_ARRIVAL LAND_DETACHED LAND_FOREGROUND
ROOT=$(cd "$(dirname "$0")/.." && pwd)
. "$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)/internal/gitenv.sh" || exit 2
T=$(mktemp -d)
PIDS=""
cleanup() {
	local p
	for p in $PIDS; do kill -KILL "$p" 2>/dev/null || :; done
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
	printf '#!/bin/sh\nexit 0\n' >scripts/check
	chmod +x scripts/check
	printf '# NEXT\n' >notes/NEXT.md; printf '# CHECK\n' >notes/CHECK.md; echo a >a.txt
	git add . && git commit -q -m base
)
git -C "$M" worktree add -q -b feat "$T/feat" editor
(cd "$T/feat" && echo x >x.txt && git add x.txt && git commit -q -m feat)

# Make kaagaz-land-out unwritable.
mkdir -p "$M/.git/kaagaz-land-out"
chmod 555 "$M/.git/kaagaz-land-out"

(cd "$T/feat" && exec scripts/land) >"$T/out" 2>&1 &
lpid=$!
PIDS="$PIDS $lpid"

exited=0
for _ in $(seq 1 40); do
	if ! kill -0 "$lpid" 2>/dev/null; then
		exited=1
		break
	fi
	sleep 0.1
done

if [ "$exited" = 0 ]; then
	echo "FAIL: scripts/land hung (>4s) when kaagaz-land-out is unwritable (output: $(cat "$T/out"))"
	exit 1
fi
rc=0
wait "$lpid" || rc=$?
if [ "$rc" -eq 0 ]; then
	echo "FAIL: scripts/land exited 0 when kaagaz-land-out is unwritable"
	exit 1
fi
echo PASS
