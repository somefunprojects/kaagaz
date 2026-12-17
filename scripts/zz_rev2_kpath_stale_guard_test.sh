#!/usr/bin/env bash
# Reviewer test (kpath, round 2): kaagaz_path takes the FIRST PATH entry spelled */.claude/rm-guard/?* as the guard
# without asking whether it holds an rm. A stale entry (the guard folder of an older Claude Code, removed; a
# long-lived shell inherited it) ahead of the live one:
#   1. the caller's live guard (its rm, the one it really ran) is dropped: rm under kaagaz_path is not the guard;
#   2. a caller whose only entry is stale gets the dead folder first, while a bare caller with the same HOME gets
#      the one live guard: two PATHs (two test-cache keys), and that caller runs check with no guard at all.
set -u
K="$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)/internal/kpath.sh"
T=$(mktemp -d); trap 'rm -rf "$T"' EXIT
guard() { mkdir -p "$1/.claude/rm-guard/$2" && printf '#!/bin/sh\necho guard\n' >"$1/.claude/rm-guard/$2/rm" && chmod +x "$1/.claude/rm-guard/$2/rm"; }
kp() { HOME=$1 PATH=$2 GOROOT=/usr/local/go /bin/bash -c '. "$0" && kaagaz_path' "$K"; }
fails=0
H="$T/h" && guard "$H" live
stale="$H/.claude/rm-guard/old" # no such folder
p=$(kp "$H" "$stale:$H/.claude/rm-guard/live:/usr/bin:/bin")
[ "$(PATH=$p rm 2>/dev/null)" = guard ] || { echo "FAIL 1: the caller's live guard dropped: $p"; fails=$((fails + 1)); }
s=$(kp "$H" "$stale:/usr/bin:/bin"); b=$(kp "$H" /usr/bin:/bin)
[ "$s" = "$b" ] || { echo "FAIL 2: stale-entry caller $s"; echo "        bare caller        $b"; fails=$((fails + 1)); }
[ $fails = 0 ] && echo "ok zz_rev2_kpath_stale_guard" || exit 1
