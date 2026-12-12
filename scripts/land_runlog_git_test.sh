#!/usr/bin/env bash
# Self-test of the run log in git: each landing's CHECK commit sets notes/land-runs.log to the
# whole shared run log (kaagaz-land-runs.log) including its own line, written once. A throwaway
# repository, a stub scripts/check, a TMPDIR and lock of its own; the real logs are never touched.
#   1 a failed run then a landing: both lines on editor, the failed one first
#   2 two landings in a row: no line twice, the file equals the shared log
#   3 the commit fails, then the fast-forward fails: editor not moved, the run's line once (stopped)
#   4 a notes-only landing carries the log too
#   5 a branch with a stale copy by base: the landed file is the shared log, no conflict markers; a
#     branch's own edit of the file is refused (with code or alone, editor moved or not)
#   6 scripts/landrate prints the same from the shared log and, without it, from notes/land-runs.log
#   7 no shared log (a fresh clone): editor's copy carries on, nothing lost, and becomes the shared log
set -eu
unset CHECK_LOCKED CHECK_NOLOCK LOCK KAAGAZ_CHECK_LOCK KAAGAZ_LAND_LOG KAAGAZ_LAND_RUNS KAAGAZ_LAND_TREE
ROOT=$(cd "$(dirname "$0")/.." && pwd)
. "$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)/internal/gitenv.sh" || exit 2
. "$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)/internal/absent.sh" || exit 2 # what the public tree leaves out
T=$(mktemp -d)
trap 'chmod -R u+w "$T" 2>/dev/null; rm -rf "$T" 2>/dev/null || :' EXIT
fail() { echo "FAIL: $*"; exit 1; }
export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_SYSTEM=/dev/null GIT_AUTHOR_NAME=t GIT_AUTHOR_EMAIL=t@x GIT_COMMITTER_NAME=t GIT_COMMITTER_EMAIL=t@x
export TMPDIR="$T/tmp"; mkdir -p "$TMPDIR"
export KAAGAZ_CHECK_LOCK="$TMPDIR/kaagaz-check.lock"
M="$T/main"
RUNS="$M/.git/kaagaz-land-runs.log"
git init -q -b editor "$M"; cd "$M"
mkdir -p scripts/internal notes
cp "$ROOT/scripts/land" scripts/; absent_cp land_runlog_git_test scripts landrate; cp "$ROOT/scripts/internal/lock.sh" "$ROOT/scripts/internal/gitenv.sh" scripts/internal/
cp "$ROOT/.gitattributes" .
printf '#!/bin/sh\necho "what failed (1):"\necho "  p: TestA"\nexit 1\n' >scripts/check; chmod +x scripts/check
printf '# NEXT\n' >notes/NEXT.md; echo a >a; git add . && git commit -q -m base
n=0
branch() { # branch NAME [BASE]: a worktree at $T/NAME on a new branch with one code commit
	n=$((n + 1))
	git -C "$M" worktree add -q -b "$1" "$T/$1" "${2:-editor}"
	(cd "$T/$1" && echo "$n" >"f$n" && git add "f$n" && git commit -q -m "$1")
}
land() { # land NAME: exit status in $rc, output in $out
	rc=0; out=$(cd "$T/$1" && scripts/land 2>&1) || rc=$?
}
tracked() { git -C "$M" show editor:notes/land-runs.log; }
pass() { printf '#!/bin/sh\nexit 0\n' >"$M/scripts/check"; (cd "$M" && git commit -qam "check passes"); }
same() { # the tracked copy on editor is the shared log, byte for byte, with no line twice
	tracked | cmp -s - "$RUNS" || fail "$1: editor's notes/land-runs.log is not the shared log: $(tracked | diff - "$RUNS")"
	[ -z "$(sort "$RUNS" | uniq -d)" ] || fail "$1: a line twice: $(sort "$RUNS" | uniq -d)"
}
fixbranch() { # fixbranch NAME: do what land's refusal says
	(cd "$T/$1" && eval "$(grep -o 'git checkout [0-9a-f]* -- notes/land-runs.log' <<<"$out")" && git commit -qm "take land-runs.log back")
}
markers() { ! git -C "$M" grep -nE '^(<<<<<<< |=======$|>>>>>>> )' editor -- notes/land-runs.log >/dev/null || fail "$1: conflict markers"; }

# 1. a failed check, then a landing: both lines on editor, the failed one first
branch b1
land b1; [ $rc -eq 1 ] || fail "1 failed run: exit $rc: $out"
pass
land b1; [ $rc -eq 0 ] || fail "1 landing: exit $rc: $out"
tracked | awk -F'\t' '$3=="b1" {o = o $4 " "} END {exit o != "check landed "}' || fail "1: b1's lines are not check then landed: $(tracked)"
[ "$(wc -l <"$RUNS" | tr -d ' ')" = 2 ] || fail "1: shared log not 2 lines: $(cat "$RUNS")"
same 1
git -C "$M" log -1 --format=%s editor | grep -q '^CHECK fast: b1 PASS on editor' || fail "1: commit message: $(git -C "$M" log -1 --format=%s editor)"

# 2. two landings in a row
branch b2; land b2; [ $rc -eq 0 ] || fail "2 first: exit $rc: $out"
branch b3; land b3; [ $rc -eq 0 ] || fail "2 second: exit $rc: $out"
[ "$(wc -l <"$RUNS" | tr -d ' ')" = 4 ] || fail "2: shared log not 4 lines: $(cat "$RUNS")"
same 2

