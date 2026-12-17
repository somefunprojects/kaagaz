#!/usr/bin/env bash
# Reviewer test (SMALL, also fails on editor 95e5d76bc~1): scripts/check changes directory to
# $root (`cd "$root"`) before running `CHECK_LOCKED=1 exec "$0" "$tier" "$@"`. When invoked via
# a relative path from a subdirectory (e.g. `cd sub && ../scripts/check fast`), `exec "$0"`
# fails after bailing (and also on the lock-taken path) with "No such file or directory".
set -u
unset CHECK_LOCKED CHECK_NOLOCK CHECK_LOCK_BAIL LOCK KAAGAZ_CHECK_LOCK KAAGAZ_BTEST_LOCK BTEST_LOCKED GOFLAGS LOCK_ARRIVAL
ROOT=$(cd "$(dirname "$0")/.." && pwd)
. "$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)/internal/gitenv.sh" || exit 2
T=$(mktemp -d)
pids=""
trap '{ for p in $pids; do kill "$p" 2>/dev/null || :; done; rm -rf "$T" 2>/dev/null || :; } 2>/dev/null' EXIT
export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_SYSTEM=/dev/null GIT_AUTHOR_NAME=t GIT_AUTHOR_EMAIL=t@x GIT_COMMITTER_NAME=t GIT_COMMITTER_EMAIL=t@x
export TMPDIR="$T/tmp"; mkdir -p "$TMPDIR" "$T/bin"
export KAAGAZ_CHECK_LOCK="$TMPDIR/kaagaz-check.lock" KAAGAZ_BTEST_LOCK="$TMPDIR/kaagaz-btest.lock"
printf '#!/bin/sh\nexit 0\n' >"$T/bin/go"; chmod +x "$T/bin/go"
export PATH="$T/bin:$PATH"
cd "$T" && git init -q -b editor repo && cd repo || exit 2
mkdir -p scripts/internal sub
cp "$ROOT/scripts/check" scripts/; cp "$ROOT/scripts/internal/lock.sh" "$ROOT/scripts/internal/gitenv.sh" scripts/internal/
printf '#!/bin/sh\necho "scans: planted FAIL"\nexit 1\n' >scripts/scans; chmod +x scripts/scans
git add . && git commit -q -m x

sleep 60 >/dev/null 2>&1 & holder=$!; pids="$pids $holder"
mkdir "$KAAGAZ_CHECK_LOCK" && echo "$holder" >"$KAAGAZ_CHECK_LOCK/pid"

rc=0
(cd sub && CHECK_LOCK_BAIL=3 ../scripts/check fast) >"$T/out" 2>&1 || rc=$?
kill "$holder" 2>/dev/null; wait "$holder" 2>/dev/null || :

if [ "$rc" != 1 ] || ! grep -q 'scans: planted FAIL' "$T/out" || ! grep -q 'running without it' "$T/out"; then
	echo "FAIL [relpath-exec]: bail exec \"\$0\" failed when invoked from subdir (rc=$rc): $(cat "$T/out")"
	exit 1
fi
echo "zz_rev_checkbail_relpath_exec_test: ok"
