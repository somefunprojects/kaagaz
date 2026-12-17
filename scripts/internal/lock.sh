# Sourced by scripts/land and scripts/tidy: the machine-wide check lock (a directory with a pid
# file, the same one scripts/check fast takes). The caller sets LOCK (the directory).
#
#   lock_take   one attempt, never waits: 0 = taken (our pid written), 1 = busy.
#   lock_drop   removes the lock only while it still holds OUR pid, so a late cleanup can never
#               delete a lock somebody else took after ours was stolen or removed.
#
# A holder that died is replaced, and the replacement is serialized: stealers first take
# "$LOCK.steal" (an atomic mkdir, a mutex that expires after a minute), then re-read the pid
# under it and remove the lock only if it is still the dead one. Two takers that both saw the
# same dead holder therefore cannot both end up with the lock, and neither can remove a lock
# the other has just taken.
# Known limit (fails safe): a lock with no pid, or whose pid has been reused by a live process,
# stays busy until someone removes it by hand.
lock_steal() { # lock_steal DEAD_PID
	find "$LOCK.steal" -maxdepth 0 -mmin +1 -exec rmdir {} + 2>/dev/null # a crashed stealer's mutex
	mkdir "$LOCK.steal" 2>/dev/null || return 1
	[ "$(cat "$LOCK/pid" 2>/dev/null)" = "$1" ] && rm -rf "$LOCK"
	rmdir "$LOCK.steal" 2>/dev/null
	return 0
}
# The queue (machinery, 2026-12-08: three notes-only lands gave up after 25-103 min of 5 s polls
# that later lands won). A waiter joins with lock_queue CLASS and may take the lock only while its
# ticket is the lowest live one in $LOCK.q; lock_take removes it once the lock is taken. A ticket is
# "<class><arrival>.<pid>", byte-sorted by class: 0, a land of a branch the front marked first
# (notes/LAND-FIRST); 1, a notes-only land (seconds of lock); 2, anything else; then by arrival
# (19 digits: date's nanoseconds, or seconds and nine zeros where date has no %N, a same-second
# tie then going by pid). No other priorities (front, 2026-12-08) but lock_promote's after 3 h. It holds its pid's start time
# (ps lstart, in UTC whatever the waiter's TZ): a ticket whose pid is dead (gone, or a zombie not
# yet reaped), or now another process, is removed by whoever sees it, so a killed waiter never
# blocks the queue. A taker with no ticket (tidy's cache trim) yields to every live one.
# Known limit: a waiter stopped (SIGSTOP) while waiting keeps its place, as a stopped holder keeps the lock.
# A ticket name is never taken from the environment: a LOCK_TICKET or LOCK_RETICKET a caller
# exported would let lock_queue or lock_unqueue remove another waiter's ticket (round 1,
# mach/probe-rows-xs). LOCK_ARRIVAL is inherited on purpose (a place kept across a stop).
unset LOCK_TICKET LOCK_RETICKET
lock_now() { local a; a=$(date +%s%N); case $a in [0-9][0-9][0-9][0-9][0-9][0-9][0-9][0-9][0-9][0-9][0-9][0-9][0-9][0-9][0-9][0-9][0-9][0-9][0-9]) ;; *) a=$(date +%s)000000000 ;; esac; echo "$a"; }
lock_queue() { # lock_queue CLASS [ARRIVAL]: (re)join with this process's first arrival, or with ARRIVAL (a promoted name's; LOCK_ARRIVAL stays); false if the ticket cannot be written
	local q="$LOCK.q" a old=${LOCK_TICKET:-}
	a=${2:-${LOCK_ARRIVAL:-}}
	[ -n "$a" ] || { a=$(lock_now); LOCK_ARRIVAL=$a; }
	mkdir -p "$q" 2>/dev/null
	# The new ticket goes in place before the old one goes (never a moment with none); while both
	# names may be on disk, LOCK_RETICKET holds the new one, so lock_unqueue (a signal's EXIT trap)
	# removes both. If it cannot be written, an old ticket stays ours; with none, LOCK_TICKET names
	# the missing one and lock_turn tries again.
	LOCK_RETICKET="$q/$1$a.$$"
	if ! { LC_ALL=C TZ=UTC ps -o lstart= -p $$ >"$q/.new.$$" 2>/dev/null && mv -f "$q/.new.$$" "$LOCK_RETICKET"; }; then
		rm -f "$q/.new.$$" 2>/dev/null
		[ -n "$old" ] || LOCK_TICKET=$LOCK_RETICKET
		LOCK_RETICKET=""
		return 1
	fi
	[ -z "$old" ] || [ "$old" = "$LOCK_RETICKET" ] || rm -f "$old"
	LOCK_TICKET=$LOCK_RETICKET
	LOCK_RETICKET=""
}
lock_unqueue() { rm -f ${LOCK_TICKET:+"$LOCK_TICKET"} ${LOCK_RETICKET:+"$LOCK_RETICKET"}; LOCK_TICKET="" LOCK_RETICKET=""; }
lock_ticket_live() { # lock_ticket_live NAME: the pid after the last '.' is alive, not a zombie, and started when the ticket says
	local p=${1##*.}
	kill -0 "$p" 2>/dev/null && ! ps -o stat= -p "$p" 2>/dev/null | grep -q Z &&
		[ "$(LC_ALL=C TZ=UTC ps -o lstart= -p "$p" 2>/dev/null)" = "$(cat "$LOCK.q/$1" 2>/dev/null)" ]
}
# lock_order: the queue's ticket names in turn order (byte order of the names).
lock_order() { ls "$LOCK.q" 2>/dev/null | LC_ALL=C grep -E '^[012][0-9]{19}\.[0-9]+$' | LC_ALL=C sort; }
# lock_priority_waiter: says which land waits in the queue, or which scripts/prequeue runs ($LOCK.preq/PID:
# its start time, its branch); false for none. A long probe yields to both (front, 2026-12-16). A marker whose pid is gone, a zombie or reused is removed.
lock_priority_waiter() {
	local f p b
	for f in $(lock_order); do p=${f##*.}; lock_ticket_live "$f" && ps -o command= -p "$p" 2>/dev/null | grep -Eq '^(([^ ]*/)?(ba)?sh )?([^ ]*/)?scripts/land( |$)' || continue # the program, not an argument
		b=$(awk -F'\t' -v p="$p" -v s="$(LC_ALL=C TZ=UTC ps -o lstart= -p "$p" 2>/dev/null)" '$1 == p && $2 == s { print $3; exit }' "$(git rev-parse --git-common-dir 2>/dev/null)"/kaagaz-land-out/*.who 2>/dev/null); echo "a land of ${b:-pid $p} waits"; return 0; done
	for f in "$LOCK.preq"/[0-9]*; do [ -f "$f" ] || continue; p=${f##*/}
		kill -0 "$p" 2>/dev/null && ! ps -o stat= -p "$p" 2>/dev/null | grep -q Z && [ "$(LC_ALL=C TZ=UTC ps -o lstart= -p "$p" 2>/dev/null)" = "$(sed -n 1p "$f" 2>/dev/null)" ] || { rm -f "$f"; continue; }; echo "a prequeue of $(sed -n 2p "$f") runs"; return 0; done
	return 1
}
# lock_promote: our own class 1 or 2 ticket that arrived 3 h to a day ago (LOCK_PROMOTE seconds: a
# test hook; the name's arrival), once no live ticket of its class under a day old is before it,
# goes up one class, 2 to 1 and 1 to 0, at a fresh arrival, same pid (lock_queue C A: new name
# first; LOCK_ARRIVAL kept): never past a waiting ticket (front, 2026-12-13: reland passed notes; observer
# run 27: a long day's queue starved a full check). Only a waiter renames, and only its own ticket, so
# every waiter, whatever its lock.sh, reads one order from the names. A resumed LOCK_ARRIVAL that old
# promotes at once (to 1). An arrival over a day old is no real wait (a LOCK_ARRIVAL made up, a
# clock set back): it keeps its class, so it never passes a marked land. One way: never undone.
lock_promote() {
	local f=${LOCK_TICKET##*/} n g
	n=$(date +%s)
	case $f in [12][0-9]*) [ "${f:1:10}" -lt $((n - ${LOCK_PROMOTE:-10800})) ] && [ "${f:1:10}" -gt $((n - 86400)) ] && for g in $(lock_order | grep "^${f:0:1}"); do [ "$g" = "$f" ] && break; [ "${g:1:10}" -le $((n - 86400)) ] || ! lock_ticket_live "$g" || break; done && [ "$g" = "$f" ] && lock_queue $((${f:0:1} - 1)) "$(lock_now)" ;; esac
	return 0
}
lock_turn() { # true when no live ticket is before ours in lock_order (with no ticket: no live ticket at all)
	local f i gone
	if [ -n "${LOCK_TICKET:-}" ] && [ ! -e "$LOCK_TICKET" ]; then # removed by someone: back in our place
		f=${LOCK_TICKET##*/}; lock_queue "${f:0:1}" "${f:1:19}" || return 1 # the name's class and arrival
	fi
	[ -z "${LOCK_TICKET:-}" ] || lock_promote
	# A name ahead that is not live is removed, or was gone already: renamed by a waiter promoting
	# itself after our listing, it may be ahead under its new name, so the queue is listed again
	# before we answer (review round 2); three listings at most, then not our turn this look.
	for i in 1 2 3; do
		gone=""
		for f in $(lock_order); do
			[ "$LOCK.q/$f" = "${LOCK_TICKET:-}" ] && { [ -n "$gone" ] && continue 2; return 0; }
			lock_ticket_live "$f" && return 1
			rm -f "$LOCK.q/$f"
			gone=1
		done
		[ -n "$gone" ] || { [ -z "${LOCK_TICKET:-}" ]; return; }
	done
	return 1
}
lock_take() {
	local holder
	lock_turn || return 1
	while ! mkdir "$LOCK" 2>/dev/null; do
		holder=$(cat "$LOCK/pid" 2>/dev/null)
		if [ -z "$holder" ] || kill -0 "$holder" 2>/dev/null; then return 1; fi
		lock_steal "$holder" || return 1
	done
	echo $$ >"$LOCK/pid"
	lock_unqueue
}
# lock_full_held: true while the holder of $LOCK is a full-tier run (scripts/fulltier writes the
# file $LOCK/full right after it takes the lock). Stale handling is the lock's own: the file lives
# in the lock directory, so a stolen or dropped lock takes it along, and a marker whose holder pid
# is dead counts as not held (the holder is the check's process group while it runs, see fulltier).
# Used by scripts/btest (waits) and scripts/check fast (does not give up the wait).
lock_full_held() {
	local h
	[ -f "$LOCK/full" ] || return 1
	h=$(cat "$LOCK/pid" 2>/dev/null)
	[ -n "$h" ] && kill -0 "$h" 2>/dev/null
}
lock_drop() { [ "$(cat "$LOCK/pid" 2>/dev/null)" = "$$" ] && rm -rf "$LOCK"; return 0; }
# lock_runline KIND DETAIL START LOCKED: one line in scripts/land's run log (kaagaz-land-runs.log, the
# same file and overrides as land's log_run) for a taker that is not a land (scripts/bprobe: probe,
# scripts/tidy: tidy), written while it still holds the lock (a landing rewrites the shared log
# under it): start, end, KIND, the branch (or the short sha; never a path: the log goes into git),
# DETAIL (bprobe: its package (lock_pkg); btest: its package and run or refused; tidy: its mode;
# scripts/fulltier, "full": pass, fail, skipped or stopped; scripts/review-speed, "speed": the set
# measured), seconds waited, seconds held. scripts/landrate skips these. (scripts/land also writes its
# "queued" line with it, to kaagaz-land-queue.log beside the run log, never to the run log itself.) (scripts/check fast writes its
# own six-field "check-direct" line; under scripts/land it takes no lock and writes none.) A taker of a
# private lock (KAAGAZ_CHECK_LOCK or KAAGAZ_BTEST_LOCK) writes only to a private log (KAAGAZ_LAND_RUNS
# or KAAGAZ_LAND_LOG), so a test never adds to the shared one. A failure to write only warns.
# lock_pkg PKG: PKG when it is inside the module (".", or "./" and safe characters with no ".."),
# else "(outside)": the log goes into git, so never a local path.
lock_pkg() { if [ "$1" = . ] || { [[ $1 =~ ^\./[A-Za-z0-9_./-]*$ ]] && [[ /$1/ != */../* ]]; }; then printf '%s' "$1"; else printf '(outside)'; fi; }
lock_runline() {
	local now f=${KAAGAZ_LAND_RUNS:-} c
	now=$(date +%s)
	if [ -z "$f" ] && [ -n "${KAAGAZ_LAND_LOG:-}" ]; then f=$(dirname "$KAAGAZ_LAND_LOG")/kaagaz-land-runs.log; fi
	if [ -z "$f" ]; then
		[ -z "${KAAGAZ_CHECK_LOCK:-}${KAAGAZ_BTEST_LOCK:-}" ] || return 0
		c=$(git rev-parse --git-common-dir 2>/dev/null) && c=$(CDPATH= cd -- "$c" && pwd -P) ||
			{ echo "warning: not in a git repository: no line in land's run log" >&2; return 0; }
		f=$c/kaagaz-land-runs.log
	fi
	printf '%s\t%s\t%s\t%s\t%s\t%s\t%s\n' "$(date -r "$3" +%Y-%m-%dT%H:%M:%S%z)" "$(date -r "$now" +%Y-%m-%dT%H:%M:%S%z)" "$1" \
		"$(git symbolic-ref --short -q HEAD 2>/dev/null || git rev-parse --short HEAD 2>/dev/null || echo -)" "$(printf '%s' "$2" | tr '\t\n' '  ')" \
		$(($4 - $3)) $((now - $4)) 2>/dev/null >>"$f" || echo "warning: could not write land's run log $f" >&2
}