# 3. the CHECK commit fails (git commit-tree refused), then the fast-forward fails (git merge
# refused): editor not moved, the shared log gets the run's line once, as stopped
mkdir -p "$T/shim"; real=$(command -v git)
printf '#!/bin/sh\nfor a; do case "$a" in commit-tree|merge) [ "$a" = "$FAILGIT" ] && exit 1;; esac; done\nexec "%s" "$@"\n' "$real" >"$T/shim/git"
chmod +x "$T/shim/git"
for what in commit-tree merge; do
	branch "b3$what"; ed=$(git -C "$M" rev-parse editor); before=$(wc -l <"$RUNS")
	rc=0; out=$(cd "$T/b3$what" && FAILGIT=$what PATH="$T/shim:$PATH" scripts/land 2>&1) || rc=$?
	[ $rc -eq 1 ] || fail "3 $what: exit $rc: $out"
	[ "$(git -C "$M" rev-parse editor)" = "$ed" ] || fail "3 $what: editor moved"
	[ "$(wc -l <"$RUNS")" -eq $((before + 1)) ] || fail "3 $what: not one new line: $(cat "$RUNS")"
	tail -n 1 "$RUNS" | awk -F'\t' -v b="b3$what" '$3==b && $4!="landed" {ok=1} END{exit !ok}' || fail "3 $what: line: $(tail -n 1 "$RUNS")"
	! tracked | grep -q "	b3$what	" || fail "3 $what: its line is on editor"
	want=2
	if [ $what = merge ]; then # the branch holds land's commit: refused until it takes the file back
		land "b3$what"; [ $rc -eq 1 ] && grep -q 'changes notes/land-runs.log' <<<"$out" || fail "3 merge: not refused: exit $rc: $out"
		fixbranch "b3$what"; want=3
	fi
	land "b3$what"; [ $rc -eq 0 ] || fail "3 $what then landing: exit $rc: $out"
	[ "$(grep -c "	b3$what	" "$RUNS")" = $want ] || fail "3 $what: not $want lines (stopped.., landed): $(cat "$RUNS")"
	same "3 $what"
done

# 4. a notes-only landing carries the log
git -C "$M" worktree add -q -b b4 "$T/b4" editor
(cd "$T/b4" && echo note >notes/x.md && git add notes/x.md && git commit -q -m "a note")
land b4; [ $rc -eq 0 ] || fail "4: exit $rc: $out"
git -C "$M" log -1 --format=%s editor | grep -q '^CHECK notes-only: b4 PASS' || fail "4: not the notes path: $(git -C "$M" log -1 --format=%s editor)"
tail -n 1 "$RUNS" | awk -F'\t' '$3=="b4" && $4=="landed" && $8=="notes" {ok=1} END{exit !ok}' || fail "4: line: $(tail -n 1 "$RUNS")"
same 4

# 5. a stale copy by base lands; a branch's own edit of the file (with code, or alone; editor moved
# or not) is refused, editor untouched, and lands once it takes the file back as land says
branch b5a editor~3
branch b5c; land b5c; [ $rc -eq 0 ] || fail "5 editor moves: exit $rc: $out"
land b5a; [ $rc -eq 0 ] || fail "5 by base: exit $rc: $out"; same "5 by base"; markers "5 by base"
for kind in code-no code-yes only-no only-yes; do
	b="b5$kind"
	git -C "$M" worktree add -q -b "$b" "$T/$b" editor
	(cd "$T/$b" && echo "own line" >>notes/land-runs.log && git commit -qam "own copy")
	case $kind in code-*) (cd "$T/$b" && echo c >"c$kind" && git add "c$kind" && git commit -qm code) ;; esac
	case $kind in *-yes) branch "b5mv$kind"; land "b5mv$kind"; [ $rc -eq 0 ] || fail "5 $kind editor moves: exit $rc: $out" ;; esac
	ed=$(git -C "$M" rev-parse editor)
	land "$b"; [ $rc -eq 1 ] && grep -q 'changes notes/land-runs.log' <<<"$out" || fail "5 $kind: not refused: exit $rc: $out"
	[ "$(git -C "$M" rev-parse editor)" = "$ed" ] || fail "5 $kind: editor moved"
	fixbranch "$b"; land "$b"; [ $rc -eq 0 ] || fail "5 $kind after taking it back: exit $rc: $out"
	same "5 $kind"; markers "5 $kind"
	! tracked | grep -q 'own line' || fail "5 $kind: the branch's line landed"
done

# 6. landrate: the same from either file
cd "$M"
if absent_skip land_runlog_git_test "case 6-landrate" landrate; then
	mv "$RUNS" "$T/runs.saved" # case 7 starts with no shared log all the same
else
	a=$(scripts/landrate 50) || fail "6: landrate: $a"
	grep -q 'first try' <<<"$a" || fail "6: no numbers: $a"
	mv "$RUNS" "$T/runs.saved"
	b=$(scripts/landrate 50) || fail "6: landrate from git: $b"
	[ "$a" = "$b" ] || fail "6: landrate differs: shared: $a; git: $b"
fi

# 7. no shared log (moved away above, as on a fresh clone): editor's copy, then one more line
branch b7; land b7; [ $rc -eq 0 ] || fail "7: exit $rc: $out"
[ "$(wc -l <"$RUNS")" -eq $(($(wc -l <"$T/runs.saved") + 1)) ] || fail "7: editor's copy not carried: $(cat "$RUNS")"
head -n "$(wc -l <"$T/runs.saved")" "$RUNS" | cmp -s - "$T/runs.saved" || fail "7: the start is not the old log"
same 7
echo PASS
