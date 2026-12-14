#!/usr/bin/env bash
# Self-test: a land refused after it queued keeps its arrival when the same branch is queued again
# within 30 min of the refusal (scripts/land: kaagaz-land-reland/ in the shared git dir).
#   1 kept      mach/a (first), C and D queue; mach/a's check fails; C runs; mach/a queued again
#               gets its old arrival ("kept arrival from" in its queued line), goes before D (as
#               before the refusal), and its record is used up
#   2 trial     a refusal found by the trial while waiting (a conflict) keeps the arrival too; the
#               reland lands and leaves no record
#   3 other     another branch queued after the refusal gets its own new arrival and leaves the
#               record alone; a record older than 30 min gives a new arrival and goes
#   4 once      two lands of the branch after one refusal: the first keeps, the second is new;
#               a withdraw of them writes no record
#   5 withdraw  --withdraw of a branch with no land running removes its record
#   6 none      stopped (TERM while queued) and moved (a commit during its check) write no record;
#               a LOCK_ARRIVAL in the caller's environment is not used
#   7 class     a notes land refused, now with code, queues as class 2 with its old arrival; a code
#               land refused, now notes only, queues as class 1 with a new arrival
# Throwaway repository, the real land and lock.sh, a stub check that records "full WHO", waits for
# $GATE/WHO and fails when $GATE/WHO.fail exists; a lock and logs of each case's own.
set -eu
unset CHECK_LOCKED CHECK_NOLOCK CHECK_LOCK_BAIL LOCK KAAGAZ_CHECK_LOCK KAAGAZ_LAND_LOG KAAGAZ_LAND_RUNS KAAGAZ_LAND_TREE LOCK_TICKET LOCK_ARRIVAL LOCK_PROMOTE LAND_DETACHED LAND_FOREGROUND LAND_LOCK_POLL LAND_OUT LAND_WITHDRAW_WAIT KAAGAZ_LANDLOG_PUSH
ROOT=$(cd "$(dirname "$0")/.." && pwd)
. "$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)/internal/gitenv.sh" || exit 2
T=$(mktemp -d)
cleanup() { # every background process this test started, killed by the pid it recorded
	local p
	for p in $(cat "$T/pids" $(find "$T" -path '*/kaagaz-land-out/*.pid') 2>/dev/null); do kill -KILL "$p" 2>/dev/null || :; done
	chmod -R u+w "$T" 2>/dev/null; rm -rf "$T" 2>/dev/null || :
}
trap cleanup EXIT
export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_SYSTEM=/dev/null GIT_AUTHOR_NAME=t GIT_AUTHOR_EMAIL=t@x GIT_COMMITTER_NAME=t GIT_COMMITTER_EMAIL=t@x
export TMPDIR="$T/tmp" GOWORK=off LAND_WITHDRAW_WAIT=20; mkdir -p "$TMPDIR"
bad() { echo "FAIL [$CASE]: $*"; echo "$CASE" >>"$T/failed"; }

