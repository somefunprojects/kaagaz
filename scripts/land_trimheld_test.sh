#!/usr/bin/env bash
# Self-test: scripts/land trims the Go cache to its cap under its own lock, before it gives the lock
# away (scripts/tidy --trim-cache --held), so a busy day cannot skip the trim; and the trim never
# deletes while another process holds the lock.
#   1 busy      land A holds the lock while land B waits in the queue (the busy day: the old trim,
#               taken after A's lock_drop, yielded to B's ticket and was skipped). A trims anyway:
#               the oldest idle entries go, every delete made while the lock's pid is A's; nothing
#               touched in the last 2 h, no fuzz entry, no root file goes; one "tidy" run line,
#               0 s waited. B then lands and finds the cache under the cap.
#   2 waits     a land waiting behind another holder deletes nothing while it waits; once it has
#               the lock it lands and trims.
#   3 not held  tidy --trim-cache --held run while another process holds the lock (its parent is not
#               the holder), or with no lock at all, deletes nothing, says the lock is not its
#               caller's, exits 1, writes no run line, takes and leaves no lock (no fallback).
#   4 usage     --held without --trim-cache is refused.
# Throwaway repository, a stand-in Go cache (GOCACHE, checked before anything runs; no build runs),
# a private lock and logs, the real land, tidy and lock.sh, a stub check. Touches nothing real.
set -u
unset CHECK_LOCKED CHECK_NOLOCK CHECK_LOCK_BAIL LOCK KAAGAZ_CHECK_LOCK KAAGAZ_BTEST_LOCK KAAGAZ_LAND_LOG KAAGAZ_LAND_RUNS KAAGAZ_LAND_TREE LOCK_TICKET LOCK_ARRIVAL LAND_FOREGROUND LAND_DETACHED
ROOT=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
. "$ROOT/scripts/internal/gitenv.sh" || exit 2
. "$ROOT/scripts/internal/absent.sh" || exit 2 # what the public tree leaves out
absent_self "$0" tidy # its subject; skipped, saying so, where that is kept out of the tree
T=$(mktemp -d)
pids=""
cleanup() { for p in $pids; do kill "$p" 2>/dev/null; done; rm -rf "$T" 2>/dev/null || :; }
trap cleanup EXIT
export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_SYSTEM=/dev/null GIT_AUTHOR_NAME=t GIT_AUTHOR_EMAIL=t@x GIT_COMMITTER_NAME=t GIT_COMMITTER_EMAIL=t@x
export TMPDIR="$T/tmp"; mkdir -p "$TMPDIR"
export KAAGAZ_CHECK_LOCK="$T/check.lock" KAAGAZ_LAND_LOG="$T/fail.log" KAAGAZ_LAND_RUNS="$T/runs.log" KAAGAZ_FULLTIER_DIR="$T/fulltier"
export LAND_LOCK_POLL=1 GOWORK=off GOFLAGS=-trimpath
export GOROOT="${GOROOT:-$(go env GOROOT)}" # before GOCACHE moves: land asks go for it only when unset
LOCKD=$KAAGAZ_CHECK_LOCK
fails=0
bad() { echo "FAIL [$CASE]: $*"; fails=$((fails + 1)); }

