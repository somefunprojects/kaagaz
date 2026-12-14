#!/usr/bin/env bash
# Self-test of lock.sh's lock_promote (front, 2026-12-13): a class-2 ticket whose name's arrival
# is over LOCK_PROMOTE old goes to class 1 with its name's arrival now, so it waits behind the notes
# already queued and ahead of later ones; class 1 goes to 0 behind every mark; LOCK_ARRIVAL (what
# land keeps for a reland) never changes. Its own lock (LOCK in a temporary directory), never the
# real queue. Other waiters' tickets belong to one live sleep of ours. Every case runs; every
# failure is named.
#   1 behind     code 4 h old, notes 1 h old: after the code waiter's look, notes then code
#   2 later      notes arriving after the promotion go behind the promoted code ticket
#   3 mark       a class-0 mark arriving after the code ticket stays first (and after class 1 -> 0)
#   4 again      a promoted ticket goes to class 0 once LOCK_PROMOTE passes again (small hook)
#   5 arrival    LOCK_ARRIVAL is unchanged by promotion
#   6 removed    a promoted ticket removed by someone comes back with its promoted name
#   7 day        an arrival over a day old does not promote
#   8 inorder    two due class-2 tickets promote in arrival order; one over a day old blocks none
set -eu
unset LOCK KAAGAZ_CHECK_LOCK LOCK_TICKET LOCK_RETICKET LOCK_ARRIVAL LOCK_PROMOTE
ROOT=$(cd "$(dirname "$0")/.." && pwd)
T=$(mktemp -d)
u=""
cleanup() { [ -z "$u" ] || { kill "$u" 2>/dev/null; wait "$u" 2>/dev/null; } || :; rm -rf "$T" 2>/dev/null || :; }
trap cleanup EXIT
failed=""
bad() { echo "FAIL [$CASE]: $*"; failed="$failed $CASE"; }
sleep 600 & u=$! # every other waiter's pid, its start time in its tickets
st=$(LC_ALL=C TZ=UTC ps -o lstart= -p $u)
. "$ROOT/scripts/internal/lock.sh"
fresh() { # fresh NAME: a new queue for one case
	CASE=$1
	lock_unqueue
	unset LOCK_ARRIVAL LOCK_PROMOTE
	LOCK="$T/$1.lock"; Q="$LOCK.q"; mkdir -p "$Q"
	now=$(date +%s)
}
tk() { printf '%s\n' "$st" >"$Q/$1$2.$u"; echo "$1$2.$u"; } # tk CLASS ARRIVAL: another live waiter's ticket
ago() { echo "$((now - $1))000000000"; }                     # ago SECONDS: an arrival that old
me() { echo "${LOCK_TICKET##*/}"; }
order() { lock_order | tr '\n' ' '; }
turn() { if lock_turn; then t=go; else t=wait; fi; } # sets t; in this shell (lock_turn renames our ticket)

# 1, 5: code 4 h old, notes 1 h old.
fresh behind
n=$(tk 1 "$(ago 3600)")
a=$(ago 14400)
LOCK_ARRIVAL=$a
lock_queue 2
before=$(lock_now)
turn
after=$(lock_now)
mine=$(me)
[ "$t" = wait ] || bad "the promoted code waiter's turn came before the notes: $(order)"
case $mine in 1[0-9]*".$$") ;; *) bad "not class 1 with our pid: $mine" ;; esac
[ "${mine:1:19}" -ge "$before" ] && [ "${mine:1:19}" -le "$after" ] || bad "name's arrival ${mine:1:19} is not the moment of promotion ($before..$after)"
[ "$(order)" = "$n $mine " ] || bad "order is not notes, then code: $(order)"
[ -z "$(ls "$Q" | grep -E "^2[0-9]{19}\.$$\$")" ] || bad "the old class-2 name stayed: $(ls "$Q" | tr '\n' ' ')"
CASE=arrival
[ "$LOCK_ARRIVAL" = "$a" ] || bad "LOCK_ARRIVAL changed from $a to $LOCK_ARRIVAL"

# 2: notes that come after the promotion go behind it; the promoted ticket stays class 1 while young.
CASE=later
n2=$(tk 1 "$(lock_now)")
turn
[ "$t" = wait ] || bad "the code waiter's turn came with the old notes ahead"
[ "$(me)" = "$mine" ] || bad "promoted again, or renamed, at once: $(me), was $mine"
[ "$(order)" = "$n $mine $n2 " ] || bad "order is not old notes, promoted code, new notes: $(order)"