key() { printf '%s' "$1" | sed 's,/,S,g'; }
setup() { # setup CASE BRANCH...: $M on editor, a worktree $T/CASE/<key> per branch with one commit of its own
	local b
	CASE=$1; shift
	M="$T/$CASE/main"
	export RAN="$T/$CASE/ran" GATE="$T/$CASE/gate" KAAGAZ_CHECK_LOCK="$T/$CASE/check.lock" KAAGAZ_LAND_RUNS="$T/$CASE/runs.log" KAAGAZ_LAND_LOG="$T/$CASE/fail.log"
	Q="$KAAGAZ_CHECK_LOCK.q" QL="$T/$CASE/kaagaz-land-queue.log" R="$M/.git/kaagaz-land-reland"
	mkdir -p "$GATE"; : >"$RAN"
	git init -q -b editor "$M"
	(
		cd "$M"
		mkdir -p scripts/internal notes
		cp "$ROOT/scripts/land" scripts/
		cp "$ROOT/scripts/internal/lock.sh" "$ROOT/scripts/internal/gitenv.sh" scripts/internal/
		printf '#!/bin/sh\necho "full $WHO" >>"$RAN"\nwhile [ ! -e "$GATE/$WHO" ] && kill -0 $PPID 2>/dev/null; do sleep 0.1; done\n[ ! -e "$GATE/$WHO.fail" ]\n' >scripts/check
		chmod +x scripts/check
		printf '# NEXT\n' >notes/NEXT.md; printf '# CHECK\n' >notes/CHECK.md; echo a >a.txt
		git add . && git commit -q -m base
	)
	for b in "$@"; do
		git -C "$M" worktree add -q -b "$b" "$T/$CASE/$(key "$b")" editor
		commit "$b" "own-$(key "$b").txt"
	done
}
commit() { mkdir -p "$(dirname "$T/$CASE/$(key "$1")/$2")"; echo "${3:-$1}" >>"$T/$CASE/$(key "$1")/$2"; git -C "$T/$CASE/$(key "$1")" add -A && git -C "$T/$CASE/$(key "$1")" commit -q -m "$1 $2"; }
land() { # land BRANCH WHO: detached scripts/land on BRANCH, polling every 0.1 s; WHO names this run
	(cd "$T/$CASE/$(key "$1")" && WHO=$2 LAND_LOCK_POLL=0.1 exec scripts/land) >"$T/$CASE/$2.out" 2>&1 &
	eval "pid_$2=$!"; echo $! >>"$T/pids"
}
pidof_() { eval "echo \$pid_$1"; }
lpid() { cat "$M/.git/kaagaz-land-out/"*".$(pidof_ "$1").pid" 2>/dev/null | head -1; }
until_() { local n=$(($1 * 10)); shift; while [ $n -gt 0 ]; do "$@" && return 0; sleep 0.1; n=$((n - 1)); done; return 1; }
ticket_of() { local p; p=$(lpid "$1") && [ -n "$p" ] && ls "$Q" 2>/dev/null | grep -E "^[012][0-9]{19}\.$p\$"; }
has_ticket() { [ -n "$(ticket_of "$1")" ]; }
finished() { local p; p=$(pidof_ "$1"); ! kill -0 "$p" 2>/dev/null || ps -o stat= -p "$p" | grep -q Z; }
reap() { local r=0 p; p=$(pidof_ "$1"); until_ 30 finished "$1" || kill -KILL "$p" 2>/dev/null; wait "$p" 2>/dev/null || r=$?; eval "rc_$1=$r"; }
hold() { sleep 300 & holder=$!; echo $holder >>"$T/pids"; mkdir "$KAAGAZ_CHECK_LOCK"; echo $holder >"$KAAGAZ_CHECK_LOCK/pid"; }
unhold() { rm -rf "$KAAGAZ_CHECK_LOCK"; kill $holder 2>/dev/null || :; wait $holder 2>/dev/null || :; }
qline() { local p; p=$(lpid "$1"); awk -F'\t' -v p="pid $p" '$3 == "queued" && index($5, p) { print $5 }' "$QL" 2>/dev/null; }
queued() { [ -n "$(qline "$1")" ]; }
arr() { until_ 10 queued "$1" || :; qline "$1" | sed -n 's/.*arrival \([0-9]*\),.*/\1/p'; } # the ticket comes before the queued line
ran() { tr '\n' ',' <"$RAN"; }
refuse() { # refuse BRANCH WHO: a land of BRANCH that waits behind a held lock, then fails its check
	touch "$GATE/$2" "$GATE/$2.fail"; hold; land "$1" "$2"; until_ 10 has_ticket "$2" || bad "$2 has no ticket"
	unhold; reap "$2"; [ "$(eval echo \$rc_$2)" = 1 ] || bad "$2 was not refused: $(cat "$T/$CASE/$2.out")"
}

