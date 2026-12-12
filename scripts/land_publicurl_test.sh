#!/usr/bin/env bash
# Self-test: nothing from this machine is pushed to the public repository (github.com's
# somefunprojects/kaagaz; front, 2026-12-12), only to the private kaagaz-dev.
#   1 match     scripts/internal/gitenv.sh's kaagaz_public: the public repository in every URL
#               form (scp-style ssh, ssh://, with a port, https, with and without .git, a trailing
#               slash, any case) matches; kaagaz-dev, kaagaz-devx, kaagazx and other owners do not
#   2 hook      scripts/githooks/pre-push refuses a push whose URL is the public repository (a
#               local bare repository at a path that ends like it, so nothing leaves this machine)
#               and lets one to kaagaz-dev through; with the matcher missing it refuses
#   3 pusher    scripts/land's log pusher (it runs with no hooks) does not push when origin's push
#               URL is the public repository: as url, as pushurl, or through insteadOf; it says so in
#               kaagaz-land-log.err; the land itself lands; a kaagaz-dev origin is pushed
# Throwaway repositories; never a network remote. Every case runs; every failure is named.
set -eu
unset CHECK_LOCKED CHECK_NOLOCK CHECK_LOCK_BAIL LOCK KAAGAZ_CHECK_LOCK KAAGAZ_LAND_LOG KAAGAZ_LAND_RUNS KAAGAZ_LAND_TREE LOCK_TICKET LOCK_ARRIVAL LOCK_PROMOTE LAND_DETACHED LAND_FOREGROUND LAND_LOCK_POLL LAND_OUT LAND_WITHDRAW_WAIT KAAGAZ_LANDLOG_PUSH GIT_SSH_COMMAND
ROOT=$(cd "$(dirname "$0")/.." && pwd)
. "$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)/internal/gitenv.sh" || exit 2
T=$(mktemp -d)
trap 'chmod -R u+w "$T" 2>/dev/null; rm -rf "$T" 2>/dev/null || :' EXIT
export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_SYSTEM=/dev/null GIT_AUTHOR_NAME=t GIT_AUTHOR_EMAIL=t@x GIT_COMMITTER_NAME=t GIT_COMMITTER_EMAIL=t@x
export TMPDIR="$T/tmp" GOWORK=off LAND_FOREGROUND=1 LAND_LOCK_POLL=0.1; mkdir -p "$TMPDIR"
bad() { echo "FAIL [$CASE]: $*"; echo "$CASE" >>"$T/failed"; }
until_() { local n=$(($1 * 10)); shift; while [ $n -gt 0 ]; do "$@" && return 0; sleep 0.1; n=$((n - 1)); done; return 1; }

CASE=1-match
(
	. "$ROOT/scripts/internal/gitenv.sh"
	for u in git@github.com:somefunprojects/kaagaz git@github.com:somefunprojects/kaagaz.git git@github.com:somefunprojects/kaagaz/ \
		ssh://git@github.com/somefunprojects/kaagaz.git ssh://git@github.com:22/somefunprojects/kaagaz ssh://git@ssh.github.com:443/somefunprojects/kaagaz.git \
		https://github.com/somefunprojects/kaagaz https://github.com/somefunprojects/kaagaz.git https://github.com/somefunprojects/kaagaz/ \
		https://github.com/somefunprojects/kaagaz.git/ https://GitHub.com/SomeFunProjects/Kaagaz.git; do
		kaagaz_public "$u" || bad "not matched: $u"
	done
	for u in git@github.com:somefunprojects/kaagaz-dev git@github.com:somefunprojects/kaagaz-dev.git ssh://git@github.com/somefunprojects/kaagaz-dev \
		https://github.com/somefunprojects/kaagaz-dev.git https://github.com/somefunprojects/kaagaz-devx git@github.com:somefunprojects/kaagazx \
		git@github.com:other/kaagaz https://github.com/somefunprojects/kaagaz.gitx "$T/origin.git"; do
		! kaagaz_public "$u" || bad "matched: $u"
	done
	kaagaz_public "$T/dev.git" "https://github.com/somefunprojects/kaagaz" || bad "a public URL on a second line not matched"
) || bad "case crashed"

