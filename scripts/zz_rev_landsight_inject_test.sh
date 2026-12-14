#!/usr/bin/env bash
# Reviewer failing test for scripts/land sightings injection via test/package names (Question e):
# 1. Backslash escape injection into `awk -v` on lines 322 & 323: `Test\106oo` decodes `\106` to `F`
#    in BSD awk, falsely matching `TestFoo` in both `notes/FLAKES.md` (`FLAKES row: yes`) and
#    `git diff` (`the branch's own test`).
# 2. Git pathspec glob injection on line 322: `:(glob)${n%%:*}/*_test.go` expands `*` in package
#    names (`*:TestNew`, `p*:TestNew`), matching `p/new_test.go` and falsely flagging them as
#    `the branch's own test`.
set -eu
unset CHECK_LOCKED CHECK_NOLOCK CHECK_LOCK_BAIL LOCK KAAGAZ_CHECK_LOCK KAAGAZ_BTEST_LOCK KAAGAZ_LAND_LOG KAAGAZ_LAND_RUNS KAAGAZ_LAND_TREE LOCK_TICKET LOCK_ARRIVAL LAND_FOREGROUND LAND_DETACHED
ROOT=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
. "$ROOT/scripts/internal/gitenv.sh" || exit 2
T=$(mktemp -d)
trap 'chmod -R u+w "$T" 2>/dev/null; rm -rf "$T" 2>/dev/null || :' EXIT
export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_SYSTEM=/dev/null GIT_AUTHOR_NAME=t GIT_AUTHOR_EMAIL=t@x GIT_COMMITTER_NAME=t GIT_COMMITTER_EMAIL=t@x
export TMPDIR="$T/tmp"; mkdir -p "$TMPDIR"
export KAAGAZ_CHECK_LOCK="$T/check.lock" KAAGAZ_LAND_LOG="$T/fail.log" KAAGAZ_LAND_RUNS="$T/runs.log" KAAGAZ_LAND_TREE="$T/landtree"
export SIGHT_OUT="$T/out"

fails=0
bad() { echo "FAIL: $*"; fails=$((fails + 1)); }

M="$T/main" W="$T/wt"
git init -q -b editor "$M"
(
	cd "$M"
	mkdir -p scripts/internal notes p
	cp "$ROOT/scripts/land" scripts/
	cp "$ROOT/scripts/internal/lock.sh" "$ROOT/scripts/internal/gitenv.sh" scripts/internal/
	printf '#!/bin/sh\ncat "$SIGHT_OUT"\nexit 1\n' >scripts/check
	chmod +x scripts/check
	printf '# NEXT\n' >notes/NEXT.md
	printf '| test | owner |\n|---|---|\n| p TestFoo | Machinery |\n' >notes/FLAKES.md
	cat <<'EOF' >p/a_test.go
package p

import "testing"

func TestFoo(t *testing.T) {
	x := 1
	_ = x
}
EOF
	git add -A && git commit -qm base
)
git -C "$M" worktree add -q -b feat "$W" editor
(
	cd "$W"
	sed -i.bak 's/x := 1/x := 2/' p/a_test.go && rm p/a_test.go.bak
	cat <<'EOF' >p/new_test.go
package p

import "testing"

func TestNew(t *testing.T) {
	y := 1
	_ = y
}
EOF
	git add -A && git commit -qm feat
)

printf '%s\n' \
	'what failed (3):' \
	'  p: Test\106oo' \
	'  *: TestNew' \
	'  p*: TestNew' \
	'first failure:' \
	'  boom' >"$SIGHT_OUT"

rc=0
out=$(cd "$W" && scripts/land 2>&1 </dev/null) || rc=$?
[ "$rc" = 1 ] || bad "land exited $rc, want 1: $out"

sl() { grep -F "land: sightings $1: " <<<"$out" || true; }

l=$(sl 'p:Test\106oo')
[ -n "$l" ] || bad "missing sightings line for p:Test\\106oo: $out"
if ! grep -qF "FLAKES row: no" <<<"$l"; then
	bad "awk -v decoded \\106 in FLAKES lookup: $l"
fi
if grep -qF "the branch's own test" <<<"$l"; then
	bad "awk -v decoded \\106 in own-test lookup: $l"
fi

for wild in '*:TestNew' 'p*:TestNew'; do
	l=$(sl "$wild")
	[ -n "$l" ] || bad "missing sightings line for $wild: $out"
	if grep -qF "the branch's own test" <<<"$l"; then
		bad "git pathspec :(glob) expanded wildcard in $wild to match p/new_test.go: $l"
	fi
done

[ "$fails" = 0 ] || exit 1
echo "zz_rev_landsight_inject_test: ok"
