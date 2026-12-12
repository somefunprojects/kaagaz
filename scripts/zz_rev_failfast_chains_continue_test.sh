#!/usr/bin/env bash
# Reviewer test (SMALL, round 1): chains (`chain0`, `chains`), `vets`, and the unsharded `else`
# branch continue starting new `go test` and `go vet` invocations after a failure.
#
# Cases:
#   1. `chain0` fails in its `rest-nocache` step: `chain0` still starts `go test` on `rest`.
#   2. `chains` starts module `sub1`; `chain0` (or `sub1`) fails: `chains` still starts `go test`
#      on module `sub2` and `go vet ./...` on every module.
#   3. Unsharded `else` branch (`CHECK_SHARDS=1`): module `.` fails, yet module `sub1` and `go vet`
#      still start afterward.
#
# Hermetic: stand-in `go`, own TMPDIR; no real repo or lock touched.
set -eu
unset CHECK_LOCKED CHECK_NOLOCK LOCK KAAGAZ_CHECK_LOCK CHECK_SHARDS CHECK_JOBS CHECK_P CHECK_SHARD_TIMEOUT CHECK_FAILFAST CHECK_FAILFAST_GRACE CHECK_NOCACHE # a caller's CHECK_NOCACHE changes what the chains run (12-11 false red)
ROOT=$(cd "$(dirname "$0")/.." && pwd)
. "$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)/internal/gitenv.sh" || exit 2
export GOROOT="${GOROOT:-$(go env GOROOT)}"
T=$(mktemp -d)
cleanup() { chmod -R u+w "$T" 2>/dev/null || :; rm -rf "$T" 2>/dev/null || :; }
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
	example.com/t) printf 'example.com/t/ui\nexample.com/t/nc\nexample.com/t/rest\n' ;;
	example.com/t/sub1) echo "example.com/t/sub1" ;;
	example.com/t/sub2) echo "example.com/t/sub2" ;;
	esac
	exit 0 ;;
vet)
	echo "vet $mod" >>"$INV"
	exit 0 ;;
test)
	is_list=0 pkgs=""
	for a in "$@"; do
		case "$a" in
		-list) is_list=1 ;;
		-*) ;;
		example.com/* | ./* | .) pkgs="$pkgs $a" ;;
		esac
	done
	if [ $is_list = 1 ]; then
		printf 'TestU1\nTestU2\n'
		exit 0
	fi
	echo "test $mod:$pkgs" >>"$INV"
	if [ "$mod" = "example.com/t" ] && [[ " $pkgs " == *" example.com/t/nc "* || " $pkgs " == *" ./nc "* ]]; then
		[ -n "${WAIT_FOR_SUB1:-}" ] && { n=0; while [ ! -f "$T/sub1_started" ] && [ $n -lt 100 ]; do sleep 0.05; n=$((n + 1)); done; }
		printf -- '--- FAIL: TestNC (0.01s)\n    nc failed\nFAIL\texample.com/t/nc\t0.010s\n'
		exit 1
	fi
	if [ "$mod" = "example.com/t/sub1" ]; then
		: >"$T/sub1_started"
		sleep 0.5
	fi
	for p in $pkgs; do printf 'ok  \t%s\t0.010s\n' "$p"; done
	exit 0 ;;
esac
STUB
chmod +x "$T/bin/go"
export PATH="$T/bin:$PATH"

R="$T/repo"
git init -q -b editor "$R"
cd "$R"
mkdir -p scripts/internal notes ui nc rest sub1 sub2
cp "$ROOT/scripts/check" scripts/
cp "$ROOT/scripts/internal/lock.sh" "$ROOT/scripts/internal/gitenv.sh" scripts/internal/
printf 'module example.com/t\n\ngo 1.21\n' >go.mod
printf 'module example.com/t/sub1\n\ngo 1.21\n' >sub1/go.mod
printf 'module example.com/t/sub2\n\ngo 1.21\n' >sub2/go.mod
printf 'package ui\n' >ui/ui.go
printf 'package nc\n' >nc/nc.go
printf 'package rest\n' >rest/rest.go
printf 'package sub1\n' >sub1/sub1.go
printf 'package sub2\n' >sub2/sub2.go
printf 'pkg nc  test nocache chain order\n' >scripts/check.nocache
git add . && git commit -q -m init

# 1. chain0 fails in rest-nocache (nc): chain0 must not start rest afterwards.
CASE=1-chain0-rest-after-nocache-fail
(
	rm -f "$T/inv" "$T/sub1_started" notes/CHECK.md
	rc=0
	out=$(T="$T" INV="$T/inv" WAIT_FOR_SUB1=1 CHECK_NOLOCK=1 CHECK_SHARD_PKGS=ui CHECK_SHARDS=2 CHECK_JOBS=2 \
		scripts/check fast 2>&1) || rc=$?
	[ $rc = 1 ] || bad "exit $rc"
	if grep -q 'example.com/t/rest' "$T/inv"; then
		bad "chain0 started go test on rest after nc already failed: $(cat "$T/inv")"
	fi
) || bad "case crashed"

# 2. chains already started sub1 when chain0 failed: chains must not start sub2 or go vet afterwards.
CASE=2-chains-sub2-and-vet-after-fail
(
	rm -f "$T/inv" "$T/sub1_started" notes/CHECK.md
	rc=0
	out=$(T="$T" INV="$T/inv" WAIT_FOR_SUB1=1 CHECK_NOLOCK=1 CHECK_SHARD_PKGS=ui CHECK_SHARDS=2 CHECK_JOBS=2 \
		scripts/check fast 2>&1) || rc=$?
	[ $rc = 1 ] || bad "exit $rc"
	if grep -q 'example.com/t/sub2' "$T/inv" || grep -q '^vet ' "$T/inv"; then
		bad "chains started sub2 or go vet after failure: $(cat "$T/inv")"
	fi
) || bad "case crashed"

# 3. Unsharded else branch (CHECK_SHARDS=1): root module fails, yet sub1/sub2/vet still run.
CASE=3-unsharded-else-continues
(
	rm -f "$T/inv" "$T/sub1_started" notes/CHECK.md
	rc=0
	out=$(T="$T" INV="$T/inv" WAIT_FOR_SUB1="" CHECK_NOLOCK=1 CHECK_SHARD_PKGS=ui CHECK_SHARDS=1 \
		scripts/check fast 2>&1) || rc=$?
	[ $rc = 1 ] || bad "exit $rc"
	if grep -q 'example.com/t/sub1' "$T/inv" || grep -q '^vet ' "$T/inv"; then
		bad "unsharded chain/vets started sub1 or go vet after root module failed: $(cat "$T/inv")"
	fi
) || bad "case crashed"

if [ -s "$T/failed" ]; then
	echo "zz_rev_failfast_chains_continue_test: FAIL ($(sort -u "$T/failed" | tr '\n' ' '))"
	exit 1
fi
echo "zz_rev_failfast_chains_continue_test: PASS"
