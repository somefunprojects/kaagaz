# Sourced by the guest's display scripts (embed.sh, smoke.sh,
# cmd/miniharness/selftest-linux.sh). Bash.
#
# xvfb_start LOG SCREEN [WRAPPER...]: start Xvfb on a display number it
# picks itself, and wait until it accepts connections. Sets XVFB_PID (the
# PID started, WRAPPER's if one is given, e.g. setsid) and XVFB_DISPLAY
# (":N"). Returns 1 if the server did not come up.
#
# Never a fixed number: with one, a display already taken (a second run in
# the same guest, a leftover of a killed one) makes the new Xvfb exit at
# once while "a server answers on :N" still holds, and the run goes on, on
# someone else's server. -displayfd makes Xvfb take the first free number
# and write it once it listens: what is written is ours.
xvfb_start() {
	local log=$1 screen=$2 num n
	shift 2
	num=$(mktemp)
	"$@" Xvfb -displayfd 3 -screen 0 "$screen" -nolisten tcp -noreset >"$log" 2>&1 3>"$num" &
	XVFB_PID=$!
	for _ in $(seq 1 100); do
		[ -s "$num" ] && break
		kill -0 "$XVFB_PID" 2>/dev/null || break
		sleep 0.1
	done
	n=$(tr -dc 0-9 <"$num")
	rm -f "$num"
	[ -n "$n" ] || return 1
	XVFB_DISPLAY=:$n
}
