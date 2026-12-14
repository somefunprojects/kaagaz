#!/usr/bin/env bash
# Reviewer test (BIG): runin writes $sd/failed-$i before running $(memnow) and writing
# $sd/killed-${f##*/}, so fail-fast can kill the killed job itself before its kill record is written.
#
# In scripts/check:428-430:
#   [ $rc = 0 ] || echo 1 >"$sd/failed-$i"
#   case $k in ... esac
#   [ $rc -le 128 ] || printf ... "$(memnow)" >"$sd/killed-${f##*/}"
# When a sharded job's `go test` dies by SIGKILL, line 428 makes `anyfail` true immediately while
# line 430 is still spawning `memnow` (memory_pressure + ps) and before `done-$id` is written.
# With CHECK_FAILFAST_GRACE=0 (or whenever memnow outlasts remaining grace under memory pressure),
# the parent fail-fast loop sees `anyfail` and kills this very job via `stopgroups` before
# `killed-*` is written. Because the job is in `$run`, `lostjob` skips it and `stopmark` sees no
# output: the summary reverts to `what failed (0):` with blank `first failure:` and misnames the
# killed shard as `(stopped after N s)`.
#
# Hermetic: throwaway module, stand-in `go` and `memory_pressure`, own TMPDIR.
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
if [ "${1:-}" = test ] && [ -n "${KILLGO:-}" ] && [[ " $* " =~ $KILLGO ]]; then
	kill -KILL $$
fi
exec "$REALGO" "$@"
SH
chmod +x "$T/bin/go"

REALMP=$(command -v memory_pressure 2>/dev/null || true)
cat >"$T/bin/memory_pressure" <<SH
#!/usr/bin/env bash
[ -z "\${MP_DELAY:-}" ] || sleep "\$MP_DELAY"
if [ -n "$REALMP" ]; then exec "$REALMP" "\$@"; fi
echo "System-wide memory free percentage: 50%"
SH
chmod +x "$T/bin/memory_pressure"

export PATH="$T/bin:$PATH" CHECK_NOLOCK=1 CHECK_NOCACHE=1

cd "$T"
git init -q -b editor repo
cd repo
mkdir -p scripts/internal notes a ui
cp "$ROOT/scripts/check" scripts/
cp "$ROOT/scripts/internal/lock.sh" "$ROOT/scripts/internal/gitenv.sh" scripts/internal/
printf 'module example.com/t\n\ngo 1.21\n' >go.mod
printf 'package a\n\nimport "testing"\n\nfunc TestA(t *testing.T) {}\n' >a/a_test.go
cat >ui/ui_test.go <<'GO'
package ui

import "testing"

func TestU1(t *testing.T) {}

func TestU2(t *testing.T) {}
GO
git add . && git commit -q -m x

# Setup check: with CHECK_FAILFAST=0 and the same slow memory_pressure, the kill IS named.
rm -f notes/CHECK.md
rc=0
setup_out=$(MP_DELAY=1.5 KILLGO=' -run \^\(TestU1\)\$ ' CHECK_SHARD_PKGS=ui CHECK_SHARDS=2 CHECK_JOBS=4 CHECK_FAILFAST=0 scripts/check fast 2>&1) || rc=$?
if [ "$rc" != 1 ] || ! grep -q '^what failed (1):$' <<<"$setup_out" || ! grep -qE '^  ui shard [01]: go test killed \(signal 9;' <<<"$setup_out"; then
	echo "SETUP FAIL: baseline without fail-fast did not name the kill (rc=$rc): $setup_out"
	exit 2
fi
echo "setup check: PASS (without fail-fast, killed shard is named)"

# Bug check: with fail-fast (CHECK_FAILFAST_GRACE=0), runin writes failed-0 before memnow finishes,
# so fail-fast kills the killed shard itself before killed-* is written.
rm -f notes/CHECK.md
rc=0
out=$(MP_DELAY=1.5 KILLGO=' -run \^\(TestU1\)\$ ' CHECK_SHARD_PKGS=ui CHECK_SHARDS=2 CHECK_JOBS=4 CHECK_FAILFAST_GRACE=0 scripts/check fast 2>&1) || rc=$?
fails=0
bad() { echo "FAIL: $*"; fails=$((fails + 1)); }
[ "$rc" = 1 ] || bad "exit $rc, want 1"
grep -q '^what failed (1):$' <<<"$out" || bad "want 'what failed (1):', got: $(grep -E '^(stopped |what failed|  )' <<<"$out")"
grep -qE '^  ui shard [01]: go test killed \(signal 9;' <<<"$out" || bad "killed shard missing from what failed (reverted to what failed (0)): $(grep -E '^(stopped |what failed|  )' <<<"$out")"

if [ "$fails" -gt 0 ]; then
	echo "zz_rev_killnamed_failfast_race_test: FAIL ($fails)"
	exit 1
fi
echo "zz_rev_killnamed_failfast_race_test: PASS"
