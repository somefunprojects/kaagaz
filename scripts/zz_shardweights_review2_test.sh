#!/bin/bash
# Review 2 of t3/check-shard-weights (front's ruling 2026-12-07). Rig from zz_shardweights_review_test.sh:
# a throwaway module with packages ui and embed, real go test, no GOCACHE set, /bin/bash on purpose.
# Cases: scripts/weights' "package passed, so an unlisted test was skipped by name" rule against a
# filtered run and against JSON from an older commit; every test exactly once across tiers and knobs.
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

# ---- 1. a -run filtered run passes the package; the tests it filtered out did not run, they were
# not "skipped by name", and their old weights must stay (the ruling: an old line the input has no
# time for keeps its weight)
printf '# h\nui TestAlpha 5.0\nui TestAlphaBeta 7.0\nui TestGamma 30.0\nui TestBoom 20.0\nembed TestE1 2.0\n' >scripts/check.weights
git commit -qam w1
go test -short -count=1 -json -run '^TestAlpha$' ./ui >"$T/filtered.json" 2>/dev/null
/bin/bash scripts/weights "$T/filtered.json" 2>/dev/null || fail "1: weights exit $?"
g=$(grep '^ui TestGamma ' scripts/check.weights); b=$(grep '^ui TestBoom ' scripts/check.weights)
[ "$g" = "ui TestGamma 30.0" ] && [ "$b" = "ui TestBoom 20.0" ] && ok "1: filtered run keeps old weights" ||
	fail "1: a -run filtered run that passed overwrote weights of tests it never ran: '$g' '$b' (were 30.0, 20.0)"
git checkout -q -- scripts/check.weights

# ---- 2. JSON measured on an older commit; a slow test added since is a genuinely new test and must
# stay unweighted (counted in check fast's WARNING), not get 0.1 s as if skipped by name
go test -short -count=1 -json ./ui ./embed >"$T/old.json" 2>/dev/null
cat >ui/new_test.go <<'GO'
package ui

import "testing"

func TestNewSlow(t *testing.T) { mark(t) }
GO
git add ui/new_test.go && git commit -qm newtest
/bin/bash scripts/weights "$T/old.json" 2>/dev/null || fail "2: weights exit $?"
git commit -qam w2
rc=0; out=$(CHECK_NOLOCK=1 /bin/bash scripts/check fast ./ui ./embed 2>&1) || rc=$?
w=$(echo "$out" | grep 'ui test(s) have no weight')
nl=$(grep '^ui TestNewSlow ' scripts/check.weights)
[ -n "$w" ] || [ -z "$nl" ] && ok "2: new test still unweighted" ||
	fail "2: a test added after the JSON was measured got '$nl' and check fast warns nothing (rc=$rc)"
rm -f notes/CHECK.md

# ---- 3. every test exactly once: default part run, CHECK_SHARD_PKGS=embed, CHECK_SHARDS=3, full tier
once() { # once LABEL WANT ENV...: run check with ENV, every test ran exactly once, WANT lines
	local lab=$1 want=$2; shift 2
	rm -f "$COUNT"; local rc=0 o
	o=$(env "$@" CHECK_NOCACHE=1 CHECK_NOLOCK=1 /bin/bash scripts/check ${TIER:-fast} ./ui ./embed 2>&1) || rc=$?
	local dup n; dup=$(sort "$COUNT" 2>/dev/null | uniq -d); n=$(wc -l <"$COUNT" 2>/dev/null | tr -d ' ')
	[ $rc -eq 0 ] && [ -z "$dup" ] && [ "$n" = "$want" ] && ok "3: $lab: each test once ($n)" || fail "3: $lab: rc=$rc n=$n dup=$dup: $(echo "$o" | tail -5)"
	SHOUT=$o; rm -f notes/CHECK.md
}
once default 7 X=1
once "CHECK_SHARD_PKGS=embed" 7 CHECK_SHARD_PKGS=embed
echo "$SHOUT" | grep -q '^shards (limit 600 s): embed [0-9]* [0-9]* s$' && ok "3: only embed sharded, 2 shards" || fail "3: CHECK_SHARD_PKGS=embed: $(echo "$SHOUT" | grep '^shards')"
once "CHECK_SHARDS=3" 7 CHECK_SHARDS=3
TIER=full once "full" 8 X=1
echo "$SHOUT" | grep -q '^shards' && fail "3: full tier sharded: $(echo "$SHOUT" | grep '^shards')" || ok "3: full not sharded"

[ $bad = 0 ] && echo "ok: zz_shardweights_review2_test" || { echo "FAIL: zz_shardweights_review2_test"; exit 1; }
