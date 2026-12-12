#!/bin/bash
# Run `miniharness -selftest` on Linux under Xvfb, inside the test guest
# (scripts/vm), from the synced tree's root:
#
#   cmd/miniharness/selftest-linux.sh [wm|nowm] [OUTDIR]
#
# wm: with a window manager (openbox, if installed); nowm: none. Builds
# with -tags nowayland, starts Xvfb on a free display, runs the self-test,
# and stops every process it started, by the PID it recorded. Exits with
# the self-test's status. LIBGL_ALWAYS_SOFTWARE: the guest has no GPU.
# XVFB_SCREEN sets the screen (default 1600x1000x24); FYNE_SCALE passes through.
set -u
mode=${1:-nowm}
out=${2:-/work/mh-$mode}
rm -rf "$out" && mkdir -p "$out"
export LIBGL_ALWAYS_SOFTWARE=1

(cd cmd/miniharness && go build -tags nowayland -o /work/bin/mh .) || exit 2

pids=()
cleanup() { for p in "${pids[@]}"; do kill "$p" 2>/dev/null; done; wait 2>/dev/null; }
trap cleanup EXIT

. testrig/vm/xvfb.sh
xvfb_start "$out/xvfb.log" "${XVFB_SCREEN:-1600x1000x24}"
st=$?
pids+=($XVFB_PID)
[ $st = 0 ] || { echo "selftest-linux: Xvfb did not start (log $out/xvfb.log)"; exit 2; }
export DISPLAY=$XVFB_DISPLAY HOME=$out/home XDG_RUNTIME_DIR=$out/run
mkdir -p "$HOME" "$XDG_RUNTIME_DIR" && chmod 700 "$XDG_RUNTIME_DIR"

if [ "$mode" = wm ]; then
	command -v openbox >/dev/null || { echo "selftest-linux: openbox not installed (sudo apt-get install openbox)"; exit 2; }
	openbox >"$out/wm.log" 2>&1 &
	pids+=($!)
	for _ in $(seq 1 50); do xprop -root _NET_SUPPORTING_WM_CHECK 2>/dev/null | grep -q 'window id' && break; sleep 0.1; done
	xprop -root _NET_SUPPORTING_WM_CHECK | grep -q 'window id' || { echo "selftest-linux: the window manager did not start"; exit 2; }
	echo "window manager: openbox (pid ${pids[-1]})"
fi

/work/bin/mh -selftest >"$out/selftest.log" 2>&1 &
mh=$!
pids+=($mh)
wait "$mh"
st=$?
grep -E '^(PASS|FAIL|NOTE|SELFTEST)' "$out/selftest.log"
echo "selftest-linux $mode: exit $st (log $out/selftest.log)"
exit $st