# 1. mach/a first, then C and D; mach/a's check fails; C runs; mach/a again goes before D.
setup 1-kept mach/a C D
(
	touch "$GATE/A1.fail" "$GATE/A1" "$GATE/D"
	hold
	land mach/a A1; until_ 10 has_ticket A1 || bad "A1 has no ticket"
	land C C; until_ 10 has_ticket C || bad "C has no ticket"
	land D D; until_ 10 has_ticket D || bad "D has no ticket"
	a1=$(arr A1)
	unhold
	reap A1; [ "$rc_A1" = 1 ] || bad "A1 was not refused: $(cat "$T/$CASE/A1.out")"
	until_ 10 grep -qx "full C" "$RAN" || bad "C did not start: $(ran)"
	[ "$(cut -f2 "$R/mach_a" 2>/dev/null)" = "$a1" ] || bad "no record with A1's arrival $a1: $(cat "$R/mach_a" 2>&1)"
	land mach/a A2; touch "$GATE/A2"; until_ 10 has_ticket A2 || bad "A2 has no ticket"
	[ "$(arr A2)" = "$a1" ] || bad "A2's arrival $(arr A2), not A1's $a1"
	until_ 10 queued A2 || :
	case "$(qline A2)" in *"; kept arrival from "20*) ;; *) bad "A2's queued line does not say it kept: $(qline A2)" ;; esac
	case "$(ticket_of A2)" in 2"$a1".*) ;; *) bad "A2's ticket $(ticket_of A2)" ;; esac
	[ ! -e "$R/mach_a" ] || bad "the record was not used up"
	[[ "$(ticket_of A2)" < "$(ticket_of D)" ]] || bad "A2 is not before D: $(ls "$Q" | tr '\n' ' ')"
	touch "$GATE/C"
	reap C; reap A2; reap D
	[ "$rc_C$rc_A2$rc_D" = 000 ] || bad "exits C $rc_C A2 $rc_A2 D $rc_D"
	[ "$(ran)" = "full A1,full C,full A2,full D," ] || bad "order $(ran)"
	[ ! -e "$R/mach_a" ] || bad "a record after landing"
) || bad "case crashed"

# 2. A waits; editor gets a change to the file A changed: the trial refuses A while it waits. A,
# made again on the new editor, keeps its arrival and lands.
setup 2-trial A
(
	commit A a.txt
	hold
	land A A1; until_ 10 has_ticket A1 || bad "A1 has no ticket"
	a1=$(arr A1)
	(cd "$M" && echo editor >>a.txt && git commit -q -am editor)
	reap A1; [ "$rc_A1" = 1 ] && grep -q 'found while waiting' "$T/$CASE/A1.out" || bad "A1 not refused by the trial ($rc_A1): $(cat "$T/$CASE/A1.out")"
	[ "$(cut -f2 "$R/A" 2>/dev/null)" = "$a1" ] || bad "no record with A1's arrival $a1: $(cat "$R/A" 2>&1)"
	git -C "$T/$CASE/A" reset -q --hard editor; commit A a2.txt
	land A A2; touch "$GATE/A2"; until_ 10 has_ticket A2 || bad "A2 has no ticket"
	[ "$(arr A2)" = "$a1" ] || bad "A2's arrival $(arr A2), not A1's $a1"
	unhold; reap A2
	[ "$rc_A2" = 0 ] || bad "A2 did not land: $(cat "$T/$CASE/A2.out")"
	[ ! -e "$R/A" ] || bad "a record after landing: $(cat "$R/A")"
) || bad "case crashed"

# 3. A refused; B queued after it gets a new arrival, A's record stays; the record made 31 min old
# gives A a new arrival and goes.
setup 3-other A B
(
	refuse A A1; a1=$(arr A1)
	hold
	land B B1; until_ 10 has_ticket B1 || bad "B1 has no ticket"
	[ "$(arr B1)" \> "$a1" ] && [ -n "$(arr B1)" ] || bad "B1's arrival $(arr B1) is not new (A1's $a1)"
	case "$(qline B1)" in *kept*) bad "B1 kept an arrival: $(qline B1)" ;; esac
	[ "$(cut -f2 "$R/A" 2>/dev/null)" = "$a1" ] || bad "B took A's record: $(cat "$R/A" 2>&1)"
	awk -F'\t' -v OFS='\t' -v t=$(($(date +%s) - 1860)) '{ $3 = t; print }' "$R/A" >"$R/x" && mv "$R/x" "$R/A"
	land A A2; until_ 10 has_ticket A2 || bad "A2 has no ticket"
	[ "$(arr A2)" \> "$a1" ] || bad "A2 kept a stale arrival: $(qline A2)"
	case "$(qline A2)" in *kept*) bad "A2 says kept: $(qline A2)" ;; esac
	[ ! -e "$R/A" ] || bad "the stale record stayed"
	(cd "$M" && scripts/land --withdraw A >/dev/null 2>&1; scripts/land --withdraw B >/dev/null 2>&1) || :
	reap A2; reap B1; unhold
) || bad "case crashed"

