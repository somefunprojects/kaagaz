#!/usr/bin/env bash
# Reviewer test (kpath): a guarded caller whose guard entry carries a trailing slash ("…/rm-guard/abc/") gets a PATH
# spelled differently from a bare caller's ("…/rm-guard/abc"): two PATH strings, two Go test-cache keys, not one.
set -u
K="$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)/internal/kpath.sh"
T=$(mktemp -d); trap 'rm -rf "$T"' EXIT
H="$T/h" && mkdir -p "$H/.claude/rm-guard/abc" && printf '#!/bin/sh\n' >"$H/.claude/rm-guard/abc/rm" && chmod +x "$H/.claude/rm-guard/abc/rm"
kp() { HOME=$1 PATH=$2 GOROOT=/usr/local/go /bin/bash -c '. "$0" && kaagaz_path' "$K"; }
s=$(kp "$H" "$H/.claude/rm-guard/abc/:/usr/bin:/bin"); b=$(kp "$H" /usr/bin:/bin)
[ "$s" = "$b" ] || { echo "FAIL: slash caller $s"; echo "      bare caller  $b"; exit 1; }
echo "ok zz_rev_kpath_trailing_slash"
