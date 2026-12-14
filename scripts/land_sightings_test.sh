#!/usr/bin/env bash
# Self-contained test of the "sightings" lines scripts/land prints after a red check (front, 2026-12-13):
# one per failed Go test, its 7-day reds from the failure log (this red counted once), loads, a
# notes/FLAKES.md row, and "the branch's own test". A throwaway repository, a stub scripts/check that
# prints $SIGHT_OUT, and a TMPDIR and log path of its own (nothing real is touched).
set -eu
unset CHECK_LOCKED CHECK_NOLOCK LOCK KAAGAZ_CHECK_LOCK KAAGAZ_LAND_LOG # hermetic: may run inside scripts/check
ROOT=$(cd "$(dirname "$0")/.." && pwd)
. "$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)/internal/gitenv.sh" || exit 2
T=$(mktemp -d)
trap 'chmod -R u+w "$T" 2>/dev/null; rm -rf "$T" 2>/dev/null || :' EXIT # cleanup never decides the verdict
fail() { echo "FAIL: $*"; exit 1; }
export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_SYSTEM=/dev/null GIT_AUTHOR_NAME=t GIT_AUTHOR_EMAIL=t@x GIT_COMMITTER_NAME=t GIT_COMMITTER_EMAIL=t@x
export TMPDIR="$T/tmp"; mkdir -p "$TMPDIR"
export KAAGAZ_CHECK_LOCK="$TMPDIR/kaagaz-check.lock" KAAGAZ_LAND_RUNS="$T/runs.log"
M="$T/main"; W="$T/wt"; LOG="$T/fail.log"; export KAAGAZ_LAND_LOG="$LOG" SIGHT_OUT="$T/out"
git init -q -b editor "$M"; cd "$M"
mkdir -p scripts/internal notes p
cp "$ROOT/scripts/land" scripts/; cp "$ROOT/scripts/internal/lock.sh" "$ROOT/scripts/internal/gitenv.sh" scripts/internal/
printf '#!/bin/sh\ncat "$SIGHT_OUT"\nexit 1\n' >scripts/check; chmod +x scripts/check
printf '# NEXT\n' >notes/NEXT.md
printf '| test | owner |\n|---|---|\n| p TestFooBar | Machinery |\n| p TestSubRow/41 | Review |\n' >notes/FLAKES.md
fn() { printf 'func %s(t *testing.T) {\n\tx := %s\n\t_ = x\n}\n\n' "$1" "$2"; }
{ printf 'package p\n\nimport "testing"\n\n'; fn TestBefore 1; fn TestBody 1; fn TestAfter 1; echo '// sig doc'; fn TestSig 1; } >p/a_test.go
mkdir p/sub; { printf 'package sub\n\nimport "testing"\n\n'; fn TestBefore 1; } >p/sub/c_test.go # p/sub's TestBefore is not p's
printf 'package p\n\nimport "testing"\n\nfunc TestLast(t *testing.T) {\n}\n' >p/b_test.go # no blank line at its end
git add . && git commit -q -m base
# The branch adds TestNew in a new file, changes TestBody's body (its neighbours TestBefore and
# TestAfter untouched), TestSig's signature line and its doc comment, which -W shows under TestAfter.
git worktree add -q -b feat "$W" editor; cd "$W"
{ printf 'package p\n\nimport "testing"\n\n'; fn TestNew 1; } >p/new_test.go
sed -i.bak -e '/func TestBody/,/^}/s/x := 1/x := 2/' -e 's/func TestSig(t \*testing.T)/func TestSig(tt *testing.T)/' -e 's|// sig doc|// sig doc 2|' p/a_test.go && rm p/a_test.go.bak
perl -pi -e 's/x := 1/x := 9/' p/sub/c_test.go
{ echo; fn TestAppended 1; } >>p/b_test.go # its added blank line falls before TestAppended, after TestLast
git add . && git commit -q -m feat

iso() { date "$@" +%Y-%m-%dT%H:%M:%S%z; }
row() { printf '%s\tcheck\t%s\te\tload=%s\t%s\n' "$1" "$2" "$3" "$4" >>"$LOG"; }
land() { rc=0; out=$(cd "$W" && scripts/land 2>&1) || rc=$?; [ $rc = 1 ] || fail "$1: land exit $rc, want 1: $out"; }
sl() { l=$(grep -F "land: sightings $1: " <<<"$out") || fail "no sightings line for $1: $out"; } # sets l

# 1. one red naming many tests, against a log of earlier sightings
now=$(iso) d2=$(iso -v-2d) d9=$(iso -v-9d)
printf '%s\n' 'what failed (14):' '  p: TestNew, TestBody, TestBefore, TestAfter, TestSig, TestFoo, TestFooBar/sub, TestR/a.b[1], TestOld, TestMal, TestCap, TestK (killed), TestLast, TestSubRow/7' \
	'  q/r: TestOther' '  k: go test killed (signal 9)' 'first failure:' '  boom' 'scans: nextrows FAIL' >"$SIGHT_OUT"
