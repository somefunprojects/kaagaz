#!/usr/bin/env bash
# Reviewer test (round 3, mach/fair-queue): scripts/land exports LAND_DETACHED=1 for its own
# self-reexec (perl setsid) and never unsets it afterward. As a result, LAND_DETACHED=1 leaks into
# scripts/check fast, scripts/scans, and every subprocess of a detached land. Commit 681a16eec
# scrubbed LAND_DETACHED only in land_fairqueue_test.sh and four steps of scripts/scans, leaving
# the leak in scripts/land intact: all other land tests in scans (land_nextrows, land_bare, hooks,
# land_clockscan, land_faillog, land_runlog, land_runlog_git, zz_rev*_landgit_*, fulltier,
# zz_rev_mech_pinned*) and any child invoking scripts/land silently skip detaching and run in
# foreground instead.
set -eu
unset CHECK_LOCKED CHECK_NOLOCK CHECK_LOCK_BAIL LOCK KAAGAZ_CHECK_LOCK KAAGAZ_LAND_LOG KAAGAZ_LAND_RUNS KAAGAZ_LAND_TREE LOCK_TICKET LOCK_ARRIVAL LAND_DETACHED LAND_FOREGROUND LAND_LOCK_POLL
ROOT=$(cd "$(dirname "$0")/.." && pwd)
. "$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)/internal/gitenv.sh" || exit 2
T=$(mktemp -d)
cleanup() {
	local p
	for p in $(find "$T" -path '*/kaagaz-land-out/*.pid' -exec cat {} + 2>/dev/null); do
		kill -KILL "$p" 2>/dev/null || :
	done
	chmod -R u+w "$T" 2>/dev/null || :
	rm -rf "$T" 2>/dev/null || :
}
trap cleanup EXIT
export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_SYSTEM=/dev/null GIT_AUTHOR_NAME=t GIT_AUTHOR_EMAIL=t@x GIT_COMMITTER_NAME=t GIT_COMMITTER_EMAIL=t@x
export TMPDIR="$T/tmp"; mkdir -p "$TMPDIR"

# Inner throwaway repo: stands in for any other land test in scripts/scans (which unsets
# CHECK_LOCKED and KAAGAZ_CHECK_LOCK, not LAND_DETACHED) or any child process invoking scripts/land.
M2="$T/inner-main"
git init -q -b editor "$M2"
(
	cd "$M2"
	mkdir -p scripts/internal notes
	cp "$ROOT/scripts/land" scripts/
	cp "$ROOT/scripts/internal/lock.sh" "$ROOT/scripts/internal/gitenv.sh" scripts/internal/
	printf '#!/bin/sh\nsleep 0.1\nexit 0\n' >scripts/check
	chmod +x scripts/check
	printf '# NEXT\n' >notes/NEXT.md; printf '# CHECK\n' >notes/CHECK.md; echo a >a.txt
	git add . && git commit -q -m base
)
git -C "$M2" worktree add -q -b inner "$T/inner-wt" editor
(cd "$T/inner-wt" && echo b >b.txt && git add b.txt && git commit -q -m inner)

# Outer throwaway repo: runs real detached scripts/land whose check records LAND_DETACHED and
# invokes scripts/land on the inner repo without scrubbing LAND_DETACHED.
M1="$T/outer-main"
git init -q -b editor "$M1"
(
	cd "$M1"
	mkdir -p scripts/internal notes
	cp "$ROOT/scripts/land" scripts/
	cp "$ROOT/scripts/internal/lock.sh" "$ROOT/scripts/internal/gitenv.sh" scripts/internal/
	cat >scripts/check <<STUB
#!/bin/sh
printf '%s\n' "\${LAND_DETACHED-<unset>}" >"$T/seen.land_detached"
unset CHECK_LOCKED CHECK_NOLOCK LOCK KAAGAZ_CHECK_LOCK KAAGAZ_LAND_LOG KAAGAZ_LAND_RUNS KAAGAZ_LAND_TREE
export KAAGAZ_CHECK_LOCK="$T/inner.lock"
(cd "$T/inner-wt" && scripts/land) >"$T/inner.out" 2>&1
STUB
	chmod +x scripts/check
	printf '# NEXT\n' >notes/NEXT.md; printf '# CHECK\n' >notes/CHECK.md; echo a >a.txt
	git add . && git commit -q -m base
)
git -C "$M1" worktree add -q -b outer "$T/outer-wt" editor
(cd "$T/outer-wt" && echo c >c.txt && git add c.txt && git commit -q -m outer)

rc=0
out=$(cd "$T/outer-wt" && KAAGAZ_CHECK_LOCK="$T/outer.lock" scripts/land 2>&1) || rc=$?
[ "$rc" -eq 0 ] || { echo "SETUP FAIL: outer land exited $rc: $out"; exit 1; }

seen=$(cat "$T/seen.land_detached" 2>/dev/null || echo "<missing>")
inner_rc=$(find "$M2/.git/kaagaz-land-out" -name '*.rc' 2>/dev/null | head -n 1 || true)

if [ "$seen" != "<unset>" ]; then
	echo "FAIL: detached scripts/land leaked LAND_DETACHED=$seen to scripts/check (nested land detached rc file: ${inner_rc:-none})"
	exit 1
fi
if [ -z "$inner_rc" ]; then
	echo "FAIL: nested scripts/land skipped detaching (no kaagaz-land-out/*.rc created); output: $(cat "$T/inner.out" 2>/dev/null)"
	exit 1
fi
echo PASS
