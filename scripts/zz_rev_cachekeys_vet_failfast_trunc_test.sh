#!/usr/bin/env bash
# Reviewer test (rev-cachekeys, SMALL): in scripts/check vets() (scripts/check:560-563),
# `echo 1 >"$sd/vetfailed-$i"` is written BEFORE the un-trimmed `go vet` rerun overwrites
# `"$sd/vet-$i"` (`> "$sd/vet-$i"`). When fail-fast stops `chains` while the rerun is still
# running (e.g. CHECK_FAILFAST_GRACE=0, or an earlier failure's grace expiring during the
# rerun), `$sd/vet-$i` is truncated empty and `what failed` / `first failure` prints
# `.: vet failed: ` with no diagnostic, losing the error that the first `go vet` had already
# captured.
set -eu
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

# Stand-in go wrapper: slows the un-trimmed `go vet` rerun (no -trimpath in GOFLAGS)
# enough for fail-fast (CHECK_FAILFAST_GRACE=0) to stop `chains` mid-rerun.
cat >"$T/bin/go" <<'SH'
#!/bin/sh
if [ "${1:-}" = vet ] && [ "${GOFLAGS#*trimpath}" = "${GOFLAGS:-}" ]; then
	sleep 2
fi
exec "$REAL_GO" "$@"
SH
chmod +x "$T/bin/go"
export PATH="$T/bin:$PATH"

TAG=$(basename "$T" | tr -cd '[:alnum:]')
R="$T/repo"
git init -q -b editor "$R"
cd "$R" || exit 2
mkdir -p scripts/internal notes ui a
cp "$ROOT/scripts/check" scripts/
cp "$ROOT/scripts/internal/lock.sh" "$ROOT/scripts/internal/gitenv.sh" scripts/internal/
printf 'module example.com/rv_%s\n\ngo 1.21\n' "$TAG" >go.mod

cat >ui/ui_test.go <<'GO'
package ui

import "testing"

func TestOk(t *testing.T) {}
GO

# unreachable code passes go test and fails only go vet.
cat >a/a.go <<'GO'
package a

func F() {
	return
	_ = 1
}
GO

gofmt -w ui/ui_test.go a/a.go
git add . && git commit -q -m base

rc=0
out=$(CHECK_NOLOCK=1 CHECK_SHARD_PKGS=ui CHECK_SHARDS=2 CHECK_JOBS=2 CHECK_FAILFAST_GRACE=0 scripts/check fast 2>&1) || rc=$?
[ $rc -eq 1 ] || fail "expected check fast to fail on go vet (rc=$rc): $out"
printf '%s\n' "$out" | grep -q 'vet: a/a.go:5:2: unreachable code' || fail "vet diagnostic lost when fail-fast stopped chains mid-rerun:\n$out"

echo "ok: zz_rev_cachekeys_vet_failfast_trunc_test"
