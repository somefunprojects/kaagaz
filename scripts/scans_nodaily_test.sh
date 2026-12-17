#!/usr/bin/env bash
# Self-test: a land's check never runs the daily shell self-test pass (front 2026-12-16). scripts/land
# runs check fast with SCANS_NODAILY=1, and scans then skips the daily all-run even when its stamp is
# due (the real-tree readers, unrun, the nocache oracle and the serial lists, still run); without it (scripts/fulltier's daily mode, a hand run) the stamp-due day runs all and stamps.
# Throwaway repository, stand-in go and self-tests (the setup of scripts/scans_gate_test.sh).
set -eu
unset CHECK_LOCKED CHECK_NOLOCK LOCK KAAGAZ_CHECK_LOCK SCANS_ALL SCANS_NOW SCANS_NODAILY FULLTIER_WT FULLTIER_SHA FULLTIER_DEADLINE FULLTIER_POLL CHECK_KNOWN_SKIP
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

stub unrun; stub zz_rev_nocache_oracle_realrepos; stub zz_rev_serialcache_lists; chmod +x scripts/*_test.sh
git add -A && git commit -q -m "the real-tree readers record their runs"
git checkout -q -b prod
printf '// change\n' >>prod.go && git commit -q -am "product only"
# 1. stamp due, SCANS_NODAILY=1: the self-tests skip, the stamp stays
printf '2026-12-13\n' >"$STAMP"
run_scans "$R" env SCANS_NODAILY=1 SCANS_NOW="2026-12-14 08:30"
[ $rc = 0 ] || fail "1 exit $rc: $(cat "$T/out" "$T/err")"
ran_has claim && fail "1 the daily all-run ran under SCANS_NODAILY=1"
ran_has dropcheck && ran_has absent || fail "1 the tree steps did not run"
for x in unrun zz_rev_nocache_oracle_realrepos zz_rev_serialcache_lists; do ran_has $x || fail "1 $x (reads the real tree) did not run in a land's check"; done
[ "$(cat "$STAMP")" = 2026-12-13 ] || fail "1 the stamp moved: $(cat "$STAMP")"
# 2. the same without it: all run, stamped
run_scans "$R" env SCANS_NOW="2026-12-14 08:30"
ran_has claim && [ "$(cat "$STAMP")" = 2026-12-14 ] || fail "2 the daily all-run did not run or stamp"
# 3. a scripts change still runs its own self-tests under SCANS_NODAILY=1 (the diff gate stands)
printf '# x\n' >>scripts/claim_test.sh && git commit -q -am "scripts change"
printf '2026-12-14\n' >"$STAMP"
run_scans "$R" env SCANS_NODAILY=1 SCANS_NOW="2026-12-14 09:00"
ran_has claim || fail "3 a scripts change ran no self-test under SCANS_NODAILY=1"
# 4. land passes it to its check
grep -q 'SCANS_NODAILY=1 scripts/check fast' "$ROOT/scripts/land" || fail "4 scripts/land does not give its check SCANS_NODAILY=1"
echo "scans_nodaily_test: ok"
