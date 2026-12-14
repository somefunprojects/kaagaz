#!/usr/bin/env bash
# Self-test: scripts/land records its queue and run logs as commits on refs/kaagaz/land-log and
# pushes them to origin's wip/land-log, best effort (front, observer run 27); and lock.sh's
# lock_order sorts a ticket that has waited over 3 h with class 0, by its own arrival.
#   1 push      a land that lands: origin (a local bare repo) has wip/land-log, whose tree is exactly
#               the two logs as they are here (its queued line, its landed line); the local ref has
#               a commit per line, each the parent of the next; no pusher is left running; origin's
#               only other ref is editor (land_pusheditor_test.sh)
#   2 hang      origin's receive-pack hangs: the land ends as fast as with no push at all, the push
#               is killed within its 5 s (its sleep with it), and the next land's push still gets
#               through once origin answers again
#   3 noorigin  no origin: the land lands, the ref is recorded, nothing hangs
#   4 private   private logs (KAAGAZ_LAND_RUNS) without KAAGAZ_LANDLOG_PUSH=1: no ref, no push
#   5 order     lock_turn renames our own class 1 or 2 ticket that arrived 3 h to a day ago (a
#               resumed LOCK_ARRIVAL) to class 0, same arrival and pid, and it goes before a live
#               younger class 0; nobody else's ticket is renamed; a day-old arrival keeps its class
# Throwaway repositories, the real land and lock.sh, a stub check; a lock and logs of its own. Never
# the real origin. Every case runs; every failure is named.
set -eu
unset CHECK_LOCKED CHECK_NOLOCK CHECK_LOCK_BAIL LOCK KAAGAZ_CHECK_LOCK KAAGAZ_LAND_LOG KAAGAZ_LAND_RUNS KAAGAZ_LAND_TREE LOCK_TICKET LOCK_ARRIVAL LOCK_PROMOTE LAND_DETACHED LAND_FOREGROUND LAND_LOCK_POLL LAND_OUT LAND_WITHDRAW_WAIT KAAGAZ_LANDLOG_PUSH GIT_SSH_COMMAND
ROOT=$(cd "$(dirname "$0")/.." && pwd)
. "$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)/internal/gitenv.sh" || exit 2
T=$(mktemp -d)
cleanup() { # every background process this test started, killed by the pid it recorded
	local p
	for p in $(cat "$T/pids" 2>/dev/null); do kill -KILL "$p" 2>/dev/null || :; done
	chmod -R u+w "$T" 2>/dev/null; rm -rf "$T" 2>/dev/null || :
}
trap cleanup EXIT
export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_SYSTEM=/dev/null GIT_AUTHOR_NAME=t GIT_AUTHOR_EMAIL=t@x GIT_COMMITTER_NAME=t GIT_COMMITTER_EMAIL=t@x
export TMPDIR="$T/tmp" GOWORK=off LAND_FOREGROUND=1 LAND_LOCK_POLL=0.1; mkdir -p "$TMPDIR"
bad() { echo "FAIL [$CASE]: $*"; echo "$CASE" >>"$T/failed"; }
until_() { local n=$(($1 * 10)); shift; while [ $n -gt 0 ]; do "$@" && return 0; sleep 0.1; n=$((n - 1)); done; return 1; }

repo() { # repo NAME: a main checkout on editor at $T/NAME with the real land, a passing stub check, a branch b with one commit
	local m="$T/$1"
	git init -q -b editor "$m"
	(
		cd "$m"
		mkdir -p scripts/internal notes
		cp "$ROOT/scripts/land" scripts/
		cp "$ROOT/scripts/internal/lock.sh" "$ROOT/scripts/internal/gitenv.sh" scripts/internal/
		printf '#!/bin/sh\nexit 0\n' >scripts/check; chmod +x scripts/check
		printf '# NEXT\n' >notes/NEXT.md; printf '# CHECK\n' >notes/CHECK.md; echo a >a.txt
		git add . && git commit -q -m base
	)
	git -C "$m" worktree add -q -b b "$T/$1-b" editor
	(cd "$T/$1-b" && echo b >b.txt && git add . && git commit -q -m b)
}
land() { (cd "$T/$1-b" && KAAGAZ_CHECK_LOCK="$T/$1.lock" scripts/land) >"$T/$1.out" 2>&1; }
pushers() { pgrep -f "wip/land-log" 2>/dev/null | while read -r p; do ps -o command= -p "$p" | grep -qF "$T/" && echo "$p"; done; }
nopushers() { [ -z "$(pushers)" ]; }

