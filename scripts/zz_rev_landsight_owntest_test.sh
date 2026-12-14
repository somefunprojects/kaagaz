#!/usr/bin/env bash
# Reviewer failing test for scripts/land sightings "the branch's own test" detection (Question b):
# On valid, gofmt-clean Go test files, git diff -W -U0 + the column-0 `}` awk scanner gets own-test wrong:
# 1. False positive on an unchanged one-line test (`func TestOneLine(t *testing.T) { t.Log("ok") }`)
#    when a comment right below it changes (`s == "}"` never fires, so c stays 1).
# 2. False positive on an unchanged test closed by `} // end` when a comment right below it changes
#    (`s == "}"` never fires, so c stays 1).
# 3. False negative on a changed test containing a multi-line raw string with `}` at column 0 before
#    the edited line (`s == "}"` resets c to 0 before the edit).
# 4. False negative on a changed test containing a Go label (`outer:`) at column 0 before the edited
#    line (with no `*.go diff=golang`, git diff -W -U0 puts `func TestWithLabel` in `@@` only).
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
	printf '| test | owner |\n|---|---|\n' >notes/FLAKES.md
	cat <<'EOF' >p/a_test.go
package p

import "testing"

func TestOneLine(t *testing.T) { t.Log("ok") }

// doc for TestNext
func TestNext(t *testing.T) {
	x := 1
	_ = x
}

func TestTrailing(t *testing.T) {
	a := 1
	_ = a
} // end TestTrailing

// doc for TestAfterTrailing
func TestAfterTrailing(t *testing.T) {
	b := 1
	_ = b
}

func TestRawBrace(t *testing.T) {
	src := `
}
`
	_ = src
	z := 1
	_ = z
}

func TestWithLabel(t *testing.T) {
	for i := 0; i < 3; i++ {
		if i == 1 {
			break outer
		}
	}
outer:
	w := 1
	_ = w
}
EOF
	git add -A && git commit -qm base
)
git -C "$M" worktree add -q -b feat "$W" editor
(
	cd "$W"
	# Leave TestOneLine and TestTrailing untouched; edit only the doc comments below them.
	# Edit the bodies of TestRawBrace and TestWithLabel after their raw-string `}` / `outer:` label.
	sed -i.bak \
		-e 's|// doc for TestNext|// doc 2 for TestNext|' \
		-e 's|// doc for TestAfterTrailing|// doc 2 for TestAfterTrailing|' \
		-e 's/z := 1/z := 2/' \
		-e 's/w := 1/w := 2/' \
		p/a_test.go && rm p/a_test.go.bak
	git add -A && git commit -qm feat
)

printf '%s\n' \
	'what failed (4):' \
	'  p: TestOneLine, TestTrailing, TestRawBrace, TestWithLabel' \
	'first failure:' \
	'  boom' >"$SIGHT_OUT"

rc=0
out=$(cd "$W" && scripts/land 2>&1 </dev/null) || rc=$?
[ "$rc" = 1 ] || bad "land exited $rc, want 1: $out"

sl() { grep -F "land: sightings $1: " <<<"$out" || true; }

l=$(sl p:TestOneLine)
[ -n "$l" ] || bad "missing sightings line for p:TestOneLine"
if grep -qF "the branch's own test" <<<"$l"; then
	bad "unchanged one-line TestOneLine falsely flagged as own test: $l"
fi

l=$(sl p:TestTrailing)
[ -n "$l" ] || bad "missing sightings line for p:TestTrailing"
if grep -qF "the branch's own test" <<<"$l"; then
	bad "unchanged TestTrailing (closed by '} // ...') falsely flagged as own test: $l"
fi

l=$(sl p:TestRawBrace)
[ -n "$l" ] || bad "missing sightings line for p:TestRawBrace"
if ! grep -qF "the branch's own test" <<<"$l"; then
	bad "changed TestRawBrace (raw string with col-0 '}') missed as own test: $l"
fi

l=$(sl p:TestWithLabel)
[ -n "$l" ] || bad "missing sightings line for p:TestWithLabel"
if ! grep -qF "the branch's own test" <<<"$l"; then
	bad "changed TestWithLabel (col-0 Go label) missed as own test: $l"
fi

[ "$fails" = 0 ] || exit 1
echo "zz_rev_landsight_owntest_test: ok"
