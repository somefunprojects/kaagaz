#!/usr/bin/env bash
# Self-test: scripts/land prints one warning line, before it queues for the lock, when
# `git worktree list` has more than 100 entries: the count and the three biggest owners (a branch's
# prefix up to its first '/'; "(no prefix)" for a branch without '/'; "(detached)" for no branch).
# Silent at 100 or fewer and when `git worktree list --porcelain -z` fails; never changes the exit
# code (a landing stays 0, a failed check 1).
#   100       exactly 100 (detached, prunable and '/'-less ones among them): no line, lands
#   101       one more rv/: "101 worktrees (over 100): t3/ 40, rv/ 21, mach/ 20", once, before
#             "checking", lands
#   detached  ten more detached (one prunable): (detached) 25 is second
#   noprefix  thirty more '/'-less branches: (no prefix) 35 is second
#   gitfails  `git worktree list --porcelain -z` prints part of a list, then fails: no line, lands
#   checkfail the check fails: exit 1 as before, the line once, before "checking"
#   300       300 worktrees: the line names them all; the warning's own cost under a second
# Throwaway repository; worktrees beyond the first two are made the way git makes them (an entry in
# .git/worktrees and a .git file; a prunable one has no directory), since 300 `git worktree add`
# take ~20 s. The real land, lock.sh and gitenv.sh; a stub check. Touches nothing real.
set -u
unset CHECK_LOCKED CHECK_NOLOCK CHECK_LOCK_BAIL LOCK KAAGAZ_CHECK_LOCK KAAGAZ_BTEST_LOCK KAAGAZ_LAND_LOG KAAGAZ_LAND_RUNS KAAGAZ_LAND_TREE LOCK_TICKET LOCK_ARRIVAL LAND_FOREGROUND LAND_DETACHED
ROOT=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
. "$ROOT/scripts/internal/gitenv.sh" || exit 2
T=$(mktemp -d)
trap 'rm -rf "$T" 2>/dev/null || :' EXIT
export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_SYSTEM=/dev/null GIT_AUTHOR_NAME=t GIT_AUTHOR_EMAIL=t@x GIT_COMMITTER_NAME=t GIT_COMMITTER_EMAIL=t@x
export TMPDIR="$T/tmp"; mkdir -p "$TMPDIR"
export KAAGAZ_CHECK_LOCK="$T/check.lock" KAAGAZ_LAND_LOG="$T/fail.log" KAAGAZ_LAND_RUNS="$T/runs.log" KAAGAZ_FULLTIER_DIR="$T/fulltier" KAAGAZ_LAND_TREE="$T/landtree"
export LAND_LOCK_POLL=1
fails=0
bad() { echo "FAIL [$CASE]: $*"; fails=$((fails + 1)); }

M="$T/main" W="$T/lander"
git init -q -b editor "$M"
(
	cd "$M"
	mkdir -p scripts/internal notes
	cp "$ROOT/scripts/land" scripts/
	cp "$ROOT/scripts/internal/lock.sh" "$ROOT/scripts/internal/gitenv.sh" scripts/internal/
	printf '#!/bin/sh\n[ ! -e "%s/checkfail" ]\n' "$T" >scripts/check
	chmod +x scripts/check
	printf '# NEXT\n' >notes/NEXT.md
	git add -A && git commit -qm base
)
# git's automatic gc (2.54: after a commit, in the background) prunes entries whose directory is gone,
# here or in land's land tree; off in this repository so the prunable fixtures last the test.
git -C "$M" config gc.auto 0; git -C "$M" config maintenance.auto false; git -C "$M" config gc.worktreePruneExpire never
git -C "$M" worktree add -q -b lander "$W" editor
GD=$(cd "$M/.git" && pwd -P)
tip=$(git -C "$M" rev-parse editor)
fakewt() { # fakewt ID HEAD [gone]: a worktree as git registers one; "gone": its directory is missing (prunable)
	local d="$GD/worktrees/$1" p="$T/w/$1"
	mkdir -p "$d"
	printf '%s\n' "$2" >"$d/HEAD"; printf '../..\n' >"$d/commondir"; printf '%s/.git\n' "$p" >"$d/gitdir"
	[ "${3:-}" = gone ] || { mkdir -p "$p"; printf 'gitdir: %s\n' "$d" >"$p/.git"; }
}
branches() { # branches PREFIX FROM TO: worktrees on PREFIX<i>, their branches made too
	local i
	for i in $(seq "$2" "$3"); do
		fakewt "$(printf '%s' "$1$i" | tr / -)" "ref: refs/heads/$1$i"
		echo "create refs/heads/$1$i $tip"
	done | git -C "$M" update-ref --stdin
}
detached() { # detached FROM TO [gone]
	local i
	for i in $(seq "$1" "$2"); do
		fakewt "det$i" "$tip" ${3:-}
	done
}
bump() { (cd "$W" && date +%s >>l.txt && git add l.txt && git commit -qm l); }
count() { git -C "$M" worktree list --porcelain | grep -c '^worktree '; }
warnline() { grep 'worktrees (over 100)' "$T/out"; }
land() { # land: land lander (bump commits on it first); output in $T/out, exit code in $rc
	rc=0; (cd "$W" && scripts/land) >"$T/out" 2>&1 </dev/null || rc=$?
}
landed() { [ $rc = 0 ] && [ "$(git -C "$M" rev-parse editor)" = "$(git -C "$M" rev-parse lander)" ] && grep -q '(lander landed)' "$T/out"; }
before_check() { # the warning comes once, before land's "checking" line (so before the lock is held)
	[ "$(warnline | wc -l | tr -d ' ')" = 1 ] || { bad "want the line once: $(cat "$T/out")"; return; }
	awk '/worktrees \(over 100\)/ { w = NR } /^land: checking / { c = NR } END { exit !(w && c && w < c) }' "$T/out" ||
		bad "the line is not before \"checking\": $(cat "$T/out")"
}

