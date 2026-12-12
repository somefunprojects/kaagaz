#!/usr/bin/env bash
# Reviewer test (SMALL, round 1): a running shard stopped by CHECK_FAILFAST_GRACE after already
# printing `--- FAIL: TestX` loses `TestX` from `what failed` (and from kaagaz-land-failures.log)
# and leaves its module marked `NOT ALL RUN` instead of `FAIL`.
#
# When `sub/p shard 0` (module `sub`) fails first, already-running `ui shard 0` (module `.`)
# has printed `--- FAIL: TestU1Broken` and is hanging in a second test until killtree kills it
# at CHECK_FAILFAST_GRACE=1 before `FAIL\texample.com/t/ui` or `failed-0` is written.
# Because `failed=` awk only emits items upon seeing `^FAIL\t` (and resets on `^ok`), and
# `ui shard 1` passes with `ok\t...`, `ui: TestU1Broken` is dropped from `what failed` and module
# `.` reads `NOT ALL RUN` instead of `FAIL`.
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
bad() { echo "FAIL: $*"; echo 1 >>"$T/failed"; }

export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_SYSTEM=/dev/null GIT_AUTHOR_NAME=t GIT_AUTHOR_EMAIL=t@x GIT_COMMITTER_NAME=t GIT_COMMITTER_EMAIL=t@x
export TMPDIR="$T/tmp"
mkdir -p "$TMPDIR" "$T/bin"

cat >"$T/bin/go" <<'STUB'
#!/usr/bin/env bash
set -u
cmd=${1:-}
shift || true
mod=$(awk '$1=="module"{print $2; exit}' go.mod 2>/dev/null || echo "?")
case "$cmd" in
env)
	[ "${1:-}" = GOROOT ] && echo "$GOROOT"
	exit 0 ;;
list)
	case "$mod" in
	example.com/t) echo "example.com/t/ui" ;;
	example.com/t/sub) echo "example.com/t/sub/p" ;;
	esac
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
		if [ "$mod" = "example.com/t" ]; then
			printf 'TestU1Broken\nTestU2Pass\nTestU3Queued\nTestU4Queued\n'
		else
			printf 'TestSubFail\n'
		fi
		exit 0
	fi
	echo "$$" >>"$PIDLOG"
	if [ "$mod" = "example.com/t/sub" ]; then
		n=0; while [ ! -f "$T/u1_printed" ] && [ $n -lt 100 ]; do sleep 0.1; n=$((n + 1)); done
		sleep 0.2
		printf -- '--- FAIL: TestSubFail (0.01s)\n    sub failed\nFAIL\texample.com/t/sub/p\t0.010s\n'
		exit 1
	fi
	if [ "$mod" = "example.com/t" ]; then
		case "$run_pat" in
		*TestU1Broken*)
			printf -- '--- FAIL: TestU1Broken (0.01s)\n    ui also failed before hanging\n'
			: >"$T/u1_printed"
			sleep 15
			exit 1 ;;
		*TestU2Pass*)
			n=0; while [ ! -f "$T/u1_printed" ] && [ $n -lt 100 ]; do sleep 0.1; n=$((n + 1)); done
			printf 'ok  \texample.com/t/ui\t0.010s\n'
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
mkdir -p scripts/internal notes ui sub/p
cp "$ROOT/scripts/check" scripts/
cp "$ROOT/scripts/internal/lock.sh" "$ROOT/scripts/internal/gitenv.sh" scripts/internal/
printf 'module example.com/t\n\ngo 1.21\n' >go.mod
printf 'module example.com/t/sub\n\ngo 1.21\n' >sub/go.mod
printf 'package ui\n' >ui/ui.go
printf 'package p\n' >sub/p/p.go
# Weights ensure chain0, chains finish, then sub/p shard 0, ui shard 0 (TestU1Broken), ui shard 1
# (TestU2Pass) occupy the 3 slots while ui shard 2, 3 remain queued so CHECK_FAILFAST_GRACE=1 fires.
printf 'sub/p TestSubFail 100\nui TestU1Broken 90\nui TestU2Pass 80\nui TestU3Queued 10\nui TestU4Queued 1\n' >scripts/check.weights
git add . && git commit -q -m init

rc=0
out=$(T="$T" PIDLOG="$PIDLOG" CHECK_NOLOCK=1 CHECK_SHARD_PKGS="sub/p ui" CHECK_SHARDS=4 CHECK_JOBS=3 CHECK_FAILFAST_GRACE=1 \
	scripts/check fast 2>&1) || rc=$?
[ $rc = 1 ] || bad "exit $rc, want 1"

if ! echo "$out" | sed -n '/^what failed/,/^first failure/p' | grep -q 'ui: .*TestU1Broken'; then
	bad "TestU1Broken printed '--- FAIL: TestU1Broken' before grace stop, yet was dropped from 'what failed': $out"
fi
if ! echo "$out" | grep -qE '^modules .*: \. FAIL \('; then
	bad "module . had a printed TestU1Broken failure, yet was not marked FAIL: $(grep '^modules ' <<<"$out")"
fi

if [ -s "$T/failed" ]; then
	echo "zz_rev_failfast_stopped_failure_dropped_test: FAIL"
	exit 1
fi
echo "zz_rev_failfast_stopped_failure_dropped_test: PASS"
