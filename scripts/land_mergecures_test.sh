#!/usr/bin/env bash
# Self-test of the merge rules for lists two branches edit at once (.gitattributes):
#   union     scripts/public-private-tests.txt: two branches each append a test: both kept, any rebase
#   add       notes/LAND-FIRST with land's driver (scripts/internal/lfmerge): both sides add a name:
#             both kept, editor's order then the branch's; a name both add is there once
#   landed    one side removes a name (it landed), the other adds one: removed stays out, added kept;
#             either way round
#   both      both sides remove (different names): both gone
#   readd     editor removes x (landed); a branch commit that removes and re-adds x in one go changes
#             nothing, so x stays out; a later commit of the branch that adds x again (against a base
#             without it) is an add, so x is kept. Removal beats "unchanged"; a deliberate re-add wins.
#   comments  a header the branch edited replaces editor's (at the top); a comment the branch added
#             follows the line it followed there; CRLF and blanks around a name match the bare name
#   plain     the same edits as add, rebased by hand (no driver defined): git's text merge conflicts
#   land      the real scripts/land: editor moved (x landed, w marked) while the front's branch added
#             z: lands, LAND-FIRST is y, w, z
# Throwaway repositories; every case runs; every failure is named.
set -u
unset CHECK_LOCKED CHECK_NOLOCK CHECK_LOCK_BAIL LOCK KAAGAZ_CHECK_LOCK KAAGAZ_LAND_LOG KAAGAZ_LAND_RUNS KAAGAZ_LAND_TREE LOCK_TICKET LOCK_ARRIVAL LAND_DETACHED LAND_FOREGROUND LAND_LOCK_POLL LAND_OUT LAND_WITHDRAW_WAIT KAAGAZ_LF_DRIVER
ROOT=$(cd "$(dirname "$0")/.." && pwd)
. "$ROOT/scripts/internal/gitenv.sh" || exit 2
T=$(mktemp -d)
trap 'chmod -R u+w "$T" 2>/dev/null; rm -rf "$T" 2>/dev/null || :' EXIT
export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_SYSTEM=/dev/null GIT_AUTHOR_NAME=t GIT_AUTHOR_EMAIL=t@x GIT_COMMITTER_NAME=t GIT_COMMITTER_EMAIL=t@x
export TMPDIR="$T/tmp"; mkdir -p "$TMPDIR"
fails=0
bad() { echo "FAIL [$CASE]: $*"; fails=$((fails + 1)); }
DRV="'$ROOT/scripts/internal/lfmerge' %A %O %B" # as land passes it

# mk CASE FILE BASE EDITOR BRANCH: a repository $R (the real .gitattributes) whose editor and branch f
# each change FILE (printf escapes) from BASE in one commit
mk() {
	CASE=$1 F=$2 R="$T/$1"
	git init -q -b editor "$R" && cd "$R" || exit 2
	mkdir -p notes scripts && cp "$ROOT/.gitattributes" . && printf "$3" >"$F" && git add -A && git commit -qm base
	git checkout -qb f && printf "$5" >"$F" && git commit -qam f
	git checkout -q editor && printf "$4" >"$F" && git commit -qam editor && git checkout -q f
}
# rb [DRIVER]: rebase f onto editor, with land's driver when given; false on a conflict (aborted)
rb() {
	if git ${1:+-c merge.kaagaz-landfirst.driver="$1"} rebase -q editor >/dev/null 2>&1; then return 0; fi
	git rebase --abort >/dev/null 2>&1; return 1
}
want() { # want TEXT: FILE on f is TEXT (printf escapes)
	local w; w=$(printf "$1"; echo .)
	[ "$(cat "$F"; echo .)" = "$w" ] || bad "$F is [$(cat "$F")], want [${w%.}]"
}

