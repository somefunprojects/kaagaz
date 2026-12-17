#!/usr/bin/env bash
# Reviewer test (kpath): an ssh caller with a bare PATH (/usr/bin:/bin, no go) runs scripts/check. check computes
# GOROOT with `go env GOROOT` BEFORE it sets kaagaz_path's PATH, so go is not found, GOROOT is exported EMPTY, and
# -trimpath test binaries see runtime.GOROOT()=="" (the tests the GOROOT line exists for break), and the
# environment differs from a caller with go on PATH (GOROOT=/usr/local/go): two cache keys, not one.
# Runs `scripts/check goenv /usr/bin/env` in a throwaway copy with a fake HOME; needs go at /usr/local/go.
set -u
ROOT=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
[ -x /usr/local/go/bin/go ] || { echo "skip: no /usr/local/go/bin/go"; exit 0; }
T=$(mktemp -d); trap 'rm -rf "$T"' EXIT
mkdir -p "$T/repo/scripts/internal" "$T/home"
cp "$ROOT/scripts/check" "$T/repo/scripts/"; cp "$ROOT/scripts/internal/gitenv.sh" "$ROOT/scripts/internal/kpath.sh" "$T/repo/scripts/internal/"
run() { (cd "$T/repo" && env -u GOROOT HOME="$T/home" PATH="$1" scripts/check goenv /usr/bin/env 2>"$T/err") | grep -E '^(GOROOT|PATH)='; }
bare=$(run /usr/bin:/bin)
withgo=$(run /usr/local/go/bin:/usr/bin:/bin)
fails=0
case $bare in *"GOROOT=/usr/local/go"*) ;; *) echo "FAIL: bare caller: check's GOROOT is not /usr/local/go: $(echo "$bare" | grep GOROOT) ($(cat "$T/err"))"; fails=1 ;; esac
[ "$bare" = "$withgo" ] || { echo "FAIL: bare and go-on-PATH callers get different environments:"; echo " bare:   $bare"; echo " withgo: $withgo"; fails=1; }
[ $fails = 0 ] && echo "ok zz_rev_kpath_bare_goroot" || exit 1
