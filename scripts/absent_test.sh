#!/usr/bin/env bash
# Self-test of scripts/internal/absent.sh, the loud skip of what a public tree leaves out.
#   1 here      each private script is here (and not absent; absent_cp copies it), or absent (kept
#               out of this tree, and editor lacks it too: skipped, saying so); missing while editor
#               has it is a failure
#   2 gone      in a throwaway copy without scripts/nextrows: absent, said on stderr by name
#               (absent_skip, absent_self, absent_cp); absent_uses sees a test that names it (a
#               path, a quoted word, a loop or a brace) and not a comment or a longer name;
#               absent_for names it for a listed reviewer test that runs it, and for nothing else
#   3 notabsent a private script present but not executable, a dangling link in its place, one a
#               branch deleted while editor (local, or origin's) still has it, and a missing script
#               that is not private are all "not absent": their tests run and fail
#   4 commit    absent_commit: a commit here is not absent; a missing one is skipped, said by name,
#               with no editor or in a shallow clone, and runs (to fail) where editor is here
#   5 list      scripts/public-private-tests.txt, the one list: exact paths of reviewer tests, each
#               here unless kept out with it, and every reviewer test here that runs a private
#               script is on it; skipped, saying so, only where the list is kept out of the tree
set -u
ROOT=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
. "$ROOT/scripts/internal/gitenv.sh" || exit 2
T=$(mktemp -d)
trap 'rm -rf "$T" 2>/dev/null || :' EXIT
export TMPDIR="$T/tmp"; mkdir -p "$TMPDIR"
export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_SYSTEM=/dev/null GIT_AUTHOR_NAME=t GIT_AUTHOR_EMAIL=t@x GIT_COMMITTER_NAME=t GIT_COMMITTER_EMAIL=t@x
fails=0
bad() { echo "FAIL [$CASE]: $*"; fails=$((fails + 1)); }
# inside DIR CMD: run CMD (bash) with DIR's absent.sh sourced, stdout and stderr apart
inside() { (cd "$1" && bash -c ". scripts/internal/absent.sh; $2") >"$T/out" 2>"$T/err"; }

CASE=1-here
. "$ROOT/scripts/internal/absent.sh"
for n in $ABSENT_PRIVATE; do
	if [ -e "$ROOT/scripts/$n" ] || [ -L "$ROOT/scripts/$n" ]; then
		absent "$n" && bad "scripts/$n is here but absent"
	elif absent "$n"; then
		absent_say absent_test "$n" "case 1's checks of it"
	else
		bad "scripts/$n is not here, though editor ($(absent_editor)) has it"
	fi
done
if [ -e "$ROOT/scripts/nextrows" ]; then
	mkdir -p "$T/cp1"
	absent_cp t "$T/cp1" nextrows 2>"$T/err" || bad "absent_cp failed: $(cat "$T/err")"
	cmp -s "$ROOT/scripts/nextrows" "$T/cp1/nextrows" || bad "absent_cp did not copy nextrows"
	[ ! -s "$T/err" ] || bad "absent_cp said something for a script that is here: $(cat "$T/err")"
fi

# A throwaway tree (not a repository: no editor): scripts/internal/absent.sh and a stand-in for each
# private script but nextrows.
mk() {
	rm -rf "$T/tree"
	mkdir -p "$T/tree/scripts/internal"
	cp "$ROOT/scripts/internal/absent.sh" "$T/tree/scripts/internal/"
	for n in $ABSENT_PRIVATE; do printf '#!/bin/sh\n' >"$T/tree/scripts/$n"; chmod +x "$T/tree/scripts/$n"; done
	rm "$T/tree/scripts/nextrows"
}

CASE=2-gone
mk
inside "$T/tree" 'absent nextrows' || bad "nextrows not absent where it is not"
inside "$T/tree" 'absent tidy' && bad "tidy absent where it is"
inside "$T/tree" 'absent_skip mytest "case 9" tidy nextrows' || bad "absent_skip did not skip"
grep -qx 'absent: mytest: scripts/nextrows is kept out of this tree: skipping case 9' "$T/err" || bad "absent_skip said: $(cat "$T/err")"
[ ! -s "$T/out" ] || bad "absent_skip wrote to stdout: $(cat "$T/out")"
inside "$T/tree" 'absent_skip mytest "case 9" tidy' && bad "absent_skip skipped for a script that is here"
[ ! -s "$T/err" ] || bad "absent_skip said something for a script that is here: $(cat "$T/err")"
# absent_for reads the list: a listed test that names nextrows (runs it, or writes its own stand-in:
# conservative); not one whose only mention is a comment, one not listed, or one listed and not here
S="$T/tree/scripts"
printf '#!/usr/bin/env bash\n"$ROOT/scripts/nextrows" check\n' >"$S/zz_rev_runs_test.sh"
printf '#!/usr/bin/env bash\ncat >"$R/scripts/nextrows" <<EOF\nEOF\n' >"$S/zz_rev_stub_test.sh"
printf '#!/usr/bin/env bash\n# runs "$ROOT/scripts/nextrows"\n' >"$S/zz_rev_comment_test.sh"
cp "$S/zz_rev_runs_test.sh" "$S/zz_rev_unlisted_test.sh"
printf '# a reason\nscripts/zz_rev_runs_test.sh\nscripts/zz_rev_stub_test.sh\nscripts/zz_rev_comment_test.sh\nscripts/zz_rev_gone_test.sh\n' >"$S/public-private-tests.txt"
for t in runs stub; do
	inside "$T/tree" "absent_for scripts/zz_rev_${t}_test.sh" && [ "$(cat "$T/out")" = nextrows ] || bad "absent_for zz_rev_${t}_test.sh: $(cat "$T/out")"
