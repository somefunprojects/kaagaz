#!/usr/bin/env bash
# Self-contained test of scripts/scans' single self-test gate, daily stamp in the shared git
# common dir, and SCANS_NOW / SCANS_ALL hooks. Throwaway repositories and a stand-in `go`;
# no real Go tests or locks run.
set -eu
unset CHECK_LOCKED CHECK_NOLOCK LOCK KAAGAZ_CHECK_LOCK SCANS_ALL SCANS_NOW FULLTIER_WT FULLTIER_SHA FULLTIER_DEADLINE FULLTIER_POLL CHECK_KNOWN_SKIP
ROOT=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
. "$ROOT/scripts/internal/gitenv.sh" || exit 2
T=$(mktemp -d)
trap 'chmod -R u+w "$T" 2>/dev/null || :; rm -rf "$T" 2>/dev/null || :' EXIT
fail() { echo "FAIL: $*"; exit 1; }
export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_SYSTEM=/dev/null GIT_AUTHOR_NAME=t GIT_AUTHOR_EMAIL=t@x GIT_COMMITTER_NAME=t GIT_COMMITTER_EMAIL=t@x
export TMPDIR="$T/tmp"
mkdir -p "$TMPDIR" "$T/bin"
cat >"$T/bin/go" <<EOF
#!/bin/sh
case "\${2:-}" in
./scripts/dropcheck) echo dropcheck >>"$T/ran"; [ ! -f "$T/fail-dropcheck" ] || { echo "dropcheck fail"; exit 1; } ;;
./scripts/clockscan) echo clockscan >>"$T/ran" ;;
esac
exit 0
EOF
chmod +x "$T/bin/go"
export PATH="$T/bin:$PATH"

R="$T/repo"
git init -q -b editor "$R"
cd "$R"
mkdir -p scripts/internal notes
cp "$ROOT/scripts/scans" "$ROOT/scripts/check" scripts/
cp "$ROOT/scripts/internal/gitenv.sh" "$ROOT/scripts/internal/lock.sh" scripts/internal/
# Populate no-op stubs for every explicit test scans names so has() skips nothing as absent here.
for t in $(grep -oE 'scripts/[A-Za-z0-9_]+_test\.sh' "$ROOT/scripts/scans" | sort -u) \
	scripts/zz_nightlyrev3_fetchcap_test.sh scripts/zz_nightlyrev3_knownmask_test.sh scripts/zz_rev_landgit_a_test.sh; do
	printf '#!/bin/sh\nexit 0\n' >"$t"
