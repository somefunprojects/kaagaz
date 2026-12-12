#!/usr/bin/env bash
# Self-contained test of the failure log scripts/land appends to and of `scripts/scorecard --flaky`
# which reads it. A throwaway repository, a stub scripts/check, and a TMPDIR and log path of its
# own (nothing real is touched; the outer check's CHECK_LOCKED and lock are not inherited).
set -eu
unset CHECK_LOCKED CHECK_NOLOCK LOCK KAAGAZ_CHECK_LOCK KAAGAZ_LAND_LOG # hermetic: may run inside scripts/check
ROOT=$(cd "$(dirname "$0")/.." && pwd)
. "$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)/internal/gitenv.sh" || exit 2
. "$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)/internal/absent.sh" || exit 2 # what the public tree leaves out
T=$(mktemp -d)
trap 'chmod -R u+w "$T" 2>/dev/null; rm -rf "$T" 2>/dev/null || :' EXIT # cleanup never decides the verdict
fail() { echo "FAIL: $*"; exit 1; }
export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_SYSTEM=/dev/null GIT_AUTHOR_NAME=t GIT_AUTHOR_EMAIL=t@x GIT_COMMITTER_NAME=t GIT_COMMITTER_EMAIL=t@x
export TMPDIR="$T/tmp"; mkdir -p "$TMPDIR"
export KAAGAZ_CHECK_LOCK="$TMPDIR/kaagaz-check.lock"
M="$T/main"; W="$T/wt"
LOG="$M/.git/kaagaz-land-failures.log" # beside the landed record, in the shared git dir
git init -q -b editor "$M"; cd "$M"
mkdir -p scripts/internal notes
cp "$ROOT/scripts/land" scripts/; cp "$ROOT/scripts/internal/lock.sh" "$ROOT/scripts/internal/gitenv.sh" scripts/internal/
cat >scripts/check <<'STUB'
#!/bin/sh
printf 'FAIL\treview/changeset\nwhat failed (3):\n  review/changeset: TestA, TestB/sub\n  view: TestC\nfirst failure:\n  boom\n'
echo "scans: nextrows FAIL"
exit 1
STUB
chmod +x scripts/check
printf '# NEXT\n' >notes/NEXT.md; echo a >a; git add . && git commit -q -m base
git worktree add -q -b feat "$W" editor; cd "$W"; echo b >b; git add b; git commit -q -m b

# 1. a failed check: exit 1, editor untouched, one line with the fields
rc=0; out=$(scripts/land 2>&1) || rc=$?
[ $rc -eq 1 ] || fail "check fail: land exit $rc: $out"
[ "$(wc -l <"$LOG" | tr -d ' ')" = 1 ] || fail "check fail: not one line: $(cat "$LOG" 2>&1)"
IFS=$'\t' read -r when kind br tip load names <"$LOG"
[[ $when =~ ^20[0-9][0-9]-[0-9][0-9]-[0-9][0-9]T[0-9:]{8}[+-][0-9]{4}$ ]] || fail "time: $when"
[ "$kind" = check ] && [ "$br" = feat ] && [ "$tip" = "$(git -C "$M" rev-parse --short editor)" ] || fail "fields: $kind $br $tip"
[[ $load =~ ^load=[0-9.]+$ ]] || fail "load: $load"
[ "$names" = "review/changeset:TestA,review/changeset:TestB/sub,view:TestC,scans:nextrows" ] || fail "names: $names"

# 2. a rebase conflict, marked as such, no tests
cd "$M"; echo x >c; git add c; git commit -q -m "editor c"
git worktree add -q -b clash "$T/wt2" HEAD~1; (cd "$T/wt2" && echo y >c && git add c && git commit -q -m "clash c")
rc=0; out=$(cd "$T/wt2" && scripts/land 2>&1) || rc=$?
[ $rc -eq 1 ] || fail "conflict: land exit $rc: $out"
tail -n 1 "$LOG" | awk -F'\t' '$2=="conflict" && $3=="clash" && $6=="-" {ok=1} END{exit !ok}' || fail "conflict line: $(tail -n 1 "$LOG")"

