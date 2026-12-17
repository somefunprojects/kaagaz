#!/usr/bin/env bash
# Reviewer test (BIG): scripts/check fast resets `h0` and `held` whenever $LOCK/pid reads empty
# (e.g. truncated while being written) or unreadable while $LOCK is still held by the same
# stuck holder. A brief empty/unreadable read wipes out accumulated hold time, and a flapping
# empty/unreadable read prevents the bail from ever firing.
set -u
unset CHECK_LOCKED CHECK_NOLOCK CHECK_LOCK_BAIL LOCK KAAGAZ_CHECK_LOCK KAAGAZ_BTEST_LOCK BTEST_LOCKED GOFLAGS LOCK_ARRIVAL held
ROOT=$(cd "$(dirname "$0")/.." && pwd)
. "$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)/internal/gitenv.sh" || exit 2
T=$(mktemp -d)
pids=""
trap '{ for p in $pids; do kill "$p" 2>/dev/null || :; done; chmod -R u+w "$T" 2>/dev/null || :; rm -rf "$T" 2>/dev/null || :; } 2>/dev/null' EXIT
fails=0
bad() { echo "FAIL [$case]: $*"; fails=1; }
export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_SYSTEM=/dev/null GIT_AUTHOR_NAME=t GIT_AUTHOR_EMAIL=t@x GIT_COMMITTER_NAME=t GIT_COMMITTER_EMAIL=t@x
export TMPDIR="$T/tmp"; mkdir -p "$TMPDIR" "$T/bin"
export KAAGAZ_CHECK_LOCK="$TMPDIR/kaagaz-check.lock" KAAGAZ_BTEST_LOCK="$TMPDIR/kaagaz-btest.lock"
printf '#!/bin/sh\nexit 0\n' >"$T/bin/go"; chmod +x "$T/bin/go"
export PATH="$T/bin:$PATH"
cd "$T" && git init -q -b editor repo && cd repo || exit 2
mkdir -p scripts/internal; cp "$ROOT/scripts/check" scripts/; cp "$ROOT/scripts/internal/lock.sh" "$ROOT/scripts/internal/gitenv.sh" scripts/internal/
printf '#!/bin/sh\necho "scans: planted FAIL"\nexit 1\n' >scripts/scans; chmod +x scripts/scans
git add . && git commit -q -m x

hold() {
	sleep 300 >/dev/null 2>&1 & holder=$!; pids="$pids $holder"
	rm -rf "$KAAGAZ_CHECK_LOCK"; mkdir "$KAAGAZ_CHECK_LOCK"
	echo "$holder" >"$KAAGAZ_CHECK_LOCK/pid"
}

wait_for_first_poll() {
	local out=$1 i
	for i in $(seq 1 100); do
		grep -q "another check is running (pid $holder); waiting" "$out" 2>/dev/null && return 0
		sleep 0.1
	done
	return 1
}

# Case 1: $LOCK/pid is briefly truncated (empty while being written) across polls, while the same
# live holder keeps $LOCK continuously. Total hold ~22s >> CHECK_LOCK_BAIL=8.
case=flap-empty
hold
CHECK_LOCK_BAIL=8 scripts/check fast >"$T/c1.out" 2>&1 & ck=$!; pids="$pids $ck"
wait_for_first_poll "$T/c1.out" || bad "check never logged waiting: $(cat "$T/c1.out")"
for _ in 1 2; do
	sleep 2.5
	: >"$KAAGAZ_CHECK_LOCK/pid"
	sleep 4
	echo "$holder" >"$KAAGAZ_CHECK_LOCK/pid"
	sleep 3.5
done
sleep 2
if kill -0 "$ck" 2>/dev/null; then
	bad "check never bailed from one stuck holder whose pid file briefly read empty twice (bail 8 s, waited ~22 s): $(cat "$T/c1.out")"
	kill "$ck" 2>/dev/null; wait "$ck" 2>/dev/null || :
else
	grep -q "pid $holder has held the check lock" "$T/c1.out" || bad "bail line did not name holder $holder: $(cat "$T/c1.out")"
	grep -q 'running without it' "$T/c1.out" || bad "no bail line: $(cat "$T/c1.out")"
fi
kill "$holder" 2>/dev/null; wait "$holder" 2>/dev/null || :
rm -rf "$KAAGAZ_CHECK_LOCK"

# Case 2: $LOCK/pid is briefly unreadable (chmod 000) across polls (skipped when running as root).
if [ "$(id -u)" != 0 ]; then
	case=flap-unreadable
	hold
	CHECK_LOCK_BAIL=8 scripts/check fast >"$T/c2.out" 2>&1 & ck=$!; pids="$pids $ck"
	wait_for_first_poll "$T/c2.out" || bad "check never logged waiting: $(cat "$T/c2.out")"
	for _ in 1 2; do
		sleep 2.5
		chmod 000 "$KAAGAZ_CHECK_LOCK/pid"
		sleep 4
		chmod 644 "$KAAGAZ_CHECK_LOCK/pid"
		sleep 3.5
	done
	sleep 2
	if kill -0 "$ck" 2>/dev/null; then
		bad "check never bailed from one stuck holder whose pid file was briefly unreadable twice (bail 8 s, waited ~22 s): $(cat "$T/c2.out")"
		kill "$ck" 2>/dev/null; wait "$ck" 2>/dev/null || :
	else
		grep -q "pid $holder has held the check lock" "$T/c2.out" || bad "bail line did not name holder $holder: $(cat "$T/c2.out")"
		grep -q 'running without it' "$T/c2.out" || bad "no bail line: $(cat "$T/c2.out")"
	fi
	kill "$holder" 2>/dev/null; wait "$holder" 2>/dev/null || :
	rm -rf "$KAAGAZ_CHECK_LOCK"
fi

[ $fails = 0 ] && echo "zz_rev_checkbail_empty_pid_flap_test: ok" || exit 1
