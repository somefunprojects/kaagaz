#!/usr/bin/env bash
# Reviewer test (round 2, mach/fair-queue): notes/LAND-FIRST is supposed to be written by the front
# only, yet scripts/land neither blocks a branch from changing it (unlike notes/land-runs.log) nor
# excludes it in notesonly(). An ordinary branch b1 can delete front-marked entries (X) and add
# another branch (b2), land via the fast notes-only path, and let b2 jump the queue as class 0 on a
# later run.
set -eu
unset CHECK_LOCKED CHECK_NOLOCK LOCK KAAGAZ_CHECK_LOCK KAAGAZ_LAND_LOG KAAGAZ_LAND_RUNS KAAGAZ_LAND_TREE LOCK_TICKET LOCK_ARRIVAL LAND_DETACHED LAND_FOREGROUND
ROOT=$(cd "$(dirname "$0")/.." && pwd)
. "$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)/internal/gitenv.sh" || exit 2
T=$(mktemp -d)
PIDS=""
cleanup() {
	local p
	for p in $PIDS $(find "$T" -path '*/kaagaz-land-out/*.pid' -exec cat {} + 2>/dev/null); do
		kill -KILL "$p" 2>/dev/null || :
	done
	chmod -R u+w "$T" 2>/dev/null || :
	rm -rf "$T" 2>/dev/null || :
}
trap cleanup EXIT
export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_SYSTEM=/dev/null GIT_AUTHOR_NAME=t GIT_AUTHOR_EMAIL=t@x GIT_COMMITTER_NAME=t GIT_COMMITTER_EMAIL=t@x
export TMPDIR="$T/tmp"; mkdir -p "$TMPDIR"
export KAAGAZ_CHECK_LOCK="$T/check.lock"
export RAN="$T/ran"
Q="$KAAGAZ_CHECK_LOCK.q"

M="$T/main"
git init -q -b editor "$M"
(
	cd "$M"
	mkdir -p scripts/internal notes
	cp "$ROOT/scripts/land" scripts/
	cp "$ROOT/scripts/internal/lock.sh" "$ROOT/scripts/internal/gitenv.sh" scripts/internal/
	printf '#!/bin/sh\necho "$WHO" >>"$RAN"\nsleep 0.1\nexit 0\n' >scripts/check
	printf '#!/bin/sh\necho "notes $WHO" >>"$RAN"\nexit 0\n' >scripts/nowcheck
	chmod +x scripts/check scripts/nowcheck
	printf '# NEXT\n' >notes/NEXT.md; printf '# CHECK\n' >notes/CHECK.md
	printf 'X\n' >notes/LAND-FIRST
	echo a >a.txt
	git add . && git commit -q -m base
)
git -C "$M" worktree add -q -b b1 "$T/b1" editor
git -C "$M" worktree add -q -b b2 "$T/b2" editor
git -C "$M" worktree add -q -b F "$T/F" editor
: >"$RAN"

# Branch b1 (not in LAND-FIRST) deletes front-marked X and adds b2 to notes/LAND-FIRST.
(cd "$T/b1" && printf 'b2\n' >notes/LAND-FIRST && git add notes/LAND-FIRST && git commit -q -m "tamper LAND-FIRST")
rc1=0; out1=$(cd "$T/b1" && WHO=b1 scripts/land 2>&1) || rc1=$?

if [ "$rc1" -eq 0 ]; then
	lf=$(git -C "$M" show editor:notes/LAND-FIRST 2>/dev/null | tr '\n' ',')
	# Demonstrate queue jump on the next run: F arrives first (class 2), b2 arrives second and jumps as class 0.
	(cd "$T/F" && git rebase -q editor && echo f >f.txt && git add f.txt && git commit -q -m F)
	(cd "$T/b2" && git rebase -q editor && echo b >b.txt && git add b.txt && git commit -q -m b2)
	: >"$RAN"
	sleep 60 & holder=$!; PIDS="$PIDS $holder"
	mkdir -p "$KAAGAZ_CHECK_LOCK"; echo "$holder" >"$KAAGAZ_CHECK_LOCK/pid"
	(cd "$T/F" && WHO=F LAND_LOCK_POLL=0.1 exec scripts/land) >"$T/F.out" 2>&1 & pF=$!; PIDS="$PIDS $pF"
	for _ in $(seq 1 50); do ls "$Q"/2* >/dev/null 2>&1 && break; sleep 0.05; done
	(cd "$T/b2" && WHO=b2 LAND_LOCK_POLL=0.1 exec scripts/land) >"$T/b2.out" 2>&1 & pb2=$!; PIDS="$PIDS $pb2"
	for _ in $(seq 1 50); do ls "$Q"/0* >/dev/null 2>&1 && break; sleep 0.05; done
	rm -rf "$KAAGAZ_CHECK_LOCK"; kill "$holder" 2>/dev/null || :; wait "$holder" 2>/dev/null || :
	wait "$pF" || true; wait "$pb2" || true
	order=$(tr '\n' ',' <"$RAN")
	echo "FAIL: branch b1 tampered with notes/LAND-FIRST and landed (editor:notes/LAND-FIRST=[$lf]); later branch b2 jumped ahead of F ($order)"
	exit 1
fi

# When refused, editor:notes/LAND-FIRST must still contain X and not b2.
lf=$(git -C "$M" show editor:notes/LAND-FIRST 2>/dev/null | tr -d '\r')
[ "$lf" = X ] || { echo "FAIL: editor:notes/LAND-FIRST changed despite refusal: [$lf]"; exit 1; }
echo PASS
