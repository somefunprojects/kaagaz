#!/usr/bin/env bash
# Reviewer test (BIG + SMALL, round 3): stopped chain attribution and module verdict bugs in
# stopmark() / failmark() (scripts/check:664-683).
#
# Cases:
#   1. (BIG — wrong attribution) Stopped single-package chains in root module (`b`) and sub-module
#      (`sub/p`): because `go test` streams unbuffered output for a single package, both print
#      `--- FAIL: Test...` before grace stops them. stopmark() (scripts/check:674) calls failmark
#      with `${mpaths[$i]}` (the module path, not the package), so `what failed` reports
#      `example.com/t: TestB1` instead of `b: TestB1` and `sub: TestSubP1` instead of
#      `sub/p: TestSubP1`.
#   2. (SMALL — wrong module verdict) Stopped multi-package chain (`chains` running `sub/p1` and
#      `sub/p2` in module `sub`): `sub/p1` finishes and prints `--- FAIL: TestP1` +
#      `FAIL\texample.com/t/sub/p1\t0.010s` while `sub/p2` is still running when grace stops
#      `chains`. Because `chains` is killed before `go test` exits, `runin` never writes
#      `$sd/failed-1`; failmark() then resets `f = 0` upon seeing `^FAIL\t` and also skips writing
#      `$sd/failed-1`. Result: `what failed` lists `sub/p1: TestP1`, yet the `modules` line reports
#      `sub NOT ALL RUN` instead of `sub FAIL`.
#
# Hermetic: stand-in `go`, own TMPDIR; kills only PIDs it recorded in cleanup.
set -eu
unset CHECK_LOCKED CHECK_NOLOCK LOCK KAAGAZ_CHECK_LOCK CHECK_SHARDS CHECK_JOBS CHECK_P CHECK_SHARD_TIMEOUT CHECK_FAILFAST CHECK_FAILFAST_GRACE
ROOT=$(cd "$(dirname "$0")/.." && pwd)
. "$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)/internal/gitenv.sh" || exit 2
export GOROOT="${GOROOT:-$(go env GOROOT)}"
T=$(mktemp -d)
PIDLOG="$T/spawned_pids"
kill_recorded() {
	local p
	[ -f "$PIDLOG" ] || return 0
	for p in $(sort -u "$PIDLOG"); do
		kill -9 "$p" 2>/dev/null || :
	done
}
cleanup() {
	kill_recorded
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
mod=$(awk '$1=="module"{print $2; exit}' go.mod 2>/dev/null || echo "?")
case "$cmd" in
env)
	[ "${1:-}" = GOROOT ] && echo "$GOROOT"
	exit 0 ;;
list)
	case "$mod" in
	example.com/t)
		printf 'example.com/t/ui\nexample.com/t/b\n' ;;
	example.com/t/sub)
		if [ "${CASE_MODE:-}" = single ]; then
			printf 'example.com/t/sub/p\n'
		else
			printf 'example.com/t/sub/p1\nexample.com/t/sub/p2\n'
		fi ;;
	esac
	exit 0 ;;
vet)
	exit 0 ;;