done
for t in comment unlisted gone; do
	inside "$T/tree" "absent_for scripts/zz_rev_${t}_test.sh" && bad "absent_for zz_rev_${t}_test.sh: $(cat "$T/out")"
done
inside "$T/tree" 'absent_listed' && [ "$(grep -c . "$T/out")" = 4 ] && ! grep -q '#' "$T/out" || bad "absent_listed: $(cat "$T/out")"
rm "$S/public-private-tests.txt"
inside "$T/tree" 'absent_for scripts/zz_rev_runs_test.sh' && bad "absent_for with no list"
# absent_uses: each way of naming a private script counts; a comment or a longer name does not;
# tidy only as a path
uses() { printf '%s\n' "$1" >"$T/u.sh"; inside "$T/tree" "absent_uses '$T/u.sh'"; tr '\n' ' ' <"$T/out"; }
for l in '"$ROOT/scripts/nextrows" check' 'S=$ROOT/scripts; "$S/nextrows"' 'for s in land nextrows; do :; done' 'cp "$ROOT"/scripts/{land,nextrows} x' "x 'nextrows'" 'scripts/nextrows'; do
	[ "$(uses "$l")" = "nextrows " ] || bad "absent_uses missed: $l ($(cat "$T/out"))"
done
for l in '# runs scripts/nextrows' '  # "$ROOT/scripts/landrate"' 'scripts/nextrows_test.sh' 'NEXTROWS_LANDING=x' 'tidy up' 'x-landrate'; do
	[ -z "$(uses "$l")" ] || bad "absent_uses counted: $l ($(cat "$T/out"))"
done
[ "$(uses '"$ROOT/scripts/tidy" --trim-cache')" = "tidy " ] || bad "absent_uses missed scripts/tidy"
[ "$(uses 'for n in nextrows landrate fulltier linux-sweep scorecard; do')" = "nextrows scorecard landrate fulltier linux-sweep " ] || bad "absent_uses on all five: $(cat "$T/out")"
# absent_self: exit 0 before the test body, saying so; a test whose subject is here goes on
printf '#!/usr/bin/env bash\n. "$(dirname "$0")/internal/absent.sh"\nabsent_self "$0" nextrows\necho BODY\nexit 3\n' >"$S/nextrows_test.sh"
sed 's/ nextrows$/ tidy/' "$S/nextrows_test.sh" >"$S/tidy_test.sh"
chmod +x "$S/"*_test.sh
rc=0; "$S/nextrows_test.sh" >"$T/out" 2>"$T/err" || rc=$?
[ $rc = 0 ] && ! grep -q BODY "$T/out" || bad "absent_self ran the body or failed: exit $rc: $(cat "$T/out")"
grep -qx 'absent: nextrows_test.sh: scripts/nextrows is kept out of this tree: skipping all its cases' "$T/err" || bad "absent_self said: $(cat "$T/err")"
rc=0; "$S/tidy_test.sh" >"$T/out" 2>&1 || rc=$?
[ $rc = 3 ] && grep -q BODY "$T/out" || bad "absent_self stopped a test whose subject is here: exit $rc"
# absent_cp: an absent script left out, said each time (scans shows a step's lines once each)
mkdir -p "$T/cp2"
inside "$T/tree" "absent_cp mytest '$T/cp2' nextrows tidy" || bad "absent_cp failed on an absent script"
[ ! -e "$T/cp2/nextrows" ] && [ -e "$T/cp2/tidy" ] || bad "absent_cp copied the wrong things: $(ls "$T/cp2")"
[ "$(grep -c . "$T/err")" = 1 ] && grep -qx 'absent: mytest: scripts/nextrows is kept out of this tree: its throwaway repos run without it' "$T/err" || bad "absent_cp said: $(cat "$T/err")"
inside "$T/tree" "absent_cp mytest '$T/cp2' nosuchscript" && bad "absent_cp passed a missing script that is not private"

