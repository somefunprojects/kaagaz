#!/usr/bin/env bash
# scripts/scans: a diff whose only paths under the gate are data lists runs the real lists' readers, not the self-tests.
# Throwaway repositories and a stand-in `go`; no real Go tests or locks run.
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
stub claim
stub land_pinned
stub linux_sweep
stub guards
stub zz_rev_serialcache_lists
chmod +x scripts/scans scripts/check scripts/*_test.sh
printf '*.txt text\n' >.gitattributes
printf '# known reds\n' >notes/linux-known-reds.txt
printf 'pkg TestA\n' >scripts/check.serial
printf 'pkg a\n' >scripts/guards.txt
printf 'package p\n' >prod.go
git add -A && git commit -q -m base
STAMP="$R/.git/kaagaz-scans-all.stamp"
run_scans() {
	rm -f "$T/ran"; rc=0
	(cd "$R" && env SCANS_NOW="2026-12-14 08:30" scripts/scans </dev/null) >"$T/out" 2>"$T/err" || rc=$?
}
ran_has() { [ -f "$T/ran" ] && grep -qE "^$1( |$)" "$T/ran"; }
case_() { # case_ NAME FILE...: a branch from editor appending a line to each FILE, today's stamp
	git checkout -q -B "$1" editor; shift
	for f; do printf 'x\n' >>"$f"; done
	git add -A && git commit -q -m "$*"
	printf '2026-12-14\n' >"$STAMP"
	run_scans
}
# 1. check.serial alone: tree steps, no self-test, the one line, exit 0, stamp untouched.
case_ c1 scripts/check.serial
[ $rc = 0 ] || fail "1 exit $rc: $(cat "$T/err")"
for s in dropcheck clockscan absent; do ran_has "$s" || fail "1 tree step $s did not run"; done
for s in claim land_pinned linux_sweep guards; do ran_has "$s" && fail "1 self-test $s ran for check.serial alone: $(cat "$T/err")"; done
grep -q '^scans: data lists only' "$T/err" || fail "1 no data-list line: $(cat "$T/err")"
ran_has zz_rev_serialcache_lists || fail "1 check.serial's reader zz_rev_serialcache_lists did not run: $(cat "$T/ran" 2>/dev/null)"
grep -q 'running all shell self-tests' "$T/err" && fail "1 said running all"
[ "$(cat "$STAMP")" = 2026-12-14 ] || fail "1 stamp changed"
# 2. linux-known-reds alone: linux_sweep runs, nothing else.
case_ c2 notes/linux-known-reds.txt
[ $rc = 0 ] || fail "2 exit $rc: $(cat "$T/err")"
ran_has linux_sweep || fail "2 linux_sweep did not run: $(cat "$T/ran" 2>/dev/null)"
ran_has claim && fail "2 claim ran"
# 3. guards.txt and check.serial: guards runs.
case_ c3 scripts/guards.txt scripts/check.serial
ran_has guards || fail "3 guards did not run"
ran_has claim && fail "3 claim ran"
# 4. A list and a script test: the gate opens as before.
case_ c4 scripts/check.serial scripts/claim_test.sh
ran_has claim || fail "4 claim did not run with a script test beside the list"
grep -q 'data lists only' "$T/err" && fail "4 took the data-list path"
# 5. A list and an unknown data-looking file: the gate opens as before.
case_ c5 scripts/check.serial scripts/check.other
ran_has claim || fail "5 claim did not run with an unknown file beside the list"
# 6. .gitattributes and a list: the gate opens as before.
case_ c6 scripts/check.serial .gitattributes
ran_has claim || fail "6 claim did not run with .gitattributes beside the list"
# 7. A list alone on a stamp-due day: the daily all-run wins.
case_ c7 scripts/check.serial
printf '2026-12-13\n' >"$STAMP"; run_scans
ran_has claim || fail "7 daily all-run did not run"
[ "$(cat "$STAMP")" = 2026-12-14 ] || fail "7 the all-run did not stamp"
echo "scans_datalist_test: ok"
