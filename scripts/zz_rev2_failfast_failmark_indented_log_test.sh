#!/usr/bin/env bash
# Reviewer test (SMALL, round 2): failmark() falsely marks a non-failing stopped shard as FAIL
# when a running test logged an indented `    --- FAIL: ...` line.
#
# Per scripts/check:832-834, indented `--- FAIL:` text inside a test's log is not a test failure
# unless it is a child of a depth-0 `--- FAIL:`. And per the fail-fast promise, a stopped job that
# printed no failure stays `NOT ALL RUN` (not reported as `FAIL <pkg> (stopped)`).
# Because failmark() (scripts/check:679) matches `/^ *--- FAIL: |^panic: /` with arbitrary leading
# spaces, a passing/running test that logs `    --- FAIL: TestLogged (0.01s)` before being stopped
# at grace gets `FAIL\tui (stopped)` appended and `failed-0` written, turning module `.` from
# `NOT ALL RUN` into `FAIL` and adding a bogus `ui: no test named; last output: ...` entry to
# `what failed`.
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
			printf 'TestU1LogsOnly\nTestU2Queued\n'
		else
			printf 'TestSubFail\n'
		fi
		exit 0
	fi
	echo "$$" >>"$PIDLOG"
	if [ "$mod" = "example.com/t/sub" ]; then
		n=0; while [ ! -f "$T/u1_logged" ] && [ $n -lt 100 ]; do sleep 0.1; n=$((n + 1)); done
		sleep 0.2
		printf -- '--- FAIL: TestSubFail (0.01s)\n    sub failed\nFAIL\texample.com/t/sub/p\t0.010s\n'
		exit 1
	fi
	if [ "$mod" = "example.com/t" ]; then
		# Not failing: only prints indented log text containing `--- FAIL:`, then keeps running.
		printf '    parser_test.go:12: sample input:\n    --- FAIL: TestLoggedExample (0.01s)\n'
		: >"$T/u1_logged"
		sleep 15
		exit 0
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
printf 'sub/p TestSubFail 100\nui TestU1LogsOnly 90\nui TestU2Queued 10\n' >scripts/check.weights
git add . && git commit -q -m init

rc=0
out=$(T="$T" PIDLOG="$PIDLOG" CHECK_NOLOCK=1 CHECK_SHARD_PKGS="sub/p ui" CHECK_SHARDS=2 CHECK_JOBS=2 CHECK_FAILFAST_GRACE=1 \
	scripts/check fast 2>&1) || rc=$?
[ $rc = 1 ] || bad "exit $rc, want 1"

if echo "$out" | sed -n '/^what failed/,/^first failure/p' | grep -q '^  ui: '; then
	bad "non-failing stopped shard that logged indented '--- FAIL:' was falsely listed under 'what failed': $out"
fi
if ! echo "$out" | grep -qE '^modules .*: \. NOT ALL RUN \('; then
	bad "module . had no real failure, yet was not marked NOT ALL RUN: $(grep '^modules ' <<<"$out")"
fi

if [ -s "$T/failed" ]; then
	echo "zz_rev2_failfast_failmark_indented_log_test: FAIL"
	exit 1
fi
echo "zz_rev2_failfast_failmark_indented_log_test: PASS"
