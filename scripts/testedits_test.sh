#!/usr/bin/env bash
# Self-contained test of scripts/testedits (blunt rule) and scripts/land calling it:
#   - modified/deleted/renamed pre-existing *_test.go must be named by full repo path after "Tests edited:"
#   - basename-only fails; path mentioned only in prose before "Tests edited:" fails
#   - "Tests edited: none" passes with no edited test files (incl. a newly added *_test.go without t.Skip or "skips")
#   - "Tests edited: none" fails with any edited test file (even if path appears elsewhere or in a second clause)
#   - added *_test.go with "skips" in its name or a t.Skip line counts as an edit of that file
#   - modified/unskipped *skips*_test.go counts as an edit of that file
#   - trailing sentence-ending period passes; .go.bak / .go.-bak / .go..bak do not match
#   - rename passes with either old or new full repo path
#   - scripts/land refuses before check when testedits fails and lands once fixed
set -eu
unset CHECK_LOCKED CHECK_NOLOCK LOCK KAAGAZ_CHECK_LOCK KAAGAZ_LAND_LOG
ROOT=$(cd "$(dirname "$0")/.." && pwd)
. "$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)/internal/gitenv.sh" || exit 2
TE="$ROOT/scripts/testedits"
T=$(mktemp -d)
trap 'rm -rf "$T" 2>/dev/null || :' EXIT
fail() { echo "FAIL: $*"; exit 1; }
export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_SYSTEM=/dev/null GIT_AUTHOR_NAME=t GIT_AUTHOR_EMAIL=t@x GIT_COMMITTER_NAME=t GIT_COMMITTER_EMAIL=t@x
export TMPDIR="$T/tmp"; mkdir -p "$TMPDIR"
export KAAGAZ_CHECK_LOCK="$TMPDIR/kaagaz-check.lock"

R="$T/repo"
git init -q -b editor "$R"
cd "$R"
mkdir -p pkg notes
cat >pkg/foo_test.go <<'EOF'
package pkg

import "testing"

func TestAlpha(t *testing.T) {}
EOF
cat >pkg/zz_skips_test.go <<'EOF'
package pkg

var skipped = []string{
	"TestOldSkipped",
}
EOF
cat >pkg/del_test.go <<'EOF'
package pkg

import "testing"

func TestToDelete(t *testing.T) {}
EOF
printf '# NEXT\n' >notes/NEXT.md
git add . && git commit -q -m base

new_branch() {
	git checkout -q editor
	git branch -q -D t 2>/dev/null || true
	git checkout -q -b t editor
}
run_te() { # run_te EXPECT DESC
	local want=$1 desc=$2 rc=0 out
	out=$("$TE" editor HEAD 2>&1) || rc=$?
	case "$want:$rc" in
	pass:0 | fail:1) ;;
	*) fail "$desc: want $want, got exit $rc"$'\n'"$out" ;;
	esac
	LAST_OUT="$out"
}

# 1. Missing edited pre-existing *_test.go fails; basename-only fails; full repo path after "Tests edited:" passes.
new_branch
printf '\nfunc helper() {}\n' >>pkg/foo_test.go
printf '%s\n' '- LANDED x1 thing. Tests edited: none. Built by Opus 5.5; reviewed by Gemini 4 Neon. rounds: 1; bigs: 0; design-review: no.' >>notes/NEXT.md
git commit -q -am "edit foo_test with none"
run_te fail "missing edited file with none"
printf '%s\n' "$LAST_OUT" | grep -Fq 'pkg/foo_test.go' || fail "missing edited file not named in error: $LAST_OUT"

# Prose mention before "Tests edited: none" still fails.
printf '# NEXT\n- LANDED x1 thing (cf. pkg/foo_test.go; Tests edited: none). Built by Opus 5.5; reviewed by Gemini 4 Neon. rounds: 1; bigs: 0; design-review: no.\n' >notes/NEXT.md
git commit -q -am "prose path with none"
run_te fail "prose path with Tests edited: none"

