#!/usr/bin/env bash
# Review tests for mach/check-cap: small edge bugs in scripts/check phase-1 sharding & CHECK_JOBS.
#
# Cases:
#  1. CHECK_JOBS=08 (leading zero) must not trigger bash octal error leaving shardprocs empty,
#     and CHECK_JOBS=00 must not divide by zero and hang forever.
#  2. CHECK_SHARD_PKGS="a-b a" must run every test in `a` exactly once, not twice via the
#     `$sd/list-"$n"-*` prefix glob collision.
#
# Hermetic: throwaway Go module in mktemp -d; no GOCACHE set; kills only PIDs it recorded.
set -u
unset CHECK_LOCKED CHECK_NOLOCK LOCK KAAGAZ_CHECK_LOCK CHECK_SHARDS CHECK_JOBS CHECK_P CHECK_GOMAXPROCS CHECK_SHARD_TIMEOUT
ROOT=$(cd "$(dirname "$0")/.." && pwd)
. "$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)/internal/gitenv.sh" || exit 2
T=$(mktemp -d)
BG=()
cleanup() {
	local p
	for p in ${BG[@]+"${BG[@]}"}; do kill -9 "$p" 2>/dev/null || :; done
	chmod -R u+w "$T" 2>/dev/null || :
	rm -rf "$T" 2>/dev/null || :
}
trap cleanup EXIT
bad=0
fail() { echo "FAIL: $*"; bad=1; }
ok() { echo "ok: $*"; }

export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_SYSTEM=/dev/null GIT_AUTHOR_NAME=t GIT_AUTHOR_EMAIL=t@x GIT_COMMITTER_NAME=t GIT_COMMITTER_EMAIL=t@x
export TMPDIR="$T/tmp" CHECK_NOLOCK=1 CHECK_NOCACHE=1 COUNT="$T/count"
mkdir -p "$TMPDIR"

R="$T/repo"
git init -q -b editor "$R"
cd "$R" || exit 2
mkdir -p scripts/internal notes a a-b
cp "$ROOT/scripts/check" scripts/
cp "$ROOT/scripts/internal/lock.sh" "$ROOT/scripts/internal/gitenv.sh" scripts/internal/
printf 'module example.com/edgerev\n\ngo 1.21\n' >go.mod
cat >a/a_test.go <<'GO'
package a

import (
	"os"
	"testing"
)

func TestA1(t *testing.T) {
	f, _ := os.OpenFile(os.Getenv("COUNT"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	_, _ = f.WriteString("a TestA1\n")
	_ = f.Close()
}

func TestA2(t *testing.T) {
	f, _ := os.OpenFile(os.Getenv("COUNT"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	_, _ = f.WriteString("a TestA2\n")
	_ = f.Close()
}
GO
cat >a-b/ab_test.go <<'GO'
package ab

import (
	"os"
	"testing"
)

func TestAB1(t *testing.T) {
	f, _ := os.OpenFile(os.Getenv("COUNT"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	_, _ = f.WriteString("ab TestAB1\n")
	_ = f.Close()
}

func TestAB2(t *testing.T) {
	f, _ := os.OpenFile(os.Getenv("COUNT"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	_, _ = f.WriteString("ab TestAB2\n")
	_ = f.Close()
}
GO
gofmt -w a/a_test.go a-b/ab_test.go
git add . && git commit -q -m x

# ---- 1a. CHECK_JOBS=08 must not emit a bash octal arithmetic error
rm -f "$COUNT" notes/CHECK.md
out=$(CHECK_SHARD_PKGS=a CHECK_SHARDS=2 CHECK_JOBS=08 scripts/check fast 2>&1)
if echo "$out" | grep -q 'value too great for base'; then
	fail "1a: CHECK_JOBS=08 triggered bash octal error: $(echo "$out" | grep 'value too great for base')"
else
	ok "1a: CHECK_JOBS=08 handled cleanly"
fi

# ---- 1b. CHECK_JOBS=00 must normalize to 1, not divide by zero and hang
rm -f "$COUNT" notes/CHECK.md
CHECK_SHARD_PKGS=a CHECK_SHARDS=2 CHECK_JOBS=00 scripts/check fast >"$T/j00.out" 2>&1 &
P00=$!; BG+=($P00)
n=0; while kill -0 "$P00" 2>/dev/null && [ $n -lt 40 ]; do sleep 0.2; n=$((n + 1)); done
if kill -0 "$P00" 2>/dev/null; then
	fail "1b: CHECK_JOBS=00 divided by zero and hung forever: $(head -3 "$T/j00.out")"
	kill -9 "$P00" 2>/dev/null || :
else
	wait "$P00" 2>/dev/null || :
	ok "1b: CHECK_JOBS=00 normalized cleanly"
fi

# ---- 2. CHECK_SHARD_PKGS="a-b a" must run each test once (no list-$n-* prefix collision)
rm -f "$COUNT" notes/CHECK.md
rc=0; out=$(CHECK_SHARD_PKGS="a-b a" CHECK_SHARDS=2 CHECK_JOBS=2 scripts/check fast 2>&1) || rc=$?
dup=$(sort "$COUNT" 2>/dev/null | uniq -d)
if [ "$rc" -ne 0 ] || [ -n "$dup" ]; then
	fail "2: CHECK_SHARD_PKGS='a-b a' duplicated tests (rc=$rc): $(sort "$COUNT" | uniq -c | tr '\n' ';')"
else
	ok "2: CHECK_SHARD_PKGS='a-b a' ran each test once"
fi

[ $bad = 0 ] && echo "ok: zz_rev_checkcap_check_edge_test" || { echo "FAIL: zz_rev_checkcap_check_edge_test"; exit 1; }
