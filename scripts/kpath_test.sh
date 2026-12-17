#!/usr/bin/env bash
# kaagaz_path (scripts/internal/kpath.sh): one PATH for check and fulltier whoever calls them. A fake HOME each case;
# touches nothing real.
set -eu
K="$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)/internal/kpath.sh"
T=$(mktemp -d)
trap 'rm -rf "$T"' EXIT
fail() { echo "FAIL: $*"; exit 1; }
guard() { mkdir -p "$1/.claude/rm-guard/$2" && printf '#!/bin/sh\necho guard\n' >"$1/.claude/rm-guard/$2/rm" && chmod +x "$1/.claude/rm-guard/$2/rm"; }
kp() { HOME=$1 PATH=$2 GOROOT=/usr/local/go /bin/bash -c '. "$0" && kaagaz_path' "$K"; }
FIXED="/usr/local/go/bin:HOME/go/bin:/opt/homebrew/bin:/usr/local/bin:/usr/bin:/bin:/usr/sbin:/sbin"

# 1: a guarded caller and a bare caller (ssh: no guard on PATH) get the same PATH, the guard first.
H="$T/h1" && guard "$H" abc
g=$(kp "$H" "$H/.claude/rm-guard/abc:/opt/homebrew/bin:/usr/bin:/bin")
b=$(kp "$H" "/usr/bin:/bin")
[ "$g" = "$b" ] || fail "guarded $g, bare $b"
[ "$g" = "$H/.claude/rm-guard/abc:${FIXED/HOME/$H}" ] || fail "guarded: $g"

# 2: no guard folder: the fixed list.
H="$T/h2" && mkdir -p "$H"
[ "$(kp "$H" /usr/bin:/bin)" = "${FIXED/HOME/$H}" ] || fail "no guard: $(kp "$H" /usr/bin:/bin)"

# 3: two guard folders and a bare caller: the fixed list, never a guess; a guarded caller still gets its own.
H="$T/h3" && guard "$H" one && guard "$H" two
[ "$(kp "$H" /usr/bin:/bin)" = "${FIXED/HOME/$H}" ] || fail "two guards, bare: $(kp "$H" /usr/bin:/bin)"
[ "$(kp "$H" "$H/.claude/rm-guard/two:/usr/bin")" = "$H/.claude/rm-guard/two:${FIXED/HOME/$H}" ] || fail "two guards, guarded"

# 4: the rm guard is the rm found first, as go test's children would find it.
H="$T/h1"
[ "$(PATH=$(kp "$H" /usr/bin:/bin) rm)" = guard ] || fail "rm under kaagaz_path is not the guard"
echo "ok kpath"
