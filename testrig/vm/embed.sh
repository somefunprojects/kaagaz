#!/bin/bash
# Embedded-view tests under three display setups, run INSIDE the guest from the
# synced tree's root.
#   testrig/vm/embed.sh [-c CONFIGS] [-o OUTDIR] [-t SECONDS] [CMD]
#
# CONFIGS (comma-separated, default wm,nowm,wayland):
#   wm       Xvfb + openbox (a reparenting, EWMH window manager)
#   nowm     Xvfb, no window manager
# Xvfb takes a free display number of its own (testrig/vm/xvfb.sh), so
# runs side by side, or beside a leftover server, never share one.
#   wayland  headless sway (wlroots, pixman renderer) with XWayland; DISPLAY is
#            XWayland's, WAYLAND_DISPLAY stays set as in a real Wayland session
# CMD is a bash command line run from the tree root (default: build
# cmd/miniharness once, then `miniharness -selftest`). Every config runs it with
# FYNE_PLATFORM=x11, GOFLAGS=-tags=nowayland (so `go run` builds Gio X11-only),
# LIBGL_ALWAYS_SOFTWARE=1, and its own XDG_RUNTIME_DIR / XDG_CONFIG_HOME /
# XDG_CACHE_HOME / XDG_DATA_HOME under OUTDIR/CONFIG and its own D-Bus session
# bus (Go's build cache is shared).
#
# Per config: OUTDIR/CONFIG/{cmd.log,server.log,wm.log,dbus.log,fail.png};
# fail.png is the whole screen when the command ended, taken only when the
# config fails. Prints one "CONFIG PASS|FAIL" line per config (with the
# command's FAIL lines under it) and "EMBED PASS" or "EMBED FAIL ..."; exits 1
# if any config failed.
# Each config's servers and command run in their own process groups, recorded
# by PID and stopped by that group; nothing is killed by name.
set -u
CONFIGS=wm,nowm,wayland
OUT=/work/embed
T=300
while getopts c:o:t: o; do
	case $o in
	c) CONFIGS=$OPTARG ;;
	o) OUT=$OPTARG ;;
	t) T=$OPTARG ;;
	*) awk 'NR > 1 && /^set -u/ {exit} NR > 1' "$0" >&2; exit 2 ;;
	esac
done
shift $((OPTIND - 1))
CMD=${*:-}
TREE=$(pwd)
rm -rf "$OUT" && mkdir -p "$OUT"
export PATH=/usr/local/go/bin:$PATH
GOCACHE=$(go env GOCACHE) GOMODCACHE=$(go env GOMODCACHE)
export GOCACHE GOMODCACHE

if [ -z "$CMD" ]; then
	echo "== build cmd/miniharness (-tags nowayland)"
	mkdir -p /work/bin
	(cd cmd/miniharness && go build -tags nowayland -o /work/bin/miniharness .) || { echo "EMBED FAIL build"; exit 1; }
	CMD="/work/bin/miniharness -selftest"
fi

