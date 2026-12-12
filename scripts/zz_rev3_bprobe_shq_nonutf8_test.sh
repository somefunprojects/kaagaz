#!/usr/bin/env bash
# Reviewer test (round 3, mach/probe-rows-xs): promise (4) says bprobe's resume line quotes
# every argument via shq so it pastes back unchanged in bash 3.2 and zsh. Under macOS's default
# UTF-8 locale (LC_ALL=en_US.UTF-8), shq pipes non-safe arguments through BSD sed without
# LC_ALL=C; any argument containing a non-UTF-8 byte (valid in POSIX argv/paths) makes sed fail
# with "RE error: illegal byte sequence" and empty stdout, turning the argument into '' (empty
# string) in both bash 3.2 and zsh. Private check lock; kills only PIDs it recorded.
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
mkdir -p "$TMPDIR"
export KAAGAZ_CHECK_LOCK="$TMPDIR/kaagaz-check.lock" KAAGAZ_BTEST_LOCK="$TMPDIR/kaagaz-btest.lock" KAAGAZ_LAND_RUNS="$T/runs.log"
case " ${GOFLAGS:-} " in *" -trimpath "*) ;; *) export GOFLAGS="${GOFLAGS:+$GOFLAGS }-trimpath" ;; esac
[ -n "${GOROOT:-}" ] || export GOROOT="$(go env GOROOT)"
BP="$ROOT/scripts/bprobe"

sleep 300 & holder=$!; PIDS+=("$holder")
mkdir "$KAAGAZ_CHECK_LOCK"; echo "$holder" >"$KAAGAZ_CHECK_LOCK/pid"

arg=$'Test\xe9'
LC_ALL=en_US.UTF-8 "$BP" ./x "$arg" -count=2 2>"$T/e" & bp=$!; PIDS+=("$bp")
for _ in $(seq 1 50); do grep -q '^bprobe: queued' "$T/e" 2>/dev/null && break; sleep 0.1; done
line=$(grep '^bprobe: queued' "$T/e") || { echo "FAIL: no queued line: $(cat "$T/e")"; exit 1; }
kill -TERM "$bp" 2>/dev/null; wait "$bp" 2>/dev/null

bad=0
if grep -q 'sed: RE error' "$T/e"; then
	echo "FAIL: bprobe leaked sed error on stderr:"
	grep 'sed: RE error' "$T/e" | sed 's/^/    /'
	bad=1
fi
cmd=${line#*rerun: }
for sh in "/bin/bash" "zsh -f"; do
	got=$(LC_ALL=en_US.UTF-8 $sh -c "set -- $cmd; printf '%sX' \"\$4\"" 2>&1)
	if [ "$got" != "${arg}X" ]; then
		printf 'FAIL: pasted into %s, non-UTF-8 arg did not round-trip (got %q, want %q; line: %s)\n' "${sh%% *}" "${got%X}" "$arg" "$line"
		bad=1
	fi
done
[ $bad = 0 ] || exit 1
echo "PASS zz_rev3_bprobe_shq_nonutf8_test"
