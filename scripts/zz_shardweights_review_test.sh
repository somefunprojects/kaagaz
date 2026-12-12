#!/bin/bash
# Review of t3/check-shard-weights (front's ruling 2026-12-07): check fast prints each shard's
# time, warns on unweighted tests, ui 8 shards / embed 6, CHECK_SHARDS applies to both, and
# scripts/weights regenerates scripts/check.weights from `go test -json` (every top-level test,
# packages not in the input keep their lines). Runs under /bin/bash (3.2 on macOS) on purpose.
# A throwaway module with packages ui and embed; real go test; no GOCACHE set. Each case prints
# ok/FAIL and the script fails if any case failed.
set -u
. "$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)/internal/gitenv.sh" || exit 2
unset CHECK_LOCKED CHECK_NOLOCK LOCK KAAGAZ_CHECK_LOCK CHECK_SHARDS CHECK_SHARD_PKGS CHECK_NOCACHE WEIGHTS_PKGS
ROOT=$(cd "$(dirname "$0")/.." && pwd)
T=$(mktemp -d)
trap 'chmod -R u+w "$T" 2>/dev/null; rm -rf "$T" 2>/dev/null || :' EXIT
bad=0
fail() { echo "FAIL: $*"; bad=1; }
ok() { echo "ok: $*"; }
export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_SYSTEM=/dev/null GIT_AUTHOR_NAME=t GIT_AUTHOR_EMAIL=t@x GIT_COMMITTER_NAME=t GIT_COMMITTER_EMAIL=t@x
export TMPDIR="$T/tmp"; mkdir -p "$TMPDIR"
export COUNT="$T/count"
cd "$T"; git init -q -b editor repo; cd repo
mkdir -p scripts/internal ui embed notes
cp "$ROOT/scripts/check" "$ROOT/scripts/weights" scripts/; cp "$ROOT/scripts/internal/lock.sh" "$ROOT/scripts/internal/gitenv.sh" scripts/internal/
printf 'module example.com/t\n\ngo 1.21\n' >go.mod
printf '# header\n' >scripts/check.weights
cat >ui/ui_test.go <<'GO'
package ui

import (
	"os"
	"testing"
)

