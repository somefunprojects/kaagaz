#!/usr/bin/env bash
# Self-contained test that scripts/land puts a new wall-clock test's line into
# scripts/check.serial before the check (clockscan -add), commits it to the branch and lands on
# the first try; and that check.serial lines added on editor and on the branch at once rebase
# without a conflict (merge=union in .gitattributes). A throwaway repository, a stub
# clockscan (adds `w TestWall` when w/w_test.go says WALLCLOCK) and a stub check that fails,
# as the real scan would, when that line is missing. Its own TMPDIR and lock.
set -eu
unset CHECK_LOCKED CHECK_NOLOCK LOCK KAAGAZ_CHECK_LOCK # hermetic, as in land_nextrows_test.sh
ROOT=$(cd "$(dirname "$0")/.." && pwd)
. "$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)/internal/gitenv.sh" || exit 2
. "$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)/internal/absent.sh" || exit 2 # what the public tree leaves out
T=$(mktemp -d)
trap 'rm -rf "$T" 2>/dev/null || :' EXIT # cleanup never decides the verdict
fail() { echo "FAIL: $*"; exit 1; }
export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_SYSTEM=/dev/null GIT_AUTHOR_NAME=t GIT_AUTHOR_EMAIL=t@x GIT_COMMITTER_NAME=t GIT_COMMITTER_EMAIL=t@x
export TMPDIR="$T/tmp"; mkdir -p "$TMPDIR"
export KAAGAZ_CHECK_LOCK="$TMPDIR/kaagaz-check.lock" GOFLAGS=-mod=mod
M="$T/main"; W="$T/wt"
git init -q -b editor "$M"
cd "$M"
mkdir -p scripts/internal scripts/clockscan notes w
cp "$ROOT/scripts/land" scripts/; absent_cp land_clockscan_test scripts nextrows; cp "$ROOT/scripts/internal/lock.sh" "$ROOT/scripts/internal/gitenv.sh" scripts/internal/
grep 'check.serial' "$ROOT/.gitattributes" >.gitattributes || fail "no check.serial line in .gitattributes"
printf 'module example.com/x\n\ngo 1.21\n' >go.mod
cat >scripts/clockscan/main.go <<'EOF'
package main

import (
	"fmt"
	"os"
	"strings"
)

func main() {
	src, _ := os.ReadFile("w/w_test.go")
	ser, _ := os.ReadFile("scripts/check.serial")
	if !strings.Contains(string(src), "WALLCLOCK") || strings.Contains(string(ser), "w TestWall\n") {
		return
	}
	if len(os.Args) < 2 || os.Args[1] != "-add" {
		os.Exit(1)
	}
	f, _ := os.OpenFile("scripts/check.serial", os.O_APPEND|os.O_WRONLY, 0)
	f.WriteString("w TestWall\n")
	f.Close()
	fmt.Println("w/w_test.go:3: TestWall in w asserts on wall-clock time: added `w TestWall` to scripts/check.serial")
}
EOF
cat >scripts/check <<'EOF'
#!/bin/sh
# stub: the scan fails when w/w_test.go asserts on time and check.serial lacks its line
if grep -q WALLCLOCK w/w_test.go && ! grep -qx 'w TestWall' scripts/check.serial; then echo "scans: clockscan FAIL"; exit 1; fi
exit 0
EOF
chmod +x scripts/check
printf '# serial\nw TestOld\n' >scripts/check.serial
printf 'package w\n' >w/w_test.go
printf '# NEXT\n' >notes/NEXT.md
git add . && git commit -q -m base
git worktree add -q -b feat "$W" editor

# editor gains a serial line of its own while the branch is out
printf 'w TestOnEditor\n' >>scripts/check.serial
git commit -q -am "editor: another serial line"

cd "$W"
printf 'package w\n// WALLCLOCK\n' >w/w_test.go
git commit -q -am "a new wall-clock test, no serial line"
rc=0; out=$(scripts/land 2>&1) || rc=$?
[ $rc -eq 0 ] || fail "land exit $rc, want 0 on the first try: $out"
[ "$(git -C "$M" rev-parse editor)" = "$(git rev-parse HEAD)" ] || fail "editor did not move to the branch"
echo "$out" | grep -q 'added `w TestWall`' || fail "land did not say which line it added: $out"
git -C "$M" show editor:scripts/check.serial | grep -qx 'w TestWall' || fail "editor's check.serial lacks the added line"
git -C "$M" show editor:scripts/check.serial | grep -qx 'w TestOnEditor' || fail "editor's own serial line was lost"
git log -2 --format=%s HEAD | grep -q 'added by scripts/land' || fail "no land commit for the serial line: $(git log -2 --format=%s HEAD)" # under land's CHECK commit
[ -z "$(git status --porcelain --untracked-files=no)" ] || fail "land left the tree dirty: $(git status --short)"

# two branches each append a serial line: the second rebases over the first without a conflict
git -C "$M" worktree add -q -b feat2 "$T/wt2" editor
printf 'w TestA\n' >>scripts/check.serial; git commit -q -am "serial A"
(cd "$T/wt2" && printf 'w TestB\n' >>scripts/check.serial && git commit -q -am "serial B")
scripts/land >/dev/null 2>&1 || fail "landing serial A failed"
rc=0; out=$(cd "$T/wt2" && scripts/land 2>&1) || rc=$?
[ $rc -eq 0 ] || fail "two appends to check.serial: second land exit $rc: $out"
for l in TestA TestB TestWall; do git -C "$M" show editor:scripts/check.serial | grep -qx "w $l" || fail "after both lands, w $l is missing"; done
echo "land_clockscan_test: ok"
