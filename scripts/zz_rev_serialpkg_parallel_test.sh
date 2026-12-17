#!/usr/bin/env bash
# Reviewer test (serial-perpkg): "everything else unchanged" includes the first phase's
# package parallelism. Before, a module's unsharded packages ran in one `go test` (Go runs
# packages side by side); a package that defines a check.serial test now gets a go test of its
# own, one after another in the chain. Two such packages whose plain tests each take 3 s must
# still overlap in the first phase. (kaagaz's root module has ~30 such packages: view,
# lookup/front, index/workspace, review/*, ...) No GOCACHE is set.
set -eu
unset CHECK_LOCKED CHECK_NOLOCK LOCK KAAGAZ_CHECK_LOCK CHECK_NOCACHE CHECK_SHARD_PKGS CHECK_SHARDS CHECK_FAILFAST CHECK_JOBS CHECK_P
ROOT=$(cd "$(dirname "$0")/.." && pwd)
. "$ROOT/scripts/internal/gitenv.sh" || exit 2
T=$(mktemp -d)
trap 'chmod -R u+w "$T" 2>/dev/null || :; rm -rf "$T" 2>/dev/null || :' EXIT
fail() { printf 'FAIL: %b\n' "$*"; exit 1; }
export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_SYSTEM=/dev/null GIT_AUTHOR_NAME=t GIT_AUTHOR_EMAIL=t@x GIT_COMMITTER_NAME=t GIT_COMMITTER_EMAIL=t@x
export TMPDIR="$T/tmp" SPANS="$T/spans" CHECK_NOLOCK=1
mkdir -p "$TMPDIR"
TAG=$(basename "$T" | tr -cd '[:alnum:]')
cd "$T"; git init -q -b editor repo; cd repo
mkdir -p scripts/internal notes p q
cp "$ROOT/scripts/check" scripts/
cp "$ROOT/scripts/internal/lock.sh" "$ROOT/scripts/internal/gitenv.sh" scripts/internal/
printf 'module example.com/par_%s\n\ngo 1.21\n' "$TAG" >go.mod
for p in p q; do
	U=$(printf %s "$p" | tr a-z A-Z)
	cat >"$p/${p}_test.go" <<GO
package $p

import (
	"fmt"
	"os"
	"testing"
	"time"
)

func TestSlow$U(t *testing.T) {
	a := time.Now().UnixMilli()
	time.Sleep(3 * time.Second)
	f, _ := os.OpenFile(os.Getenv("SPANS"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	fmt.Fprintf(f, "$p %d %d\n", a, time.Now().UnixMilli())
	f.Close()
}

func TestSerial$U(t *testing.T) {}
GO
done
gofmt -w p/p_test.go q/q_test.go
printf 'p TestSerialP\nq TestSerialQ\n' >scripts/check.serial
git add . && git commit -q -m base
rc=0; out=$(scripts/check fast 2>&1) || rc=$?
[ $rc -eq 0 ] || fail "exit $rc: $out"
[ "$(grep -c . "$SPANS")" = 2 ] || fail "want 2 spans: $(cat "$SPANS")"
read -r _ pa pb < <(grep '^p ' "$SPANS"); read -r _ qa qb < <(grep '^q ' "$SPANS")
[ "$pa" -lt "$qb" ] && [ "$qa" -lt "$pb" ] || fail "first phase of p and q ran one after the other (p $pa-$pb, q $qa-$qb): packages that define a serial test lost Go's package parallelism"
echo "ok: zz_rev_serialpkg_parallel"