# 1. A land that lands pushes both logs to origin's wip/land-log.
CASE=1-push
(
	repo p; git init -q --bare "$T/p-origin.git"; git -C "$T/p" remote add origin "$T/p-origin.git"
	export KAAGAZ_LAND_RUNS="$T/p-runs.log" KAAGAZ_LAND_LOG="$T/p-fail.log" KAAGAZ_LANDLOG_PUSH=1
	land p || bad "the land failed: $(cat "$T/p.out")"
	O=(git --git-dir="$T/p-origin.git")
	pushed() { [ "$(git -C "$T/p" rev-list --count refs/kaagaz/land-log 2>/dev/null)" = 2 ] && [ "$("${O[@]}" rev-parse -q --verify refs/heads/wip/land-log)" = "$(git -C "$T/p" rev-parse refs/kaagaz/land-log)" ]; }
	until_ 15 pushed || bad "origin is not at the local ref's second commit after 15 s"
	until_ 15 nopushers || bad "a pusher still runs after 15 s"
	tip=$("${O[@]}" rev-parse -q --verify refs/heads/wip/land-log) || { bad "origin has no wip/land-log"; exit 0; }
	[ "$tip" = "$(git -C "$T/p" rev-parse refs/kaagaz/land-log)" ] || bad "origin's tip is not the local ref's"
	[ "$("${O[@]}" ls-tree --name-only "$tip" | tr '\n' ' ')" = "kaagaz-land-queue.log kaagaz-land-runs.log " ] || bad "tree: $("${O[@]}" ls-tree "$tip")"
	"${O[@]}" show "$tip:kaagaz-land-queue.log" | cmp -s - "$T/kaagaz-land-queue.log" || bad "queue log differs"
	"${O[@]}" show "$tip:kaagaz-land-runs.log" | cmp -s - "$KAAGAZ_LAND_RUNS" || bad "runs log differs"
	"${O[@]}" show "$tip:kaagaz-land-queue.log" | awk -F'\t' '$3 == "queued" && $4 == "b"' | grep -q . || bad "no queued line pushed"
	"${O[@]}" show "$tip:kaagaz-land-runs.log" | awk -F'\t' '$3 == "b" && $4 == "landed"' | grep -q . || bad "no landed line pushed"
	[ "$("${O[@]}" for-each-ref --format='%(refname)' | tr '\n' ' ')" = "refs/heads/editor refs/heads/wip/land-log " ] || bad "origin has other refs: $("${O[@]}" for-each-ref)"
) || bad "case crashed"

# 2. origin hangs: the land is not delayed; the push is killed; a later push gets through.
CASE=2-hang
(
	repo h; git init -q --bare "$T/h-origin.git"; git -C "$T/h" remote add origin "$T/h-origin.git"
	git -C "$T/h" config remote.origin.receivepack "sleep 30 # $T/; git-receive-pack"
	export KAAGAZ_LAND_RUNS="$T/h-runs.log" KAAGAZ_LAND_LOG="$T/h-fail.log" KAAGAZ_LANDLOG_PUSH=1
	t0=$(date +%s); land h || bad "the land failed: $(cat "$T/h.out")"; dt=$(($(date +%s) - t0))
	[ $dt -lt 4 ] || bad "the land took ${dt}s with a hanging origin"
	until_ 10 nopushers || bad "the push (or its sleep) still runs after 10 s: $(pushers)"
	pgrep -f "sleep 30 # $T/" >/dev/null && bad "origin's sleep was left running"
	git --git-dir="$T/h-origin.git" rev-parse -q --verify refs/heads/wip/land-log >/dev/null && bad "a push got through a hanging origin"
	git -C "$T/h" config --unset remote.origin.receivepack
	(cd "$T/h-b" && echo c >c.txt && git add . && git commit -q -m c)
	land h || bad "the second land failed: $(cat "$T/h.out")"
	until_ 15 eval '[ "$(git -C "$T/h" rev-list --count refs/kaagaz/land-log 2>/dev/null)" = 4 ]' || bad "the ref has not four commits"
	until_ 15 eval '[ "$(git --git-dir="$T/h-origin.git" rev-parse -q --verify refs/heads/wip/land-log)" = "$(git -C "$T/h" rev-parse refs/kaagaz/land-log)" ]'
	until_ 15 nopushers || bad "a pusher still runs after 15 s"
	[ "$(git --git-dir="$T/h-origin.git" rev-parse -q --verify refs/heads/wip/land-log)" = "$(git -C "$T/h" rev-parse refs/kaagaz/land-log)" ] ||
		bad "the next land did not carry everything: origin $(git --git-dir="$T/h-origin.git" rev-parse -q --verify refs/heads/wip/land-log || echo none)"
) || bad "case crashed"

