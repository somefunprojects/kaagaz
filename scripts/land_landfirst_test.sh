#!/usr/bin/env bash
# Self-test: scripts/land and notes/LAND-FIRST (editor's copy, the front's file).
#   1 names     CRLF, blank lines, a # header, blanks around a name: "  X \r" marks X; a land warns
#               (stderr, never a failure) of a marked name that no land is queued or running for,
#               and not of a name that is, nor of the header
#   2 copy      a queued land of Y whose change since editor is marked X's (a cherry-picked copy):
#               a warning naming both
#   3 rebuild   the landing's LAND-FIRST is the rebased, checked copy less the landed branch's line:
#               the branch's own change to the file (a line added, one removed) lands, and a line the
#               front added on editor while the land checked is kept (editor moved: the land rebased
#               and checked again)
#   4 two       marked X lands while marked Y waits: Y stays first and lands next; the file ends
#               with neither line, its other lines (CRLF dropped only where a line came off) kept
#   5 unmarked  an unmarked landing leaves editor's copy byte for byte (CRLF kept)
# Throwaway repository, the real land and lock.sh, a stub check that records "full WHO" and waits
# for $GATE/WHO (and runs $HOOK_WHO once, if there); a lock of its own. Every case runs; every
# failure is named.
set -eu
unset CHECK_LOCKED CHECK_NOLOCK CHECK_LOCK_BAIL LOCK KAAGAZ_CHECK_LOCK KAAGAZ_LAND_LOG KAAGAZ_LAND_RUNS KAAGAZ_LAND_TREE LOCK_TICKET LOCK_ARRIVAL LAND_DETACHED LAND_FOREGROUND LAND_LOCK_POLL LAND_OUT LAND_WITHDRAW_WAIT
ROOT=$(cd "$(dirname "$0")/.." && pwd)
. "$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)/internal/gitenv.sh" || exit 2
T=$(mktemp -d)
cleanup() { # every background process this test started, killed by the pid it recorded
	local p
	for p in $(cat "$T/pids" $(find "$T" -path '*/kaagaz-land-out/*.pid') 2>/dev/null); do kill -KILL "$p" 2>/dev/null || :; done
	chmod -R u+w "$T" 2>/dev/null; rm -rf "$T" 2>/dev/null || :
}
trap cleanup EXIT
export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_SYSTEM=/dev/null GIT_AUTHOR_NAME=t GIT_AUTHOR_EMAIL=t@x GIT_COMMITTER_NAME=t GIT_COMMITTER_EMAIL=t@x
export TMPDIR="$T/tmp" GOWORK=off; mkdir -p "$TMPDIR"
bad() { echo "FAIL [$CASE]: $*"; echo "$CASE" >>"$T/failed"; }