test)
	is_list=0 run_pat="" prev="" pkgs=""
	for a in "$@"; do
		if [ "$prev" = -run ]; then
			run_pat=$a
		else
			case "$a" in
			-list) is_list=1 ;;
			./* | . | example.com/*) pkgs="$pkgs $a" ;;
			esac
		fi
		prev=$a
	done
	if [ $is_list = 1 ]; then
		printf 'TestU1Fail\nTestU2Queued\n'
		exit 0
	fi
	echo "$$" >>"$PIDLOG"
	if [ "$mod" = "example.com/t" ] && [[ " $pkgs " == *" ./ui "* ]]; then
		n=0; while { [ ! -f "$T/r_b" ] || [ ! -f "$T/r_sub" ]; } && [ $n -lt 100 ]; do sleep 0.1; n=$((n + 1)); done
		sleep 0.2
		printf -- '--- FAIL: TestU1Fail (0.01s)\n    ui boom\nFAIL\texample.com/t/ui\t0.010s\n'
		exit 1
	fi
	if [ "$mod" = "example.com/t" ]; then
		if [ "${CASE_MODE:-}" = single ]; then
			# Single-package chain0 running example.com/t/b: streams unbuffered --- FAIL, then hangs.
			printf -- '--- FAIL: TestB1 (0.01s)\n    b failed before grace stop\n'
			: >"$T/r_b"
			sleep 20
			exit 1
		fi
		: >"$T/r_b"
		printf 'ok  \texample.com/t/b\t0.010s\n'
		exit 0
	fi
	if [ "$mod" = "example.com/t/sub" ]; then
		if [ "${CASE_MODE:-}" = single ]; then
			# Single-package chains running example.com/t/sub/p: streams unbuffered --- FAIL, then hangs.
			printf -- '--- FAIL: TestSubP1 (0.01s)\n    sub/p failed before grace stop\n'
			: >"$T/r_sub"
			sleep 20
			exit 1
		else
			# Multi-package chains running sub/p1 and sub/p2: sub/p1 finishes and prints full FAIL line,
			# while sub/p2 keeps running until grace stops the chain.
			printf -- '--- FAIL: TestP1 (0.01s)\n    p1 failed\nFAIL\texample.com/t/sub/p1\t0.010s\n'
			: >"$T/r_sub"
			sleep 20
			exit 1
		fi
	fi
	exit 0 ;;
esac
STUB
chmod +x "$T/bin/go"
export PATH="$T/bin:$PATH"

R="$T/repo"
git init -q -b editor "$R"
cd "$R"
mkdir -p scripts/internal notes ui b sub/p sub/p1 sub/p2
cp "$ROOT/scripts/check" scripts/
cp "$ROOT/scripts/internal/lock.sh" "$ROOT/scripts/internal/gitenv.sh" scripts/internal/
printf 'module example.com/t\n\ngo 1.21\n' >go.mod
printf 'module example.com/t/sub\n\ngo 1.21\n' >sub/go.mod
printf 'package ui\n' >ui/ui.go
printf 'package b\n' >b/b.go
printf 'package p\n' >sub/p/p.go
printf 'package p1\n' >sub/p1/p1.go
printf 'package p2\n' >sub/p2/p2.go
printf 'ui TestU1Fail 100\nui TestU2Queued 10\n' >scripts/check.weights
git add . && git commit -q -m init

# 1. Stopped single-package chains in root module (b) and sub-module (sub/p).
CASE=1-single-pkg-chain-attribution
(
	rm -f "$T/r_b" "$T/r_sub" notes/CHECK.md
	rc=0
	out=$(T="$T" PIDLOG="$PIDLOG" CASE_MODE=single CHECK_NOLOCK=1 CHECK_SHARD_PKGS=ui CHECK_SHARDS=2 CHECK_JOBS=3 CHECK_FAILFAST_GRACE=1 \
		scripts/check fast 2>&1) || rc=$?
	[ $rc = 1 ] || bad "exit $rc, want 1"
	wf=$(sed -n '/^what failed/,/^first failure/p' <<<"$out")
	if ! grep -q '^  b: TestB1$' <<<"$wf"; then
		bad "stopped single-package root chain misattributed TestB1 (want '  b: TestB1'): $wf"
	fi
	if ! grep -q '^  sub/p: TestSubP1$' <<<"$wf"; then
		bad "stopped single-package sub-module chain misattributed TestSubP1 (want '  sub/p: TestSubP1'): $wf"
	fi
	kill_recorded
) || bad "case crashed"

# 2. Stopped multi-package chain where package 1 already emitted a complete FAIL line.
CASE=2-multi-pkg-chain-module-verdict
(
	rm -f "$T/r_b" "$T/r_sub" notes/CHECK.md
	rc=0
	out=$(T="$T" PIDLOG="$PIDLOG" CASE_MODE=multi CHECK_NOLOCK=1 CHECK_SHARD_PKGS=ui CHECK_SHARDS=2 CHECK_JOBS=3 CHECK_FAILFAST_GRACE=1 \
		scripts/check fast 2>&1) || rc=$?
	[ $rc = 1 ] || bad "exit $rc, want 1"
	wf=$(sed -n '/^what failed/,/^first failure/p' <<<"$out")
	grep -q '^  sub/p1: TestP1$' <<<"$wf" || bad "expected sub/p1: TestP1 in what failed: $wf"
	if ! grep -qE '^modules .*, sub FAIL \(' <<<"$out"; then
		bad "module sub had a full FAIL line for sub/p1 before grace stop, yet was not marked FAIL: $(grep '^modules ' <<<"$out")"
	fi
	kill_recorded
) || bad "case crashed"

if [ -s "$T/failed" ]; then
	echo "zz_rev3_failfast_chain_attribution_test: FAIL ($(sort -u "$T/failed" | tr '\n' ' '))"
	exit 1
fi
echo "zz_rev3_failfast_chain_attribution_test: PASS"