func mark(t *testing.T) {
	f, _ := os.OpenFile(os.Getenv("COUNT"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	f.WriteString("ui " + t.Name() + "\n")
	f.Close()
}

func TestAlpha(t *testing.T)     { mark(t) }
func TestAlphaBeta(t *testing.T) { mark(t) } // TestAlpha is its prefix
func TestGamma(t *testing.T)     { mark(t); t.Run("sub", func(t *testing.T) {}) }
func TestLong(t *testing.T) {
	if testing.Short() {
		t.Skip("full tier only") // like ui's TestCommentCostDoesNotGrowWithHistory
	}
	mark(t)
}
func TestBoom(t *testing.T) {
	if os.Getenv("BOOM") != "" {
		t.Fatal("boom-marker")
	}
	mark(t)
}
GO
cat >embed/embed_test.go <<'GO'
package embed

import (
	"os"
	"testing"
)

func mark(t *testing.T) {
	f, _ := os.OpenFile(os.Getenv("COUNT"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	f.WriteString("embed " + t.Name() + "\n")
	f.Close()
}

func TestE1(t *testing.T) { mark(t) }
func TestE2(t *testing.T) { mark(t) }
GO
git add . && git commit -q -m x

# ---- 1. scripts/weights from a real -json run, then a sharded part run: no unweighted warning
go test -short -count=1 -json ./ui ./embed >"$T/run.json" 2>/dev/null
/bin/bash scripts/weights "$T/run.json" 2>/dev/null || fail "weights exit $?"
git commit -qam weights
rm -f "$COUNT"
rc=0; out=$(CHECK_NOLOCK=1 /bin/bash scripts/check fast ./ui ./embed 2>&1) || rc=$?
[ $rc -eq 0 ] || fail "1: check fast part run exit $rc: $out"
echo "$out" | grep -q '^shards (limit 600 s): ' && ok "1: shard times printed" || fail "1: no shard times line: $out"
nui=$(echo "$out" | sed -n 's/^shards (limit 600 s): //p' | tr ';' '\n' | awk '$1=="ui"{print NF-2}')
nem=$(echo "$out" | sed -n 's/^shards (limit 600 s): //p' | tr ';' '\n' | awk '$1=="embed"{print NF-2}')
# 5 ui tests over 8 shards -> 5 non-empty shards; 2 embed tests -> 2
[ "$nui" = 5 ] && [ "$nem" = 2 ] && ok "1: one time per shard" || fail "1: shard times ui=$nui embed=$nem: $(echo "$out" | grep '^shards')"
dup=$(sort "$COUNT" | uniq -d); n=$(wc -l <"$COUNT" | tr -d ' ')
[ -z "$dup" ] && [ "$n" = 6 ] && ok "1: every test ran once" || fail "1: runs n=$n dup=$dup"
# right after scripts/weights, nothing is unweighted: TestLong skips under -short, and still
# has to get a line, or the WARNING fires on every run and "run scripts/weights" never clears it
w=$(echo "$out" | grep 'have no weight')
[ -z "$w" ] && ok "1: no unweighted warning right after scripts/weights" || fail "1: right after scripts/weights: $w"

# ---- 2. a failing test inside a shard: status, what failed, first failure, times still printed
rm -f "$COUNT"
rc=0; out=$(BOOM=1 CHECK_NOLOCK=1 /bin/bash scripts/check fast ./ui 2>&1) || rc=$?
[ $rc -ne 0 ] && ok "2: exit $rc" || fail "2: a failing shard exited 0"
echo "$out" | sed -n '/^what failed/,/^first failure/p' | grep -q TestBoom && ok "2: what failed names TestBoom" || fail "2: what failed: $out"
echo "$out" | sed -n '/^first failure:/,$p' | grep -q 'boom-marker' && ok "2: first failure line" || fail "2: first failure: $out"
echo "$out" | grep -q '^shards (limit 600 s): ui ' && ok "2: times printed on FAIL" || fail "2: no times on FAIL"
grep -q 'boom-marker' notes/CHECK.md && grep -q '^shards (limit 600 s)' notes/CHECK.md && ok "2: CHECK.md has times and failure" || fail "2: CHECK.md: $(cat notes/CHECK.md)"
git checkout -q -- . 2>/dev/null; rm -f notes/CHECK.md

# ---- 3. CHECK_SHARDS=2 applies to ui and embed; CHECK_SHARDS=1 shards nothing and prints no times
rc=0; out=$(CHECK_SHARDS=2 CHECK_NOLOCK=1 /bin/bash scripts/check fast ./ui ./embed 2>&1) || rc=$?
nui=$(echo "$out" | sed -n 's/^shards (limit 600 s): //p' | tr ';' '\n' | awk '$1=="ui"{print NF-2}')
[ $rc -eq 0 ] && [ "$nui" = 2 ] && ok "3: CHECK_SHARDS=2 gives ui 2 shards" || fail "3: rc=$rc ui=$nui: $out"
rm -f "$COUNT"
rc=0; out=$(CHECK_SHARDS=1 CHECK_NOLOCK=1 /bin/bash scripts/check fast ./ui ./embed 2>&1) || rc=$?
[ $rc -eq 0 ] && ! echo "$out" | grep -q '^shards' && [ "$(wc -l <"$COUNT" | tr -d ' ')" = 6 ] && ok "3: CHECK_SHARDS=1: no shards, all ran" || fail "3: CHECK_SHARDS=1 rc=$rc: $out"
rm -f notes/CHECK.md

# ---- 4. scripts/weights: a test panics mid-run; the tests after it never ran this time and
# must keep their old lines (else each falls back to 1 s and the shards unbalance)
printf '# h\nui TestAlpha 5.0\nui TestAlphaBeta 7.0\nui TestGamma 30.0\nembed TestE1 2.0\n' >scripts/check.weights
cat >"$T/panic.json" <<'J'
not json: a build line
{"Action":"run","Package":"example.com/t/ui","Test":"TestAlpha"}
{"Action":"pass","Package":"example.com/t/ui","Test":"TestAlpha","Elapsed":0}
{"Action":"pass","Package":"example.com/t/ui","Test":"TestAlpha/sub","Elapsed":3}
{"Action":"run","Package":"example.com/t/ui","Test":"TestAlphaBeta"}
{"Action":"output","Package":"example.com/t/ui","Test":"TestAlphaBeta","Output":"panic: boom\n"}
{"Action":"fail","Package":"example.com/t/ui","Test":"TestAlphaBeta","Elapsed":6.5}
{"Action":"fail","Package":"example.com/t/ui","Elapsed":6.6}
J
/bin/bash scripts/weights "$T/panic.json" 2>/dev/null || fail "4: weights exit $?"
grep -qx 'ui TestAlpha 0.1' scripts/check.weights && grep -qx 'ui TestAlphaBeta 6.5' scripts/check.weights &&
	grep -qx 'embed TestE1 2.0' scripts/check.weights && ! grep -q 'TestAlpha/sub' scripts/check.weights &&
	ok "4: non-JSON, subtest, Elapsed 0, failed test, other package" || fail "4: basics: $(cat scripts/check.weights)"
grep -q '^ui TestGamma ' scripts/check.weights && ok "4: TestGamma kept after the panic" ||
	fail "4: TestGamma (never reached: the run panicked before it) lost its weight line: $(grep -v '^#' scripts/check.weights | tr '\n' ';')"

# ---- 5. scripts/weights: a test that skipped (t.Skip under -short) gets a line too
printf '# h\n' >scripts/check.weights
cat >"$T/skip.json" <<'J'
{"Action":"pass","Package":"example.com/t/ui","Test":"TestAlpha","Elapsed":1.2}
{"Action":"skip","Package":"example.com/t/ui","Test":"TestLong","Elapsed":0}
{"Action":"pass","Package":"example.com/t/ui","Elapsed":1.3}
J
/bin/bash scripts/weights "$T/skip.json" 2>/dev/null
grep -q '^ui TestLong ' scripts/check.weights && ok "5: skipped test weighed" || fail "5: a skipped test gets no line, so check fast counts it unweighted forever: $(grep -v '^#' scripts/check.weights | tr '\n' ';')"

[ $bad = 0 ] && echo "ok: zz_shardweights_review_test" || { echo "FAIL: zz_shardweights_review_test"; exit 1; }
