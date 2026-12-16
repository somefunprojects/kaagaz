#!/usr/bin/env bash
# Self-test of scripts/land's promise: editor only ever moves to a commit whose exact tree the
# check passed on, plus land's own CHECK.md row commit on it. Each case runs in its own throwaway
# repository with a stub scripts/check that runs in the land tree, records what it ran on, fails
# on any file that is not committed on the branch, and does what $STUB says (a commit, an edit, a
# move of editor or of the main checkout, a signal) while it runs. Hooks stand in for whatever
# happens right after the branch moves or editor moves. Every case runs; every failure is named.
#   1 commit   a commit on the branch during the check, at its end, and after the branch moved
#   2 untracked  untracked and ignored files in the lander's worktree: not seen, not landed
#   3 edit     an edit, reverted or not, in the worktree during the check; a file in the way
#   4 notes    editor moves by notes only during the check: checked again; a branch notes commit
#   5 main     the main checkout off editor before the branch moves, and after it
#   6 conflict branch, worktree and editor as they were
#   7 signal   TERM during the check, after the branch moved, after editor moved; a land tree
#              left mid-rebase, with junk in it, or not a worktree at all
#   8 row      the row's parent is the checked sha, even with a commit made in the land tree
#              after the check; branch == editor == the landed record
set -eu
unset CHECK_LOCKED CHECK_NOLOCK LOCK KAAGAZ_CHECK_LOCK KAAGAZ_LAND_LOG KAAGAZ_LAND_RUNS KAAGAZ_LAND_TREE
ROOT=$(cd "$(dirname "$0")/.." && pwd)
. "$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)/internal/gitenv.sh" || exit 2
T=$(mktemp -d)
trap 'chmod -R u+w "$T" 2>/dev/null; rm -rf "$T" 2>/dev/null || :' EXIT
export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_SYSTEM=/dev/null GIT_AUTHOR_NAME=t GIT_AUTHOR_EMAIL=t@x GIT_COMMITTER_NAME=t GIT_COMMITTER_EMAIL=t@x
export TMPDIR="$T/tmp"; mkdir -p "$TMPDIR"
export KAAGAZ_CHECK_LOCK="$TMPDIR/kaagaz-check.lock"
bad() { echo "FAIL [$CASE]: $*"; echo "$CASE" >>"$T/failed"; } # cases run in subshells

# setup NAME: $M (main checkout on editor, branch `other` at editor too) and $W (worktree on feat,
# one commit ahead). The stub check's log is $CHECKLOG; the hook does $HOOKDO once when $HOOKREF
# moves (reference-transaction, committed).
setup() {
	CASE=$1; M="$T/$1/main"; W="$T/$1/wt"; LT="$M-land-tree"
	export CHECKLOG="$T/$1/check.log" WT="$W" MAINWT="$M" HOOKDONE="$T/$1/hook.done" STUB="" HOOKDO="" HOOKREF=""
	git init -q -b editor "$M"
	(
		cd "$M"
		mkdir -p scripts/internal notes w
		cp "$ROOT/scripts/land" scripts/; cp "$ROOT/scripts/internal/lock.sh" "$ROOT/scripts/internal/gitenv.sh" scripts/internal/
		cat >scripts/check <<'STUB'
#!/bin/sh
{ echo "pwd=$(pwd -P)"; echo "head=$(git rev-parse HEAD)"; echo "status=$(git status --porcelain --ignored --untracked-files=all | tr '\n' ' ')"; } >>"$CHECKLOG"
for f in x.go w/testdata/extra.txt scripts/check.quarantine sub/go.mod go.work junk.txt; do
	[ -e "$f" ] && { echo "poison=$f" >>"$CHECKLOG"; echo "what failed (1):"; echo "  p: TestPoison"; exit 1; }
done
grep -q BROKEN a.txt && { echo "poison=a.txt" >>"$CHECKLOG"; exit 1; }
for s in ${STUB:-}; do
	case $s in
	commit) (cd "$WT" && echo s >sneaky.txt && git add sneaky.txt && git commit -qm sneaky) ;;
	notescommit) (cd "$WT" && echo s >>notes/late.md && git add notes/late.md && git commit -qm "sneaky notes") ;;
	editrevert) cp "$WT/a.txt" "$CHECKLOG.a" && echo BROKEN >>"$WT/a.txt"; grep -q BROKEN a.txt && exit 1; cp "$CHECKLOG.a" "$WT/a.txt" ;;
	edit) echo edited >>"$WT/a.txt" ;;
	inway) echo mine >"$WT/e.txt" ;;
	editornotes) [ -e "$CHECKLOG.moved" ] || { : >"$CHECKLOG.moved"; (cd "$MAINWT" && echo n >>notes/NOW.md && git add notes/NOW.md && git commit -qm "front: notes"); } ;;
	editorcode) [ -e "$CHECKLOG.moved" ] || { : >"$CHECKLOG.moved"; (cd "$MAINWT" && echo e >e.txt && git add e.txt && git commit -qm "editor: e"); } ;;
	switch) git -C "$MAINWT" checkout -q other ;;
	detach) git -C "$MAINWT" checkout -q --detach ;;
	row) echo "| row $$ |" >>notes/CHECK.md ;;
	selfcommit) echo s >self.txt && git add self.txt && git commit -qm "made in the land tree after the check" ;;
	kill) kill -TERM "$(cat "$KAAGAZ_CHECK_LOCK/pid")" ;;
	esac
