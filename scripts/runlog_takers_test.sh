#!/usr/bin/env bash
# Self-test: scripts/bprobe and scripts/tidy, when they hold the check lock, add one line to land's
# run log (lock.sh's lock_runline), and scripts/landrate does not count those lines as lands.
#   1 probe     bprobe waits ~2 s behind a held lock, then runs: one line "probe", the branch,
#               "." (the package; -run is not logged), seconds waited (>= 1) and held
#   2 tidy      tidy --trim-cache: one line "tidy", the branch, "--trim-cache", 0 s waited
#   3 busy      tidy whose lock is busy writes no line
#   4 detached  on a detached HEAD the line names the short sha, never a path
#   5 private   a private lock (KAAGAZ_CHECK_LOCK) with no private log writes nothing to the
#               repository's shared log
#   6 landrate  probe and tidy lines of a branch before its landing are not failed tries
# Throwaway repository and Go module, a lock and log of their own; tidy reads a stand-in Go cache.
set -u
unset CHECK_LOCKED CHECK_NOLOCK CHECK_LOCK_BAIL LOCK KAAGAZ_CHECK_LOCK KAAGAZ_BTEST_LOCK KAAGAZ_LAND_LOG KAAGAZ_LAND_RUNS LOCK_TICKET LOCK_ARRIVAL
ROOT=$(cd "$(dirname "$0")/.." && pwd)
. "$ROOT/scripts/internal/gitenv.sh" || exit 2
. "$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)/internal/absent.sh" || exit 2 # what the public tree leaves out
T=$(mktemp -d)
holder=""
cleanup() { [ -z "$holder" ] || kill "$holder" 2>/dev/null; rm -rf "$T" 2>/dev/null || :; }
trap cleanup EXIT
export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_SYSTEM=/dev/null GIT_AUTHOR_NAME=t GIT_AUTHOR_EMAIL=t@x GIT_COMMITTER_NAME=t GIT_COMMITTER_EMAIL=t@x
export TMPDIR="$T/tmp" GOWORK=off; mkdir -p "$TMPDIR"
export KAAGAZ_CHECK_LOCK="$T/check.lock" KAAGAZ_BTEST_LOCK="$T/btest.lock" KAAGAZ_LAND_RUNS="$T/runs.log"
fails=0
bad() { echo "FAIL [$CASE]: $*"; fails=$((fails + 1)); }

R="$T/repo"
git init -q -b editor "$R"
(
	cd "$R"
	printf 'module tmp.test/runlog\n\ngo 1.21\n' >go.mod
	printf 'package runlog\n\nimport "testing"\n\nfunc TestAlpha(t *testing.T) {}\n' >a_test.go
	git add . && git commit -q -m base && git checkout -q -b probe-br
)
C="$T/gocache"; mkdir -p "$C/00"; echo 'This directory holds cached build artifacts from the Go build system.' >"$C/README"
tidy() { (cd "$R" && GOCACHE="$C" GOCACHE_CAP_KB=100000 TIDY_GUESTS=0 TIDY_WT_ROOTS= "$ROOT/scripts/tidy" --trim-cache) >"$T/tidy.out" 2>&1; }
hold() { sleep 300 & holder=$!; mkdir "$KAAGAZ_CHECK_LOCK"; echo $holder >"$KAAGAZ_CHECK_LOCK/pid"; }
release() { rm -rf "$KAAGAZ_CHECK_LOCK"; kill "$holder" 2>/dev/null; wait "$holder" 2>/dev/null; holder=""; }
ts() { [[ $1 =~ ^20[0-9]{2}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}[+-][0-9]{4}$ ]]; }
line() { # line N KIND BRANCH DETAIL MINWAIT: line N of the log has these fields
	local l a b k br d w h x
	l=$(sed -n "$1p" "$KAAGAZ_LAND_RUNS")
	IFS=$'\t' read -r a b k br d w h x <<<"$l"
	ts "$a" && ts "$b" && [ "$k" = "$2" ] && [ "$br" = "$3" ] && [ "$d" = "$4" ] && [ -z "$x" ] &&
		[[ $w =~ ^[0-9]+$ ]] && [[ $h =~ ^[0-9]+$ ]] && [ "$w" -ge "$5" ] || bad "line $1: '$l'"
}

