#!/usr/bin/env bash
# Reviewer test (round 3, mach/probe-rows-xs): after round 2, waitstop checks
# [ "$(cat "$LOCK/pid")" = $$ ] and runs "cleanup; trap - EXIT; exit 130" without calling
# lock_unqueue. If a stop (e.g. process-group TERM/INT) hits right after lock_take writes
# $LOCK/pid while lock_unqueue's rm is still running, waitstop clears the EXIT trap and drops
# the lock, leaving bprobe's queue ticket behind in $LOCK.q (a regression from editor, where
# the EXIT trap always ran lock_unqueue). Private lock and TMPDIR; kills only PIDs it recorded.
set -u
unset CHECK_LOCKED CHECK_NOLOCK LOCK KAAGAZ_CHECK_LOCK KAAGAZ_BTEST_LOCK KAAGAZ_LAND_LOG KAAGAZ_LAND_RUNS LOCK_TICKET LOCK_RETICKET LOCK_ARRIVAL BTEST_LOCKED BTEST_T0 BTEST_MAX
ROOT=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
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
mkdir -p "$TMPDIR" "$T/bin"
export KAAGAZ_CHECK_LOCK="$TMPDIR/kaagaz-check.lock" KAAGAZ_BTEST_LOCK="$TMPDIR/kaagaz-btest.lock" KAAGAZ_LAND_RUNS="$T/runs.log"
case " ${GOFLAGS:-} " in *" -trimpath "*) ;; *) export GOFLAGS="${GOFLAGS:+$GOFLAGS }-trimpath" ;; esac
[ -n "${GOROOT:-}" ] || export GOROOT="$(go env GOROOT)"
Q="$KAAGAZ_CHECK_LOCK.q"

# Stand-in rm: pause on the first attempt to unlink bprobe's ticket inside lock_take's lock_unqueue,
# so a process-group TERM hits both bprobe and rm before the unlink completes.
cat >"$T/bin/rm" <<STUB
#!/bin/sh
if [ ! -e "$T/inrm" ]; then
	for a in "\$@"; do
		case "\$a" in "$Q"/2*)
			echo \$\$ >"$T/rm.pid"
			: >"$T/inrm"
			exec sleep 5
			;;
		esac
	done
fi
exec /bin/rm "\$@"
STUB
chmod +x "$T/bin/rm"

PATH="$T/bin:$PATH" "$ROOT/scripts/bprobe" ./x TestA -count=2 2>"$T/e" & bp=$!; PIDS+=("$bp")
for _ in $(seq 1 100); do [ -e "$T/inrm" ] && [ -s "$T/rm.pid" ] && break; sleep 0.05; done
[ -e "$T/inrm" ] || { echo "FAIL: setup: bprobe never reached lock_unqueue: $(cat "$T/e")"; exit 1; }
rmp=$(cat "$T/rm.pid"); PIDS+=("$rmp")
kill -TERM "$bp" "$rmp" 2>/dev/null
for _ in $(seq 1 100); do kill -0 "$bp" 2>/dev/null || break; sleep 0.05; done
wait "$bp" 2>/dev/null

bad=0
if [ -d "$KAAGAZ_CHECK_LOCK" ]; then
	echo "FAIL: bprobe left check lock behind"
	bad=1
fi
left=$(ls "$Q" 2>/dev/null | grep -E "^2[0-9]{19}\.$bp\$" || true)
if [ -n "$left" ]; then
	echo "FAIL: stopped during lock_unqueue after taking the lock, waitstop dropped EXIT without calling lock_unqueue and left ticket: $left"
	bad=1
fi
[ $bad = 0 ] || exit 1
echo "PASS zz_rev3_bprobe_stop_in_unqueue_ticket_test"