done
exit 0
STUB
		cat >.git/hooks/reference-transaction <<'HOOK'
#!/bin/sh
lines=$(cat)
[ "$1" = committed ] && [ -n "$HOOKDO" ] && [ ! -e "$HOOKDONE" ] || exit 0
printf '%s\n' "$lines" | grep -q " refs/heads/$HOOKREF\$" || exit 0
: >"$HOOKDONE"
unset $(git rev-parse --local-env-vars) # git exports the land tree's GIT_DIR to its hooks
case $HOOKDO in
commit) (cd "$WT" && echo s >sneaky.txt && git add sneaky.txt && git commit -qm sneaky) ;;
switch) git -C "$MAINWT" checkout -q other ;;
kill) kill -TERM "$(cat "$KAAGAZ_CHECK_LOCK/pid")" ;;
esac
exit 0
HOOK
		chmod +x scripts/check .git/hooks/reference-transaction
		printf 'go.work\n' >.gitignore
		printf '# NEXT\n' >notes/NEXT.md; printf '# CHECK\n' >notes/CHECK.md; printf '# NOW\n' >notes/NOW.md
		echo a >a.txt; echo c >c.txt
		git add . && git commit -q -m base && git branch other
		git worktree add -q -b feat "$W" editor
		cd "$W" && echo b >b.txt && git add b.txt && git commit -q -m "feat: b"
	)
}
land() { rc=0; out=$(cd "$W" && scripts/land 2>&1) || rc=$?; }
outcome() { tail -n 1 "$M/.git/kaagaz-land-runs.log" | cut -f4; }
checks() { tail -n 1 "$M/.git/kaagaz-land-runs.log" | cut -f7; }
ed() { git -C "$M" rev-parse editor; }
feat() { git -C "$M" rev-parse refs/heads/feat; }
lastchecked() { sed -n 's/^head=//p' "$CHECKLOG" | tail -n 1; }
# landed: editor is the last checked commit plus land's own commit, which changes only its files
landed() { [ "$(git -C "$M" rev-parse editor~1)" = "$(lastchecked)" ] && [ -z "$(git -C "$M" diff --name-only editor~1 editor -- . ':!notes/CHECK.md' ':!notes/land-runs.log')" ]; }
on_editor_has() { git -C "$M" cat-file -e "editor:$1" 2>/dev/null; }

# 1. A commit on the branch while the check runs (commit), at its end after its row (row commit),
#    and right after land moved the branch (hook): never on editor.
for how in commit "row commit"; do
	setup "1-$(echo $how | tr ' ' -)"
	(
		e0=$(ed); STUB=$how land
		[ $rc -eq 1 ] && [ "$(outcome)" = moved ] || bad "exit $rc, outcome $(outcome), want 1 moved: $out"
		[ "$(ed)" = "$e0" ] || bad "editor moved"
		grep -q REFUSED <<<"$out" || bad "no REFUSED line: $out"
		[ "$(git -C "$M" log -1 --format=%s feat)" = sneaky ] || bad "the sneaky commit is not the branch tip"
	) || bad "case crashed"