# The stand-in cache, and the guard: tidy finds the cache with `go env GOCACHE`.
C="$T/gocache"; export GOCACHE="$C"
mkdir -p "$C"
[ "$(go env GOCACHE)" = "$C" ] || { echo "FAIL: go env GOCACHE is $(go env GOCACHE), not the stand-in $C; nothing run"; exit 1; }
fill() { # 64 KB entries 5 h .. 10 min old, an old fuzz entry, Go's README
	rm -rf "$C"; mkdir -p "$C/00" "$C/01" "$C/fuzz/pkg"
	echo "This directory holds cached build artifacts from the Go build system." >"$C/README"
	touch -a -m -t 202001010000 "$C/README"
	local spec f m
	for spec in 00/h5:300 00/h4:240 01/h3:180 01/h2.5:150 00/m100:100 01/m10:10 fuzz/pkg/corpus:300; do
		f=${spec%%:*} m=${spec##*:}
		head -c 65536 /dev/zero >"$C/$f"
		touch -a -m -t "$(date -v-"$m"M +%Y%m%d%H%M)" "$C/$f"
	done
}
kb() { du -sk "$C" | awk '{print $1}'; }
gone() { for f; do [ ! -e "$C/$f" ] || bad "$f kept"; done; }
kept() { for f; do [ -f "$C/$f" ] || bad "$f deleted"; done; }

# rm, as tidy's xargs finds it: logs the lock's pid at every delete inside the cache, then deletes.
mkdir -p "$T/bin"
cat >"$T/bin/rm" <<EOF
#!/bin/sh
for a; do case \$a in "$C"/*) echo "\$(cat "$LOCKD/pid" 2>/dev/null || echo none)" >>"$T/rm.log"; break ;; esac; done
exec /bin/rm "\$@"
EOF
chmod +x "$T/bin/rm"
export PATH="$T/bin:$PATH"

# The repository: land, tidy and their helpers, a check that waits for $T/go (so a test can hold a
# land inside its lock), notes/NEXT.md.
M="$T/main"
git init -q -b editor "$M"
(
	cd "$M"
	mkdir -p scripts/internal notes
	cp "$ROOT/scripts/land" "$ROOT/scripts/tidy" scripts/
	cp "$ROOT/scripts/internal/lock.sh" "$ROOT/scripts/internal/gitenv.sh" scripts/internal/
	printf '#!/bin/sh\ni=0\nwhile [ ! -e "%s" ] && [ $i -lt 600 ]; do sleep 0.1; i=$((i + 1)); done\nexit 0\n' "$T/go" >scripts/check
	chmod +x scripts/check
	printf '# NEXT\n' >notes/NEXT.md
	git add -A && git commit -qm base
)
branch() { # branch NAME: a worktree with one commit of its own
	git -C "$M" worktree add -q -b "$1" "$T/$1" editor
	(cd "$T/$1" && echo "$1" >"$1.txt" && git add "$1.txt" && git commit -qm "$1")
}
land_bg() { # land_bg NAME: land it in the background; output in $T/NAME.out
	(cd "$T/$1" && exec scripts/land) >"$T/$1.out" 2>&1 </dev/null &
	eval "pid_${1//-/_}=$!"; pids="$pids $!"
}
waitfor() { # waitfor SECONDS COMMAND...: true once COMMAND is
	local i=0
	until "${@:2}"; do i=$((i + 1)); [ $i -lt $(($1 * 10)) ] || return 1; sleep 0.1; done
}
tickets() { ls "$LOCKD.q" 2>/dev/null | LC_ALL=C grep -cE '^[012][0-9]{19}\.[0-9]+$'; }
locked() { [ -s "$LOCKD/pid" ]; }
lockpid() { cat "$LOCKD/pid" 2>/dev/null; }
landpid() { sed -n 's/^land: running detached as pid \([0-9]*\).*/\1/p' "$T/$1.out" | head -1; }
landed() { git -C "$M" merge-base --is-ancestor "refs/heads/$1" editor && grep -q "($1 landed)" "$T/$1.out"; }
tidylines() { awk -F'\t' '$3 == "tidy"' "$KAAGAZ_LAND_RUNS" 2>/dev/null; }

CASE=1-busy
fill; total=$(kb); export GOCACHE_CAP_KB=$((total - 128)) # two 64 KB entries over: h5 and h4 go
rm -f "$T/go" "$T/rm.log"
branch feat-a; branch feat-b
land_bg feat-a
waitfor 30 locked || bad "land A never took the lock: $(cat "$T/feat-a.out")"
apid=$(lockpid)
land_bg feat-b
waitfor 30 sh -c "[ \"\$(ls '$LOCKD.q' 2>/dev/null | wc -l | tr -d ' ')\" -ge 1 ]" || bad "land B never queued: $(cat "$T/feat-b.out")"
[ "$(tickets)" = 1 ] && [ "$(lockpid)" = "$apid" ] || bad "want A holding, B queued: lock $(lockpid), tickets $(tickets)"
[ ! -s "$T/rm.log" ] || bad "deleted before A's check ended: $(cat "$T/rm.log")"
touch "$T/go" # A's check passes; A lands with B's ticket live
wait "$pid_feat_a" 2>/dev/null || :
wait "$pid_feat_b" 2>/dev/null || :
landed feat-a && [ "$(landpid feat-a)" = "$apid" ] || bad "A did not land (or not as pid $apid): $(cat "$T/feat-a.out")"
landed feat-b || bad "B did not land: $(cat "$T/feat-b.out")"
grep -q 'skipped' "$T/feat-a.out" && bad "A skipped the trim: $(cat "$T/feat-a.out")"
grep -q '^land: go cache: .* -> .*trimmed oldest entries' "$T/feat-a.out" || bad "A printed no trim line: $(cat "$T/feat-a.out")"
gone 00/h5 00/h4; kept README 01/h3 01/h2.5 00/m100 01/m10 fuzz/pkg/corpus
[ -s "$T/rm.log" ] && [ -z "$(grep -vxF "$apid" "$T/rm.log")" ] || bad "a delete not under A's lock (pid $apid): $(cat "$T/rm.log" 2>&1)"
grep -q '^land: go cache: .*under the .* cap' "$T/feat-b.out" || bad "B did not find the cache under the cap: $(cat "$T/feat-b.out")"
[ "$(tidylines | wc -l | tr -d ' ')" = 2 ] || bad "want two tidy run lines (A's and B's): $(cat "$KAAGAZ_LAND_RUNS")"
IFS=$'\t' read -r _ _ k br d w h x <<<"$(tidylines | head -1)"
[ "$k $br $d $w" = "tidy feat-a --trim-cache 0" ] && [[ $h =~ ^[0-9]+$ ]] && [ -z "$x" ] || bad "A's tidy line: $(tidylines | head -1)"
# A's tidy line comes before B's landed line: written while A still held the lock.
awk -F'\t' '$3 == "tidy" && $4 == "feat-a" { t = NR } $3 == "feat-b" && $4 == "landed" { b = NR } END { exit !(t && b && t < b) }' "$KAAGAZ_LAND_RUNS" ||
	bad "A's tidy line is not before B's landing: $(cat "$KAAGAZ_LAND_RUNS")"
[ ! -e "$LOCKD" ] && [ "$(tickets)" = 0 ] || bad "lock or ticket left: $(ls -d "$LOCKD" "$LOCKD.q"/* 2>&1)"

CASE=2-waits
fill; export GOCACHE_CAP_KB=$((total - 128))
rm -f "$T/rm.log"
sleep 600 & holder=$!; pids="$pids $holder"
mkdir "$LOCKD" && echo "$holder" >"$LOCKD/pid"
branch feat-c
land_bg feat-c
waitfor 30 sh -c "[ \"\$(ls '$LOCKD.q' 2>/dev/null | wc -l | tr -d ' ')\" -ge 1 ]" || bad "land C never queued: $(cat "$T/feat-c.out")"
sleep 3 # C looks at the lock three times (LAND_LOCK_POLL=1)
[ "$(lockpid)" = "$holder" ] || bad "the holder's lock changed hands: $(lockpid)"
[ ! -s "$T/rm.log" ] || bad "deleted while another process held the lock: $(cat "$T/rm.log")"
kept 00/h5 00/h4
rm -rf "$LOCKD"; kill "$holder" 2>/dev/null; wait "$holder" 2>/dev/null
wait "$pid_feat_c" 2>/dev/null || :
landed feat-c || bad "C did not land: $(cat "$T/feat-c.out")"
gone 00/h5 00/h4; kept README 01/h3 01/m10 fuzz/pkg/corpus
cpid=$(landpid feat-c)
[ -s "$T/rm.log" ] && [ -z "$(grep -vxF "$cpid" "$T/rm.log")" ] || bad "a delete not under C's lock (pid $cpid): $(cat "$T/rm.log" 2>&1)"

CASE=3-not-held
fill; export GOCACHE_CAP_KB=1
rm -f "$T/rm.log"
sleep 600 & holder=$!; pids="$pids $holder"
mkdir "$LOCKD" && echo "$holder" >"$LOCKD/pid"
n0=$(tidylines | wc -l | tr -d ' ')
rc=0; out=$(cd "$M" && scripts/tidy --trim-cache --held 2>&1) || rc=$?
[ $rc = 1 ] && grep -q "^tidy: --held but the check lock is not my caller's: no trim" <<<"$out" || bad "exit $rc: $out"
kept 00/h5 00/h4 01/h3 01/h2.5
[ ! -s "$T/rm.log" ] || bad "deleted under another holder's lock: $(cat "$T/rm.log")"
[ "$(lockpid)" = "$holder" ] || bad "the holder's lock was taken or dropped: $(lockpid)"
[ "$(tidylines | wc -l | tr -d ' ')" = "$n0" ] || bad "a run line without the lock: $(tidylines | tail -1)"
rm -rf "$LOCKD"; kill "$holder" 2>/dev/null; wait "$holder" 2>/dev/null
rc=0; out=$(cd "$M" && scripts/tidy --trim-cache --held 2>&1) || rc=$? # no lock at all: no fallback to taking it
[ $rc = 1 ] && grep -q "not my caller's: no trim" <<<"$out" || bad "no lock: exit $rc: $out"
kept 00/h5 00/h4
[ ! -e "$LOCKD" ] || bad "no lock: tidy took the lock"
[ "$(tidylines | wc -l | tr -d ' ')" = "$n0" ] || bad "no lock: a run line: $(tidylines | tail -1)"

CASE=4-usage
rc=0; out=$(cd "$M" && scripts/tidy --held 2>&1) || rc=$?
[ $rc = 2 ] || bad "--held alone: exit $rc: $out"

[ $fails = 0 ] || exit 1
echo "land_trimheld: land trims the Go cache under its own lock, with the next land queued; never under another holder's"