# 4. A refused; a land of A queued keeps; a second land of A while it waits is refused (one land
# per branch, mach/gate-dup); withdrawn, no record.
setup 4-once A
(
	refuse A A1; a1=$(arr A1)
	hold
	land A A2; until_ 10 has_ticket A2 || bad "A2 has no ticket"
	land A A3; reap A3
	[ "$rc_A3" = 2 ] && grep -q 'scripts/land --withdraw A first' "$T/$CASE/A3.out" || bad "A3 not refused as a second land of A ($rc_A3): $(cat "$T/$CASE/A3.out")"
	[ "$(arr A2)" = "$a1" ] || bad "A2 did not keep: $(qline A2)"
	(cd "$M" && scripts/land --withdraw A >/dev/null 2>&1) || bad "withdraw failed"
	reap A2; unhold
	[ ! -e "$R/A" ] || bad "a record after withdraw: $(cat "$R/A")"
) || bad "case crashed"

# 5. A refused; --withdraw A with no land running removes the record.
setup 5-withdraw A
(
	refuse A A1
	[ -e "$R/A" ] || bad "no record"
	rc=0; (cd "$M" && scripts/land --withdraw A >/dev/null 2>&1) || rc=$?
	[ $rc = 1 ] || bad "withdraw exit $rc"
	[ ! -e "$R/A" ] || bad "the record stayed after --withdraw"
) || bad "case crashed"

# 6. A stopped while queued (TERM); A moved during its check; neither leaves a record. A
# LOCK_ARRIVAL given by the caller is not A's arrival.
setup 6-none A
(
	hold
	LOCK_ARRIVAL=1000000000000000000 land A A1; until_ 10 has_ticket A1 || bad "A1 has no ticket"
	[ "$(arr A1)" != 1000000000000000000 ] || bad "the caller's LOCK_ARRIVAL was used"
	kill -TERM "$(lpid A1)"; reap A1
	[ ! -e "$R/A" ] || bad "a record after a stop: $(cat "$R/A")"
	unhold
	land A A2; until_ 10 grep -qx "full A2" "$RAN" || bad "A2's check did not start"
	commit A late.txt; touch "$GATE/A2"; reap A2
	grep -q 'REFUSED: A moved' "$T/$CASE/A2.out" || bad "A2 not moved: $(cat "$T/$CASE/A2.out")"
	[ ! -e "$R/A" ] || bad "a record after moved: $(cat "$R/A")"
) || bad "case crashed"

# 7. N (notes only) fails its short check (a conflict marker); N with code queues as class 2 at
# its old arrival. K (code) fails its check; K now notes only queues as class 1, a new arrival.
setup 7-class N K
(
	git -C "$T/$CASE/N" reset -q --hard editor; commit N notes/n.md '<<<<<<< x'
	hold; land N N1; until_ 10 has_ticket N1 || bad "N1 has no ticket"
	case "$(ticket_of N1)" in 1*) ;; *) bad "N1 not class 1: $(ticket_of N1)" ;; esac
	n1=$(arr N1); unhold; reap N1
	[ "$rc_N1" = 1 ] || bad "N1 was not refused: $(cat "$T/$CASE/N1.out")"
	git -C "$T/$CASE/N" reset -q --hard editor; commit N n.txt; commit N notes/n.md
	refuse K K1; k1=$(arr K1)
	git -C "$T/$CASE/K" reset -q --hard editor; commit K notes/k.md
	hold
	land N N2; until_ 10 has_ticket N2 || bad "N2 has no ticket"
	case "$(ticket_of N2)" in 2"$n1".*) ;; *) bad "N2's ticket $(ticket_of N2), want class 2 at $n1" ;; esac
	land K K2; until_ 10 has_ticket K2 || bad "K2 has no ticket"
	case "$(ticket_of K2)" in 1*) ;; *) bad "K2 not class 1: $(ticket_of K2)" ;; esac
	[ "$(arr K2)" \> "$k1" ] || bad "K2 kept its code arrival as notes: $(qline K2)"
	(cd "$M" && scripts/land --withdraw N >/dev/null 2>&1; scripts/land --withdraw K >/dev/null 2>&1) || :
	reap N2; reap K2; unhold
) || bad "case crashed"

if [ -s "$T/failed" ]; then echo "land_reland: FAILED: $(sort -u "$T/failed" | tr '\n' ' ')"; exit 1; fi
echo "land_reland: a land refused after it queued keeps its arrival when its branch queues again within 30 min, once, in its own class (not notes after code); never another branch, a stale record, or after a landing, stop, move or withdraw"