done
setup 1-after-move
(
	STUB=row HOOKDO=commit HOOKREF=feat land
	[ $rc -eq 0 ] && [ "$(outcome)" = landed ] || bad "exit $rc, outcome $(outcome): $out"
	[ "$(git -C "$M" rev-parse editor~1)" = "$(lastchecked)" ] || bad "editor~1 is not the checked $(lastchecked)"
	git -C "$M" log -1 --format=%s editor | grep -q '^CHECK fast' || bad "editor's tip is not the row"
	on_editor_has sneaky.txt && bad "the commit made after the branch moved is on editor"
	[ "$(git -C "$M" log -1 --format=%s feat)" = sneaky ] || bad "the sneaky commit is not the branch tip"
) || bad "case crashed"

# 2. Untracked files the check would read, and an ignored go.work, in the lander's worktree: the
#    check (in the land tree, not the worktree) does not see them; editor does not get them.
setup 2-untracked
(
	mkdir -p "$W/w/testdata" "$W/sub"
	echo 'package x' >"$W/x.go"; echo t >"$W/w/testdata/extra.txt"; echo 'p TestA' >"$W/scripts/check.quarantine"
	echo 'module s' >"$W/sub/go.mod"; echo 'go 1.21' >"$W/go.work"
	land
	[ $rc -eq 0 ] || bad "exit $rc: $out"
	grep -q '^poison' "$CHECKLOG" && bad "the check saw $(grep '^poison' "$CHECKLOG")"
	[ "$(sed -n 's/^pwd=//p' "$CHECKLOG")" = "$(cd "$LT" && pwd -P)" ] || bad "the check ran in $(sed -n 's/^pwd=//p' "$CHECKLOG"), not the land tree"
	for f in x.go w/testdata/extra.txt scripts/check.quarantine sub/go.mod go.work; do
		on_editor_has "$f" && bad "$f reached editor"
		[ -e "$W/$f" ] || bad "$f was removed from the worktree"
	done
	landed && [ "$(feat)" = "$(ed)" ] || bad "editor $(ed), feat $(feat), checked $(lastchecked)"
) || bad "case crashed"

# 3. An edit made and reverted in the worktree during the check changes nothing; an edit left
#    there is kept and does not land; an untracked file where the landing puts a file is kept,
#    the files are left as they were, and land says so.
setup 3-edit
(
	STUB=editrevert land
	[ $rc -eq 0 ] && landed || bad "editrevert: exit $rc, editor $(ed), checked $(lastchecked): $out"
	[ -z "$(git -C "$W" status --porcelain)" ] || bad "editrevert: worktree dirty: $(git -C "$W" status --porcelain)"
	(cd "$W" && echo b2 >b.txt && git commit -qam b2)
	STUB=edit land
	[ $rc -eq 0 ] && landed || bad "edit: exit $rc: $out"
	[ "$(git -C "$M" show editor:a.txt)" = a ] || bad "edit: the uncommitted edit reached editor"
	grep -q edited "$W/a.txt" || bad "edit: the uncommitted edit was lost"
	git -C "$W" checkout -q -- a.txt
	(cd "$M" && echo e >e.txt && git add e.txt && git commit -qm "editor: e")
	(cd "$W" && echo b3 >b.txt && git commit -qam b3)
	STUB=inway land
	[ $rc -eq 0 ] && [ "$(ed)" = "$(feat)" ] && landed || bad "inway: exit $rc, editor $(ed), feat $(feat): $out"
	grep -q 'files were left as they were' <<<"$out" || bad "inway: no warning: $out"
	[ "$(cat "$W/e.txt")" = mine ] || bad "inway: the untracked file was overwritten"
) || bad "case crashed"

