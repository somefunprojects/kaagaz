#!/usr/bin/env bash
# Reviewer test (kpath, round 2): ${d%/} strips ONE trailing slash, so a guard entry spelled "…/rm-guard/abc//"
# (a "$DIR/" join where DIR already ends in a slash) keeps one, "…/rm-guard/abc/", and differs from a bare caller's
# "…/rm-guard/abc": two PATH strings, two Go test-cache keys.
set -u
K="$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)/internal/kpath.sh"
T=$(mktemp -d); trap 'rm -rf "$T"' EXIT
H="$T/h" && mkdir -p "$H/.claude/rm-guard/abc" && printf '#!/bin/sh\n' >"$H/.claude/rm-guard/abc/rm" && chmod +x "$H/.claude/rm-guard/abc/rm"
kp() { HOME=$1 PATH=$2 GOROOT=/usr/local/go /bin/bash -c '. "$0" && kaagaz_path' "$K"; }
s=$(kp "$H" "$H/.claude/rm-guard/abc//:/usr/bin:/bin"); b=$(kp "$H" /usr/bin:/bin)
[ "$s" = "$b" ] || { echo "FAIL: double-slash caller $s"; echo "      bare caller         $b"; exit 1; }
echo "ok zz_rev2_kpath_double_slash"
