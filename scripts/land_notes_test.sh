#!/usr/bin/env bash
# Self-test of scripts/land's notes-only path: a branch that, rebased onto editor, changes only
# files under notes/ lands after the short check (the scans that read notes, no Go test), not
# scripts/check fast. Each case runs in its own throwaway repository: the real scripts/rulings and nextrows,
# stub nowcheck, retired and dropcheck that record that they ran, and a stub scripts/check fast
# that records FULL and passes. $STUB makes the stub nowcheck (run during the short check) move
# editor or the branch. Every case runs; every failure is named.
#   1 notes    lands by the short check: the scans ran, CHECK.md notes row, logs say notes
#   2 full     notes then code, a rename out of notes/, a symlink, notes/CHECK.md, a .go file
#              under notes/, a file next to notes/, notes/linux-known-reds.txt: check fast
#   3 blocks   RULINGS-IN-FORCE.md not regenerated; a NEXT.md row without models
#   4 moves    editor moves once during the short check (checked again, lands on it); at every
#              try (stops after three); the branch moves (REFUSED)
set -eu
unset CHECK_LOCKED CHECK_NOLOCK LOCK KAAGAZ_CHECK_LOCK KAAGAZ_LAND_LOG KAAGAZ_LAND_RUNS KAAGAZ_LAND_TREE
ROOT=$(cd "$(dirname "$0")/.." && pwd)
. "$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)/internal/gitenv.sh" || exit 2
. "$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)/internal/absent.sh" || exit 2 # what the public tree leaves out
T=$(mktemp -d)
trap 'chmod -R u+w "$T" 2>/dev/null; rm -rf "$T" 2>/dev/null || :' EXIT
export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_SYSTEM=/dev/null GIT_AUTHOR_NAME=t GIT_AUTHOR_EMAIL=t@x GIT_COMMITTER_NAME=t GIT_COMMITTER_EMAIL=t@x
export TMPDIR="$T/tmp"; mkdir -p "$TMPDIR"
export KAAGAZ_CHECK_LOCK="$TMPDIR/kaagaz-check.lock" GOWORK=off
bad() { echo "FAIL [$CASE]: $*"; echo "$CASE" >>"$T/failed"; } # cases run in subshells

# setup NAME: $M (main checkout on editor) and $W (worktree on feat at editor); $RAN lists the
# scans and checks that ran.
setup() {
	CASE=$1; M="$T/$1/main"; W="$T/$1/wt"
	export RAN="$T/$1/ran" MAINWT="$M" WT="$W" STUB=""
	git init -q -b editor "$M"
	(
		cd "$M"
		mkdir -p scripts/internal scripts/dropcheck notes
		cp "$ROOT/scripts/land" "$ROOT/scripts/rulings" scripts/ && absent_cp land_notes_test scripts nextrows
		cp "$ROOT/scripts/internal/lock.sh" "$ROOT/scripts/internal/gitenv.sh" scripts/internal/
		printf '# Rulings\n\n## 2026-12-07\n\n### R1. A test ruling (the front, 2026-12-07) [in force] {process}\n\nWhy.\n' >notes/RULINGS.md
		scripts/rulings gen >/dev/null && scripts/rulings check >/dev/null || { echo "setup: scripts/rulings gen or check failed" >&2; exit 1; }
		printf '#!/bin/sh\necho FULL >>"$RAN"\nexit 0\n' >scripts/check
		printf '#!/bin/sh\necho retired >>"$RAN"\n' >scripts/retired
		cat >scripts/nowcheck <<'STUB'
#!/bin/sh
echo nowcheck >>"$RAN"
n=$(grep -c nowcheck "$RAN")
case ${STUB:-} in
editoronce) [ "$n" = 1 ] && (cd "$MAINWT" && echo n >>notes/NOW.md && git commit -qam "front: notes") ;;
editorevery) (cd "$MAINWT" && echo "$n" >>notes/NOW.md && git commit -qam "front: notes $n") ;;
branch) (cd "$WT" && echo s >>notes/late.md && git add notes/late.md && git commit -qm "late notes") ;;
esac
exit 0
STUB
		printf 'package main\n\nimport "os"\n\nfunc main() {\n\tf, _ := os.OpenFile(os.Getenv("RAN"), os.O_APPEND|os.O_WRONLY, 0)\n\tf.WriteString("dropcheck\\n")\n}\n' >scripts/dropcheck/main.go
		chmod +x scripts/check scripts/retired scripts/nowcheck
		printf 'module t\n\ngo 1.21\n' >go.mod
		printf '# NEXT\n' >notes/NEXT.md; printf '# CHECK\n\n## fast\n\nlast fast row\n' >notes/CHECK.md
		printf '# NOW\n' >notes/NOW.md; echo a >a.txt
		git add . && git commit -q -m base
		git worktree add -q -b feat "$W" editor
	)
	: >"$RAN"
}
land() { rc=0; out=$(cd "$W" && scripts/land 2>&1) || rc=$?; }
run() { tail -n 1 "$M/.git/kaagaz-land-runs.log"; }
field() { run | cut -f"$1"; }
ed() { git -C "$M" rev-parse editor; }
wc_() { git -C "$W" add -A && git -C "$W" commit -q -m "$1"; }