# 4. editor moves by notes only during the check, and the branch's own commit touches notes/: the
#    second try checks again, and editor gets exactly what was checked. A branch commit made
#    meanwhile (notes only) is refused, never skipped through.
setup 4-notes
(
	(cd "$W" && echo mine >notes/mine.md && git add notes/mine.md && git commit -qm "feat: notes")
	STUB=editornotes land
	[ $rc -eq 0 ] && [ "$(checks)" = 2 ] || bad "exit $rc, checks $(checks), want 0 and 2: $out"
	landed || bad "editor $(ed) is not the last checked $(lastchecked)"
	on_editor_has notes/mine.md && [ "$(git -C "$M" show editor:notes/NOW.md | tail -n 1)" = n ] || bad "editor lacks one of the notes changes"
) || bad "case crashed"
setup 4-notes-commit
(
	e0=$(ed); STUB="editornotes notescommit" land
	[ $rc -eq 1 ] && [ "$(outcome)" = moved ] || bad "exit $rc, outcome $(outcome), want 1 moved: $out"
	on_editor_has notes/late.md && bad "the branch's notes commit made during the check reached editor"
	[ "$(git -C "$M" rev-parse editor~1)" = "$e0" ] || bad "editor is not just the front's notes commit"
) || bad "case crashed"

# 5. The main checkout switched to another branch, or detached, before the branch moves: nothing
#    moves (`other` sits at editor's commit, so a fast-forward of it would succeed). Switched
#    right after the branch moved: editor and `other` untouched, and land says so.
for how in switch detach; do
	setup "5-$how"
	(
		e0=$(ed); f0=$(feat); STUB=$how land
		[ $rc -eq 1 ] && [ "$(outcome)" = stopped ] || bad "exit $rc, outcome $(outcome), want 1 stopped: $out"
		[ "$(ed)" = "$e0" ] && [ "$(git -C "$M" rev-parse other)" = "$e0" ] && [ "$(feat)" = "$f0" ] || bad "something moved"
		[ "$(git -C "$M" rev-parse HEAD)" = "$e0" ] || bad "the main checkout's HEAD moved"
		grep -q 'no longer on editor; nothing moved' <<<"$out" || bad "not said: $out"
	) || bad "case crashed"
done
setup 5-after-move
(
	e0=$(ed); HOOKDO=switch HOOKREF=feat land
	[ $rc -eq 1 ] && [ "$(outcome)" = stopped ] || bad "exit $rc, outcome $(outcome): $out"
	[ "$(ed)" = "$e0" ] && [ "$(git -C "$M" rev-parse other)" = "$e0" ] || bad "editor or other moved"
	grep -q 'left editor; editor untouched' <<<"$out" || bad "not said: $out"
) || bad "case crashed"

# 6. A rebase conflict: branch, worktree and editor as they were, no rebase left anywhere. (Here
#    the land tree is put elsewhere by KAAGAZ_LAND_TREE.)
setup 6-conflict
(
	export KAAGAZ_LAND_TREE="$T/6-conflict/elsewhere"; LT=$KAAGAZ_LAND_TREE
	(cd "$M" && echo E >c.txt && git commit -qam "editor: c")
	(cd "$W" && echo F >c.txt && git commit -qam "feat: c")
	e0=$(ed); f0=$(feat); land
	[ $rc -eq 1 ] && [ "$(outcome)" = conflict ] && [ "$(checks)" = 0 ] || bad "exit $rc, outcome $(outcome): $out"
	[ "$(ed)" = "$e0" ] && [ "$(feat)" = "$f0" ] || bad "editor or the branch moved"
	[ -z "$(git -C "$W" status --porcelain)" ] && [ "$(cat "$W/c.txt")" = F ] || bad "worktree changed: $(git -C "$W" status --porcelain)"
	[ ! -e "$LT" ] && [ ! -e "$M-land-tree" ] || bad "a land tree was made (or moved) for a conflicting rebase"
	for d in "$W" "$LT"; do [ ! -e "$(git -C "$d" rev-parse --git-path rebase-merge)" ] || bad "a rebase is left in $d"; done
) || bad "case crashed"

