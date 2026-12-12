#!/usr/bin/env bash
# Review2 test (BIG): false green in `scripts/check fast` when a `bgwait` subshell in the serial
# phase (or unsharded chain/vets) is killed.
#
# Sharded phase 1 checks `[ -f "$sd/done-$id" ]` so a killed job subshell marks `failed-lost` and
# fails the check. The serial phase (`bgwait runin ...`, line 610) and unsharded phase 1
# (`bgwait chain`, `bgwait vets`, lines 604-605) run in a background subshell via `bgwait` without
# checking `bgwait`'s exit status or a `done` marker. If the `bgwait runin` subshell is killed
# (e.g., SIGKILL / OOM) before writing `failed-$i`, `scripts/check fast` ignores the 137 exit,
# sees phase 1's `ok` (`ran > 0`), and exits 0 (PASS — FALSE GREEN) while the serial test never
# finished!
#
# Hermetic: own TMPDIR; CHECK_NOLOCK=1; kills only PIDs it recorded.
set -u
unset CHECK_LOCKED CHECK_NOLOCK LOCK KAAGAZ_CHECK_LOCK CHECK_SHARDS CHECK_JOBS CHECK_P CHECK_GOMAXPROCS CHECK_SHARD_TIMEOUT
ROOT=$(cd "$(dirname "$0")/.." && pwd)
. "$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)/internal/gitenv.sh" || exit 2
T=$(mktemp -d)
BG=()
killtree() {
	local c kids
	kids=$(ps -A -o pid= -o ppid= 2>/dev/null | awk -v p="$1" '$2 == p { print $1 }')
	for c in $kids; do killtree "$c"; done
	kill -9 "$1" 2>/dev/null || :
}
cleanup() {
	local p
	for p in ${BG[@]+"${BG[@]}"}; do killtree "$p"; done
	chmod -R u+w "$T" 2>/dev/null || :
	rm -rf "$T" 2>/dev/null || :
}
trap cleanup EXIT
bad=0
fail() { echo "FAIL: $*"; bad=1; }
ok() { echo "ok: $*"; }

export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_SYSTEM=/dev/null GIT_AUTHOR_NAME=t GIT_AUTHOR_EMAIL=t@x GIT_COMMITTER_NAME=t GIT_COMMITTER_EMAIL=t@x
export TMPDIR="$T/tmp" CHECK_NOLOCK=1 CHECK_NOCACHE=1
mkdir -p "$TMPDIR"

R="$T/repo"
git init -q -b editor "$R"
cd "$R" || exit 2
mkdir -p scripts/internal notes ui ser
cp "$ROOT/scripts/check" scripts/
cp "$ROOT/scripts/internal/lock.sh" "$ROOT/scripts/internal/gitenv.sh" scripts/internal/
printf 'module example.com/fgrev\n\ngo 1.21\n' >go.mod
cat >ui/ui_test.go <<'GO'
package ui

import "testing"

func TestU1(t *testing.T) {}
func TestU2(t *testing.T) {}
GO
cat >ser/ser_test.go <<'GO'
package ser

import (
	"fmt"
	"os"
	"testing"
	"time"
)

func TestSerialMustNotPassIfKilled(t *testing.T) {
	_ = os.WriteFile(os.Getenv("SER_PIDF"), []byte(fmt.Sprintf("%d\n", os.Getpid())), 0o644)
	time.Sleep(15 * time.Second)
	t.Fatal("this serial test would have failed if it had been allowed to finish")
}
GO
printf 'ser TestSerialMustNotPassIfKilled\n' >scripts/check.serial
gofmt -w ui/ui_test.go ser/ser_test.go
git add . && git commit -q -m base

PIDF="$T/ser.pid"
rm -f "$PIDF" "$T/out"
SER_PIDF="$PIDF" CHECK_SHARD_PKGS=ui CHECK_SHARDS=2 CHECK_JOBS=2 scripts/check fast >"$T/out" 2>&1 &
CP=$!; BG+=("$CP")

n=0; until [ -s "$PIDF" ]; do sleep 0.2; n=$((n + 1)); [ $n -lt 150 ] || break; done
if [ ! -s "$PIDF" ]; then
	fail "serial test never started: $(cat "$T/out")"
else
	SP=$(cat "$PIDF"); BG+=("$SP")
	# Find the `bgwait runin` subshell: direct child of $CP while serial phase is running.
	BGWAIT_PID=$(ps -A -o pid= -o ppid= 2>/dev/null | awk -v p="$CP" '$2 == p { print $1 }' | head -1)
	if [ -z "$BGWAIT_PID" ]; then
		fail "could not find bgwait child of check $CP"
	else
		# Kill the bgwait subshell (and record test process SP for cleanup after check exits).
		kill -9 "$BGWAIT_PID" 2>/dev/null || :
		wait "$CP"; rc=$?
		kill -9 "$SP" 2>/dev/null || :
		if [ "$rc" -eq 0 ]; then
			fail "FALSE GREEN: scripts/check fast exited 0 (PASS) after serial phase bgwait subshell ($BGWAIT_PID) was killed! Output: $(tail -5 "$T/out")"
		else
			ok "scripts/check fast failed (rc=$rc) when serial phase bgwait subshell was killed"
		fi
	fi
fi

[ "$bad" = 0 ] && echo "ok: zz_rev2_checkcap_falsegreen_test" || { echo "FAIL: zz_rev2_checkcap_falsegreen_test"; exit 1; }