mk union scripts/public-private-tests.txt '# c\nscripts/zz_a_test.sh\n' '# c\nscripts/zz_a_test.sh\n# r1\nscripts/zz_b_test.sh\n' '# c\nscripts/zz_a_test.sh\n# r2\nscripts/zz_c_test.sh\n'
rb || bad "rebase by hand conflicted"
grep -qx scripts/zz_b_test.sh "$F" && grep -qx scripts/zz_c_test.sh "$F" && grep -qx scripts/zz_a_test.sh "$F" || bad "lost a line: $(cat "$F")"

mk add notes/LAND-FIRST '# h\nx\n' '# h\nx\na\nd\n' '# h\nx\nb\nd\n'
rb "$DRV" || bad "conflicted"
want '# h\nx\na\nd\nb\n'

mk landed notes/LAND-FIRST '# h\nx\ny\n' '# h\ny\n' '# h\nx\ny\nz\n'
rb "$DRV" || bad "conflicted (editor removed)"
want '# h\ny\nz\n'
mk landed2 notes/LAND-FIRST '# h\nx\ny\n' '# h\nx\ny\na\n' '# h\ny\n'
rb "$DRV" || bad "conflicted (branch removed)"
want '# h\ny\na\n'

mk both notes/LAND-FIRST 'x\ny\nz\n' 'y\nz\n' 'x\ny\n'
rb "$DRV" || bad "conflicted"
want 'y\n'

mk readd notes/LAND-FIRST 'x\ny\n' 'y\n' 'x\ny\nq\n'
git reset -q --hard HEAD~ && printf 'y\n' >"$F" && git commit -qam "x off" && printf 'y\nx\n' >"$F" && git commit -qam "x again"
git checkout -qb g HEAD~2 && printf 'y\nx\n' >"$F" && git commit -qam "x off and on" # one commit, x moved
rb "$DRV" || bad "conflicted (one commit)"
want 'y\n'
git checkout -q f && rb "$DRV" || bad "conflicted (two commits)"
want 'y\nx\n'

mk comments notes/LAND-FIRST '# h1\nx\n' '# h1\nx\na\n' '# h2\n  x \r\n# about b\nb\n'
rb "$DRV" || bad "conflicted"
want '# h2\nx\n# about b\na\nb\n'

mk plain notes/LAND-FIRST '# h\nx\n' '# h\nx\na\n' '# h\nx\nb\n'
rb && bad "a rebase by hand used a driver: $(cat "$F")"

# The real land: stub check that passes; editor moves while the front's branch waits
CASE=land M="$T/land/main" W="$T/land/wt"
export KAAGAZ_CHECK_LOCK="$T/land/check.lock" KAAGAZ_LAND_RUNS="$T/land/runs.log" KAAGAZ_LAND_LOG="$T/land/fail.log"
git init -q -b editor "$M" && cd "$M" || exit 2
mkdir -p scripts/internal notes && cp "$ROOT/.gitattributes" . && cp "$ROOT/scripts/land" scripts/
cp "$ROOT/scripts/internal/lock.sh" "$ROOT/scripts/internal/gitenv.sh" "$ROOT/scripts/internal/lfmerge" scripts/internal/
printf '#!/bin/sh\nexit 0\n' >scripts/check && chmod +x scripts/check
printf '# NEXT\n' >notes/NEXT.md; printf '# CHECK\n' >notes/CHECK.md; printf '# h\nx\ny\n' >notes/LAND-FIRST
git add -A && git commit -qm base
git worktree add -q -b front "$W" editor && (cd "$W" && printf '# h\nx\ny\nz\n' >notes/LAND-FIRST && git commit -qam "mark z")
printf '# h\ny\nw\n' >notes/LAND-FIRST && git commit -qam "x landed; w marked"
out=$(cd "$W" && LAND_FOREGROUND=1 scripts/land 2>&1) || bad "land failed: $out"
[ "$(git show editor:notes/LAND-FIRST)" = "$(printf '# h\ny\nw\nz')" ] || bad "editor's LAND-FIRST: $(git show editor:notes/LAND-FIRST)"

[ $fails = 0 ] || exit 1
echo "land_mergecures_test: ok"
