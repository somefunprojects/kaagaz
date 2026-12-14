#!/usr/bin/env bash
# Self-contained test of scripts/fulltier's known reds (scripts/fulltier-known.txt): check full is told to
# skip each listed test by exact name (CHECK_KNOWN_SKIP) and its verdict is its own; each listed test then
# runs alone, and the results line says "(N known skipped: ...; alone: ...)"; refused lines (blank or
# placeholder owner, a non-lead, a blank or wrong reference, a bad date, a repeat, a name not defined in
# exactly its one package, a subtest) are said and not skipped; the alone streak (PASS +1, FAIL 0, not run
# kept) says "can come off the list" at 3; fullwarn reads the form as a pass and names them. Last, the real
# scripts/check full on a throwaway module: the listed red is skipped, a crash beside it still fails.
set -eu
unset CHECK_LOCKED CHECK_NOLOCK LOCK KAAGAZ_CHECK_LOCK KAAGAZ_FULLTIER_DIR FULLTIER_CHECK_CMD FULLTIER_TIMEOUT FULLTIER_LOCK_WAIT FULLTIER_WT FULLTIER_SHA FULLTIER_DEADLINE FULLTIER_POLL FULLTIER_GO FULLTIER_ALONE_TIMEOUT KAAGAZ_LAND_RUNS KAAGAZ_LAND_LOG FULLWARN_MAX_DAYS FULLWARN_MAX_LANDINGS CHECK_KNOWN_SKIP CHECK_SHARDS CHECK_FAILFAST # hermetic
ROOT=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
. "$ROOT/scripts/internal/gitenv.sh" || exit 2
. "$ROOT/scripts/internal/absent.sh" || exit 2 # what the public tree leaves out
absent_self "$0" fulltier # its subject; skipped, saying so, where that is kept out of the tree
T=$(mktemp -d)
trap '[ -n "${KEEP:-}" ] && { echo "kept $T"; exit; }; chmod -R u+w "$T" 2>/dev/null; rm -rf "$T" 2>/dev/null || :' EXIT
fail() { echo "FAIL: $*"; exit 1; }
export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_SYSTEM=/dev/null GIT_AUTHOR_NAME=t GIT_AUTHOR_EMAIL=t@x GIT_COMMITTER_NAME=t GIT_COMMITTER_EMAIL=t@x
export TMPDIR="$T/tmp"; mkdir -p "$TMPDIR"
export KAAGAZ_CHECK_LOCK="$TMPDIR/kaagaz-check.lock" KAAGAZ_FULLTIER_DIR="$T/state" KAAGAZ_LAND_RUNS="$T/runs" KAAGAZ_MACVM_NAME="absent-ftknown-$$"
S=$KAAGAZ_FULLTIER_DIR
M="$T/main"
git init -q -b editor "$M"; cd "$M"
mkdir -p scripts/internal notes embed ui
cp "$ROOT/scripts/fulltier" "$ROOT/scripts/check" "$ROOT/scripts/fulltier-known.txt" scripts/; cp "$ROOT/scripts/internal/lock.sh" "$ROOT/scripts/internal/gitenv.sh" "$ROOT/scripts/internal/fullwarn.sh" scripts/internal/
printf '| embed TestH13CloseStateModel | Save |\n| ui TestY |\n| TestDup TestMissing |\n' >notes/FLAKES.md
printf 'package embed\n\nimport "testing"\n\nfunc TestH13CloseStateModel(t *testing.T) {}\nfunc TestDup(t *testing.T) {}\n' >embed/a_test.go
printf 'package ui\n\nimport "testing"\n\nfunc TestY(t *testing.T) {}\nfunc TestDup(t *testing.T) {}\n' >ui/b_test.go
git add . && git commit -q -m base
list() { { echo "# known"; printf '%s\n' "$@"; } >scripts/fulltier-known.txt; git commit -qam list; }
H13='embed TestH13CloseStateModel | Save | notes/FLAKES.md "embed TestH13CloseStateModel" | 2026-12-13'
# stand-ins: check records the skip it was given and exits $RC; go records its directory and arguments
printf 'printf "%%s\\n" "${CHECK_KNOWN_SKIP:-}" >"%s/skip"; echo "full   done"; exit "${RC:-0}"\n' "$T" >"$T/check.sh"
printf '#!/bin/sh\necho "$(basename "$PWD") $*" >>"%s/go.calls"\nexit "${ALONE_RC:-0}"\n' "$T" >"$T/go"; chmod +x "$T/go"
export FULLTIER_CHECK_CMD="sh '$T/check.sh'" FULLTIER_GO="$T/go"
run() { rc=0; : >"$T/go.calls"; out=$(scripts/fulltier 2>&1) || rc=$?; res=$(tail -n 1 "$S/results"); lg=$(echo "$res" | awk '{print $5}'); }
# 1. a listed red: skipped by exact name, check's PASS is the verdict, run alone after; named in results and log
list "$H13" # the test's own list: the repository's may be empty
ALONE_RC=1 run
[ $rc = 0 ] || fail "listed: exit $rc: $out"
[ "$(cat "$T/skip")" = TestH13CloseStateModel ] || fail "skip given to check: $(cat "$T/skip")"
[ "$(cat "$T/go.calls")" = "embed test -count=1 -timeout 1200s -run ^TestH13CloseStateModel\$ ." ] || fail "alone run: $(cat "$T/go.calls")"
case $res in "FULL PASS "*" (1 known skipped: embed TestH13CloseStateModel; alone: embed TestH13CloseStateModel FAIL)") ;; *) fail "listed: results: $res" ;; esac
[ "$(tail -n 1 "$lg")" = "fulltier: PASS (1 known skipped: embed TestH13CloseStateModel; alone: embed TestH13CloseStateModel FAIL)" ] || fail "log's last line: $(tail -n 1 "$lg")"
# 2. check's FAIL stays FAIL (nothing subtracted); the alone run still happens
RC=1 run
[ $rc = 1 ] && case $res in "FULL FAIL "*"(1 known skipped: embed TestH13CloseStateModel; alone: embed TestH13CloseStateModel PASS)") true ;; *) false ;; esac || fail "check FAIL: exit $rc: $res"
# 3. refused lines: said, not skipped, not run alone
TAB=$'\t'
list "embed TestH13CloseStateModel |$TAB| notes/FLAKES.md x | 2026-12-13" 'embed TestH13CloseStateModel | TBD | notes/FLAKES.md x | 2026-12-13' \
	'embed TestH13CloseStateModel | ? | notes/FLAKES.md x | 2026-12-13' 'embed TestH13CloseStateModel | none | notes/FLAKES.md x | 2026-12-13' \
	'embed TestH13CloseStateModel | nobody | notes/FLAKES.md x | 2026-12-13' 'embed TestH13CloseStateModel | - | notes/FLAKES.md x | 2026-12-13' \
	'embed TestH13CloseStateModel | Bob | notes/FLAKES.md x | 2026-12-13' "embed TestH13CloseStateModel | Save |$TAB| 2026-12-13" \
	'embed TestH13CloseStateModel | Save | FLAKES x | 2026-12-13' 'embed TestH13CloseStateModel | Save | notes/NEXT.md x | 2026-12-13' \
	'embed TestH13CloseStateModel | Save | notes/FLAKES.md x | 13-12-2026' 'embed TestH13CloseStateModel | Save | notes/FLAKES.md x' \
	'embed TestDup | Save | notes/FLAKES.md x | 2026-12-13' 'embed TestMissing | Save | notes/FLAKES.md x | 2026-12-13' \
	'ui TestH13CloseStateModel | Save | notes/FLAKES.md x | 2026-12-13' 'embed TestH13CloseStateModel/seed_68 | Save | notes/FLAKES.md x | 2026-12-13'
