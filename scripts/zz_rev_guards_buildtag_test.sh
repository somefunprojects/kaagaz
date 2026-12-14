#!/usr/bin/env bash
# Reviewer test (BIG, false ok): a guard defined only in a build-tagged-out file (`//go:build ignore`)
# matches scripts/guards's grep check, but real Go never compiles or runs it.
#   1 standalone: `a TestTaggedOut` -> go test exits 0 with `[no tests to run]`; guards reports ok.
#   2 paired:     `a TestReal TestTaggedOut` -> go test runs only TestReal and prints plain `ok`
#                 (not even `[no tests to run]`), exiting 0; guards reports ok though TestTaggedOut
#                 never ran.
# Real Go runs strictly through scripts/btest with private lock/log files (never go test directly).
set -u
unset CHECK_LOCKED CHECK_NOLOCK LOCK KAAGAZ_CHECK_LOCK KAAGAZ_BTEST_LOCK KAAGAZ_LAND_LOG KAAGAZ_LAND_RUNS BTEST_LOCKED BTEST_T0 BTEST_MAX
ROOT=$(cd "$(dirname "$0")/.." && pwd)
T=$(cd "$(mktemp -d)" && pwd -P)
trap 'rm -rf "$T"' EXIT
fails=0
bad() { echo "FAIL [$CASE]: $*" >&2; fails=$((fails + 1)); }

export TMPDIR="$T/tmp" GOWORK=off BTEST_FULL_POLL=1
mkdir -p "$TMPDIR" "$T/scripts" "$T/a"
export KAAGAZ_CHECK_LOCK="$TMPDIR/kaagaz-check.lock"
export KAAGAZ_BTEST_LOCK="$TMPDIR/kaagaz-btest.lock"
export KAAGAZ_LAND_RUNS="$T/runs.log"
case " ${GOFLAGS:-} " in *" -trimpath "*) ;; *) export GOFLAGS="${GOFLAGS:+$GOFLAGS }-trimpath" ;; esac
[ -n "${GOROOT:-}" ] || export GOROOT="$(go env GOROOT)"

cp "$ROOT/scripts/guards" "$T/scripts/guards"
export GUARDS_BTEST="$ROOT/scripts/btest"

printf 'module example.com/scratch\n\ngo 1.22\n' >"$T/go.mod"
cat >"$T/a/a_test.go" <<'EOF'
package a

import "testing"

func TestReal(t *testing.T) {}
EOF
cat >"$T/a/ignored_test.go" <<'EOF'
//go:build ignore

package a

import "testing"

func TestTaggedOut(t *testing.T) {}
EOF

CASE=standalone-tagged-out
printf 'a TestTaggedOut\n' >"$T/scripts/guards.txt"
out=$("$T/scripts/guards" 2>&1)
rc=$?
[ "$rc" -ne 0 ] || bad "exit 0 when only listed test is build-tagged out: $out"
grep -q '^guards: a ok$' <<<"$out" && bad "reported 'guards: a ok' for build-tagged-out test: $out"

CASE=paired-tagged-out
printf 'a TestReal TestTaggedOut\n' >"$T/scripts/guards.txt"
out=$("$T/scripts/guards" 2>&1)
rc=$?
[ "$rc" -ne 0 ] || bad "exit 0 when TestTaggedOut is paired with passing TestReal: $out"
grep -q '^guards: a ok$' <<<"$out" && bad "reported 'guards: a ok' though TestTaggedOut never ran: $out"

[ "$fails" -eq 0 ] || { echo "zz_rev_guards_buildtag_test: $fails failed"; exit 1; }
echo "zz_rev_guards_buildtag_test: PASS"