# 3. a log that cannot be written: warning only, the exit status is the check's, not changed
export KAAGAZ_LAND_LOG="$T/nodir/sub/log"
rc=0; out=$(cd "$W" && scripts/land 2>&1) || rc=$?
[ $rc -eq 1 ] || fail "unwritable log: land exit $rc, want 1: $out"
grep -q 'warning: could not write the failure log' <<<"$out" || fail "unwritable log: no warning: $out"
unset KAAGAZ_LAND_LOG

# 4. a passing check logs nothing
printf '#!/bin/sh\nexit 0\n' >"$M/scripts/check"; (cd "$M" && git commit -qam "check passes"); before=$(wc -l <"$LOG")
(cd "$W" && git rebase -q editor); rc=0; out=$(cd "$W" && scripts/land 2>&1) || rc=$?
[ $rc -eq 0 ] && [ "$(wc -l <"$LOG")" = "$before" ] || fail "pass: exit $rc, log grew: $out"

# ---- 5. scorecard --flaky ----
if absent_skip land_faillog_test "the scorecard --flaky cases" scorecard; then echo "land_faillog_test: ok (5 cases, 1 skipped: 5-flaky)"; exit 0; fi
now=$(date +%Y-%m-%dT%H:%M:%S%z); old=$(date -v-9d +%Y-%m-%dT%H:%M:%S%z); day2=$(date -v-2d +%Y-%m-%dT%H:%M:%S%z)
: >"$LOG"
row() { printf '%s\tcheck\tb\te\tload=1\t%s\n' "$1" "$2" >>"$LOG"; }
row "$now" "pkg/a:TestFlaky,pkg/b:TestOnce"
row "$day2" "pkg/a:TestFlaky"
row "$day2" "pkg/a:TestFlaky,pkg/a:TestFlaky,pkg/c:TestTwice"   # one land lists a test twice: counts once
row "$now" "pkg/c:TestTwice"
row "$old" "pkg/b:TestOnce,pkg/old:TestAncient"                 # older than 7 days: not counted
printf '%s\tconflict\tb\te\tload=1\t-\n' "$now" >>"$LOG"
printf '%s\tcheck\tb\te\tload=1\tseed:TestSeeded\treal bug, quarantined\n' "$now" >>"$LOG"
printf 'garbage line\n' >>"$LOG"
export KAAGAZ_LAND_LOG="$LOG"; cd "$ROOT"; out=$(scripts/scorecard --flaky)
echo "$out" | grep -qE '^\| pkg/a:TestFlaky \| 3 \| → its stream.s manager' || fail "flaky: TestFlaky not 3 and marked: $out"
echo "$out" | grep -qE '^\| pkg/c:TestTwice \| 2 \| *\|$' || fail "flaky: TestTwice not 2, unmarked: $out"
echo "$out" | grep -qE '^\| pkg/b:TestOnce \| 1 \|' || fail "flaky: TestOnce: $out"
echo "$out" | grep -q TestAncient && fail "flaky: an entry older than 7 days counted: $out"
echo "$out" | grep -q 'real bug, quarantined' || fail "flaky: note lost: $out"
echo "$out" | grep -q 'rebase conflicts: 1' || fail "flaky: conflicts not counted: $out"
[ "$(echo "$out" | grep -n 'TestFlaky\|TestTwice\|TestOnce' | head -1 | grep -c TestFlaky)" = 1 ] || fail "flaky: not highest first: $out"
# without the override it reads the shared git dir of the repository it runs in
unset KAAGAZ_LAND_LOG; out=$(cd "$W" && python3 "$ROOT/scripts/scorecard" --flaky)
echo "$out" | grep -q "log \`$(cd "$M" && pwd -P)/.git/kaagaz-land-failures.log\`" || fail "flaky: default log is not in the shared git dir: $out"
export KAAGAZ_LAND_LOG="$LOG"
rm -f "$LOG"; scripts/scorecard --flaky | grep -q 'No failing test recorded' || fail "flaky: empty log"
echo "land_faillog_test: ok"