# setup CASE LANDFIRST BRANCH...: $M on editor with notes/LAND-FIRST holding LANDFIRST (printf
# escapes; empty: no file), a worktree $T/CASE/B per branch with one commit of its own.
setup() {
	local b
	CASE=$1; shift
	M="$T/$CASE/main"
	export RAN="$T/$CASE/ran" GATE="$T/$CASE/gate" HOOK="$T/$CASE/hook" KAAGAZ_CHECK_LOCK="$T/$CASE/check.lock" KAAGAZ_LAND_RUNS="$T/$CASE/runs.log" KAAGAZ_LAND_LOG="$T/$CASE/fail.log"
	Q="$KAAGAZ_CHECK_LOCK.q"
	mkdir -p "$GATE" "$HOOK"; : >"$T/$CASE/ran"
	git init -q -b editor "$M"
	(
		cd "$M"
		mkdir -p scripts/internal notes
		cp "$ROOT/scripts/land" scripts/
		cp "$ROOT/scripts/internal/lock.sh" "$ROOT/scripts/internal/gitenv.sh" scripts/internal/
		printf '#!/bin/sh\necho "full $WHO" >>"$RAN"\n[ -x "$HOOK/$WHO" ] && { "$HOOK/$WHO"; rm -f "$HOOK/$WHO"; }\nwhile [ ! -e "$GATE/$WHO" ] && kill -0 $PPID 2>/dev/null; do sleep 0.1; done\nexit 0\n' >scripts/check
		chmod +x scripts/check
		printf '# NEXT\n' >notes/NEXT.md; printf '# CHECK\n' >notes/CHECK.md; echo a >a.txt
		[ -z "$1" ] || printf "$1" >notes/LAND-FIRST
		git add . && git commit -q -m base
	)
	shift
	for b in "$@"; do
		git -C "$M" worktree add -q -b "$b" "$T/$CASE/$b" editor
		(cd "$T/$CASE/$b" && echo "$b" >"own-$b.txt" && git add . && git commit -q -m "$b")
	done
}
land() { # land WHO: detached scripts/land on branch WHO, polling every 0.1 s
	(cd "$T/$CASE/$1" && WHO=$1 LAND_LOCK_POLL=0.1 exec scripts/land) >"$T/$CASE/$1.out" 2>&1 &
	eval "pid_$1=$!"; echo $! >>"$T/pids"
}
pidof_() { eval "echo \$pid_$1"; }
lpid() { cat "$M/.git/kaagaz-land-out/$1.$(pidof_ "$1").pid" 2>/dev/null; }
until_() { local n=$(($1 * 10)); shift; while [ $n -gt 0 ]; do "$@" && return 0; sleep 0.1; n=$((n - 1)); done; return 1; }
ticket_of() { local p; p=$(lpid "$1") && [ -n "$p" ] && ls "$Q" 2>/dev/null | grep -E "^[012][0-9]{19}\.$p\$"; }
has_ticket() { [ -n "$(ticket_of "$1")" ]; }
class0() { case "$(ticket_of "$1")" in 0*) return 0 ;; *) return 1 ;; esac; }
finished() { local p; p=$(pidof_ "$1"); ! kill -0 "$p" 2>/dev/null || ps -o stat= -p "$p" | grep -q Z; }
reap() { local r=0 p; p=$(pidof_ "$1"); finished "$1" || kill -KILL "$p" 2>/dev/null; wait "$p" 2>/dev/null || r=$?; eval "rc_$1=$r"; }
hold() { sleep 300 & holder=$!; echo $holder >>"$T/pids"; mkdir "$KAAGAZ_CHECK_LOCK"; echo $holder >"$KAAGAZ_CHECK_LOCK/pid"; }
unhold() { rm -rf "$KAAGAZ_CHECK_LOCK"; kill $holder 2>/dev/null || :; wait $holder 2>/dev/null || :; }
lf() { git -C "$M" show "editor:notes/LAND-FIRST" 2>/dev/null | od -c | tr -s ' ' | tr '\n' ' '; }
lfis() { [ "$(git -C "$M" show editor:notes/LAND-FIRST 2>/dev/null; echo .)" = "$(printf "$1"; echo .)" ]; }

# 1. CRLF, blank lines, a header, blanks around a name; X queued, GONE not.
setup 1-names '# Only the front writes this file. One branch per line.\r\n\r\n  X \r\nGONE\r\n\r\n' X
(
	hold
	land X
	until_ 10 has_ticket X || bad "X has no ticket"
	class0 X || bad "X (\"  X \\\\r\" in the file) is not class 0: $(ls "$Q")"
	until_ 5 grep -q 'GONE' "$T/$CASE/X.out" || bad "no warning of GONE: $(cat "$T/$CASE/X.out")"
	grep -q 'warning: .*GONE.*no land' "$T/$CASE/X.out" || bad "the warning does not say GONE has no land: $(cat "$T/$CASE/X.out")"
	grep 'warning' "$T/$CASE/X.out" | grep -qv GONE && bad "another warning: $(grep warning "$T/$CASE/X.out")"
	unhold; touch "$GATE/X"
	until_ 30 finished X || bad "X did not finish"; reap X
	[ "$rc_X" = 0 ] || bad "a warning failed the land ($rc_X): $(cat "$T/$CASE/X.out")"
	lfis '# Only the front writes this file. One branch per line.\n\nGONE\n\n' || bad "LAND-FIRST after X landed: $(lf)"
) || bad "case crashed"

