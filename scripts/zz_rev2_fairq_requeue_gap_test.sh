#!/usr/bin/env bash
# Reviewer test (round 2, mach/fair-queue): when a notes-only waiter N gets a code commit while
# waiting, scripts/land calls `lock_queue 2` before `lock_drop`, then calls `wait_lock`, whose
# first line calls `lock_queue 2` a second time. That second `lock_queue` unlinks `$LOCK_TICKET`
# (`rm -f "$LOCK_TICKET"`) before running `ps -o lstart=` to recreate it -- leaving N with NO
# ticket in `$LOCK.q` while `$LOCK` is free. A younger class-2 waiter B slips into the lock
# ahead of N, violating arrival order.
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
export RAN="$T/ran"
Q="$KAAGAZ_CHECK_LOCK.q"

M="$T/main"
git init -q -b editor "$M"
(
	cd "$M"
	mkdir -p scripts/internal notes
	cp "$ROOT/scripts/land" scripts/
	cp "$ROOT/scripts/internal/lock.sh" "$ROOT/scripts/internal/gitenv.sh" scripts/internal/
	printf '#!/bin/sh\necho "$WHO" >>"$RAN"\nexit 0\n' >scripts/check
	printf '#!/bin/sh\necho "notes $WHO" >>"$RAN"\nexit 0\n' >scripts/nowcheck
	chmod +x scripts/check scripts/nowcheck
	printf '# NEXT\n' >notes/NEXT.md; printf '# CHECK\n' >notes/CHECK.md; echo a >a.txt
	git add . && git commit -q -m base
)
git -C "$M" worktree add -q -b N "$T/N" editor
git -C "$M" worktree add -q -b B "$T/B" editor
(cd "$T/N" && echo n >notes/n.md && git add notes/n.md && git commit -q -m "N notes")
(cd "$T/B" && echo b >b.txt && git add b.txt && git commit -q -m "B code")
: >"$RAN"

# Hold the lock so N (class 1) queues first, then B (class 2) queues second.
sleep 60 & holder=$!; PIDS="$PIDS $holder"
mkdir -p "$KAAGAZ_CHECK_LOCK"; echo "$holder" >"$KAAGAZ_CHECK_LOCK/pid"

# Shim ps only for N: if N already logged "no longer notes-only" (after lock_drop) and N's
# class-2 ticket has been deleted from $Q while recreating it, pause briefly so B's poll sees the
# unqueued gap. Once fixed (no unlink after lock_drop), the ticket stays present so ps never
# delays here.
mkdir -p "$T/bin"
real_ps=$(command -v ps)
cat >"$T/bin/ps" <<SHIM
#!/bin/sh
if [ "\${WHO:-}" = N ] && [ "\${1:-}" = "-o" ] && [ "\${2:-}" = "lstart=" ]; then
	if grep -qs 'no longer notes-only' "$M"/.git/kaagaz-land-out/N.*.err 2>/dev/null; then
		if ! ls "$Q"/2*.\$PPID >/dev/null 2>&1; then
			sleep 0.25
		fi
	fi
fi
exec "$real_ps" "\$@"
SHIM
chmod +x "$T/bin/ps"

(cd "$T/N" && PATH="$T/bin:$PATH" WHO=N LAND_LOCK_POLL=0.05 exec scripts/land) >"$T/N.out" 2>&1 &
pN=$!; PIDS="$PIDS $pN"
gotN=0
for _ in $(seq 1 50); do
	ls "$Q"/1* >/dev/null 2>&1 && { gotN=1; break; }
	sleep 0.05
done
[ "$gotN" = 1 ] || { echo "SETUP FAIL: N has no ticket"; exit 1; }

(cd "$T/B" && WHO=B LAND_LOCK_POLL=0.02 exec scripts/land) >"$T/B.out" 2>&1 &
pB=$!; PIDS="$PIDS $pB"
gotB=0
for _ in $(seq 1 50); do
	ls "$Q"/2* >/dev/null 2>&1 && { gotB=1; break; }
	sleep 0.05
done
[ "$gotB" = 1 ] || { echo "SETUP FAIL: B has no ticket"; exit 1; }

# Make N non-notes-only so N must requeue as class 2 in its earlier arrival place.
(cd "$T/N" && echo code >n.go && git add n.go && git commit -q -m "N code")

rm -rf "$KAAGAZ_CHECK_LOCK"
kill "$holder" 2>/dev/null || :; wait "$holder" 2>/dev/null || :

rcN=0; rcB=0
wait "$pN" || rcN=$?
wait "$pB" || rcB=$?
[ "$rcN" -eq 0 ] && [ "$rcB" -eq 0 ] || { echo "FAIL: rcN=$rcN rcB=$rcB (N: $(cat "$T/N.out"); B: $(cat "$T/B.out"))"; exit 1; }

order=$(tr '\n' ',' <"$RAN")
if [ "$order" != "N,B," ]; then
	echo "FAIL: younger class-2 waiter B slipped ahead of requeuing earlier waiter N through the unqueued window after lock_drop: order=$order"
	exit 1
fi
echo PASS