# Basename-only fails under blunt full-path rule.
printf '# NEXT\n- LANDED x1 thing. Tests edited: foo_test.go. Built by Opus 5.5; reviewed by Gemini 4 Neon. rounds: 1; bigs: 0; design-review: no.\n' >notes/NEXT.md
git commit -q -am "basename only"
run_te fail "basename only must fail"

# Full repo path with trailing sentence period passes.
printf '# NEXT\n- LANDED x1 thing. Tests edited: pkg/foo_test.go. Built by Opus 5.5; reviewed by Gemini 4 Neon. rounds: 1; bigs: 0; design-review: no.\n' >notes/NEXT.md
git commit -q -am "full repo path with period"
run_te pass "full repo path with trailing period"

# Suffix traps (.go.bak, .go.-bak, .go..bak) do not match.
printf '# NEXT\n- LANDED x1 thing. Tests edited: pkg/foo_test.go.bak pkg/foo_test.go.-bak pkg/foo_test.go..bak. Built by Opus 5.5; reviewed by Gemini 4 Neon. rounds: 1; bigs: 0; design-review: no.\n' >notes/NEXT.md
git commit -q -am "suffix traps"
run_te fail "suffix traps must not match"

# 2. Skip-file edit (adding or removing an entry in *skips*_test.go) counts as an edit of that file.
new_branch
printf 'package pkg\n\nvar skipped = []string{}\n' >pkg/zz_skips_test.go
printf '%s\n' '- LANDED x2 thing. Tests edited: none. Built by Opus 5.5; reviewed by Gemini 4 Neon. rounds: 1; bigs: 0; design-review: no.' >>notes/NEXT.md
git commit -q -am "unskip silently"
run_te fail "unskip silently"
sed -i.bak 's|Tests edited: none\.|Tests edited: pkg/zz_skips_test.go.|' notes/NEXT.md; rm -f notes/NEXT.md.bak
git commit -q -am "unskip named by path"
run_te pass "unskip named by full path"

# 3. Added *_test.go without t.Skip or "skips" in name is exempt; with "skips" or t.Skip must be named.
new_branch
cat >pkg/brand_new_test.go <<'EOF'
package pkg

import "testing"

func TestBrandNew(t *testing.T) {}
EOF
printf '%s\n' '- LANDED x3 thing. Tests edited: none. Built by Opus 5.5; reviewed by Gemini 4 Neon. rounds: 1; bigs: 0; design-review: no.' >>notes/NEXT.md
git add pkg/brand_new_test.go && git commit -q -am "added plain test file"
run_te pass "none with added plain test file"

# Adding a t.Skip line to the new file requires naming it.
cat >pkg/brand_new_test.go <<'EOF'
package pkg

import "testing"

func TestBrandNew(t *testing.T) {
	t.Skip("temp")
}
EOF
git commit -q -am "added file with t.Skip"
run_te fail "added test file with t.Skip requires naming"
sed -i.bak 's|Tests edited: none\.|Tests edited: pkg/brand_new_test.go.|' notes/NEXT.md; rm -f notes/NEXT.md.bak
git commit -q -am "name added file with t.Skip"
run_te pass "added test file with t.Skip named by full path"

# Adding a new *skips*_test.go file requires naming it.
new_branch
printf 'package pkg\nvar more = []string{"TestX"}\n' >pkg/new_skips_test.go
printf '%s\n' '- LANDED x3b thing. Tests edited: none. Built by Opus 5.5; reviewed by Gemini 4 Neon. rounds: 1; bigs: 0; design-review: no.' >>notes/NEXT.md
git add pkg/new_skips_test.go && git commit -q -am "added skips file"
run_te fail "added skips file requires naming"
sed -i.bak 's|Tests edited: none\.|Tests edited: pkg/new_skips_test.go.|' notes/NEXT.md; rm -f notes/NEXT.md.bak
git commit -q -am "name added skips file"
run_te pass "added skips file named by full path"