CASE=1-probe
hold
(cd "$R" && exec "$ROOT/scripts/bprobe" . TestAlpha -count=2) >"$T/probe.out" 2>&1 &
bp=$!
sleep 2
[ ! -s "$KAAGAZ_LAND_RUNS" ] || bad "a line while still waiting: $(cat "$KAAGAZ_LAND_RUNS")"
release
wait $bp || bad "bprobe failed: $(cat "$T/probe.out")"
[ "$(wc -l <"$KAAGAZ_LAND_RUNS" 2>/dev/null | tr -d ' ')" = 1 ] || bad "want one line: $(cat "$KAAGAZ_LAND_RUNS" 2>&1)"
line 1 probe probe-br "." 1

skipped=""
if absent_skip runlog_takers_test "cases 2-tidy to 5-private" tidy; then skipped="$skipped 2 3 4 5"; else
	CASE=2-tidy
	tidy || bad "tidy failed: $(cat "$T/tidy.out")"
	[ "$(wc -l <"$KAAGAZ_LAND_RUNS" | tr -d ' ')" = 2 ] || bad "want two lines: $(cat "$KAAGAZ_LAND_RUNS")"
	line 2 tidy probe-br --trim-cache 0
	[ "$(cut -f6 <<<"$(sed -n 2p "$KAAGAZ_LAND_RUNS")")" = 0 ] || bad "tidy waited: $(sed -n 2p "$KAAGAZ_LAND_RUNS")"

	CASE=3-busy
	hold; tidy; release
	grep -q 'trim skipped' "$T/tidy.out" || bad "tidy did not skip: $(cat "$T/tidy.out")"
	[ "$(wc -l <"$KAAGAZ_LAND_RUNS" | tr -d ' ')" = 2 ] || bad "a line without the lock: $(cat "$KAAGAZ_LAND_RUNS")"

	CASE=4-detached
	git -C "$R" checkout -q --detach
	tidy || bad "tidy failed: $(cat "$T/tidy.out")"
	line 3 tidy "$(git -C "$R" rev-parse --short HEAD)" --trim-cache 0
	git -C "$R" checkout -q probe-br

	CASE=5-private
	(unset KAAGAZ_LAND_RUNS; tidy) || bad "tidy failed: $(cat "$T/tidy.out")"
	[ ! -e "$R/.git/kaagaz-land-runs.log" ] || bad "wrote the repository's shared log: $(cat "$R/.git/kaagaz-land-runs.log")"
	[ "$(wc -l <"$KAAGAZ_LAND_RUNS" | tr -d ' ')" = 3 ] || bad "wrote the private log without it being named"
	grep -q warning "$T/tidy.out" && bad "warned: $(cat "$T/tidy.out")"
fi

if absent_skip runlog_takers_test "case 6-landrate" landrate; then skipped="$skipped 6"; else
	CASE=6-landrate
	L="$T/landrate.log"
	{
		printf '2026-12-08T06:00:00+0000\t2026-12-08T06:01:00+0000\tprobe\tbr\t. -run TestX\t30\t30\n'
		printf '2026-12-08T06:02:00+0000\t2026-12-08T06:02:05+0000\ttidy\tbr\t--trim-cache\t0\t5\n'
		printf '2026-12-08T06:10:00+0000\t2026-12-08T06:20:00+0000\tbr\tlanded\t0\t600\t1\n'
		printf '2026-12-08T06:21:00+0000\t2026-12-08T06:21:05+0000\ttidy\tbr\t--trim-cache\t0\t5\n'
	} >"$L"
	out=$(cd "$R" && KAAGAZ_LAND_RUNS="$L" KAAGAZ_LAND_LOG="$T/none.log" "$ROOT/scripts/landrate" 2>&1) || bad "landrate failed: $out"
	grep -q 'check fast 1, first try 1/1' <<<"$out" || bad "counted as tries: $out"
	grep -q 'failed tries: none' <<<"$out" || bad "counted as failed tries: $out"
	grep -q 'not yet landed: 0 branches' <<<"$out" || bad "counted as not landed: $out"
fi

[ $fails = 0 ] || exit 1
if [ -n "$skipped" ]; then set -- $skipped; echo "runlog_takers: PASS (6 cases, $# skipped:$skipped)"; exit 0; fi
echo "runlog_takers: bprobe and tidy add their line to land's run log while they hold the lock; landrate skips them"
