#!/usr/bin/env bash
# Reviewer test (round 2, mach/fair-queue): kaagaz-land-out/<branch>.<pid> uses only branch name
# and caller PID without a per-run file path, and the caller checks field 1 of .rc on line 140
# before reading field 2 separately on line 158 after flush(). If an earlier caller was killed
# (leaving detached land D1 alive) and a later caller reuses that PID on the branch:
#   1. Positive control: two simultaneous callers on the same branch with different PIDs keep
#      separate .rc files and neither reads the other's.
#   2. D1 overwriting .rc right after D2 lands (exit 0) makes Caller 2 fail with exit 1 ("ended
#      without writing its exit code") even though D2 succeeded.
#   3. BIG (false green): if D2 fails (exit 1) and D1 finishes (exit 0) between line 140 `while !
#      ours` and line 158 `exit "$(cut -d' ' -f2 "$o.rc")"`, Caller 2 returns 0 on a failing land.
set -eu
unset CHECK_LOCKED CHECK_NOLOCK LOCK KAAGAZ_CHECK_LOCK KAAGAZ_LAND_LOG KAAGAZ_LAND_RUNS KAAGAZ_LAND_TREE LOCK_TICKET LOCK_ARRIVAL LAND_DETACHED LAND_FOREGROUND
ROOT=$(cd "$(dirname "$0")/.." && pwd)
. "$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)/internal/gitenv.sh" || exit 2
T=$(mktemp -d)
PIDS=""
cleanup() {
	local p
	for p in $PIDS $(find "$T" -path '*/kaagaz-land-out/*.pid' -exec cat {} + 2>/dev/null); do
		kill -KILL "$p" 2>/dev/null || :
	done
	chmod -R u+w "$T" 2>/dev/null || :
	rm -rf "$T" 2>/dev/null || :
}
trap cleanup EXIT
export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_SYSTEM=/dev/null GIT_AUTHOR_NAME=t GIT_AUTHOR_EMAIL=t@x GIT_COMMITTER_NAME=t GIT_COMMITTER_EMAIL=t@x
export TMPDIR="$T/tmp"; mkdir -p "$TMPDIR"

bad=0
fail() { echo "FAIL: $*"; bad=1; }

# 1. Positive control: two callers on the same branch concurrently with different PIDs.
M1="$T/m1"
git init -q -b editor "$M1"
(
	cd "$M1"
	mkdir -p scripts/internal notes
	cp "$ROOT/scripts/land" scripts/
	cp "$ROOT/scripts/internal/lock.sh" "$ROOT/scripts/internal/gitenv.sh" scripts/internal/
	printf '#!/bin/sh\nsleep 0.2\nexit 0\n' >scripts/check
	chmod +x scripts/check
	printf '# NEXT\n' >notes/NEXT.md; printf '# CHECK\n' >notes/CHECK.md; echo a >a.txt
	git add . && git commit -q -m base
)
git -C "$M1" worktree add -q -b feat1 "$T/w1" editor
(cd "$T/w1" && echo f >f.txt && git add f.txt && git commit -q -m feat1)
export KAAGAZ_CHECK_LOCK="$T/l1"
(cd "$T/w1" && exec scripts/land) >"$T/c1a.out" 2>&1 & p1=$!; PIDS="$PIDS $p1"
(cd "$T/w1" && exec scripts/land) >"$T/c1b.out" 2>&1 & p2=$!; PIDS="$PIDS $p2"
rc1a=0; rc1b=0
wait "$p1" || rc1a=$?
wait "$p2" || rc1b=$?
[ "$rc1a" -eq 0 ] && [ "$rc1b" -eq 0 ] || fail "case 1 (concurrent same-branch different pids): rc1a=$rc1a rc1b=$rc1b"
git -C "$M1" cat-file -e editor:f.txt 2>/dev/null || fail "case 1: f.txt did not land"

