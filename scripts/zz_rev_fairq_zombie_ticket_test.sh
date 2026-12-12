#!/usr/bin/env bash
# Reviewer test (round 1, mach/fair-queue): a dead waiter that has not yet been reaped by its
# parent (zombie, stat Z) still passes `kill -0` and `ps -o lstart=` on macOS. lock_turn must
# treat a zombie's ticket as dead and remove it, rather than blocking every waiter behind it.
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
export KAAGAZ_CHECK_LOCK="$T/check.lock"
Q="$KAAGAZ_CHECK_LOCK.q"

M="$T/main"
git init -q -b editor "$M"
(
	cd "$M"
	mkdir -p scripts/internal notes
	cp "$ROOT/scripts/land" scripts/
	cp "$ROOT/scripts/internal/lock.sh" "$ROOT/scripts/internal/gitenv.sh" scripts/internal/
	printf '#!/bin/sh\nexit 0\n' >scripts/check
	chmod +x scripts/check
	printf '# NEXT\n' >notes/NEXT.md; printf '# CHECK\n' >notes/CHECK.md; echo a >a.txt
	git add . && git commit -q -m base
)
git -C "$M" worktree add -q -b A "$T/A" editor
git -C "$M" worktree add -q -b B "$T/B" editor
(cd "$T/A" && echo a >a1.txt && git add a1.txt && git commit -q -m A)
(cd "$T/B" && echo b >b1.txt && git add b1.txt && git commit -q -m B)

# Hold the lock so A queues first.
sleep 300 &
holder=$!
PIDS="$PIDS $holder"
mkdir "$KAAGAZ_CHECK_LOCK"
echo "$holder" >"$KAAGAZ_CHECK_LOCK/pid"

# Spawn a foreground land on A from a parent that kills A with SIGKILL and leaves it unreaped (zombie).
ready="$T/zombie.ready"
python3 - "$T/A" "$Q" "$ready" <<'PY' &
import os, signal, subprocess, sys, time
wt, q, ready = sys.argv[1], sys.argv[2], sys.argv[3]
env = os.environ.copy()
env["LAND_FOREGROUND"] = "1"
env["LAND_LOCK_POLL"] = "0.1"
p = subprocess.Popen(["scripts/land"], cwd=wt, env=env, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
deadline = time.time() + 10
found = False
while time.time() < deadline:
    if os.path.isdir(q) and any(f.endswith(f".{p.pid}") for f in os.listdir(q)):
        found = True
        break
    time.sleep(0.05)
if not found:
    p.kill(); p.wait()
    sys.exit(2)
p.kill()
# Wait until the kernel marks p as zombie, without reaping it.
deadline = time.time() + 5
while time.time() < deadline:
    st = subprocess.check_output(["ps", "-o", "stat=", "-p", str(p.pid)], text=True).strip()
    if st.startswith("Z"):
        break
    time.sleep(0.05)
with open(ready, "w") as f:
    f.write(str(p.pid))
time.sleep(60)
PY
py_pid=$!
PIDS="$PIDS $py_pid"

# Wait for the zombie waiter to be in place.
for _ in $(seq 1 100); do [ -f "$ready" ] && break; sleep 0.1; done
[ -f "$ready" ] || { echo "SETUP FAIL: zombie waiter did not register ticket"; exit 1; }
zpid=$(cat "$ready")

# Release the lock and try to land B behind the zombie's ticket.
rm -rf "$KAAGAZ_CHECK_LOCK"
kill -KILL "$holder" 2>/dev/null || :
wait "$holder" 2>/dev/null || :

(cd "$T/B" && LAND_LOCK_POLL=0.1 exec scripts/land) >"$T/B.out" 2>&1 &
bpid=$!
PIDS="$PIDS $bpid"

done_b=0
for _ in $(seq 1 80); do
	if ! kill -0 "$bpid" 2>/dev/null; then
		done_b=1
		break
	fi
	sleep 0.1
done

if [ "$done_b" = 0 ]; then
	tickets=$(ls "$Q" 2>/dev/null | tr '\n' ' ')
	zstat=$(ps -o stat= -p "$zpid" 2>/dev/null | tr -d ' ')
	echo "FAIL: B is blocked indefinitely behind dead zombie waiter pid $zpid (stat=$zstat); tickets in queue: $tickets"
	exit 1
fi
wait "$bpid" || { echo "FAIL: B exited non-zero: $(cat "$T/B.out")"; exit 1; }
echo PASS