# 1. notes only: the short check runs, not check fast; editor gets the branch plus the notes row.
setup 1-notes
(
	echo "- lead: a ruling" >"$W/notes/LEAD-RULINGS.md"; mkdir -p "$W/notes/streams"; echo s >"$W/notes/streams/s.md"; wc_ "lead rulings"
	land
	[ $rc -eq 0 ] || bad "exit $rc: $out"
	grep -q FULL "$RAN" && bad "check fast ran"
	for s in nowcheck retired dropcheck; do grep -qx "$s" "$RAN" || bad "$s did not run: $(cat "$RAN")"; done
	[ "$(field 4)" = landed ] && [ "$(field 8)" = notes ] || bad "run log: $(run)"
	git -C "$M" log -1 --format=%s editor | grep -q '^CHECK notes-only: feat PASS' || bad "tip: $(git -C "$M" log -1 --format=%s editor)"
	git -C "$M" show editor:notes/CHECK.md | grep -q '^| [0-9a-f]* | PASS notes-only' || bad "no notes row: $(git -C "$M" show editor:notes/CHECK.md)"
	git -C "$M" show editor:notes/CHECK.md | grep -q 'last fast row' || bad "the fast section was lost"
	[ "$(git -C "$M" rev-parse feat)" = "$(ed)" ] || bad "feat is not editor"
	echo "notes-only land: $(field 6) s with the lock held" >"$T/seconds"
	# a second notes landing replaces the row rather than adding one
	echo more >>"$W/notes/LEAD-RULINGS.md"; wc_ more; land
	[ $rc -eq 0 ] && [ "$(git -C "$M" show editor:notes/CHECK.md | grep -c 'PASS notes-only')" = 1 ] || bad "second land: $rc, rows: $(git -C "$M" show editor:notes/CHECK.md)"
) || bad "case crashed"

# 2. anything outside notes/, or that Go builds from, takes check fast.
for how in code rename symlink checkmd gofile beside knownreds; do
	setup "2-$how"
	(
		echo r >"$W/notes/LEAD-RULINGS.md"; wc_ "notes first"
		case $how in
		code) echo c >>"$W/a.txt"; wc_ code ;;
		rename) git -C "$W" mv notes/LEAD-RULINGS.md lead.md; wc_ "rename out" ;;
		symlink) ln -s ../a.txt "$W/notes/link.md"; wc_ symlink ;;
		checkmd) echo x >>"$W/notes/CHECK.md"; wc_ checkmd ;;
		gofile) printf 'package notes\n' >"$W/notes/x.go"; wc_ gofile ;;
		beside) echo n >"$W/notes.md"; wc_ beside ;;
		knownreds) echo r >"$W/notes/linux-known-reds.txt"; wc_ knownreds ;;
		esac
		land
		[ $rc -eq 0 ] || bad "exit $rc: $out"
		grep -qx FULL "$RAN" || bad "check fast did not run: $(cat "$RAN")"
		grep -qx nowcheck "$RAN" && bad "the short check ran"
		[ "$(field 8)" = "" ] && [ "$(field 4)" = landed ] || bad "run log: $(run)"
	) || bad "case crashed"
