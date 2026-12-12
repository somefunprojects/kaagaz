#!/usr/bin/env bash
# Review 3 test (BIG): false green & zero-run tests in scripts/check fast when two distinct
# sharded packages flatten to the same $n=${p//\//_} (e.g. "a/b" and "a_b").
#
# In shard(), each sharded package writes its shard lists to "$sd/lists-$n" and defers reading
# them until shardrun() runs from the slot queue. Because n=${p//\//_} maps both "a/b" and "a_b"
# to "a_b":
#   1. shard 0 (a/b) writes a/b's test names into lists-a_b/0..1 and enqueues shard 0 0..1.
#   2. shard 1 (a_b) overwrites lists-a_b/0..1 with a_b's test names.
#   3. shardrun 0 0..1 then reads a_b's test names and runs `go test -run '^(TestUnder...)$' ./a/b`,
#      which matches 0 tests ([no tests to run]) and exits 0.
# Result: every test in a/b runs ZERO times (even a failing t.Fatal test is silently skipped and
# scripts/check fast exits 0 — FALSE GREEN), and output/secs/unweighted files keyed by $n collide.
#
# Hermetic: throwaway Go module in mktemp -d; CHECK_NOLOCK=1; no GOCACHE set.
set -u
unset CHECK_LOCKED CHECK_NOLOCK LOCK KAAGAZ_CHECK_LOCK CHECK_SHARDS CHECK_JOBS CHECK_P CHECK_GOMAXPROCS CHECK_SHARD_TIMEOUT CHECK_SHARD_PKGS
ROOT=$(cd "$(dirname "$0")/.." && pwd)
. "$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)/internal/gitenv.sh" || exit 2
T=$(mktemp -d)
cleanup() {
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
mkdir -p scripts/internal notes a/b a_b
cp "$ROOT/scripts/check" scripts/
cp "$ROOT/scripts/internal/lock.sh" "$ROOT/scripts/internal/gitenv.sh" scripts/internal/
printf 'module example.com/colrev\n\ngo 1.21\n' >go.mod

cat >a/b/ab_test.go <<'GO'
package b

import (
	"os"
	"testing"
)

func mark(t *testing.T) {
	f, _ := os.OpenFile(os.Getenv("COUNT"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	_, _ = f.WriteString("a/b " + t.Name() + "\n")
	_ = f.Close()
}

func TestSlashFail(t *testing.T) {
	mark(t)
	if os.Getenv("FAIL_SLASH") != "" {
		t.Fatal("a/b TestSlashFail must fail the check")
	}
}

func TestSlashOK(t *testing.T) { mark(t) }
GO

cat >a_b/a_b_test.go <<'GO'
package a_b

import (
	"os"
	"testing"
)

func mark(t *testing.T) {
	f, _ := os.OpenFile(os.Getenv("COUNT"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	_, _ = f.WriteString("a_b " + t.Name() + "\n")
	_ = f.Close()
}

func TestUnder1(t *testing.T) { mark(t) }
func TestUnder2(t *testing.T) { mark(t) }
GO

gofmt -w a/b/ab_test.go a_b/a_b_test.go
git add . && git commit -q -m base

# ---- 1. Failing test in a/b must fail the check (not FALSE GREEN via lists-a_b overwrite)
rm -f "$COUNT" notes/CHECK.md
rc=0
out=$(FAIL_SLASH=1 CHECK_SHARD_PKGS="a/b a_b" CHECK_SHARDS=2 CHECK_JOBS=2 scripts/check fast 2>&1) || rc=$?
if [ "$rc" -eq 0 ]; then
	fail "1: FALSE GREEN: a/b TestSlashFail did not fail scripts/check fast (rc=0); ran: $(tr '\n' ';' <"$COUNT" 2>/dev/null)"
else
	ok "1: failing test in a/b failed the check (rc=$rc)"
fi
if ! echo "$out" | grep -q 'TestSlashFail'; then
	fail "1: TestSlashFail not named in failure output (output file 1-00-a_b-* clobbered or test never ran)"
else
	ok "1: TestSlashFail named in failure output"
fi

# ---- 2. Passing run: every test in both a/b and a_b must run exactly once, and both appear in shard times
rm -f "$COUNT" notes/CHECK.md
rc=0
out=$(CHECK_SHARD_PKGS="a/b a_b" CHECK_SHARDS=2 CHECK_JOBS=2 scripts/check fast 2>&1) || rc=$?
if [ "$rc" -ne 0 ]; then
	fail "2: passing run exited $rc: $out"
else
	missing=""
	for want in "a/b TestSlashFail" "a/b TestSlashOK" "a_b TestUnder1" "a_b TestUnder2"; do
		c=$(grep -cxF "$want" "$COUNT" 2>/dev/null || true)
		c=${c:-0}
		[ "$c" = 1 ] || missing="$missing $want(ran=$c)"
	done
	if [ -n "$missing" ]; then
		fail "2: tests did not each run exactly once:$missing"
	else
		ok "2: every test in a/b and a_b ran exactly once"
	fi
	if ! echo "$out" | grep -qE '^shards \(limit [0-9]+ s\):.*a/b ' || ! echo "$out" | grep -qE '^shards \(limit [0-9]+ s\):.*a_b '; then
		fail "2: shard times missing a/b or a_b (secs-a_b-* collision): $(echo "$out" | grep '^shards')"
	else
		ok "2: shard times reported for both a/b and a_b"
	fi
fi

[ "$bad" = 0 ] && echo "ok: zz_rev3_checkcap_list_collision_test" || { echo "FAIL: zz_rev3_checkcap_list_collision_test"; exit 1; }
