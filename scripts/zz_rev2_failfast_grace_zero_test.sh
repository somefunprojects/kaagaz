#!/usr/bin/env bash
# Reviewer test (SMALL, round 2): CHECK_FAILFAST_GRACE=0 is bypassed once all jobs have started.
#
# In scripts/check:716:
#   while [ $failfast = 1 ] && [ -n "$(jobs -pr)" ] && [ $g -lt "${CHECK_FAILFAST_GRACE:-300}" ]; do
# When CHECK_FAILFAST_GRACE=0 and all jobs have already launched before the first failure occurs
# (e.g., CHECK_JOBS=4 with 4 jobs, or among the last CHECK_JOBS running shards), `[ 0 -lt 0 ]` is
# immediately false before `anyfail` becomes true. The grace loop never executes, `if anyfail` at
# line 721 is false, and `wait` blocks until the slow/hanging shard finishes instead of stopping it
# after the first failure.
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

CASE=grace-zero-after-launch
(
	rm -f "$T/u2_started" notes/CHECK.md
	t0=$(date +%s)
	rc=0
	out=$(PIDLOG="$PIDLOG" T_U2_STARTED="$T/u2_started" \
		CHECK_NOLOCK=1 CHECK_SHARD_PKGS=ui CHECK_SHARDS=2 CHECK_JOBS=4 CHECK_FAILFAST_GRACE=0 \
		scripts/check fast 2>&1) || rc=$?
	dt=$(($(date +%s) - t0))
	[ $rc = 1 ] || bad "exit $rc, want 1"
	if [ "$dt" -ge 6 ]; then
		bad "took ${dt}s; CHECK_FAILFAST_GRACE=0 was bypassed so TestU2Slow ran to completion instead of stopping on first failure"
	fi
	grep -q 'stopped after first failure; not run: ui shard 1 (stopped after ' <<<"$out" ||
		bad "TestU2Slow was not stopped by CHECK_FAILFAST_GRACE=0: $(grep -E 'stopped after|fast ' <<<"$out")"
) || bad "case crashed"

if [ -s "$T/failed" ]; then
	echo "zz_rev2_failfast_grace_zero_test: FAIL ($(sort -u "$T/failed" | tr '\n' ' '))"
	exit 1
fi
echo "zz_rev2_failfast_grace_zero_test: PASS"
