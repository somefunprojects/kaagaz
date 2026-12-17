#!/usr/bin/env bash
# Reviewer (mach/vet-rerun), restated by mach/vet-untrimmed (go vet runs once, untrimmed): the promise is that a
# vet failure is never reported with an empty reason. A go vet that fails and prints nothing (killed by a signal, a
# crash with no output) is reported as "vet failed: no output, exit N", never "vet failed:" and nothing after it.
set -u
unset CHECK_LOCKED CHECK_NOLOCK LOCK KAAGAZ_CHECK_LOCK CHECK_NOCACHE CHECK_SHARD_PKGS CHECK_SHARDS CHECK_FAILFAST CHECK_FAILFAST_GRACE CHECK_JOBS CHECK_P
ROOT=$(cd "$(dirname "$0")/.." && pwd)
. "$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)/internal/gitenv.sh" || exit 2
REAL_GO=$(command -v go)
T=$(mktemp -d)
trap 'chmod -R u+w "$T" 2>/dev/null || :; rm -rf "$T" 2>/dev/null || :' EXIT
fail() { echo "FAIL: $*"; exit 1; }

export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_SYSTEM=/dev/null GIT_AUTHOR_NAME=t GIT_AUTHOR_EMAIL=t@x GIT_COMMITTER_NAME=t GIT_COMMITTER_EMAIL=t@x
export HOME="$T/home"
export TMPDIR="$T/caller-tmp"
export REAL_GO
mkdir -p "$HOME" "$TMPDIR" "$T/bin"

cat >"$T/bin/go" <<'SH'
#!/bin/sh
if [ "${1:-}" = vet ]; then
	if [ "${GOFLAGS#*trimpath}" != "${GOFLAGS:-}" ]; then
		echo "vet-first-run-said: a transient failure" >&2
		exit 1
	fi
	exit 1 # the rerun fails and says nothing
fi
exec "$REAL_GO" "$@"
SH
chmod +x "$T/bin/go"
export PATH="$T/bin:$PATH"

TAG=$(basename "$T" | tr -cd '[:alnum:]')
R="$T/repo"
git init -q -b editor "$R"
cd "$R" || exit 2
mkdir -p scripts/internal notes ui
cp "$ROOT/scripts/check" scripts/
cp "$ROOT/scripts/internal/lock.sh" "$ROOT/scripts/internal/gitenv.sh" scripts/internal/
printf 'module example.com/rv_%s\n\ngo 1.21\n' "$TAG" >go.mod
printf 'package ui\n\nimport "testing"\n\nfunc TestOk(t *testing.T) {}\n' >ui/ui_test.go
git add . && git commit -q -m base

rc=0
out=$(CHECK_NOLOCK=1 CHECK_SHARD_PKGS=ui CHECK_SHARDS=2 CHECK_JOBS=2 scripts/check fast 2>&1) || rc=$?
[ $rc -eq 1 ] || fail "a go vet that failed must fail the tier (rc=$rc): $out"
printf '%s\n' "$out" | grep -q 'vet failed: no output, exit 1' || fail "a go vet that failed silently has an empty reason:
$out"
echo "ok: zz_rev_vetrerun_silent_rerun_test"
