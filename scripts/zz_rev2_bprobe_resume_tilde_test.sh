#!/usr/bin/env bash
# Reviewer test (round 2, mach/probe-rows-xs): promise (4), the resume line bprobe prints when it
# queues pastes back as the same command. bprobe quotes it with printf %q, and macOS's bash 3.2
# leaves a leading "~" bare (bash 5 writes \~), so an argument '~root' or '~/c.out' comes back,
# pasted into zsh or bash, as /var/root or a home path: a different command. Private check lock
# held by a sleep this test starts; kills only the pids it recorded.
set -u
unset CHECK_LOCKED CHECK_NOLOCK LOCK KAAGAZ_CHECK_LOCK KAAGAZ_BTEST_LOCK KAAGAZ_LAND_LOG KAAGAZ_LAND_RUNS LOCK_TICKET LOCK_RETICKET LOCK_ARRIVAL BTEST_LOCKED BTEST_T0 BTEST_MAX
ROOT=$(cd "$(dirname "$0")/.." && pwd)
. "$ROOT/scripts/internal/gitenv.sh" || exit 2
T=$(mktemp -d)
PIDS=()
cleanup() {
	local p
	for p in "${PIDS[@]+"${PIDS[@]}"}"; do kill -9 "$p" 2>/dev/null || :; wait "$p" 2>/dev/null || :; done
	rm -rf "$T" 2>/dev/null || :
}
trap cleanup EXIT
export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_SYSTEM=/dev/null
export TMPDIR="$T/tmp" GOWORK=off
mkdir -p "$TMPDIR"
export KAAGAZ_CHECK_LOCK="$TMPDIR/kaagaz-check.lock" KAAGAZ_BTEST_LOCK="$TMPDIR/kaagaz-btest.lock" KAAGAZ_LAND_RUNS="$T/runs.log"
case " ${GOFLAGS:-} " in *" -trimpath "*) ;; *) export GOFLAGS="${GOFLAGS:+$GOFLAGS }-trimpath" ;; esac
[ -n "${GOROOT:-}" ] || export GOROOT="$(go env GOROOT)"
BP="$ROOT/scripts/bprobe"
sleep 300 & holder=$!; PIDS+=("$holder")
mkdir "$KAAGAZ_CHECK_LOCK"; echo "$holder" >"$KAAGAZ_CHECK_LOCK/pid"

"$BP" ./x '~root' -count=2 '-coverprofile=~/c.out' 2>"$T/e" & bp=$!; PIDS+=("$bp")
for _ in $(seq 1 50); do grep -q '^bprobe: queued' "$T/e" 2>/dev/null && break; sleep 0.1; done
line=$(grep '^bprobe: queued' "$T/e") || { echo "FAIL: no queued line: $(cat "$T/e")"; exit 1; }
kill -TERM "$bp" 2>/dev/null; wait "$bp" 2>/dev/null
cmd=${line#*rerun: }
bad=0
for sh in "zsh -f" "/bin/bash"; do
	got=$($sh -c "set -- $cmd; printf '%s\n' \"\$4\" \"\$6\"" 2>&1)
	want=$(printf '%s\n' '~root' '-coverprofile=~/c.out')
	[ "$got" = "$want" ] || { echo "FAIL: pasted into ${sh%% *}, the resume line's arguments come back as:"; printf '    %s\n' "$got"; echo "  not ~root and -coverprofile=~/c.out (line: $line)"; bad=1; }
done
[ $bad = 0 ] || exit 1
echo "PASS zz_rev2_bprobe_resume_tilde_test"