repo() { # repo NAME [hook]: a main checkout on editor at $T/NAME with the real land, lock.sh and gitenv.sh (and the pre-push hook), a branch b with one commit
	local m="$T/$1"
	git init -q -b editor "$m"
	(
		cd "$m"
		mkdir -p scripts/internal notes
		cp "$ROOT/scripts/land" scripts/
		cp "$ROOT/scripts/internal/lock.sh" "$ROOT/scripts/internal/gitenv.sh" scripts/internal/
		[ -z "${2:-}" ] || { mkdir -p scripts/githooks && cp "$ROOT/scripts/githooks/pre-push" scripts/githooks/; } # land wants the stash hook where githooks is
		printf '#!/bin/sh\nexit 0\n' >scripts/check; chmod +x scripts/check
		printf '# NEXT\n' >notes/NEXT.md; printf '# CHECK\n' >notes/CHECK.md; echo a >a.txt
		git add . && git commit -q -m base
	)
	git -C "$m" worktree add -q -b b "$T/$1-b" editor
	(cd "$T/$1-b" && echo b >b.txt && git add . && git commit -q -m b)
}
PUB="$T/github.com/somefunprojects/kaagaz.git" DEV="$T/github.com/somefunprojects/kaagaz-dev.git"
mkdir -p "$T/github.com/somefunprojects"; git init -q --bare "$PUB"; git init -q --bare "$DEV"

CASE=2-hook
(
	repo h hook
	git -C "$T/h" config core.hooksPath "$T/h/scripts/githooks"
	if git -C "$T/h" push -q "$PUB" editor:refs/heads/x 2>"$T/h.err"; then bad "pushed to the public repository"; fi
	grep -q 'is the public repository' "$T/h.err" || bad "no refusal line: $(cat "$T/h.err")"
	[ -z "$(git --git-dir="$PUB" for-each-ref)" ] || bad "the public repository got refs"
	git -C "$T/h" push -q "$DEV" editor:refs/heads/x 2>"$T/h.err" || bad "a push to kaagaz-dev refused: $(cat "$T/h.err")"
	"$T/h/scripts/githooks/pre-push" origin https://github.com/somefunprojects/kaagaz </dev/null 2>/dev/null && bad "the hook let an https URL through"
	rm "$T/h/scripts/internal/gitenv.sh"
	if git -C "$T/h" push -q "$DEV" editor:refs/heads/y 2>"$T/h.err"; then bad "pushed with the matcher missing"; fi
) || bad "case crashed"

CASE=3-pusher
(
	export KAAGAZ_LANDLOG_PUSH=1
	i=0
	for how in url pushurl insteadof dev; do
		i=$((i + 1)); r=p$i; repo $r
		case $how in
		url) git -C "$T/$r" remote add origin "$PUB" ;;
		pushurl) git -C "$T/$r" remote add origin "$DEV"; git -C "$T/$r" config remote.origin.pushurl "$PUB" ;;
		insteadof) git -C "$T/$r" remote add origin "pub:kaagaz.git"; git -C "$T/$r" config "url.$T/github.com/somefunprojects/.pushInsteadOf" "pub:" ;;
		dev) git -C "$T/$r" remote add origin "$DEV" ;;
		esac
		(cd "$T/$r-b" && KAAGAZ_CHECK_LOCK="$T/$r.lock" KAAGAZ_LAND_RUNS="$T/$r-runs.log" KAAGAZ_LAND_LOG="$T/$r-fail.log" scripts/land) >"$T/$r.out" 2>&1 ||
			bad "$how: the land failed: $(cat "$T/$r.out")"
		until_ 10 eval '[ "$(git -C "$T/$r" rev-list --count refs/kaagaz/land-log 2>/dev/null)" = 2 ]' || bad "$how: the ref has not two commits"
		if [ $how = dev ]; then
			until_ 15 eval '[ "$(git --git-dir="$DEV" rev-parse -q --verify refs/heads/wip/land-log)" = "$(git -C "$T/$r" rev-parse refs/kaagaz/land-log)" ]' ||
				bad "dev: kaagaz-dev did not get the log"
		else
			until_ 10 eval 'grep -q "public repository" "$T/$r/.git/kaagaz-land-log.err" 2>/dev/null' || bad "$how: no line in kaagaz-land-log.err"
			[ -z "$(git --git-dir="$PUB" for-each-ref)" ] || bad "$how: the public repository got $(git --git-dir="$PUB" for-each-ref)"
		fi
	done
	sleep 1
	[ -z "$(git --git-dir="$PUB" for-each-ref)" ] || bad "the public repository got refs: $(git --git-dir="$PUB" for-each-ref)"
) || bad "case crashed"

if [ -s "$T/failed" ]; then echo "land_publicurl: FAILED: $(sort -u "$T/failed" | tr '\n' ' ')"; exit 1; fi
echo "land_publicurl: the public repository is refused by the pre-push hook and by land's log pusher in every URL form; kaagaz-dev passes"