run
[ $rc = 0 ] && [ -z "$(cat "$T/skip")" ] && [ ! -s "$T/go.calls" ] || fail "refused lines counted: skip '$(cat "$T/skip")' go '$(cat "$T/go.calls")' $res"
[ "$(grep -c 'known-reds line refused' "$lg")" = 16 ] || fail "refused: $(grep -c 'known-reds line refused' "$lg") said: $(cat "$lg")"
grep -q 'known-reds line refused.*embed TestDup' <<<"$out" || fail "refused not said on output: $out"
case $res in *known*) fail "refused lines named as known: $res" ;; esac
# a repeat: the first counts, the second is refused
list "$H13" 'embed TestH13CloseStateModel | Host | notes/FLAKES.md again | 2026-12-14' 'ui TestY | Host | notes/FLAKES.md "ui TestY" | 2026-12-13'
run
[ "$(cat "$T/skip")" = 'TestH13CloseStateModel|TestY' ] && [ "$(grep -c 'line refused' "$lg")" = 1 ] && [ "$(wc -l <"$T/go.calls" | tr -d ' ')" = 2 ] || fail "repeat: $(cat "$T/skip") $(cat "$T/go.calls") $res"
# 4. streak: alone PASS twice, a FAIL resets, three PASS names it; not run (no time left in the hold) keeps the count
list "$H13"; rm -f "$S/known-streak"
run; run; ALONE_RC=1 run; run; run
grep -qx 'embed TestH13CloseStateModel 2' "$S/known-streak" || fail "reset: $(cat "$S/known-streak")"
case $res in *"can come off"*) fail "named before 3: $res" ;; esac
FULLTIER_TIMEOUT=59 run
[ ! -s "$T/go.calls" ] && grep -qx 'embed TestH13CloseStateModel 2' "$S/known-streak" || fail "not run moved the count: $(cat "$S/known-streak")"
case $res in *"alone: embed TestH13CloseStateModel not run)") ;; *) fail "not run: $res" ;; esac
run
case $res in *"alone: embed TestH13CloseStateModel PASS) (can come off the list: embed TestH13CloseStateModel)") ;; *) fail "3 runs: $res" ;; esac
# 5. fullwarn: a PASS with known skipped is a pass; the stale warning names them
. scripts/internal/fullwarn.sh
now=$(date +%s)
for age in 60 $((3 * 86400)); do
	printf 'FULL PASS %s %s %s (1 known skipped: embed TestH13CloseStateModel; alone: embed TestH13CloseStateModel FAIL)\n' "$(git rev-parse HEAD)" "$(date -j -f %s "$((now - age))" +%Y-%m-%dT%H:%M:%S%z)" "$S/x.log" >"$S/results"
	w=$(fullwarn_line editor "$now")
	[ $age = 60 ] && { [ -z "$w" ] || fail "fresh warned: $w"; continue; }
	case $w in *"3 days 0 h old"*"(1 known skipped: embed TestH13CloseStateModel). Look at"*) ;; *) fail "stale: $w" ;; esac
