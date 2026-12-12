#!/bin/bash
# Linux embed review 1 (2026-11-20). Run INSIDE the guest from the tree root:
#   scripts/vm run testrig/vm/zz_linuxreview1_display_check.sh
# Exits 1 (FAIL) while the hole is there.
#
# embed.sh starts Xvfb on a fixed display (:122 for nowm, :121 for wm) and
# only waits for "an X server answering" there. If that display is already
# taken (a second embed.sh in the same guest, a leftover from a killed run,
# smoke.sh N >= 21 which uses :101..), its own Xvfb exits at once ("server
# already active") and the config runs on the OTHER server, sharing it, and
# can report PASS. selftest-linux.sh has the same shape on :90-:98.
# The check: a decoy Xvfb holds :122; embed.sh -c nowm must not run its
# command on the decoy.
set -u
stop() { [ -n "${decoy:-}" ] && kill "$decoy" 2>/dev/null; wait 2>/dev/null; }
trap stop EXIT
Xvfb :122 -screen 0 640x480x24 -nolisten tcp >/dev/null 2>&1 &
decoy=$!
for _ in $(seq 1 50); do xdpyinfo -display :122 >/dev/null 2>&1 && break; sleep 0.1; done
xdpyinfo -display :122 >/dev/null 2>&1 || { echo "SKIP decoy did not start"; exit 2; }
out=/work/zz-linuxreview1-display
testrig/vm/embed.sh -c nowm -o "$out" 'xdpyinfo | grep -E "^  dimensions"' >"$out.log" 2>&1
st=$?
dims=$(grep -E "dimensions" "$out/nowm/cmd.log")
echo "embed.sh exit $st; the command saw:$dims"
if [ $st = 0 ] && echo "$dims" | grep -q 640x480; then
	echo "FAIL embed.sh nowm ran on another process's X server (the decoy's 640x480) and reported PASS"
	exit 1
fi
echo "PASS embed.sh refused or used its own display"
