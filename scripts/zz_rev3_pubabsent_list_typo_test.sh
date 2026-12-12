#!/usr/bin/env bash
# Reviewer test (mach/public-absent-scripts, round 3, SMALL):
# Both scripts/absent_test.sh (case 5) and scripts/scans (top loop) use `absent_kept "$f"` when a
# path in scripts/public-private-tests.txt does not exist on disk. On editor (or a branch of
# editor), a typo or stale path in the list is neither on disk nor on editor, so `absent_kept`
# returns true: absent_test.sh passes green and scans emits a false "kept out of this tree:
# skipping it" line on editor itself while exiting 0.
# Fix (swap): swap `absent_kept "$f"` to `! absent_editor >/dev/null` in both places.
set -eu
unset CHECK_LOCKED CHECK_NOLOCK CHECK_LOCK_BAIL LOCK KAAGAZ_CHECK_LOCK KAAGAZ_BTEST_LOCK KAAGAZ_LAND_LOG KAAGAZ_LAND_RUNS KAAGAZ_LAND_TREE
ROOT=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
. "$ROOT/scripts/internal/gitenv.sh" || exit 2
T=$(mktemp -d)
trap 'chmod -R u+w "$T" 2>/dev/null || :; rm -rf "$T" 2>/dev/null || :' EXIT
export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_SYSTEM=/dev/null GIT_AUTHOR_NAME=t GIT_AUTHOR_EMAIL=t@x GIT_COMMITTER_NAME=t GIT_COMMITTER_EMAIL=t@x
export TMPDIR="$T/tmp" GOWORK=off; mkdir -p "$TMPDIR"
export KAAGAZ_CHECK_LOCK="$TMPDIR/kaagaz-check.lock" KAAGAZ_LAND_LOG="$T/fail.log" KAAGAZ_LAND_RUNS="$T/runs.log"
case " ${GOFLAGS:-} " in *" -trimpath "*) ;; *) export GOFLAGS="${GOFLAGS:+$GOFLAGS }-trimpath" ;; esac
[ -n "${GOROOT:-}" ] || export GOROOT="$(go env GOROOT)"
fails=0
bad() { echo "FAIL: $*"; fails=$((fails + 1)); }

R="$T/repo"
git init -q -b editor "$R"
mkdir -p "$R/scripts/internal" "$R/scripts/dropcheck" "$R/scripts/clockscan"
cp "$ROOT/scripts/scans" "$ROOT/scripts/absent_test.sh" "$R/scripts/"
cp "$ROOT/scripts/internal/absent.sh" "$ROOT/scripts/internal/gitenv.sh" "$R/scripts/internal/"
printf 'module tmp.test/listtypo\n\ngo 1.21\n' >"$R/go.mod"
printf 'package main\nfunc main() {}\n' >"$R/scripts/dropcheck/main.go"
printf 'package main\nfunc main() {}\n' >"$R/scripts/clockscan/main.go"
for n in $(bash -c '. "$1/scripts/internal/absent.sh"; echo "$ABSENT_PRIVATE"' _ "$ROOT"); do
	printf '#!/bin/sh\nexit 0\n' >"$R/scripts/$n"
	chmod +x "$R/scripts/$n"
done
printf 'scripts/zz_rev_typo_nonexistent_test.sh\n' >"$R/scripts/public-private-tests.txt"
chmod +x "$R/scripts/scans" "$R/scripts/absent_test.sh"
(cd "$R" && git add -A && git commit -qm base)

# a. absent_test.sh must fail on a listed path that does not exist when editor is present.
rc=0
(cd "$R" && scripts/absent_test.sh) >"$T/a.out" 2>"$T/a.err" || rc=$?
[ "$rc" -ne 0 ] || bad "a. absent_test.sh passed with typo entry scripts/zz_rev_typo_nonexistent_test.sh on editor"

# b. scans must fail on a listed path that does not exist when editor is present, not skip it.
rc=0
(cd "$R" && scripts/scans) >"$T/b.out" 2>"$T/b.err" || rc=$?
if [ "$rc" -eq 0 ] || grep -q 'zz_rev_typo_nonexistent_test\.sh is kept out of this tree' "$T/b.err"; then
	bad "b. scans exited $rc and stderr had: $(grep zz_rev_typo "$T/b.err" || true)"
fi

[ "$fails" -eq 0 ] || exit 1
echo "zz_rev3_pubabsent_list_typo_test: ok"