# 3. No origin: lands, records the ref, nothing hangs.
CASE=3-noorigin
(
	repo n
	export KAAGAZ_LAND_RUNS="$T/n-runs.log" KAAGAZ_LAND_LOG="$T/n-fail.log" KAAGAZ_LANDLOG_PUSH=1
	t0=$(date +%s); land n || bad "the land failed: $(cat "$T/n.out")"
	[ $(($(date +%s) - t0)) -lt 4 ] || bad "the land took $(($(date +%s) - t0))s"
	until_ 10 eval '[ "$(git -C "$T/n" rev-list --count refs/kaagaz/land-log 2>/dev/null)" = 2 ]' || bad "the ref has not two commits"
	until_ 10 nopushers || bad "a pusher still runs"
) || bad "case crashed"

# 4. Private logs without the opt-in: nothing recorded, nothing pushed.
CASE=4-private
(
	repo q; git init -q --bare "$T/q-origin.git"; git -C "$T/q" remote add origin "$T/q-origin.git"
	export KAAGAZ_LAND_RUNS="$T/q-runs.log" KAAGAZ_LAND_LOG="$T/q-fail.log"
	land q || bad "the land failed: $(cat "$T/q.out")"
	sleep 1
	git -C "$T/q" rev-parse -q --verify refs/kaagaz/land-log >/dev/null && bad "a ref recorded for a test's private logs"
	[ -z "$(git --git-dir="$T/q-origin.git" for-each-ref)" ] || bad "pushed: $(git --git-dir="$T/q-origin.git" for-each-ref)"
) || bad "case crashed"

# 5. Promotion: a waiter renames its own ticket up one class, its name's arrival now, after 3 h (up
# to a day), no one else's (front, 2026-12-13; scripts/lock_promote_notes_test.sh has the rest).
CASE=5-order
(
	export LOCK="$T/o.lock"; Q="$LOCK.q"; mkdir -p "$Q"
	sleep 300 & u=$!; echo $u >>"$T/pids"
	st=$(LC_ALL=C TZ=UTC ps -o lstart= -p $u)
	now=$(date +%s)
	tk() { printf '%s\n' "$st" >"$Q/$1$(($now - $2))000000000.$u"; echo "$1$(($now - $2))000000000.$u"; } # tk CLASS AGE: another live waiter's ticket
	m=$(tk 0 3600) n=$(tk 1 14400) b=$(tk 2 60) z=$(tk 2 172800)
	. "$ROOT/scripts/internal/lock.sh"
	mine() { # mine CLASS AGE: queue as CLASS with an arrival AGE seconds old (a resumed LOCK_ARRIVAL); turn: lock_turn's answer
		lock_unqueue; LOCK_ARRIVAL=$(($now - $2))000000000
		lock_queue "$1"
		if lock_turn; then turn=go; else turn=wait; fi
	}
	mine 2 14400
	[ $turn = wait ] || bad "a 4 h old class-2 ticket passed the mark and the notes: $(lock_order | tr '\n' ' ')"
	case ${LOCK_TICKET##*/} in 1*".$$") f=${LOCK_TICKET##*/}; [ "${f:1:10}" -ge "$now" ] || bad "renamed with an old arrival: $LOCK_TICKET" ;; *) bad "not renamed to class 1 with its pid: $LOCK_TICKET" ;; esac
	[ "$(ls "$Q" | grep -cE "^[012][0-9]{19}\.$$\$")" = 1 ] || bad "the old name stayed: $(ls "$Q")"
	[ "$(ls "$Q" | grep "\.$u\$" | LC_ALL=C sort | tr '\n' ' ')" = "$(printf '%s\n' "$m" "$n" "$b" "$z" | LC_ALL=C sort | tr '\n' ' ')" ] || bad "another waiter's ticket was renamed: $(ls "$Q")"
	mine 1 12600
	[ $turn = wait ] || bad "a 3.5 h class-1 ticket passed the 1 h class 0"
	case ${LOCK_TICKET##*/} in 1*) ;; *) bad "a 3.5 h class-1 ticket promoted past the 4 h class 1 ahead: $LOCK_TICKET" ;; esac
	mine 2 172800
	[ $turn = wait ] || bad "a two-day-old arrival passed the queue"
	case ${LOCK_TICKET##*/} in 2*) ;; *) bad "a two-day-old arrival was promoted: $LOCK_TICKET" ;; esac
	mine 2 60
	[ $turn = wait ] || bad "a young class-2 ticket went before the queue"
	case ${LOCK_TICKET##*/} in 2*) ;; *) bad "a young ticket was promoted: $LOCK_TICKET" ;; esac
	lock_unqueue
	kill $u 2>/dev/null || :
) || bad "case crashed"

if [ -s "$T/failed" ]; then echo "land_logpush: FAILED: $(sort -u "$T/failed" | tr '\n' ' ')"; exit 1; fi
echo "land_logpush: land pushes both logs to origin's wip/land-log after each line, best effort (a hanging origin never delays it); a ticket waiting over 3 h goes up one class"