# 6: removed by someone: back with the promoted name, not 2<old arrival> or 1<old arrival>.
CASE=removed
rm -f "$Q/$mine"
turn
[ "$(me)" = "$mine" ] || bad "came back as $(me), not the promoted $mine"
[ -e "$Q/$mine" ] || bad "no ticket on disk after the re-queue: $(ls "$Q" | tr '\n' ' ')"
[ "$(order)" = "$n $mine $n2 " ] || bad "order after the re-queue: $(order)"
[ "$LOCK_ARRIVAL" = "$a" ] || bad "LOCK_ARRIVAL changed by the re-queue: $LOCK_ARRIVAL"

# 3: a mark that arrived after the code ticket stays first, through 2 -> 1 and through 1 -> 0.
fresh mark
m=$(tk 0 "$(ago 60)")
LOCK_ARRIVAL=$(ago 14400)
lock_queue 2
turn
[ "$t" = wait ] || bad "the promoted code waiter's turn came before the mark"
case $(me) in 1*) ;; *) bad "class 2 promoted to $(me), not class 1" ;; esac
[ "$(order | cut -d' ' -f1)" = "$m" ] || bad "the mark is not first: $(order)"
lock_unqueue
LOCK_ARRIVAL=$(ago 14400)
lock_queue 1 # a notes waiter as old: goes to 0, behind the mark
turn
[ "$t" = wait ] || bad "a notes waiter promoted to 0 passed the mark"
case $(me) in 0*) ;; *) bad "a 4 h old class-1 ticket was not promoted to 0: $(me)" ;; esac
[ "$(order)" = "$m $(me) " ] || bad "order is not mark, promoted notes: $(order)"

# 4: with LOCK_PROMOTE=2, class 2 -> 1 at once, then 1 -> 0 once 2 s pass on the new name.
fresh again
LOCK_PROMOTE=2
n=$(tk 1 "$(ago 1)")
LOCK_ARRIVAL=$(ago 10)
lock_queue 2
turn
first=$(me)
case $first in 1*) ;; *) bad "class 2 with an arrival past LOCK_PROMOTE was not promoted to 1: $first" ;; esac
turn
[ "$(me)" = "$first" ] || bad "promoted again before LOCK_PROMOTE passed on its new name: $(me)"
rm -f "$Q/$n" # the older notes took the lock: ours is first of class 1
sleep 3.2
turn
case $(me) in 0*) ;; *) bad "the promoted ticket did not go to 0 after LOCK_PROMOTE: $(me)" ;; esac
[ "$t" = go ] || bad "class 0 with no mark ahead still waits: $(order)"
[ "$LOCK_ARRIVAL" = "$(ago 10)" ] || bad "LOCK_ARRIVAL changed over two promotions: $LOCK_ARRIVAL"

# 7: an arrival over a day old keeps its class (2 and 1).
fresh day
b=$(tk 2 "$(ago 60)")
LOCK_ARRIVAL=$(ago 172800)
lock_queue 2
turn
case $(me) in 2*) ;; *) bad "a two-day-old class-2 arrival was promoted: $(me)" ;; esac
lock_unqueue
LOCK_ARRIVAL=$(ago 172800)
lock_queue 1
turn
case $(me) in 1*) ;; *) bad "a two-day-old class-1 arrival was promoted: $(me)" ;; esac
lock_unqueue

# 8: an older due class-2 ticket of another live waiter is ahead: ours waits in class 2 until it has
# gone up; a two-day-old one ahead (it never promotes) does not hold ours back.
fresh inorder
old=$(tk 2 "$(ago 18000)")
day=$(tk 2 "$(ago 172800)")
LOCK_ARRIVAL=$(ago 14400)
lock_queue 2
turn
case $(me) in 2*) ;; *) bad "promoted past an older due class-2 ticket: $(order)" ;; esac
rm -f "$Q/$old"; up=$(tk 1 "$(lock_now)") # the older one goes up first, as its own lock_turn does
turn
case $(me) in 1*) ;; *) bad "not promoted once first of its class (a two-day-old one ahead): $(me)" ;; esac
[ "$(order)" = "$up $(me) $day " ] || bad "order is not the older promoted, ours, the two-day-old: $(order)"
lock_unqueue

if [ -n "$failed" ]; then echo "lock_promote_notes: FAILED:$failed"; exit 1; fi
echo "lock_promote_notes: an old code ticket goes up to class 1 behind the notes waiting, class 1 to 0 behind the marks; LOCK_ARRIVAL kept; a re-queue keeps the promoted name; over a day: no promotion; in arrival order"