# 2. Y is a cherry-picked copy of marked X (X not queued): a warning naming Y and X.
setup 2-copy 'X\n' X
(
	git -C "$M" worktree add -q -b Y "$T/$CASE/Y" editor
	(cd "$T/$CASE/Y" && git cherry-pick X >/dev/null)
	hold
	land Y
	until_ 10 has_ticket Y || bad "Y has no ticket"
	until_ 5 grep -q 'same change as X' "$T/$CASE/Y.out" || bad "no misnamed-copy warning: $(cat "$T/$CASE/Y.out")"
	grep 'same change as X' "$T/$CASE/Y.out" | grep -q 'Y' || bad "the warning does not name Y: $(cat "$T/$CASE/Y.out")"
	kill -TERM "$(lpid Y)"; until_ 10 finished Y || bad "Y did not stop"
	unhold
) || bad "case crashed"

# 3. X marked; X's branch changes the file (adds Z, removes m2); while X checks, the front adds U on
# editor. The landing: both changes merged (U, no m2, Z), less X.
setup 3-rebuild 'W\nX\nm1\nm2\nm3\nV\n' X
(
	(cd "$T/$CASE/X" && printf 'W\nX\nm1\nm3\nV\nZ\n' >notes/LAND-FIRST && git commit -qam "X edits LAND-FIRST")
	printf '#!/bin/sh\ncd "%s" && printf "U\\nW\\nX\\nm1\\nm2\\nm3\\nV\\n" >notes/LAND-FIRST && git commit -qam "front: U first"\n' "$M" >"$HOOK/X"; chmod +x "$HOOK/X"
	touch "$GATE/X"
	land X
	until_ 30 finished X || bad "X did not finish"; reap X
	[ "$rc_X" = 0 ] || bad "X did not land ($rc_X): $(cat "$T/$CASE/X.out")"
	[ "$(grep -c 'full X' "$RAN")" = 2 ] || bad "X was not checked again after editor moved: $(cat "$RAN")"
	lfis 'U\nW\nm1\nm3\nV\nZ\n' || bad "LAND-FIRST after X landed: $(lf)"
) || bad "case crashed"

# 4. X and Y marked; X lands while Y waits; then Y.
setup 4-two 'keep\r\nX\r\nY\r\n' X Y
(
	hold
	land X; until_ 10 has_ticket X || bad "X has no ticket"
	land Y; until_ 10 has_ticket Y || bad "Y has no ticket"
	unhold; touch "$GATE/X"
	until_ 30 finished X || bad "X did not finish"; reap X
	[ "$rc_X" = 0 ] || bad "X did not land ($rc_X)"
	lfis 'keep\nY\n' || bad "LAND-FIRST after X: $(lf)"
	touch "$GATE/Y"
	until_ 30 finished Y || bad "Y did not finish"; reap Y
	[ "$rc_Y" = 0 ] || bad "Y did not land ($rc_Y): $(cat "$T/$CASE/Y.out")"
	lfis 'keep\n' || bad "LAND-FIRST after Y: $(lf)"
	[ "$(tr '\n' , <"$RAN")" = "full X,full Y," ] || bad "order: $(tr '\n' , <"$RAN")"
) || bad "case crashed"

# 5. An unmarked landing keeps editor's copy as it is.
setup 5-unmarked 'other\r\n# note \r\n' A
(
	touch "$GATE/A"
	land A
	until_ 30 finished A || bad "A did not finish"; reap A
	[ "$rc_A" = 0 ] || bad "A did not land ($rc_A)"
	lfis 'other\r\n# note \r\n' || bad "LAND-FIRST changed: $(lf)"
) || bad "case crashed"

if [ -s "$T/failed" ]; then echo "land_landfirst: FAILED: $(sort -u "$T/failed" | tr '\n' ' ')"; exit 1; fi
echo "land_landfirst: names read whatever the line ends; stale names and misnamed copies warned of; the landing keeps the rebased copy less the landed branch"
