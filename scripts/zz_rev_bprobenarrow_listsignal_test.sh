#!/usr/bin/env bash
# Reviewer test (mach/bprobe-refuse-narrow, SMALL): scripts/bprobe runs `go test -list` inside
# btest_accepts before installing any signal trap or PID tracking. Sending SIGTERM to bprobe while
# `go test -list` is running kills bprobe but orphans the `go test -list` child process, leaving it
# running in the background.
set -eu
unset CHECK_LOCKED CHECK_NOLOCK CHECK_LOCK_BAIL LOCK KAAGAZ_CHECK_LOCK KAAGAZ_BTEST_LOCK KAAGAZ_LAND_LOG KAAGAZ_LAND_RUNS LOCK_TICKET LOCK_ARRIVAL BTEST_MAX BTEST_LOCKED
ROOT=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
. "$ROOT/scripts/internal/gitenv.sh" || exit 2
REAL_GO=$(command -v go)
T=$(mktemp -d)
PIDS=""
cleanup() {
	local p
	for p in $PIDS; do kill "$p" 2>/dev/null || :; done
	if [ -s "$T/go.pid" ]; then
		p=$(cat "$T/go.pid" 2>/dev/null || true)
		[ -n "$p" ] && kill "$p" 2>/dev/null || :
	fi
	rm -rf "$T" 2>/dev/null || :
}
trap cleanup EXIT
export TMPDIR="$T/tmp" GOWORK=off
mkdir -p "$TMPDIR" "$T/bin"
export KAAGAZ_CHECK_LOCK="$T/check.lock" KAAGAZ_BTEST_LOCK="$T/btest.lock" KAAGAZ_LAND_RUNS="$T/runs.log"

# Stand-in go: passes `go env` to the real go, blocks on `go test -list` recording its own PID.
cat >"$T/bin/go" <<EOF
#!/bin/sh
if [ "\$1" = "env" ]; then exec "$REAL_GO" "\$@"; fi
if [ "\$1" = "test" ] && [ "\$2" = "-list" ]; then
	echo \$\$ >"$T/go.pid"
	exec sleep 30
fi
exit 0
EOF
chmod +x "$T/bin/go"

(PATH="$T/bin:$PATH" exec "$ROOT/scripts/bprobe" . TestAlpha) >"$T/bp.out" 2>&1 &
bp=$!
PIDS="$PIDS $bp"

for _ in $(seq 1 50); do
	[ -s "$T/go.pid" ] && break
	sleep 0.1
done
gpid=$(cat "$T/go.pid" 2>/dev/null || true)
[ -n "$gpid" ] || { echo "SETUP FAIL: stand-in go test -list never started: $(cat "$T/bp.out")"; exit 1; }

kill -TERM "$bp"
for _ in $(seq 1 30); do
	kill -0 "$bp" 2>/dev/null || break
	sleep 0.1
done
if kill -0 "$bp" 2>/dev/null; then
	echo "FAIL: bprobe ignored SIGTERM during go test -list"
	exit 1
fi
wait "$bp" 2>/dev/null || true

# Give any child cleanup a moment to take effect.
for _ in $(seq 1 10); do
	kill -0 "$gpid" 2>/dev/null || break
	sleep 0.1
done
if kill -0 "$gpid" 2>/dev/null; then
	echo "FAIL: SIGTERM to bprobe during go test -list orphaned child pid $gpid"
	exit 1
fi
[ -z "$(ls "$KAAGAZ_CHECK_LOCK.q" 2>/dev/null || true)" ] || { echo "FAIL: ticket left behind"; exit 1; }
echo PASS
