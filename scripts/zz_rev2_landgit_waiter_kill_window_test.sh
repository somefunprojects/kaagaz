#!/usr/bin/env bash
# Reviewer test (round 2, land-runs-in-git): a second scripts/land waiting on the check lock
# installs `trap 'log_run' EXIT` BEFORE taking the lock. If it is killed (SIGTERM) while waiting
# for the lock, it appends its `stopped` line to kaagaz-land-runs.log without holding the lock.
# If that happens between the landing process's `runs_merge "$rl" "$runlog"` read and its
# `mv "$runlog.$$" "$runlog"` replacement, the killed waiter's line is silently erased.
set -eu
unset CHECK_LOCKED CHECK_NOLOCK LOCK KAAGAZ_CHECK_LOCK KAAGAZ_LAND_LOG KAAGAZ_LAND_RUNS KAAGAZ_LAND_TREE
ROOT=$(cd "$(dirname "$0")/.." && pwd)
. "$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)/internal/gitenv.sh" || exit 2
T=$(mktemp -d)
b1_pid=""
b2_pid=""
cleanup() {
	[ -n "$b1_pid" ] && kill -KILL "$b1_pid" 2>/dev/null || true
	[ -n "$b2_pid" ] && kill -KILL "$b2_pid" 2>/dev/null || true
	chmod -R u+w "$T" 2>/dev/null || true
	rm -rf "$T" 2>/dev/null || :
}
trap cleanup EXIT
export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_SYSTEM=/dev/null GIT_AUTHOR_NAME=t GIT_AUTHOR_EMAIL=t@x GIT_COMMITTER_NAME=t GIT_COMMITTER_EMAIL=t@x
export TMPDIR="$T/tmp"; mkdir -p "$TMPDIR"
export KAAGAZ_CHECK_LOCK="$TMPDIR/kaagaz-check.lock"

M="$T/main"
RUNS="$M/.git/kaagaz-land-runs.log"
git init -q -b editor "$M"; cd "$M"
mkdir -p scripts/internal notes
cp "$ROOT/scripts/land" scripts/
cp "$ROOT/scripts/internal/lock.sh" "$ROOT/scripts/internal/gitenv.sh" scripts/internal/
cp "$ROOT/.gitattributes" .
printf '#!/bin/sh\nexit 0\n' >scripts/check; chmod +x scripts/check
printf '# NEXT\n' >notes/NEXT.md; echo a >a; git add . && git commit -q -m base

git -C "$M" worktree add -q -b b0 "$T/b0" editor
(cd "$T/b0" && echo 0 >f0 && git add f0 && git commit -q -m b0 && scripts/land >/dev/null 2>&1) || { echo "SETUP FAIL b0"; exit 1; }

# Stub scripts/check for b1: signal $T/in-check, then wait for $T/release-check so b2 can enter
# the lock-wait loop cleanly before b1 finishes.
cat >"$M/scripts/check" <<STUB
#!/bin/sh
: >"$T/in-check"
n=0
while [ ! -f "$T/release-check" ] && [ \$n -lt 100 ]; do
	sleep 0.05
	n=\$((n + 1))
done
exit 0
STUB
(cd "$M" && git commit -qam "check waits for waiter")

git -C "$M" worktree add -q -b b1 "$T/b1" editor
(cd "$T/b1" && echo 1 >f1 && git add f1 && git commit -q -m b1)
git -C "$M" worktree add -q -b b2 "$T/b2" editor
(cd "$T/b2" && echo 2 >f2 && git add f2 && git commit -q -m b2)

# Shim mv: when b1 replaces $RUNS (after runs_merge has finished reading $RUNS), send SIGTERM to
# the waiting b2 process and wait for b2 to exit (writing its stopped line without the lock)
# before completing the mv.
mkdir -p "$T/shim"
real_mv=$(command -v mv)
cat >"$T/shim/mv" <<SHIM
#!/bin/sh
case "\$*" in
*"$RUNS"*)
	if [ -f "$T/b2.pid" ]; then
		wpid=\$(cat "$T/b2.pid")
		kill -TERM "\$wpid" 2>/dev/null || true
		i=0
		while kill -0 "\$wpid" 2>/dev/null && [ \$i -lt 100 ]; do
			sleep 0.05
			i=\$((i + 1))
		done
	fi
	;;
esac
exec "$real_mv" "\$@"
SHIM
chmod +x "$T/shim/mv"

PATH="$T/shim:$PATH" bash -c 'cd "$1" && exec scripts/land' _ "$T/b1" >"$T/b1.out" 2>&1 &
b1_pid=$!

# Wait until b1 holds the lock and is inside scripts/check.
i=0
while [ ! -f "$T/in-check" ] && [ $i -lt 100 ]; do
	sleep 0.05
	i=$((i + 1))
done
[ -f "$T/in-check" ] || { kill -KILL "$b1_pid" 2>/dev/null || true; echo "SETUP FAIL: b1 never reached check"; exit 1; }

# Start b2 so it enters the lock-wait loop (trap 'log_run' EXIT active, no lock held).
bash -c 'cd "$1" && exec scripts/land' _ "$T/b2" >"$T/b2.out" 2>&1 &
b2_pid=$!
echo "$b2_pid" >"$T/b2.pid"

i=0
while ! grep -q 'waiting for the check lock' "$T/b2.out" 2>/dev/null && [ $i -lt 100 ]; do
	sleep 0.05
	i=$((i + 1))
done
grep -q 'waiting for the check lock' "$T/b2.out" 2>/dev/null || { kill -KILL "$b1_pid" 2>/dev/null || true; echo "SETUP FAIL: b2 never entered lock wait"; exit 1; }

# Release b1's check; b1 will commit, fast-forward, run runs_merge, and hit our mv shim.
: >"$T/release-check"
rc1=0
wait "$b1_pid" || rc1=$?
{ wait "$b2_pid"; } 2>/dev/null || true
b2_pid=""
[ $rc1 -eq 0 ] || { echo "SETUP FAIL: b1 exited $rc1: $(cat "$T/b1.out")"; exit 1; }

if ! awk -F'\t' '$3=="b2" && $4=="stopped" {ok=1} END{exit !ok}' "$RUNS"; then
	echo "FAIL: killed lock-waiter b2's stopped line was lost when b1 replaced $RUNS: $(tr '\n' '|' <"$RUNS")"
	exit 1
fi
echo PASS
