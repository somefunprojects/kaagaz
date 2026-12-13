#!/usr/bin/env bash
# Self-test: after a landing, scripts/land pushes the landed commit to origin's editor, best effort,
# fast-forward only, in the same background push as the land log (machinery, 2026-12-13).
#   a landed    origin's editor is the commit land fast-forwarded editor to, within seconds
#   b refused   a check failure, a rebase conflict and a nextrows refusal leave origin's editor where
#               it was (the log is still pushed: a push did run)
#   c ahead     origin's editor ahead of, or diverged from, the landed commit: not moved (never a
#               force push), the refusal in kaagaz-land-log.err, land's rc 0, the log ref pushed
#   d hang      origin's receive-pack hangs: the land is not delayed and the pusher is gone in 10 s
#   e public    an origin whose push URL is the public repository gets nothing
#   f lockbusy  a log pusher holding the push lock when the landing's push starts: editor still goes
# Throwaway repositories, the real land and lock.sh, a stub check; never the real origin. Every case
# runs; every failure is named.
set -eu
unset CHECK_LOCKED CHECK_NOLOCK CHECK_LOCK_BAIL LOCK KAAGAZ_CHECK_LOCK KAAGAZ_LAND_LOG KAAGAZ_LAND_RUNS KAAGAZ_LAND_TREE LOCK_TICKET LOCK_ARRIVAL LOCK_PROMOTE LAND_DETACHED LAND_FOREGROUND LAND_LOCK_POLL LAND_OUT LAND_WITHDRAW_WAIT KAAGAZ_LANDLOG_PUSH GIT_SSH_COMMAND
ROOT=$(cd "$(dirname "$0")/.." && pwd)
. "$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)/internal/gitenv.sh" || exit 2
T=$(mktemp -d)
trap 'chmod -R u+w "$T" 2>/dev/null; rm -rf "$T" 2>/dev/null || :' EXIT
export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_SYSTEM=/dev/null GIT_AUTHOR_NAME=t GIT_AUTHOR_EMAIL=t@x GIT_COMMITTER_NAME=t GIT_COMMITTER_EMAIL=t@x
export TMPDIR="$T/tmp" GOWORK=off LAND_FOREGROUND=1 LAND_LOCK_POLL=0.1 KAAGAZ_LANDLOG_PUSH=1; mkdir -p "$TMPDIR"
bad() { echo "FAIL [$CASE]: $*"; echo "$CASE" >>"$T/failed"; }
until_() { local n=$(($1 * 10)); shift; while [ $n -gt 0 ]; do "$@" && return 0; sleep 0.1; n=$((n - 1)); done; return 1; }

repo() { # repo NAME [ORIGIN]: a main checkout on editor at $T/NAME (the real land, a passing stub check), a branch b with one commit, origin a bare repo (or ORIGIN) holding editor's first commit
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
	O="${2:-$T/$1-origin.git}"; [ -d "$O" ] || git init -q --bare "$O"
	git -C "$m" remote add origin "$O"
	[ -n "${2:-}" ] || git -C "$m" push -q origin editor
	export KAAGAZ_LAND_RUNS="$T/$1-runs.log" KAAGAZ_LAND_LOG="$T/$1-fail.log"
}
land() { (cd "$T/$1-b" && KAAGAZ_CHECK_LOCK="$T/$1.lock" scripts/land) >"$T/$1.out" 2>&1; }
oref() { git --git-dir="$O" rev-parse -q --verify "refs/heads/$1"; }
logpushed() { # origin has the log ref at its second commit (the queued line, then the run's)
	[ "$(git -C "$T/$N" rev-list --count refs/kaagaz/land-log 2>/dev/null)" = 2 ] && [ "$(oref wip/land-log)" = "$(git -C "$T/$N" rev-parse refs/kaagaz/land-log)" ]
}
nopushers() { ! pgrep -f "wip/land-log" 2>/dev/null | while read -r p; do ps -o command= -p "$p"; done | grep -qF "$T/"; }

CASE=a-landed N=a
(
	repo a; base=$(git -C "$T/a" rev-parse editor)
	land a || bad "the land failed: $(cat "$T/a.out")"
	new=$(git -C "$T/a" rev-parse editor)
	[ "$new" != "$base" ] || bad "editor did not move"
	until_ 10 eval '[ "$(oref editor)" = "$new" ]' || bad "origin's editor is $(oref editor || echo none), not the landed $new"
	[ "$(awk '{print $2}' "$T/a/.git/kaagaz-landed")" = "$new" ] || bad "the landed record is not origin's editor"
	until_ 10 nopushers || bad "a pusher still runs"
) || bad "case crashed"