row "$d2" b1 7.5 "p:TestR/a.b[1],p:TestRXa.b[1]"   # the exact name counts once; a near name never
row "$d2" b2 8 "p:TestR/axb[1],p:TestR/a.b[1]x"     # regex near-misses: not counted
row "$d9" bold 3 "p:TestOld"                        # older than 7 days: not counted
row "$d2" bnew 4 "p:TestOld"
row "garbage" bg 1 "p:TestMal"                      # malformed time: skipped
row "2026-1x-01T00:00:00+0530" bg 1 "p:TestMal"     # malformed time: skipped
row "$d2" bl abc "p:TestMal"                        # malformed load: shown as ?
for i in 1 2 3 4 5 6 7; do row "$d2" "c$i" "1$i" "p:TestCap"; done
land many
first=$(grep -n 'FAILED; editor untouched' <<<"$out" | head -1 | cut -d: -f1)
next=$(grep -n 'land: sightings ' <<<"$out" | head -1 | cut -d: -f1)
[ -n "$first" ] && [ "$next" = $((first + 1)) ] || fail "sightings not right after the FAILED line: $out"
[ "$(grep -c 'land: sightings ' <<<"$out")" = 15 ] || fail "want 15 sightings lines (14 p, 1 q/r; no scans): $out"
grep -q 'sightings scans' <<<"$out" && fail "a scan got a sightings line: $out"
grep -q 'sightings k:' <<<"$out" && fail "a killed go test (no test name) got a sightings line: $out"
grep -q '^what failed' <<<"$out" || fail "the what-failed block is no longer printed: $out"
tail -n 1 "$LOG" | grep -q 'p:TestNew' || fail "this red's line not logged last: $(tail -n 1 "$LOG")"
load=$(tail -n 1 "$LOG" | cut -f5 | sed 's/^load=//')
# this red counted exactly once, and said so
sl p:TestNew; grep -qF "red 1 time(s) in 7 days, this red counted; load now $load; before: none; FLAKES row: no; the branch's own test" <<<"$l" || fail "added test: $l"
sl p:TestBody; grep -qF "red 1 time(s)" <<<"$l" && grep -qF "the branch's own test" <<<"$l" || fail "changed body: $l"
sl p:TestSig; grep -qF "the branch's own test" <<<"$l" || fail "changed signature: $l"
for x in TestBefore TestAfter TestFoo TestLast; do sl "p:$x"; grep -qF "own test" <<<"$l" && fail "$x flagged as the branch's own: $l"; done
sl p:TestFoo; grep -qF "FLAKES row: no" <<<"$l" || fail "TestFoo matched TestFooBar's row: $l"
sl p:TestFooBar/sub; grep -qF "FLAKES row: yes" <<<"$l" || fail "subtest's parent row not found: $l"
sl p:TestSubRow/7; grep -qF "FLAKES row: yes" <<<"$l" || fail "a row naming another subtest of the parent not found: $l"
sl 'p:TestR/a.b[1]'; grep -qF "red 2 time(s) in 7 days, this red counted; load now $load; before: b1 load=7.5; FLAKES row: no" <<<"$l" || fail "regex-char subtest: $l"
sl p:TestOld; grep -qF "red 2 time(s)" <<<"$l" && grep -qF "before: bnew load=4;" <<<"$l" || fail "older than 7 days counted: $l"
sl p:TestMal; grep -qF "red 2 time(s)" <<<"$l" && grep -qF "before: bl load=?;" <<<"$l" || fail "malformed lines: $l"
sl p:TestCap; grep -qF "red 8 time(s)" <<<"$l" && grep -qF "before: c3 load=13, c4 load=14, c5 load=15, c6 load=16, c7 load=17 (+2 more);" <<<"$l" || fail "cap at 5: $l"
sl 'p:TestK (killed)'; grep -qF "red 1 time(s)" <<<"$l" || fail "killed name: $l"
sl q/r:TestOther

# 2. a second red of the same test: the first red's line is now an earlier sighting, this one counted once
land again
sl p:TestNew; grep -qF "red 2 time(s)" <<<"$l" && grep -qF "before: feat load=$load;" <<<"$l" || fail "second red: $l"

# 3. a red of scans only prints no sightings line
printf 'scans: nextrows FAIL\n' >"$SIGHT_OUT"; land scans
grep -q 'land: sightings' <<<"$out" && fail "scans only: $out"

# 4. an empty log: only this red, counted once
printf 'what failed (1):\n  p: TestNew\nfirst failure:\n  boom\n' >"$SIGHT_OUT"
: >"$LOG"; land empty
sl p:TestNew; grep -qF "red 1 time(s) in 7 days, this red counted" <<<"$l" && grep -qF "before: none" <<<"$l" || fail "empty log: $l"

# 5. a missing (unwritable) log and an unreadable one: land's exit stays 1, the line still prints
export KAAGAZ_LAND_LOG="$T/nodir/sub/log"; land missing
grep -q 'warning: could not write the failure log' <<<"$out" || fail "missing log: no write warning: $out"
sl p:TestNew; grep -qF "red 1 time(s)" <<<"$l" || fail "missing log: $l"
export KAAGAZ_LAND_LOG="$LOG"; row "$d2" b1 1 "p:TestNew"; chmod 000 "$LOG"; land unreadable
sl p:TestNew; grep -qF "red 1 time(s)" <<<"$l" || fail "unreadable log: $l"
chmod 644 "$LOG"
# a log that is a directory: cat fails inside sightings; land still exits 1
rm -f "$LOG"; mkdir "$LOG"; land dirlog
grep -q 'FAILED; editor untouched' <<<"$out" || fail "dir log: $out"
echo "land_sightings_test: ok"