# 7. TERM during the check: exit 130, logged stopped, nothing moved; the next land reuses the land
#    tree (one registered, none prunable). TERM right after the branch moved, or after editor
#    moved: ignored, the landing completes and is logged landed. A land tree left mid-rebase, with
#    junk in it (changed, staged, untracked, ignored files), or deleted: set exactly. A plain
#    directory or another repository's worktree at its path: left alone, land stops.
setup 7-signal
(
	e0=$(ed); f0=$(feat); STUB="row kill" land
	[ $rc -eq 130 ] && [ "$(outcome)" = stopped ] || bad "during check: exit $rc, outcome $(outcome): $out"
	[ "$(ed)" = "$e0" ] && [ "$(feat)" = "$f0" ] || bad "during check: something moved"
	[ ! -d "$KAAGAZ_CHECK_LOCK" ] || bad "during check: lock left behind"
	for ref in feat editor; do
		rm -f "$HOOKDONE"; (cd "$W" && echo "$ref" >>b.txt && git commit -qam "$ref")
		HOOKDO=kill HOOKREF=$ref land
		[ $rc -eq 0 ] && [ "$(outcome)" = landed ] && [ "$(ed)" = "$(feat)" ] || bad "TERM after $ref moved: exit $rc, outcome $(outcome): $out"
	done
	[ "$(git -C "$M" worktree list --porcelain | grep -c '^worktree ')" = 3 ] || bad "worktrees: $(git -C "$M" worktree list)"
	git -C "$M" worktree list --porcelain | grep -q prunable && bad "a prunable worktree: $(git -C "$M" worktree list)"
	(cd "$LT" && git checkout -q --detach editor~1 && echo X >c.txt && git commit -qam x && git checkout -q --detach editor~1 &&
		echo Y >c.txt && git commit -qam y && ! git rebase -q "$(git rev-parse HEAD@{2})" >/dev/null 2>&1) || bad "could not leave a rebase in the land tree"
	echo j >"$LT/junk.txt"; echo 'go 1.21' >"$LT/go.work"; echo z >>"$LT/a.txt"; echo s >"$LT/x.go"; git -C "$LT" add x.go 2>/dev/null || :
	(cd "$W" && echo again >>b.txt && git commit -qam again); land
	[ $rc -eq 0 ] && landed || bad "after a leftover rebase and junk: exit $rc: $out"
	grep -q '^poison' "$CHECKLOG" && bad "the check saw $(grep '^poison' "$CHECKLOG")"
	[ "$(tail -n 2 "$CHECKLOG" | sed -n 's/^status=//p')" = "" ] || bad "the land tree was not clean before the check: $(tail -n 1 "$CHECKLOG")"
	git -C "$M" worktree remove --force "$LT"
	git init -q "$T/7-signal/other-repo" && git -C "$T/7-signal/other-repo" commit -q --allow-empty -m o
	(cd "$W" && echo plain >>b.txt && git commit -qam plain)
	git -C "$M" worktree add -q --detach "$T/7-signal/w2" editor
	for what in plain other link; do # a plain directory, another repository's worktree, a symlink to one of ours: left alone
		case $what in
		plain) mkdir -p "$LT" ;;
		other) git -C "$T/7-signal/other-repo" worktree add -q --detach "$LT" ;;
		link) ln -s "$T/7-signal/w2" "$LT" ;;
		esac
		echo j >"$LT/junk.txt"; e0=$(ed); f0=$(feat); land
		[ $rc -eq 1 ] && [ "$(outcome)" = stopped ] && [ "$(ed)" = "$e0" ] && [ "$(feat)" = "$f0" ] || bad "$what at the land tree: exit $rc, outcome $(outcome): $out"
		[ -f "$LT/junk.txt" ] || bad "$what at the land tree was removed"
		grep -q 'left alone' <<<"$out" || bad "$what at the land tree: not said: $out"
		case $what in
		plain) rm -rf "$LT" ;;
		other) git -C "$T/7-signal/other-repo" worktree remove --force "$LT" ;;
		link) [ "$(git -C "$T/7-signal/w2" rev-parse HEAD)" = "$(git -C "$M" rev-parse editor~0)" ] || git -C "$T/7-signal/w2" log -1 >/dev/null
			rm -f "$LT" ;;
		esac
	done
	# A stale registration at the land tree's path, and a directory there whose .git file points at
	# another worktree's gitdir (w2): left alone, w2's HEAD and index untouched.
	land; [ $rc -eq 0 ] || bad "before the backlink case: exit $rc: $out"
	w2head=$(git -C "$T/7-signal/w2" rev-parse HEAD); echo dirty >>"$T/7-signal/w2/a.txt"; git -C "$T/7-signal/w2" add a.txt
	rm -rf "$LT"; mkdir -p "$LT"; cp "$T/7-signal/w2/.git" "$LT/.git"; echo j >"$LT/junk.txt"
	(cd "$W" && echo back >>b.txt && git commit -qam back); e0=$(ed); land
	[ $rc -ne 0 ] && [ "$(ed)" = "$e0" ] || bad "backlink: exit $rc, editor moved: $out"
	[ "$(git -C "$T/7-signal/w2" rev-parse HEAD)" = "$w2head" ] && git -C "$T/7-signal/w2" diff --cached --quiet -- a.txt && bad "backlink: w2's staged change was lost"
	[ "$(git -C "$T/7-signal/w2" rev-parse HEAD)" = "$w2head" ] || bad "backlink: w2's HEAD moved"
	[ -f "$LT/junk.txt" ] || bad "backlink: the directory at the land tree was cleaned"
	rm -rf "$LT"; git -C "$M" worktree prune
	git -C "$M" worktree remove --force "$T/7-signal/w2"
	land
	[ $rc -eq 0 ] && landed && [ -f "$LT/.git" ] || bad "after the land tree was moved away: exit $rc: $out"
	rm -rf "$LT" # deleted but still registered
	(cd "$W" && echo gone >>b.txt && git commit -qam gone); land
	[ $rc -eq 0 ] && landed || bad "a deleted land tree: exit $rc: $out"
	[ "$(git -C "$M" worktree list --porcelain | grep -c '^worktree ')" = 3 ] || bad "worktrees after re-making it: $(git -C "$M" worktree list)"
	[ -z "$(git -C "$M" status --porcelain)" ] || bad "the main checkout changed: $(git -C "$M" status --porcelain)"
) || bad "case crashed"