# A first land makes the land tree (a detached worktree beside main): main, lander, land tree.
CASE=warmup
bump; land; landed || bad "did not land: $(cat "$T/out")"
[ "$(count)" = 3 ] || bad "want 3 worktrees, have $(count)"
! warnline >/dev/null || bad "a line at 3: $(warnline)"

CASE=100
bump
branches t3/a 1 40; branches rv/x 1 20; branches mach/m 1 20
detached 1 12; detached 13 14 gone # with the land tree, 15 detached, two prunable
for s in solo1 solo2 solo3; do fakewt "$s" "ref: refs/heads/$s"; done # with main and lander, 5 without '/'
[ "$(count)" = 100 ] || bad "fixture: want 100 worktrees, have $(count)"
[ "$(git -C "$M" worktree list --porcelain | grep -c '^prunable')" = 2 ] || bad "fixture: want 2 prunable"
land; landed || bad "did not land: $(cat "$T/out")"
! warnline >/dev/null || bad "a line at exactly 100: $(warnline)"

CASE=101
bump
branches rv/x 21 21
[ "$(count)" = 101 ] || bad "fixture: want 101, have $(count)"
[ "$(git -C "$M" worktree list --porcelain | grep -c '^prunable')" = 2 ] || bad "fixture: want 2 prunable"
land; landed || bad "did not land: $(cat "$T/out")"
want="land: 101 worktrees (over 100): t3/ 40, rv/ 21, mach/ 20; remove your stale ones"
grep -qxF "$want" "$T/out" || bad "want '$want': $(cat "$T/out")"
before_check

CASE=detached
bump
detached 15 23; detached 24 24 gone
[ "$(count)" = 111 ] || bad "fixture: want 111, have $(count)"
[ "$(git -C "$M" worktree list --porcelain | grep -c '^prunable')" = 3 ] || bad "fixture: want 3 prunable"
land; landed || bad "did not land: $(cat "$T/out")"
want="land: 111 worktrees (over 100): t3/ 40, (detached) 25, rv/ 21; remove your stale ones"
grep -qxF "$want" "$T/out" || bad "want '$want': $(cat "$T/out")"
before_check

CASE=noprefix
bump
for i in $(seq 1 30); do fakewt "plain$i" "ref: refs/heads/plain$i"; done
[ "$(count)" = 141 ] || bad "fixture: want 141, have $(count)"
land; landed || bad "did not land: $(cat "$T/out")"
want="land: 141 worktrees (over 100): t3/ 40, (no prefix) 35, (detached) 25; remove your stale ones"
grep -qxF "$want" "$T/out" || bad "want '$want': $(cat "$T/out")"
before_check

CASE=gitfails # only the warning's call (-z) fails; land's own `git worktree list --porcelain` runs as ever
bump
mkdir -p "$T/bin"
cat >"$T/bin/git" <<EOF
#!/bin/sh
case " \$* " in *" worktree list --porcelain -z "*)
	i=0; while [ \$i -lt 150 ]; do printf 'worktree /x/%s\0branch refs/heads/t3/f%s\0\0' \$i \$i; i=\$((i + 1)); done
	echo "fatal: stand-in failure" >&2; exit 128 ;;
esac
exec "$(command -v git)" "\$@"
EOF
chmod +x "$T/bin/git"
PATH="$T/bin:$PATH" land
landed || bad "did not land: $(cat "$T/out")"
! warnline >/dev/null || bad "a line though git failed: $(warnline)"
! grep -q 'stand-in failure' "$T/out" || bad "git's error shown: $(cat "$T/out")"

CASE=checkfail
bump
touch "$T/checkfail"
land
rm -f "$T/checkfail"
[ $rc = 1 ] || bad "a failed check: want exit 1, got $rc: $(cat "$T/out")"
grep -q '^land: check FAILED; editor untouched' "$T/out" || bad "no FAILED line: $(cat "$T/out")"
before_check

CASE=300
bump
branches t3/a 41 199
[ "$(count)" = 300 ] || bad "fixture: want 300, have $(count)"
land; landed || bad "did not land: $(cat "$T/out")"
want="land: 300 worktrees (over 100): t3/ 199, (no prefix) 35, (detached) 25; remove your stale ones"
grep -qxF "$want" "$T/out" || bad "want '$want': $(cat "$T/out")"
before_check
# The warning's own cost: its function, as land has it, timed alone in the main checkout.
f="$T/wtwarn.sh"
sed -n '/^wt_warn() {/,/^wt_warn$/p' "$ROOT/scripts/land" >"$f"
grep -qx 'wt_warn' "$f" || bad "wt_warn not found in scripts/land"
s=$(cd "$M" && TIMEFORMAT=%R; { time bash -c ". '$f'" >/dev/null 2>&1; } 2>&1)
awk -v s="$s" 'BEGIN { exit !(s + 0 < 1) }' || bad "the warning took ${s}s at 300 worktrees"

[ $fails = 0 ] || exit 1
echo "land_wtcount: one line over 100 worktrees (count, top three owners), before the lock; silent at 100 and when git fails; exit codes unchanged (300 worktrees: ${s}s)"