groups=() # process-group leaders (PIDs we started) of the current config
# descendants PID...: every process below the given PIDs (a compositor's
# clients may set up process groups of their own)
descendants() {
	local p c
	for p in "$@"; do
		for c in $(ps -o pid= --ppid "$p" 2>/dev/null); do echo "$c"; descendants "$c"; done
	done
}
stop_groups() {
	local g kids
	[ ${#groups[@]} = 0 ] && return
	kids=$(descendants "${groups[@]}")
	for g in "${groups[@]}"; do kill -TERM -- "-$g" 2>/dev/null; done
	sleep 0.3
	for g in "${groups[@]}"; do kill -KILL -- "-$g" 2>/dev/null; done
	for g in $kids; do kill -KILL "$g" 2>/dev/null; done
	for g in "${groups[@]}"; do wait "$g" 2>/dev/null; done
	groups=()
}
trap 'stop_groups' EXIT
trap 'stop_groups; exit 130' INT TERM

# xready DISPLAY: wait up to 10 s for an X server to answer
xready() { for _ in $(seq 1 100); do xdpyinfo -display "$1" >/dev/null 2>&1 && return 0; sleep 0.1; done; return 1; }

. "$TREE/testrig/vm/xvfb.sh"

# start_x CFG: Xvfb in its own process group, on a free display
start_x() {
	xvfb_start "$OUT/$1/server.log" 1280x800x24 setsid
	local st=$?
	groups+=($XVFB_PID)
	[ $st = 0 ] || { echo "Xvfb did not start" >>"$OUT/$1/cmd.log"; return 1; }
	DISPLAY=$XVFB_DISPLAY
	xready "$DISPLAY" || { echo "Xvfb $DISPLAY did not answer" >>"$OUT/$1/cmd.log"; return 1; }
}

# wayland_displays DIR: read the DISPLAY and WAYLAND_DISPLAY the compositor's
# child wrote, and wait for XWayland
wayland_displays() {
	for _ in $(seq 1 100); do [ -s "$1/run/displays" ] && break; sleep 0.1; done
	[ -s "$1/run/displays" ] || { echo "compositor did not start" >>"$1/cmd.log"; return 1; }
	read -r DISPLAY WAYLAND_DISPLAY <"$1/run/displays"
	export WAYLAND_DISPLAY
	xready "$DISPLAY" || { echo "XWayland $DISPLAY did not start" >>"$1/cmd.log"; return 1; }
}

run_config() {
	local cfg=$1 dir="$OUT/$1" status
	mkdir -p "$dir/run" "$dir/config" "$dir/cache" "$dir/data"
	chmod 700 "$dir/run"
	unset DISPLAY WAYLAND_DISPLAY DBUS_SESSION_BUS_ADDRESS
	export XDG_RUNTIME_DIR="$dir/run" XDG_CONFIG_HOME="$dir/config" XDG_CACHE_HOME="$dir/cache" XDG_DATA_HOME="$dir/data"
	case $cfg in
	wm)
		start_x wm || return 1
		setsid env DISPLAY="$DISPLAY" openbox --sm-disable >"$dir/wm.log" 2>&1 &
		groups+=($!)
		# the WM is up once it has claimed the EWMH check window
		for _ in $(seq 1 100); do xprop -display "$DISPLAY" -root _NET_SUPPORTING_WM_CHECK 2>/dev/null | grep -q 'window id' && break; sleep 0.1; done
		xprop -display "$DISPLAY" -root _NET_SUPPORTING_WM_CHECK 2>/dev/null | grep -q 'window id' || { echo "openbox did not start" >>"$dir/cmd.log"; return 1; }
		;;
	nowm)
		start_x nowm || return 1
		;;
	wayland)
		# XWayland starts on the first X client; sway hands its DISPLAY to exec'd children.
		printf '%s\n' 'xwayland enable' 'output HEADLESS-1 resolution 1280x800' \
			'exec sh -c "echo $DISPLAY $WAYLAND_DISPLAY >$XDG_RUNTIME_DIR/displays"' >"$dir/sway.cfg"
		WLR_BACKENDS=headless WLR_RENDERER=pixman WLR_LIBINPUT_NO_DEVICES=1 \
			setsid sway -c "$dir/sway.cfg" >"$dir/server.log" 2>&1 &
		groups+=($!)
		wayland_displays "$dir" || return 1
		;;
	*) echo "unknown config $cfg" >>"$dir/cmd.log"; return 1 ;;
	esac
	export DISPLAY
	# a session bus of its own, as on a desktop (Fyne watches settings over it)
	setsid dbus-daemon --session --nofork --nopidfile --address="unix:path=$dir/run/bus" >"$dir/dbus.log" 2>&1 &
	groups+=($!)
	export DBUS_SESSION_BUS_ADDRESS="unix:path=$dir/run/bus"
	for _ in $(seq 1 50); do [ -S "$dir/run/bus" ] && break; sleep 0.1; done
	echo "display $DISPLAY${WAYLAND_DISPLAY:+ wayland $WAYLAND_DISPLAY}; cmd: $CMD" >>"$dir/cmd.log"
	# timeout makes its own process group, so the sweep below reaches whatever CMD left behind
	FYNE_PLATFORM=x11 GOFLAGS=-tags=nowayland LIBGL_ALWAYS_SOFTWARE=1 \
		timeout -k 5 "$T" bash -c "cd \"\$0\" && $CMD" "$TREE" >>"$dir/cmd.log" 2>&1 &
	local cpid=$!
	groups+=($cpid)
	wait "$cpid"
	status=$?
	[ $status = 124 ] && echo "TIMEOUT after ${T}s" >>"$dir/cmd.log"
	return $status
}

shot() { # shot CFG: the whole screen, for a failed config
	local dir="$OUT/$1"
	if [ -n "${WAYLAND_DISPLAY:-}" ]; then
		grim "$dir/fail.png" 2>>"$dir/cmd.log" ||
			import -display "$DISPLAY" -window root "$dir/fail.png" 2>>"$dir/cmd.log"
	elif [ -n "${DISPLAY:-}" ]; then
		import -display "$DISPLAY" -window root "$dir/fail.png" 2>>"$dir/cmd.log"
	fi
}

fail=0 failed=""
IFS=, read -ra cfgs <<<"$CONFIGS"
for cfg in "${cfgs[@]}"; do
	mkdir -p "$OUT/$cfg"
	t0=$(date +%s)
	if run_config "$cfg"; then v=PASS; else v=FAIL; fail=1; failed="$failed $cfg"; shot "$cfg"; fi
	stop_groups
	echo "$cfg $v $(($(date +%s) - t0))s $(grep -cE '^PASS' "$OUT/$cfg/cmd.log") PASS lines, $(grep -cE '^FAIL' "$OUT/$cfg/cmd.log") FAIL lines (log $OUT/$cfg/cmd.log)"
	grep -E '^(FAIL|TIMEOUT)' "$OUT/$cfg/cmd.log" | sed 's/^/    /'
done
if [ $fail = 0 ]; then echo "EMBED PASS ($CONFIGS)"; else echo "EMBED FAIL:$failed (logs and fail.png in $OUT)"; exit 1; fi
