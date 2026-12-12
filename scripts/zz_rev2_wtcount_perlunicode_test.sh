#!/usr/bin/env bash
# Reviewer round-2 failing test for scripts/land's worktree-count warning (wt_warn, one perl pass):
# land's comment promises "perl compares and prints bytes, so a name that is not UTF-8 is kept
# whatever the locale". With PERL_UNICODE in the environment (set empty it means -CSDL: STDIN/STDOUT
# decoded as UTF-8 when the locale is UTF-8, the macOS default), perl reads git's bytes through a
# :utf8 layer; the owner regex then fails on the malformed \377\376 prefix, so those 60 worktrees are
# counted as "(no prefix)" and the line names an owner that does not exist. (perl -C0 ignores it.)
# Throwaway repository; wt_warn extracted from scripts/land and run alone, as land_wtcount does.
set -u
ROOT=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
. "$ROOT/scripts/internal/gitenv.sh" || exit 2
T=$(mktemp -d)
trap 'rm -rf "$T" 2>/dev/null || :' EXIT
export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_SYSTEM=/dev/null GIT_AUTHOR_NAME=t GIT_AUTHOR_EMAIL=t@x GIT_COMMITTER_NAME=t GIT_COMMITTER_EMAIL=t@x
unset GIT_DIR GIT_WORK_TREE GIT_INDEX_FILE GIT_COMMON_DIR
fails=0
bad() { echo "FAIL [$CASE]: $*"; fails=$((fails + 1)); }

f="$T/wtwarn.sh"
sed -n '/^wt_warn() {/,/^wt_warn$/p' "$ROOT/scripts/land" >"$f"
grep -qx 'wt_warn' "$f" || { echo "FAIL: wt_warn not found in scripts/land"; exit 1; }

M="$T/main"
git init -q -b editor "$M" && git -C "$M" commit -q --allow-empty -m base || exit 2
git -C "$M" config gc.auto 0
GD=$(cd "$M/.git" && pwd -P)
fakewt() { # fakewt ID HEAD-CONTENT
	local d="$GD/worktrees/$1" p="$T/w/$1"
	mkdir -p "$d" "$p"
	printf '%s\n' "$2" >"$d/HEAD"; printf '../..\n' >"$d/commondir"; printf '%s/.git\n' "$p" >"$d/gitdir"
	printf 'gitdir: %s\n' "$d" >"$p/.git"
}
# main (editor: no prefix) + 60 on \377\376/ + 30 t3/ + 15 rv/ = 106
for i in $(seq 1 60); do fakewt "bad$i" "$(printf 'ref: refs/heads/\377\376/b')$i"; done
for i in $(seq 1 30); do fakewt "t3-$i" "ref: refs/heads/t3/a$i"; done
for i in $(seq 1 15); do fakewt "rv-$i" "ref: refs/heads/rv/r$i"; done
n=$(git -C "$M" worktree list --porcelain | grep -c '^worktree ')
[ "$n" = 106 ] || { echo "FAIL: fixture: want 106 worktrees, have $n"; exit 1; }
want=$(printf 'land: 106 worktrees (over 100): \377\376/ 60, t3/ 30, rv/ 15; remove your stale ones')

for CASE in plain 'PERL_UNICODE=' 'PERL_UNICODE=SDA'; do
	e=(); [ "$CASE" = plain ] || e=("$CASE")
	(cd "$M" && env -u PERL_UNICODE ${e[@]+"${e[@]}"} LANG=en_US.UTF-8 LC_ALL=en_US.UTF-8 bash -c ". '$f'") >"$T/out" 2>"$T/err"
	[ ! -s "$T/out" ] || bad "stdout not empty: $(cat -v "$T/out")"
	got=$(cat "$T/err")
	[ "$got" = "$want" ] || bad "want '$(printf '%s' "$want" | cat -v)', got '$(printf '%s' "$got" | cat -v)'"
done

[ $fails = 0 ] || exit 1
echo "zz_rev2_wtcount_perlunicode: a non-UTF-8 owner is kept with PERL_UNICODE set"
