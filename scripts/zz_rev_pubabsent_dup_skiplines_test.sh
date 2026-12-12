#!/usr/bin/env bash
# Reviewer test (mach/public-absent-scripts, round 1, SMALL):
# In a tree where a private script and its tests are dropped (the public export), scripts/scans
# prints every explicitly-called dropped test TWICE on stderr: once in `absent_gone scans`
# (`its tests not in this tree either: ... land_nextrows ...`) and a second time in `has`
# (`skipping land_nextrows_test.sh`).
set -eu
unset CHECK_LOCKED CHECK_NOLOCK CHECK_LOCK_BAIL LOCK KAAGAZ_CHECK_LOCK KAAGAZ_BTEST_LOCK KAAGAZ_LAND_LOG KAAGAZ_LAND_RUNS KAAGAZ_LAND_TREE
ROOT=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
. "$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)/internal/gitenv.sh" || exit 2
T=$(mktemp -d)
trap 'chmod -R u+w "$T" 2>/dev/null || :; rm -rf "$T" 2>/dev/null || :' EXIT
export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_SYSTEM=/dev/null GIT_AUTHOR_NAME=t GIT_AUTHOR_EMAIL=t@x GIT_COMMITTER_NAME=t GIT_COMMITTER_EMAIL=t@x
export TMPDIR="$T/tmp" GOWORK=off; mkdir -p "$TMPDIR"
export KAAGAZ_CHECK_LOCK="$TMPDIR/kaagaz-check.lock" KAAGAZ_LAND_LOG="$T/fail.log" KAAGAZ_LAND_RUNS="$T/runs.log"
case " ${GOFLAGS:-} " in *" -trimpath "*) ;; *) export GOFLAGS="${GOFLAGS:+$GOFLAGS }-trimpath" ;; esac
[ -n "${GOROOT:-}" ] || export GOROOT="$(go env GOROOT)"

R="$T/repo"
git init -q -b main "$R"
mkdir -p "$R/scripts/internal" "$R/scripts/dropcheck" "$R/scripts/clockscan"
cp "$ROOT/scripts/scans" "$R/scripts/"
cp "$ROOT/scripts/internal/absent.sh" "$ROOT/scripts/internal/gitenv.sh" "$R/scripts/internal/"
printf 'module tmp.test/dupskip\n\ngo 1.21\n' >"$R/go.mod"
printf 'package main\nfunc main() {}\n' >"$R/scripts/dropcheck/main.go"
printf 'package main\nfunc main() {}\n' >"$R/scripts/clockscan/main.go"
chmod +x "$R/scripts/scans"
(cd "$R" && git add -A && git commit -qm base)

rc=0
(cd "$R" && scripts/scans) >"$T/out" 2>"$T/err" || rc=$?
[ "$rc" -eq 0 ] || { echo "FAIL: scans exited $rc: $(cat "$T/out")"; exit 1; }

# land_nextrows (dropped with nextrows) should be reported on stderr once, not twice.
n=$(grep -cE '(^| )land_nextrows(_test\.sh)?($| )' "$T/err" || true)
if [ "$n" -ne 1 ]; then
	echo "FAIL: expected exactly 1 stderr skip line naming land_nextrows, got $n:"
	grep -E '(^| )land_nextrows(_test\.sh)?($| )' "$T/err" || true
	exit 1
fi
echo "zz_rev_pubabsent_dup_skiplines_test: ok"