done
# 6. the real check full and go on a throwaway module: the listed red skipped (PASS, alone FAIL); a crash of a
# neighbour in its package is check's own FAIL
unset FULLTIER_CHECK_CMD FULLTIER_GO
export GOFLAGS=-trimpath; [ -n "${GOROOT:-}" ] || export GOROOT="$(go env GOROOT)"
printf 'module example.com/ftknown\n\ngo 1.24\n' >go.mod
printf 'package embed\n\nimport "testing"\n\nfunc TestH13CloseStateModel(t *testing.T) { t.Fatal("known red") }\nfunc TestOther(t *testing.T) {}\n' >embed/a_test.go
printf 'package ui\n\nimport "testing"\n\nfunc TestY(t *testing.T) {}\n' >ui/b_test.go
git add . && git commit -qm module
rm -f "$S/known-streak"; run
[ $rc = 0 ] || fail "real check: exit $rc: $out $(cat "$lg")"
case $res in "FULL PASS "*"(1 known skipped: embed TestH13CloseStateModel; alone: embed TestH13CloseStateModel FAIL)") ;; *) fail "real check: $res" ;; esac
grep -q 'quarantined, NOT run.*TestH13CloseStateModel' "$lg" || fail "real check did not name the skip: $(cat "$lg")"
printf 'package embed\n\nimport (\n\t"log"\n\t"testing"\n)\n\nfunc TestH13CloseStateModel(t *testing.T) { t.Fatal("known red") }\nfunc TestOther(t *testing.T) { log.Fatal("killed") }\n' >embed/a_test.go
git commit -qam crash; run
[ $rc = 1 ] && grep -q '^FULL FAIL ' <<<"$res" || fail "real check, crash beside the listed red: exit $rc: $res"
[ ! -e "$KAAGAZ_CHECK_LOCK" ] || fail "lock left behind"
echo "ok: fulltier_known_test"
