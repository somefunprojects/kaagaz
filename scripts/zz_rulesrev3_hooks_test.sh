#!/usr/bin/env bash
# Reviewer round-3 failing tests (review/rules3) for scripts/githooks/reference-transaction:
#   1. [SMALL] With a pre-existing refs/stash (such as stash@{0} in the shared repo),
#      `git pack-refs --all` fails (exit 128) because reference-transaction refuses
#      pack-refs's packing transaction and loose-ref deletion of refs/stash
#      (scripts/githooks/reference-transaction:9-12).
set -eu
unset CHECK_LOCKED CHECK_NOLOCK LOCK KAAGAZ_CHECK_LOCK KAAGAZ_LAND_LOG
ROOT=$(cd "$(dirname "$0")/.." && pwd)
. "$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)/internal/gitenv.sh" || exit 2
T=$(mktemp -d)
trap 'rm -rf "$T" 2>/dev/null || :' EXIT
export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_SYSTEM=/dev/null GIT_AUTHOR_NAME=t GIT_AUTHOR_EMAIL=t@x GIT_COMMITTER_NAME=t GIT_COMMITTER_EMAIL=t@x
export TMPDIR="$T/tmp"; mkdir -p "$TMPDIR"

bad() { echo "FAIL [$1]: $2"; echo "$1" >>"$T/failed"; }

R="$T/repo"
git init -q -b editor "$R"
(
	cd "$R"
	mkdir -p scripts/internal scripts/githooks
	cp "$ROOT/scripts/hooks" scripts/
	cp "$ROOT/scripts/githooks/reference-transaction" scripts/githooks/
	cp "$ROOT/scripts/internal/gitenv.sh" scripts/internal/
	chmod +x scripts/hooks scripts/githooks/reference-transaction
	printf 'base\n' >a.txt
	git add . && git commit -q -m base
	# Pre-seed a stash before hook install (matching pre-existing stash@{0}).
	printf 'stashed\n' >a.txt
	git stash push -q -m pre-existing
	./scripts/hooks install >/dev/null
	rc=0; out=$(git pack-refs --all 2>&1) || rc=$?
	if [ $rc -ne 0 ]; then
		bad pack_refs_with_existing_stash "git pack-refs --all failed (rc=$rc) with pre-existing stash: $out"
	fi
)

if [ -s "$T/failed" ]; then
	echo "zz_rulesrev3_hooks_test: FAIL ($(tr '\n' ' ' <"$T/failed"))"
	exit 1
fi
echo "zz_rulesrev3_hooks_test: ok"
