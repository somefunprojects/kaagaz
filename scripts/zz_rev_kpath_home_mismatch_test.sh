#!/usr/bin/env bash
# Reviewer test (kpath): the caller's rm-guard entry is recognised only by the text "$HOME/.claude/rm-guard/", so a
# guarded caller whose HOME does not spell the same path is stripped of its guard (promise: never dropped when the
# caller had it):
#   1. HOME changed for the call (a fake or sandboxed HOME, sudo -H...) while PATH keeps the real home's guard;
#   2. HOME with a trailing slash and two guard folders (the fallback refuses to guess);
#   3. HOME a symlink to the home the guard path was written with, two guard folders.
set -u
K="$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)/internal/kpath.sh"
T=$(mktemp -d); trap 'rm -rf "$T"' EXIT
guard() { mkdir -p "$1/.claude/rm-guard/$2" && printf '#!/bin/sh\necho guard\n' >"$1/.claude/rm-guard/$2/rm" && chmod +x "$1/.claude/rm-guard/$2/rm"; }
kp() { HOME=$1 PATH=$2 GOROOT=/usr/local/go /bin/bash -c '. "$0" && kaagaz_path' "$K"; }
fails=0
first() { case $2 in "$3":*) ;; *) echo "FAIL $1: guard $3 not first: $2"; fails=$((fails + 1)) ;; esac; }
R="$T/real" && guard "$R" abc && mkdir -p "$T/fake"
first "1 (other HOME)" "$(kp "$T/fake" "$R/.claude/rm-guard/abc:/usr/bin:/bin")" "$R/.claude/rm-guard/abc"
guard "$R" two
first "2 (HOME/)" "$(kp "$R/" "$R/.claude/rm-guard/abc:/usr/bin:/bin")" "$R/.claude/rm-guard/abc"
ln -s "$R" "$T/link"
first "3 (symlinked HOME)" "$(kp "$T/link" "$R/.claude/rm-guard/abc:/usr/bin:/bin")" "$R/.claude/rm-guard/abc"
[ $fails = 0 ] && echo "ok zz_rev_kpath_home_mismatch" || exit 1