# 4. Renamed *_test.go fails when unnamed, passes naming either old or new full repo path.
new_branch
git mv pkg/foo_test.go pkg/bar_test.go
printf '%s\n' '- LANDED x4 thing. Tests edited: none. Built by Opus 5.5; reviewed by Gemini 4 Neon. rounds: 1; bigs: 0; design-review: no.' >>notes/NEXT.md
git commit -q -am "rename unnamed"
run_te fail "unnamed rename"
sed -i.bak 's|Tests edited: none\.|Tests edited: pkg/foo_test.go (renamed).|' notes/NEXT.md; rm -f notes/NEXT.md.bak
git commit -q -am "rename named by old path"
run_te pass "rename named by old full path"
sed -i.bak 's|pkg/foo_test\.go|pkg/bar_test.go|' notes/NEXT.md; rm -f notes/NEXT.md.bak
git commit -q -am "rename named by new path"
run_te pass "rename named by new full path"

# 5. Deleted *_test.go fails when unnamed, passes when named by full repo path.
new_branch
git rm -q pkg/del_test.go
printf '%s\n' '- LANDED x5 thing. Tests edited: none. Built by Opus 5.5; reviewed by Gemini 4 Neon. rounds: 1; bigs: 0; design-review: no.' >>notes/NEXT.md
git commit -q -am "delete unnamed"
run_te fail "unnamed delete"
sed -i.bak 's|Tests edited: none\.|Tests edited: pkg/del_test.go (deleted).|' notes/NEXT.md; rm -f notes/NEXT.md.bak
git commit -q -am "delete named"
run_te pass "named delete by full path"

# 6. scripts/land refuses when scripts/testedits fails, leaving editor untouched, and lands once fixed.
M="$T/land-main"; W="$T/land-wt"
git init -q -b editor "$M"
cd "$M"
mkdir -p scripts/internal pkg notes
# No scripts/nextrows here (the NEXT-row rules are private and not this test's subject): land says
# so and checks testedits alone.
cp "$ROOT/scripts/land" "$ROOT/scripts/testedits" scripts/
cp "$ROOT/scripts/internal/lock.sh" "$ROOT/scripts/internal/gitenv.sh" scripts/internal/
printf '#!/bin/sh\necho ran >"%s/land-check-ran"\nexit 0\n' "$T" >scripts/check
chmod +x scripts/check scripts/land scripts/testedits
printf 'package pkg\nimport "testing"\nfunc TestOne(t *testing.T) {}\n' >pkg/one_test.go
printf '# NEXT\n' >notes/NEXT.md
git add . && git commit -q -m base
git worktree add -q -b feat "$W" editor
cd "$W"
printf '// changed\nfunc helper() {}\n' >>pkg/one_test.go
printf '%s\n' '- LANDED y1 thing. Tests edited: none. Built by Opus 5.5; reviewed by Gemini 4 Neon. rounds: 1; bigs: 0; design-review: no.' >>notes/NEXT.md
git commit -q -am "undisclosed edit"
before=$(git -C "$M" rev-parse editor)
rc=0; out=$(scripts/land 2>&1) || rc=$?
[ $rc -eq 1 ] || fail "land bad testedits: exit $rc, want 1: $out"
printf '%s\n' "$out" | grep -Fq 'editor untouched' || fail "land bad testedits: missing editor untouched: $out"
[ ! -e "$T/land-check-ran" ] || fail "land bad testedits: check ran"
[ "$(git -C "$M" rev-parse editor)" = "$before" ] || fail "land bad testedits: editor moved"

sed -i.bak 's|Tests edited: none\.|Tests edited: pkg/one_test.go (helper).|' notes/NEXT.md; rm -f notes/NEXT.md.bak
git commit -q -am "disclose edit"
rc=0; out=$(scripts/land 2>&1) || rc=$?
[ $rc -eq 0 ] || fail "land fixed testedits: exit $rc: $out"
[ "$(git -C "$M" rev-parse editor)" = "$(git rev-parse HEAD)" ] || fail "land fixed testedits: editor did not move"

echo "testedits_test: ok"