done
printf '#!/bin/sh\necho absent >>"%s/ran"\n' "$T" >scripts/absent_test.sh
stub() {
	cat >"scripts/$1_test.sh" <<EOF
#!/bin/sh
echo "$1 all=\${SCANS_ALL:-} now=\${SCANS_NOW:-}" >>"$T/ran"
[ ! -f "$T/fail-$1" ]
EOF
}
stub claim
stub land_pinned
stub zz_rev_failfast_a
stub tidy_worktrees
stub linux_sweep
chmod +x scripts/scans scripts/check scripts/*_test.sh
printf '*.txt text\n' >.gitattributes
printf '# known reds\n' >notes/linux-known-reds.txt
printf 'package p\n' >prod.go
git add -A && git commit -q -m base
STAMP="$R/.git/kaagaz-scans-all.stamp"

run_scans() {
	local dir=$1; shift
	rm -f "$T/ran"
	rc=0
	(cd "$dir" && "$@" scripts/scans </dev/null) >"$T/out" 2>"$T/err" || rc=$?
}
ran_has() { [ -f "$T/ran" ] && grep -qE "^$1( |$)" "$T/ran"; }

# 1. Product-only diff with a current stamp: tree steps run, self-tests skipped with exact stderr line.
git checkout -q -b prod
printf '// change\n' >>prod.go && git commit -q -am "product only"
printf '2026-12-14\n' >"$STAMP"
run_scans "$R" env SCANS_NOW="2026-12-14 08:30"
[ $rc = 0 ] || fail "1 product-only: exit $rc: $(cat "$T/out" "$T/err")"
for s in dropcheck clockscan absent; do ran_has "$s" || fail "1 tree step $s did not run"; done
grep -q '^scans: nocache   ok' "$T/out" || fail "1 nocache did not run: $(cat "$T/out")"
for s in claim land_pinned zz_rev_failfast_a tidy_worktrees linux_sweep; do
	ran_has "$s" && fail "1 self-test $s ran on product-only diff"
done
grep -qx 'scans: shell self-tests skipped (no change under scripts/, .gitattributes, notes/linux-known-reds.txt; all ran 2026-12-14)' "$T/err" ||
	fail "1 wrong stderr: $(cat "$T/err")"

# 1b. A failing tree step still fails scans when the self-test gate is shut.
touch "$T/fail-dropcheck"
run_scans "$R" env SCANS_NOW="2026-12-14 08:30"
rm -f "$T/fail-dropcheck"
[ $rc = 1 ] || fail "1b failing tree step: exit $rc, want 1"
ran_has claim && fail "1b self-test ran with shut gate"

# 2. Diff under scripts/ (a script test): the ungated self-tests run; a narrow gate whose own paths
#    are untouched stays shut (front, 2026-12-14: only the all-run opens them all).
git checkout -q -b chg-script editor
printf '# edited\n' >>scripts/claim_test.sh && git commit -q -am "edit test"
printf '2026-12-14\n' >"$STAMP"
run_scans "$R" env SCANS_NOW="2026-12-14 08:30"
[ $rc = 0 ] || fail "2 scripts diff: exit $rc: $(cat "$T/out" "$T/err")"
for s in claim linux_sweep; do
	ran_has "$s" || fail "2 scripts diff: $s did not run: $(cat "$T/ran")"
done
for s in land_pinned zz_rev_failfast_a; do
	ran_has "$s" && fail "2 scripts diff: narrow-gated $s ran though its paths are untouched"
done
grep -q '^scans: running all shell self-tests (changes under scripts/' "$T/err" || fail "2 stderr why missing: $(cat "$T/err")"

# 3. .gitattributes diff: the ungated self-tests run (no narrow gate lists .gitattributes, as before the gate).
git checkout -q -b chg-attr editor
printf '*.md text\n' >>.gitattributes && git commit -q -am "edit attr"
printf '2026-12-14\n' >"$STAMP"
run_scans "$R" env SCANS_NOW="2026-12-14 08:30"
[ $rc = 0 ] || fail "3 attr diff: exit $rc"
for s in claim linux_sweep; do
	ran_has "$s" || fail "3 attr diff: $s did not run"
done

# 4. notes/linux-known-reds.txt diff: all run (specifically linux_sweep_test).
git checkout -q -b chg-known editor
printf 'pkg TestFoo\n' >>notes/linux-known-reds.txt && git commit -q -am "edit known reds"
printf '2026-12-14\n' >"$STAMP"
run_scans "$R" env SCANS_NOW="2026-12-14 08:30"
[ $rc = 0 ] || fail "4 known-reds diff: exit $rc"
ran_has linux_sweep || fail "4 known-reds diff: linux_sweep did not run"

# 5. SCANS_ALL=1 on product-only diff with current stamp: all run, SCANS_ALL/SCANS_NOW not leaked to children.
git checkout -q prod
printf '2026-12-14\n' >"$STAMP"
run_scans "$R" env SCANS_ALL=1 SCANS_NOW="2026-12-14 08:30"
[ $rc = 0 ] || fail "5 SCANS_ALL=1: exit $rc"
for s in claim land_pinned zz_rev_failfast_a tidy_worktrees linux_sweep; do
	ran_has "$s" || fail "5 SCANS_ALL=1: $s did not run"
done
grep -q '^scans: running all shell self-tests (SCANS_ALL=1)' "$T/err" || fail "5 stderr why missing: $(cat "$T/err")"
grep -qx 'claim all= now=' "$T/ran" || fail "5 SCANS_ALL or SCANS_NOW leaked to child: $(cat "$T/ran")"

# 6. Stamp missing after 04:00: all run and stamp is written on pass (atomically, no temp files left).
rm -f "$STAMP"
run_scans "$R" env SCANS_NOW="2026-12-14 04:01"
[ $rc = 0 ] || fail "6 missing stamp: exit $rc"
ran_has claim && ran_has land_pinned || fail "6 missing stamp: self-tests did not run"
[ "$(cat "$STAMP" 2>/dev/null || true)" = "2026-12-14" ] || fail "6 missing stamp: stamp=$(cat "$STAMP" 2>/dev/null || echo missing)"
ls "$R/.git/kaagaz-scans-all.stamp.tmp."* >/dev/null 2>&1 && fail "6 leftover stamp temp file"

# 7. Stamp yesterday's after 04:00: all run and stamp updated to today on pass.
printf '2026-12-13\n' >"$STAMP"
run_scans "$R" env SCANS_NOW="2026-12-14 04:01"
[ $rc = 0 ] || fail "7 stale stamp after 04:00: exit $rc"
ran_has claim && ran_has zz_rev_failfast_a || fail "7 stale stamp after 04:00: self-tests did not run"
[ "$(cat "$STAMP")" = "2026-12-14" ] || fail "7 stale stamp not updated: $(cat "$STAMP")"

# 8. Stamp yesterday's and a failing self-test: exit 1, stamp NOT updated.
printf '2026-12-13\n' >"$STAMP"
touch "$T/fail-claim"
run_scans "$R" env SCANS_NOW="2026-12-14 08:30"
rm -f "$T/fail-claim"
[ $rc = 1 ] || fail "8 failing self-test: exit $rc, want 1"
[ "$(cat "$STAMP")" = "2026-12-13" ] || fail "8 failing self-test overwrote stamp: $(cat "$STAMP")"

# 9. Before 04:00 with a stale stamp: skipped; at 04:01: runs. Also @EPOCH with TZ=Asia/Kolkata.
printf '2026-12-13\n' >"$STAMP"
run_scans "$R" env SCANS_NOW="2026-12-14 03:59"
[ $rc = 0 ] || fail "9a 03:59: exit $rc"
ran_has claim && fail "9a 03:59 stale stamp ran self-tests"
grep -qx 'scans: shell self-tests skipped (no change under scripts/, .gitattributes, notes/linux-known-reds.txt; all ran 2026-12-13)' "$T/err" ||
	fail "9a 03:59 stderr: $(cat "$T/err")"
# 2026-12-13 22:29:00 UTC = 2026-12-14 03:59:00 IST; 22:31:00 UTC = 2026-12-14 04:01:00 IST
ep0359=$(TZ=UTC date -j -f '%Y-%m-%d %H:%M:%S' '2026-12-13 22:29:00' +%s 2>/dev/null || date -u -d '2026-12-13 22:29:00' +%s)
ep0401=$((ep0359 + 120))
run_scans "$R" env TZ=Asia/Kolkata SCANS_NOW="@$ep0359"
[ $rc = 0 ] && ! ran_has claim || fail "9b @epoch 03:59 IST should skip"
run_scans "$R" env TZ=Asia/Kolkata SCANS_NOW="@$ep0401"
[ $rc = 0 ] && ran_has claim && [ "$(cat "$STAMP")" = "2026-12-14" ] || fail "9c @epoch 04:01 IST should run and stamp 2026-12-14 (got $(cat "$STAMP"))"

# 10. Linked worktree writes stamp to the shared git common dir, never its private gitdir.
git worktree add -q -b wt-prod "$T/wt" editor
(cd "$T/wt" && printf '// wt\n' >>prod.go && git commit -q -am "wt prod")
wt_gitdir=$(git -C "$T/wt" rev-parse --git-dir)
rm -f "$STAMP" "$wt_gitdir/kaagaz-scans-all.stamp"
run_scans "$T/wt" env SCANS_NOW="2026-12-14 09:00"
[ $rc = 0 ] && ran_has claim || fail "10 worktree: did not run"
[ "$(cat "$STAMP" 2>/dev/null || true)" = "2026-12-14" ] || fail "10 worktree: stamp not in common dir"
[ ! -e "$wt_gitdir/kaagaz-scans-all.stamp" ] || fail "10 worktree: stamp written in private gitdir $wt_gitdir"
# Main checkout sees the stamp written by the worktree and skips.
run_scans "$R" env SCANS_NOW="2026-12-14 09:05"
[ $rc = 0 ] && ! ran_has claim || fail "10 main did not see worktree's shared stamp"

# 11. Old branch behind editor does NOT consume the shared stamp.
git checkout -q editor
printf '// newer on editor\n' >>prod.go && git commit -q -am "editor advances"
rm -f "$STAMP"
run_scans "$T/wt" env SCANS_NOW="2026-12-14 10:00"
[ $rc = 0 ] && ran_has claim || fail "11 old branch: did not run"
[ ! -e "$STAMP" ] || fail "11 old branch behind editor wrote shared stamp: $(cat "$STAMP")"

# 12. --only and nocache behave as before; --only never writes the stamp.
rm -f "$STAMP"
run_scans "$R" env SCANS_NOW="2026-12-14 10:00"
[ "$(cat "$STAMP")" = "2026-12-14" ] || fail "12 setup: editor did not write stamp"
rm -f "$T/ran"
rc=0; out=$(cd "$R" && SCANS_NOW="2026-12-14 10:00" scripts/scans --only claim </dev/null 2>&1) || rc=$?
[ $rc = 0 ] && ran_has claim && ! ran_has land_pinned || fail "12a --only claim: rc=$rc out=$out"
rm -f "$STAMP"
rc=0; out=$(cd "$R" && SCANS_NOW="2026-12-14 10:00" scripts/scans --only nocache </dev/null 2>&1) || rc=$?
[ $rc = 0 ] && [ ! -e "$STAMP" ] || fail "12b --only nocache wrote stamp or failed: rc=$rc"
rc=0; out=$(cd "$R" && scripts/scans nocache 2>&1) || rc=$?
[ $rc = 0 ] && grep -qx 'no test reads what the cache cannot see, by this tripwire' <<<"$out" || fail "12c scans nocache: rc=$rc out=$out"

# 13. No editor branch (noeditor=1): runs all self-tests and writes no stamp.
R2="$T/noed"
git init -q -b main "$R2"
mkdir -p "$R2/scripts/internal"
cp "$ROOT/scripts/scans" "$R2/scripts/"
cp "$ROOT/scripts/internal/gitenv.sh" "$R2/scripts/internal/"
cp "$R/scripts/claim_test.sh" "$R2/scripts/"
chmod +x "$R2/scripts/scans" "$R2/scripts/claim_test.sh"
(cd "$R2" && git add -A && git commit -q -m base)
run_scans "$R2" env SCANS_NOW="2026-12-14 10:00"
[ $rc = 0 ] && ran_has claim || fail "13 noeditor: did not run"
[ ! -e "$R2/.git/kaagaz-scans-all.stamp" ] || fail "13 noeditor wrote stamp"

# 14. scripts/check full does not run scripts/scans (as on editor; the daily stamp carries the all-run).
C="$T/chk"
git init -q -b editor "$C"
mkdir -p "$C/scripts/internal"
cp "$ROOT/scripts/check" "$C/scripts/"
cp "$ROOT/scripts/internal/gitenv.sh" "$ROOT/scripts/internal/lock.sh" "$C/scripts/internal/"
printf '#!/bin/sh\necho ran >"%s/check-scans.ran"\nexit 1\n' "$T" >"$C/scripts/scans"
chmod +x "$C/scripts/check" "$C/scripts/scans"
(cd "$C" && git add -A && git commit -q -m base)
out=$(cd "$C" && CHECK_NOLOCK=1 scripts/check full 2>&1) || true
[ ! -e "$T/check-scans.ran" ] || fail "14 check full invoked scripts/scans"

echo "scans_gate_test: ok"