done

# 3. the short check blocks: editor untouched, failure log kind notes, run log notes.
for how in rulings nextrows; do
	[ $how = nextrows ] && absent_skip land_notes_test "case 3-nextrows" nextrows && continue
	setup "3-$how"
	(
		e0=$(ed)
		case $how in
		rulings) printf '\n### R2. Another (the front, 2026-12-07) [in force] {process}\n' >>"$W/notes/RULINGS.md" ;;
		nextrows) echo '- LANDED abc123 thing. Built by Opus 5.5.' >>"$W/notes/NEXT.md" ;;
		esac
		wc_ "$how"
		land
		[ $rc -eq 1 ] || bad "exit $rc, want 1: $out"
		[ "$(ed)" = "$e0" ] || bad "editor moved"
		grep -q FULL "$RAN" && bad "check fast ran"
		case $how in
		rulings) tail -n 1 "$M/.git/kaagaz-land-failures.log" | awk -F'\t' '$2 == "notes" && $6 == "scans:rulings" {ok = 1} END {exit !ok}' &&
			grep -q 'out of date' "$(sed -n 's/.*; log: //p' <<<"$out")" || bad "rulings: $(cat "$M/.git/kaagaz-land-failures.log"): $out"
			[ "$(field 4)" = notes ] && [ "$(field 8)" = notes ] || bad "run log: $(run)"
			grep -q 'notes-only check FAILED' <<<"$out" || bad "no FAILED line: $out" ;;
		nextrows) [ "$(field 4)" = nextrows ] || bad "run log: $(run)" ;;
		esac
	) || bad "case crashed"
done

# 4. moves during the short check.
setup 4-editoronce
(
	echo r >"$W/notes/LEAD-RULINGS.md"; wc_ lead; STUB=editoronce land
	[ $rc -eq 0 ] && [ "$(field 7)" = 2 ] || bad "exit $rc, checks $(field 7): $out"
	git -C "$M" log --format=%s editor | grep -q '^front: notes$' || bad "the front's commit is not on editor"
	git -C "$M" cat-file -e editor:notes/LEAD-RULINGS.md || bad "the branch is not on editor"
) || bad "case crashed"
setup 4-editorevery
(
	echo r >"$W/notes/LEAD-RULINGS.md"; wc_ lead; STUB=editorevery land
	[ $rc -eq 1 ] && grep -q 'editor moved three times' <<<"$out" || bad "exit $rc: $out"
	if git -C "$M" cat-file -e editor:notes/LEAD-RULINGS.md 2>/dev/null; then bad "the branch reached editor"; fi
) || bad "case crashed"
setup 4-branch
(
	echo r >"$W/notes/LEAD-RULINGS.md"; wc_ lead; e0=$(ed); STUB=branch land
	[ $rc -eq 1 ] && [ "$(field 4)" = moved ] && grep -q REFUSED <<<"$out" || bad "exit $rc, $(run): $out"
	[ "$(ed)" = "$e0" ] || bad "editor moved"
) || bad "case crashed"

[ -f "$T/seconds" ] && cat "$T/seconds"
if [ -f "$T/failed" ]; then echo "land_notes_test: FAIL ($(sort -u "$T/failed" | tr '\n' ' '))"; exit 1; fi
echo "land_notes_test: ok"