# 8. The CHECK.md row's commit sits on exactly the checked sha and only adds the row and the run log; afterwards
#    branch == editor == the landed record, and the worktree is clean at it.
setup 8-row
(
	STUB="row selfcommit" land
	[ $rc -eq 0 ] || bad "exit $rc: $out"
	[ "$(git -C "$M" rev-parse editor~1)" = "$(lastchecked)" ] || bad "the row's parent is not the checked commit"
	[ "$(git -C "$M" diff --name-only editor~1 editor | tr '\n' ' ')" = "notes/CHECK.md notes/land-runs.log " ] || bad "the row commit changes more: $(git -C "$M" diff --name-only editor~1 editor)"
	on_editor_has self.txt && bad "a commit made in the land tree after the check is on editor"
	git -C "$M" log -1 --format=%s editor | grep -q '^CHECK fast: feat PASS' || bad "tip: $(git -C "$M" log -1 --format=%s editor)"
	[ "$(sed -n 's/^status=//p' "$CHECKLOG")" = "" ] || bad "the check's tree was not exactly the commit: $(cat "$CHECKLOG")"
	[ "$(feat)" = "$(ed)" ] && [ "$(tail -n 1 "$M/.git/kaagaz-landed")" = "feat $(ed)" ] || bad "feat $(feat), editor $(ed), record $(tail -n 1 "$M/.git/kaagaz-landed")"
	[ "$(git -C "$W" rev-parse HEAD)" = "$(ed)" ] && [ -z "$(git -C "$W" status --porcelain)" ] || bad "worktree: $(git -C "$W" status --porcelain)"
) || bad "case crashed"

if [ -s "$T/failed" ]; then
	echo "land_pinned_test: FAIL ($(sort -u "$T/failed" | tr '\n' ' '))"
	exit 1
fi
echo "land_pinned_test: ok"