CASE=b-refused
for how in check conflict nextrows; do
	(
		N=b$how; repo $N; base=$(git -C "$T/$N" rev-parse editor)
		case $how in
		check) (cd "$T/$N-b" && printf '#!/bin/sh\nexit 1\n' >scripts/check && git commit -qam c) ;;
		conflict) (cd "$T/$N-b" && echo x >a.txt && git commit -qam x) && (cd "$T/$N" && echo y >a.txt && git commit -qam y) ;;
		nextrows) (cd "$T/$N-b" && printf '#!/bin/sh\nexit 1\n' >scripts/nextrows && chmod +x scripts/nextrows && git add . && git commit -qm n) ;;
		esac
		ed=$(git -C "$T/$N" rev-parse editor)
		if land $N; then bad "$how: the land landed: $(cat "$T/$N.out")"; fi
		[ "$(git -C "$T/$N" rev-parse editor)" = "$ed" ] || bad "$how: editor moved here"
		until_ 10 logpushed || bad "$how: the log was not pushed (no push ran)"
		until_ 10 nopushers || bad "$how: a pusher still runs"
		[ "$(oref editor)" = "$base" ] || bad "$how: origin's editor moved to $(oref editor || echo none)"
	) || bad "case crashed ($how)"
done

CASE=c-ahead
for how in ahead diverged; do
	(
		N=c$how; repo $N; base=$(git -C "$T/$N" rev-parse editor)
		if [ $how = ahead ]; then # the landing's push waits on a held push lock while origin's editor goes past the landed commit
			mkdir "$T/$N/.git/kaagaz-land-log.push"
		else # origin's editor and this one: siblings on base
			git clone -q -b editor "$O" "$T/$N-other" && (cd "$T/$N-other" && echo o >o.txt && git add . && git commit -qm o && git push -q origin HEAD:editor)
			(cd "$T/$N" && echo d >d.txt && git add . && git commit -qm d)
		fi
		land $N || bad "$how: land's rc is not 0: $(cat "$T/$N.out")"
		new=$(git -C "$T/$N" rev-parse editor)
		if [ $how = ahead ]; then
			x=$(git -C "$T/$N" commit-tree -p "$new" -m x "$new^{tree}") && git -C "$T/$N" push -q origin "$x:refs/heads/editor"
			rmdir "$T/$N/.git/kaagaz-land-log.push"
		fi
		theirs=$(oref editor)
		until_ 25 logpushed || bad "$how: the log ref was not pushed"
		until_ 10 nopushers || bad "$how: a pusher still runs"
		[ "$(oref editor)" = "$theirs" ] || bad "$how: origin's editor was moved (forced?) from $theirs to $(oref editor || echo none)"
		grep -qiE 'rejected|non-fast-forward|fetch first' "$T/$N/.git/kaagaz-land-log.err" || bad "$how: no refusal logged: $(cat "$T/$N/.git/kaagaz-land-log.err" 2>&1)"
	) || bad "case crashed ($how)"
done

CASE=d-hang N=d
(
	repo d; base=$(git -C "$T/d" rev-parse editor)
	git -C "$T/d" config remote.origin.receivepack "sleep 30 # $T/; git-receive-pack"
	t0=$(date +%s); land d || bad "the land failed: $(cat "$T/d.out")"; dt=$(($(date +%s) - t0))
	[ $dt -lt 4 ] || bad "the land took ${dt}s with a hanging origin"
	idle() { [ "$(git -C "$T/d" rev-list --count refs/kaagaz/land-log 2>/dev/null)" = 2 ] && nopushers && [ ! -d "$T/d/.git/kaagaz-land-log.push" ]; } # both pushers done, not between them
	settled() { idle && sleep 1.5 && idle; }
	until_ 25 settled || bad "a push still runs (or waits) after 25 s"
	pgrep -f "sleep 30 # $T/" >/dev/null && bad "origin's sleep was left running"
	[ "$(oref editor)" = "$base" ] || bad "origin's editor moved through a hanging origin"
) || bad "case crashed"

CASE=e-public N=e
(
	PUB="$T/github.com/somefunprojects/kaagaz.git"; mkdir -p "${PUB%/*}"; git init -q --bare "$PUB"
	repo e "$PUB"
	land e || bad "the land failed: $(cat "$T/e.out")"
	sleep 2; until_ 10 nopushers || bad "a pusher still runs"
	[ -z "$(git --git-dir="$PUB" for-each-ref)" ] || bad "the public repository got $(git --git-dir="$PUB" for-each-ref)"
	grep -q 'public repository' "$T/e/.git/kaagaz-land-log.err" || bad "not said in kaagaz-land-log.err"
) || bad "case crashed"

CASE=f-lockbusy N=f
(
	repo f
	mkdir "$T/f/.git/kaagaz-land-log.push" # another pusher's lock, held for 3 s
	(sleep 3; rmdir "$T/f/.git/kaagaz-land-log.push") &
	land f || bad "the land failed: $(cat "$T/f.out")"
	new=$(git -C "$T/f" rev-parse editor)
	until_ 15 eval '[ "$(oref editor)" = "$new" ]' || bad "origin's editor is $(oref editor || echo none), not the landed $new"
	wait
) || bad "case crashed"

if [ -s "$T/failed" ]; then echo "land_pusheditor: FAILED: $(sort -u "$T/failed" | tr '\n' ' ')"; exit 1; fi
echo "land_pusheditor: a landing pushes the landed commit to origin's editor, fast-forward only, best effort; refused runs, a public origin and a hanging origin push no editor"