# 2. Killed earlier caller whose detached D1 shares <branch>.<pid>.rc via reused caller PID:
#    D1 overwriting .rc right after D2 lands (exit 0) makes Caller 2 exit 1 ("ended without
#    writing its exit code") even though D2 succeeded.
M2="$T/m2"
git init -q -b editor "$M2"
(
	cd "$M2"
	mkdir -p scripts/internal notes
	cp "$ROOT/scripts/land" scripts/
	cp "$ROOT/scripts/internal/lock.sh" "$ROOT/scripts/internal/gitenv.sh" scripts/internal/
	printf '#!/bin/sh\nsleep 0.2\nexit 0\n' >scripts/check
	chmod +x scripts/check
	printf '# NEXT\n' >notes/NEXT.md; printf '# CHECK\n' >notes/CHECK.md; echo a >a.txt
	git add . && git commit -q -m base
)
git -C "$M2" worktree add -q -b feat2 "$T/w2" editor
(cd "$T/w2" && echo b >b.txt && git add b.txt && git commit -q -m feat2)
export KAAGAZ_CHECK_LOCK="$T/l2"
rc2=0
out2=$(
	cd "$T/w2"
	sh -c '
		o="$1/feat2.$$"
		(
			for _ in $(seq 1 100); do
				[ -s "$o.rc" ] && break
				sleep 0.01
			done
			[ -s "$o.rc" ] && printf "oldnonce 1\n" >"$o.rc.t" && mv -f "$o.rc.t" "$o.rc"
		) >/dev/null 2>&1 &
		echo $! >"$2/bg2.pid"
		exec scripts/land
	' sh "$M2/.git/kaagaz-land-out" "$T" 2>&1
) || rc2=$?
[ -f "$T/bg2.pid" ] && kill "$(cat "$T/bg2.pid")" 2>/dev/null || :
if [ "$rc2" -ne 0 ]; then
	fail "case 2 (reused pid, D1 overwrites .rc after D2 lands): Caller 2 exited $rc2 even though feat2 landed (output: $(tr '\n' ' ' <<<"$out2"))"
fi

# 3. BIG (false green): D2 fails (exit 1), while D1 (reused caller PID) finishes (exit 0) between
#    line 140 `while ! ours` and line 158 `exit "$(cut -d' ' -f2 "$o.rc")"`.
M3="$T/m3"
git init -q -b editor "$M3"
(
	cd "$M3"
	mkdir -p scripts/internal notes
	cp "$ROOT/scripts/land" scripts/
	cp "$ROOT/scripts/internal/lock.sh" "$ROOT/scripts/internal/gitenv.sh" scripts/internal/
	printf '#!/bin/sh\necho "what failed (1):"\necho "  p: TestFail"\nexit 1\n' >scripts/check
	chmod +x scripts/check
	printf '# NEXT\n' >notes/NEXT.md; printf '# CHECK\n' >notes/CHECK.md; echo a >a.txt
	git add . && git commit -q -m base
)
git -C "$M3" worktree add -q -b feat3 "$T/w3" editor
(cd "$T/w3" && echo c >c.txt && git add c.txt && git commit -q -m feat3)
export KAAGAZ_CHECK_LOCK="$T/l3"
before3=$(git -C "$M3" rev-parse editor)

mkdir -p "$T/bin3"
real_wc=$(command -v wc)
cat >"$T/bin3/wc" <<SHIM
#!/bin/sh
if [ -f "\$RCFILE" ] && [ ! -f "\$DONE3" ]; then
	: >"\$DONE3"
	printf "oldnonce 0\n" >"\$RCFILE.t" && mv -f "\$RCFILE.t" "\$RCFILE"
fi
exec "$real_wc" "\$@"
SHIM
chmod +x "$T/bin3/wc"

rc3=0
out3=$(
	cd "$T/w3"
	sh -c '
		export RCFILE="$1/feat3.$$.rc" DONE3="$2/done3"
		PATH="$2/bin3:$PATH" exec scripts/land
	' sh "$M3/.git/kaagaz-land-out" "$T" 2>&1
) || rc3=$?
after3=$(git -C "$M3" rev-parse editor)

if [ "$rc3" -eq 0 ]; then
	fail "case 3 (BIG false green): scripts/land exited 0 on a failing check (editor before=$before3 after=$after3; output: $(tr '\n' ' ' <<<"$out3"))"
fi

[ "$bad" -eq 0 ] || exit 1
echo PASS
