#!/usr/bin/env bash
# Reviewer round-1 failing test for scripts/land worktree-count warning (t3/land-worktree-count-warning):
# Under a UTF-8 locale (macOS default LANG=en_US.UTF-8 / LC_CTYPE=UTF-8), if one of the top three
# worktree branch prefixes contains non-UTF-8 bytes (valid in git's HEAD / packed-refs even on APFS),
# macOS BSD awk at scripts/land:347 runs without LC_ALL=C and aborts with
# "awk: towc: multibyte conversion failure", leaking multi-line awk error text to stderr and
# dropping both that owner and any remaining top-three owners (such as rv/ 15) from the warning line.
set -u
unset CHECK_LOCKED CHECK_NOLOCK CHECK_LOCK_BAIL LOCK KAAGAZ_CHECK_LOCK KAAGAZ_BTEST_LOCK KAAGAZ_LAND_LOG KAAGAZ_LAND_RUNS KAAGAZ_LAND_TREE LOCK_TICKET LOCK_ARRIVAL LAND_FOREGROUND LAND_DETACHED LC_ALL
ROOT=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
. "$ROOT/scripts/internal/gitenv.sh" || exit 2
T=$(mktemp -d)
trap 'rm -rf "$T" 2>/dev/null || :' EXIT
export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_SYSTEM=/dev/null GIT_AUTHOR_NAME=t GIT_AUTHOR_EMAIL=t@x GIT_COMMITTER_NAME=t GIT_COMMITTER_EMAIL=t@x
export TMPDIR="$T/tmp"; mkdir -p "$TMPDIR"
export KAAGAZ_CHECK_LOCK="$T/check.lock" KAAGAZ_LAND_LOG="$T/fail.log" KAAGAZ_LAND_RUNS="$T/runs.log" KAAGAZ_LAND_TREE="$T/landtree"
export LAND_LOCK_POLL=1
export LANG=en_US.UTF-8 LC_CTYPE=UTF-8

fails=0
bad() { echo "FAIL: $*"; fails=$((fails + 1)); }

M="$T/main" W="$T/lander"
git init -q -b editor "$M"
(
	cd "$M"
	mkdir -p scripts/internal notes
	cp "$ROOT/scripts/land" scripts/
	cp "$ROOT/scripts/internal/lock.sh" "$ROOT/scripts/internal/gitenv.sh" scripts/internal/
	printf '#!/bin/sh\nexit 0\n' >scripts/check
	chmod +x scripts/check
	printf '# NEXT\n' >notes/NEXT.md
	git add -A && git commit -qm base
)
git -C "$M" config gc.auto 0; git -C "$M" config maintenance.auto false; git -C "$M" config gc.worktreePruneExpire never
git -C "$M" worktree add -q -b lander "$W" editor
GD=$(cd "$M/.git" && pwd -P)

fakewt() {
	local d="$GD/worktrees/$1" p="$T/w/$1"
	mkdir -p "$d" "$p"
	printf '%s\n' "$2" >"$d/HEAD"
	printf '../..\n' >"$d/commondir"
	printf '%s/.git\n' "$p" >"$d/gitdir"
	printf 'gitdir: %s\n' "$d" >"$p/.git"
}

# 50 t3/, 40 non-UTF-8 prefix (\xff\xfe/), 15 rv/, plus main + lander = 107 worktrees (> 100).
for i in $(seq 1 50); do fakewt "t3-$i" "ref: refs/heads/t3/a$i"; done
badref=$(printf 'ref: refs/heads/\377\376/b')
for i in $(seq 1 40); do fakewt "bad-$i" "${badref}$i"; done
for i in $(seq 1 15); do fakewt "rv-$i" "ref: refs/heads/rv/r$i"; done

(cd "$W" && echo 1 >l.txt && git add l.txt && git commit -qm l)
rc=0
(cd "$W" && scripts/land) >"$T/stdout" 2>"$T/stderr" </dev/null || rc=$?

[ "$rc" = 0 ] || bad "land exited $rc (stderr: $(cat "$T/stderr"))"
! LC_ALL=C grep -q 'worktrees (over 100)' "$T/stdout" || bad "warning printed to stdout: $(cat "$T/stdout")"
! LC_ALL=C grep -q 'awk:' "$T/stderr" || bad "awk error leaked to stderr: $(LC_ALL=C grep -n 'awk:\|multibyte' "$T/stderr")"

wlines=$(LC_ALL=C grep 'worktrees (over 100)' "$T/stderr" || true)
[ "$(printf '%s\n' "$wlines" | LC_ALL=C grep -c 'worktrees (over 100)')" = 1 ] ||
	bad "expected 1 warning line on stderr, got: $wlines"

# Must keep all three top owners (including rv/ 15 after the non-UTF-8 #2 owner).
printf '%s\n' "$wlines" | LC_ALL=C grep -qE '^land: 107 worktrees \(over 100\): t3/ 50, .+ 40, rv/ 15; remove your stale ones$' ||
	bad "warning line dropped top-three owners: $wlines"

[ "$fails" = 0 ] || exit 1
echo "zz_rev_wtcount_nonutf8: ok"
