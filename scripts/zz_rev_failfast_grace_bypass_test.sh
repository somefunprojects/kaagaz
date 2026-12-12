#!/usr/bin/env bash
# Reviewer test (SMALL, round 1): CHECK_FAILFAST_GRACE is bypassed whenever all queued jobs
# have already started before the first failure occurs.
#
# In scripts/check, `if anyfail; then ... CHECK_FAILFAST_GRACE ...` runs once right after the
# `for id in "${!jobl[@]}"` launch loop exits and before `wait "${jpids[$id]}"`. Whenever the
# total jobs <= CHECK_JOBS (e.g. CHECK_JOBS=4 with 4 jobs) or the first failure occurs among the
# last CHECK_JOBS running jobs (even with CHECK_JOBS=2, CHECK_SHARDS=2 after chain0/chains finish),
# `if anyfail` evaluates before the failure happens and skips the grace timer completely, holding
# the lock for the full CHECK_SHARD_TIMEOUT (600s in production) instead of stopping at grace.
#
# Hermetic: stand-in `go`, own TMPDIR; kills only PIDs it recorded.
set -eu
unset CHECK_LOCKED CHECK_NOLOCK LOCK KAAGAZ_CHECK_LOCK CHECK_SHARDS CHECK_JOBS CHECK_P CHECK_SHARD_TIMEOUT CHECK_FAILFAST CHECK_FAILFAST_GRACE
ROOT=$(cd "$(dirname "$0")/.." && pwd)
. "$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)/internal/gitenv.sh" || exit 2
export GOROOT="${GOROOT:-$(go env GOROOT)}"
T=$(mktemp -d)
PIDLOG="$T/pids"
cleanup() {
	local p
	if [ -f "$PIDLOG" ]; then
		for p in $(sort -u "$PIDLOG"); do kill -9 "$p" 2>/dev/null || :; done
	fi
	chmod -R u+w "$T" 2>/dev/null || :
	rm -rf "$T" 2>/dev/null || :
}
trap cleanup EXIT
bad() { echo "FAIL [$CASE]: $*"; echo "$CASE" >>"$T/failed"; }

export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_SYSTEM=/dev/null GIT_AUTHOR_NAME=t GIT_AUTHOR_EMAIL=t@x GIT_COMMITTER_NAME=t GIT_COMMITTER_EMAIL=t@x
export TMPDIR="$T/tmp"
mkdir -p "$TMPDIR" "$T/bin"

cat >"$T/bin/go" <<'STUB'
#!/usr/bin/env bash
set -u
cmd=${1:-}
shift || true
case "$cmd" in
env)
	[ "${1:-}" = GOROOT ] && echo "$GOROOT"
	exit 0 ;;
list)
	echo "example.com/t/ui"
	echo "example.com/t/b"
	exit 0 ;;
vet)
	exit 0 ;;
test)
	is_list=0 run_pat="" pkg=""
	for a in "$@"; do
		case "$a" in
		-list) is_list=1 ;;
		^*) run_pat=$a ;;
		./* | .) pkg=$a ;;
		esac
	done
	if [ $is_list = 1 ]; then
		[ "$pkg" = "./ui" ] && printf 'TestU1Fail\nTestU2Slow\n'
		exit 0
	fi
	[ "$pkg" = "./b" ] && { printf 'ok  \texample.com/t/b\t0.010s\n'; exit 0; }
	if [ "$pkg" = "./ui" ]; then
		echo "$$" >>"$PIDLOG"
		case "$run_pat" in
		*TestU1Fail*)
			n=0; while [ ! -f "$T_U2_STARTED" ] && [ $n -lt 100 ]; do sleep 0.1; n=$((n + 1)); done
			sleep 0.2
			printf -- '--- FAIL: TestU1Fail (0.01s)\n    boom\nFAIL\texample.com/t/ui\t0.010s\n'
			exit 1 ;;
		*TestU2Slow*)
			: >"$T_U2_STARTED"
			sleep 8
			printf 'ok  \texample.com/t/ui\t8.000s\n'
			exit 0 ;;
		esac
	fi
	exit 0 ;;
esac
STUB
chmod +x "$T/bin/go"
export PATH="$T/bin:$PATH"

R="$T/repo"
git init -q -b editor "$R"
cd "$R"
mkdir -p scripts/internal notes ui b
cp "$ROOT/scripts/check" scripts/
cp "$ROOT/scripts/internal/lock.sh" "$ROOT/scripts/internal/gitenv.sh" scripts/internal/
printf 'module example.com/t\n\ngo 1.21\n' >go.mod
printf 'package ui\n' >ui/ui.go
printf 'package b\n' >b/b.go
printf 'ui TestU1Fail 100\nui TestU2Slow 90\n' >scripts/check.weights
git add . && git commit -q -m init

# Both CHECK_JOBS=4 (jobs <= slots) and CHECK_JOBS=2 (last 2 shards run after chain0/chains finish)
# bypass CHECK_FAILFAST_GRACE=1 and wait the full 8s for TestU2Slow.
for jobs in 4 2; do
	CASE="grace-bypass-jobs-$jobs"
	(
		rm -f "$T/u2_started" notes/CHECK.md
		t0=$(date +%s)
		rc=0
		out=$(PIDLOG="$PIDLOG" T_U2_STARTED="$T/u2_started" \
			CHECK_NOLOCK=1 CHECK_SHARD_PKGS=ui CHECK_SHARDS=2 CHECK_JOBS="$jobs" CHECK_FAILFAST_GRACE=1 \
			scripts/check fast 2>&1) || rc=$?
		dt=$(($(date +%s) - t0))
		[ $rc = 1 ] || bad "exit $rc, want 1"
		if [ "$dt" -ge 6 ]; then
			bad "took ${dt}s; CHECK_FAILFAST_GRACE=1 was bypassed so TestU2Slow ran to completion instead of stopping at ~1s"
		fi
		grep -q 'stopped after first failure; not run: ui shard 1 (stopped after ' <<<"$out" ||
			bad "TestU2Slow was not stopped by grace: $(grep -E 'stopped after|fast ' <<<"$out")"
	) || bad "case crashed"
done

if [ -s "$T/failed" ]; then
	echo "zz_rev_failfast_grace_bypass_test: FAIL ($(sort -u "$T/failed" | tr '\n' ' '))"
	exit 1
fi
echo "zz_rev_failfast_grace_bypass_test: PASS"