CASE=3-notabsent
mk
printf '#!/bin/sh\n' >"$T/tree/scripts/nextrows" # here, not executable
inside "$T/tree" 'absent nextrows' && bad "a non-executable nextrows counted as absent"
rm "$T/tree/scripts/nextrows"; ln -s nowhere "$T/tree/scripts/nextrows"
inside "$T/tree" 'absent nextrows' && bad "a dangling link counted as absent"
rm "$T/tree/scripts/nextrows"
inside "$T/tree" 'absent check' && bad "a script that is not private counted as absent"
# a repository whose editor has scripts/nextrows, on a branch that deleted it: not absent, whether
# editor is a local branch or only origin's
mk
printf '#!/bin/sh\n' >"$T/tree/scripts/nextrows"
(
	cd "$T/tree" && export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_SYSTEM=/dev/null GIT_AUTHOR_NAME=t GIT_AUTHOR_EMAIL=t@x GIT_COMMITTER_NAME=t GIT_COMMITTER_EMAIL=t@x
	git init -q -b editor . && git add -A && git commit -qm base && git checkout -qb gone && git rm -q scripts/nextrows && git commit -qm gone
) || bad "setup of the repository failed"
inside "$T/tree" 'absent nextrows' && bad "nextrows counted as absent on a branch while editor has it"
git -C "$T/tree" update-ref refs/remotes/origin/editor refs/heads/editor && git -C "$T/tree" branch -q -D editor
inside "$T/tree" 'absent_editor' && [ "$(cat "$T/out")" = refs/remotes/origin/editor ] || bad "absent_editor with only origin's: $(cat "$T/out")"
inside "$T/tree" 'absent nextrows' && bad "nextrows counted as absent on a branch while origin/editor has it"
git -C "$T/tree" update-ref -d refs/remotes/origin/editor
inside "$T/tree" 'absent_editor' && bad "absent_editor with no editor: $(cat "$T/out")"
inside "$T/tree" 'absent nextrows' || bad "nextrows not absent where there is no editor branch"
inside "$T/tree" 'absent next' && bad "part of a name counted"
rm "$T/tree/scripts/scorecard"
inside "$T/tree" 'absent "scorecard tidy"' && bad "two names at once counted"
inside "$T/tree" 'absent ""' && bad "an empty name counted"

CASE=4-commit
here=$(git -C "$ROOT" rev-parse HEAD)
absent_commit t "$here" x 2>"$T/err" && bad "HEAD counted as absent"
[ ! -s "$T/err" ] || bad "said something for HEAD: $(cat "$T/err")"
Z=0000000000000000000000000000000000000001
# a whole repository with editor (local or origin's): a missing commit runs its case (to fail)
mk
(cd "$T/tree" && git init -q -b editor . && git add -A && git commit -qm one && echo 2 >two && git add two && git commit -qm two) || bad "setup failed"
inside "$T/tree" "absent_commit t $Z 'case 7'" && bad "a missing commit skipped where editor is here"
grep -qx "t: commit $Z is not in this repository, though editor is here and the clone is whole: running case 7" "$T/err" || bad "absent_commit said: $(cat "$T/err")"
# a shallow clone of it: skipped, saying why
git clone -q --depth 1 "file://$T/tree" "$T/shallow" && git -C "$T/shallow" fetch -q --depth 1 origin editor:refs/remotes/origin/editor || bad "shallow clone failed"
inside "$T/shallow" "absent_commit t $Z 'case 7'" || bad "a missing commit not skipped in a shallow clone"
grep -qx "absent: t: commit $Z is not in this repository (a shallow clone): skipping case 7" "$T/err" || bad "absent_commit said: $(cat "$T/err")"
# no editor (the public tree): skipped, saying why
git -C "$T/tree" branch -q -m editor main
inside "$T/tree" "absent_commit t $Z 'case 7'" || bad "a missing commit not skipped with no editor"
grep -qx "absent: t: commit $Z is not in this repository (no editor here, no history): skipping case 7" "$T/err" || bad "absent_commit said: $(cat "$T/err")"

CASE=5-list
if [ ! -e "$ROOT/$ABSENT_LIST" ]; then
	if absent_kept "$ABSENT_LIST"; then
		echo "absent: absent_test: $ABSENT_LIST is kept out of this tree: skipping case 5-list" >&2
	else
		bad "$ABSENT_LIST is not here, though editor ($(absent_editor)) has it"
	fi
else
	listed=$(absent_listed)
	# exact paths of reviewer tests, each once, each here unless kept out of the tree with its script
	while IFS= read -r f; do
		[ -n "$f" ] || continue
		case $f in *[][*?[:space:]]*) bad "listed with a pattern or a space, not an exact path: '$f'"; continue ;; esac
		case $f in scripts/zz*_test.sh) ;; *) bad "$f is not a reviewer test (scripts/zz*_test.sh)" ;; esac
		[ "$(grep -cxF "$f" <<<"$listed")" = 1 ] || bad "$f is listed more than once"
		[ -e "$ROOT/$f" ] || ! absent_editor >/dev/null || bad "$f is listed and not here, though editor ($(absent_editor)) is"
	done <<<"$listed"
	# every reviewer test here that runs a private script is on the list
	for f in "$ROOT"/scripts/zz*_test.sh; do
		[ -f "$f" ] || continue
		u=$(absent_uses "$f")
		[ -n "$u" ] || continue
		grep -qxF "scripts/${f##*/}" <<<"$listed" || bad "scripts/${f##*/} runs scripts/$(echo $u) but is not on $ABSENT_LIST"
	done
fi

[ $fails = 0 ] || exit 1
echo "absent_test: ok"
