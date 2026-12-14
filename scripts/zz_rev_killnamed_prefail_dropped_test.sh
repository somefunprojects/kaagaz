#!/usr/bin/env bash
# Reviewer test (SMALL): a `go test` that prints `--- FAIL: TestPreFail` and is then killed by a
# signal drops `TestPreFail` from `what failed`, naming only `go test killed` (unlike stopmark and
# lostjob, which call failmark to keep any printed `--- FAIL:`/`panic:` in `what failed`).
# Note: on `editor` before 59e0e6f10, `what failed` was `(0)` here too; 59e0e6f10 adds the kill
# line without closing the prior `--- FAIL:` output via failmark.
#
# Hermetic: throwaway module, stand-in `go`, own TMPDIR.
set -eu
unset CHECK_LOCKED CHECK_NOLOCK LOCK KAAGAZ_CHECK_LOCK CHECK_SHARDS CHECK_JOBS CHECK_P CHECK_SHARD_TIMEOUT CHECK_FAILFAST CHECK_FAILFAST_GRACE CHECK_SHARD_PKGS
ROOT=$(cd "$(dirname "$0")/.." && pwd)
. "$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)/internal/gitenv.sh" || exit 2
T=$(mktemp -d)
cleanup() { chmod -R u+w "$T" 2>/dev/null || :; rm -rf "$T" 2>/dev/null || :; }
trap cleanup EXIT

export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_SYSTEM=/dev/null GIT_AUTHOR_NAME=t GIT_AUTHOR_EMAIL=t@x GIT_COMMITTER_NAME=t GIT_COMMITTER_EMAIL=t@x
export TMPDIR="$T/tmp"
mkdir -p "$TMPDIR" "$T/bin"
REALGO=$(command -v go)
export REALGO GOROOT="${GOROOT:-$("$REALGO" env GOROOT)}"

cat >"$T/bin/go" <<'SH'
#!/usr/bin/env bash
if [ "${1:-}" = test ] && [ -n "${PREFAIL_KILL:-}" ] && [[ " $* " =~ $PREFAIL_KILL ]]; then
	printf -- '--- FAIL: TestU1 (0.01s)\n    ui_test.go:10: real failure before kill\n'
	kill -KILL $$
fi
exec "$REALGO" "$@"
SH
chmod +x "$T/bin/go"

export PATH="$T/bin:$PATH" CHECK_NOLOCK=1 CHECK_NOCACHE=1

cd "$T"
git init -q -b editor repo
cd repo
mkdir -p scripts/internal notes ui
cp "$ROOT/scripts/check" scripts/
cp "$ROOT/scripts/internal/lock.sh" "$ROOT/scripts/internal/gitenv.sh" scripts/internal/
printf 'module example.com/t\n\ngo 1.21\n' >go.mod
cat >ui/ui_test.go <<'GO'
package ui

import (
	"os"
	"testing"
)

func TestU1(t *testing.T) {
	if os.Getenv("FAILU1") == "1" {
		t.Fatal("real failure")
	}
}

func TestU2(t *testing.T) {}
GO
git add . && git commit -q -m x

# Setup check: normal failure of TestU1 is named `ui: TestU1` in what failed.
rm -f notes/CHECK.md
rc=0
setup_out=$(FAILU1=1 CHECK_SHARD_PKGS=ui CHECK_SHARDS=2 CHECK_JOBS=2 scripts/check fast 2>&1) || rc=$?
if [ "$rc" != 1 ] || ! sed -n '/^what failed/,/^first failure/p' <<<"$setup_out" | grep -q '^  ui: TestU1$'; then
	echo "SETUP FAIL: normal TestU1 failure not named in what failed (rc=$rc): $setup_out"
	exit 2
fi
echo "setup check: PASS (normal TestU1 failure named as ui: TestU1)"

# Bug check: TestU1 prints `--- FAIL: TestU1` before `go test` is SIGKILLed.
rm -f notes/CHECK.md
rc=0
out=$(PREFAIL_KILL=' -run \^\(TestU1\)\$ ' CHECK_SHARD_PKGS=ui CHECK_SHARDS=2 CHECK_JOBS=2 scripts/check fast 2>&1) || rc=$?
wf=$(sed -n '/^what failed/,/^first failure/p' <<<"$out")
if [ "$rc" != 1 ] || ! grep -qE '^  ui shard [01]: go test killed \(signal 9;' <<<"$wf" || ! grep -q '^failed tests: 1 top-level;' <<<"$out"; then
	echo "SETUP FAIL: killed go test after printed FAIL did not behave as expected (rc=$rc): $out"
	exit 2
fi
if ! grep -q '^  ui: TestU1$' <<<"$wf"; then
	echo "FAIL: TestU1 printed '--- FAIL: TestU1' before SIGKILL, yet what failed dropped it:"
	printf '%s\n' "$wf"
	echo "zz_rev_killnamed_prefail_dropped_test: FAIL"
	exit 1
fi
echo "zz_rev_killnamed_prefail_dropped_test: PASS"
