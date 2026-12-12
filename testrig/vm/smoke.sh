#!/bin/bash
# Real-window smoke test, run INSIDE the guest from the synced tree's root.
#   testrig/vm/smoke.sh N OUTDIR
# Starts N editors in parallel, each on its own Xvfb display (a free one, testrig/vm/xvfb.sh), clicks
# and types into each with xdotool, screenshots each before and after, and
# asserts: process alive, screenshot not blank, input changed the picture.
# Prints one line per instance and "SMOKE PASS n=N" or "SMOKE FAIL ...".
# Every process it starts is recorded by PID and stopped by that PID.
set -u
N=${1:-1}
OUT=${2:-/work/smoke}
BIN=/work/bin/kgz
rm -rf "$OUT" && mkdir -p "$OUT"
export LIBGL_ALWAYS_SOFTWARE=1 # Mesa llvmpipe / lavapipe; there is no GPU in the guest

. testrig/vm/xvfb.sh
pids=()
cleanup() { for p in "${pids[@]}"; do kill "$p" 2>/dev/null; done; wait 2>/dev/null; }
trap cleanup EXIT

# Distinct content per instance so a mix-up between displays would show.
for i in $(seq 1 "$N"); do
	f="$OUT/file$i.go"
	{ echo "package smoke // instance $i"; for k in $(seq 1 40); do echo "func f$k() int { return $k * $i }"; done; } >"$f"
	xvfb_start "$OUT/xvfb$i.log" 1024x768x24
	st=$?
	pids+=($XVFB_PID); echo "$XVFB_PID" >"$OUT/xvfb$i.pid"
	[ $st = 0 ] || { echo "SMOKE FAIL instance $i: Xvfb did not start"; exit 1; }
	echo "${XVFB_DISPLAY#:}" >"$OUT/display$i"
done
for i in $(seq 1 "$N"); do
	d=$(cat "$OUT/display$i")
	HOME="$OUT/home$i" XDG_RUNTIME_DIR="$OUT/run$i" DISPLAY=":$d" \
		sh -c 'mkdir -p "$HOME" "$XDG_RUNTIME_DIR" && chmod 700 "$XDG_RUNTIME_DIR" && exec "$0" "$@"' \
		"$BIN" -listen off -nosysfonts -bare "$OUT/file$i.go" >"$OUT/dt$i.log" 2>&1 &
	pids+=($!); echo $! >"$OUT/dt$i.pid"
done

blank() { # prints the number of distinct colours in a PNG
	convert "$1" -format '%k' info: 2>/dev/null || echo 0
}

fail=0
drive() {
	local i=$1 d pid w c0 c1 diff
	d=$(cat "$OUT/display$i")
	pid=$(cat "$OUT/dt$i.pid")
	export DISPLAY=":$d"
	w=""
	for _ in $(seq 1 150); do
		w=$(xdotool search --onlyvisible --pid "$pid" 2>/dev/null | head -1)
		[ -z "$w" ] && w=$(xdotool search --onlyvisible --name '.' 2>/dev/null | head -1)
		[ -n "$w" ] && break
		kill -0 "$pid" 2>/dev/null || break
		sleep 0.1
	done
	if [ -z "$w" ]; then echo "instance $i :$d FAIL no window (alive=$(kill -0 "$pid" 2>/dev/null && echo y || echo n))"; return 1; fi
	sleep 1
	import -window root "$OUT/before$i.png"
	xdotool windowfocus --sync "$w" 2>/dev/null || xdotool windowfocus "$w"
	xdotool mousemove --window "$w" 120 60 click 1
	sleep 0.3
	xdotool key --window "$w" End Return
	xdotool type --delay 20 --window "$w" "typed into instance $i"
	sleep 1
	import -window root "$OUT/after$i.png"
	c0=$(blank "$OUT/before$i.png"); c1=$(blank "$OUT/after$i.png")
	diff=$(compare -metric AE "$OUT/before$i.png" "$OUT/after$i.png" null: 2>&1 | cut -d' ' -f1)
	local alive=n; kill -0 "$pid" 2>/dev/null && alive=y
	local rss
	rss=$(ps -o rss= -p "$pid" 2>/dev/null | tr -d ' ')
	local xrss
	xrss=$(ps -o rss= -p "$(cat "$OUT/xvfb$i.pid")" 2>/dev/null | tr -d ' ')
	local verdict=PASS
	[ "$alive" = y ] || verdict=FAIL
	[ "${c1:-0}" -gt 2 ] || verdict=FAIL
	[ "${diff:-0}" != 0 ] || verdict=FAIL
	echo "instance $i :$d $verdict alive=$alive colours=$c0/$c1 changed_px=$diff dt_rss_kb=${rss:-?} xvfb_rss_kb=${xrss:-?}"
	[ "$verdict" = PASS ]
}

dpids=()
for i in $(seq 1 "$N"); do drive "$i" >"$OUT/result$i" 2>&1 & dpids+=($!); done
for i in $(seq 1 "$N"); do wait "${dpids[$((i - 1))]}" || fail=1; cat "$OUT/result$i"; done
# SMOKE_HOLD=SECONDS keeps the editors up after the checks (for memory measurement).
[ -n "${SMOKE_HOLD:-}" ] && { echo "holding ${SMOKE_HOLD}s"; sleep "$SMOKE_HOLD"; }
if [ $fail = 0 ]; then echo "SMOKE PASS n=$N"; else
	echo "SMOKE FAIL n=$N (logs in $OUT)"; for i in $(seq 1 "$N"); do tail -5 "$OUT/dt$i.log"; done
	exit 1
fi
