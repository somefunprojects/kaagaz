#!/usr/bin/env bash
# Self-test of the check lock's queue (scripts/internal/lock.sh, used by scripts/land): lands get
# the lock by class (marked first, notes-only, the rest), then in arrival order, never during a
# check; a waiter that dies never blocks the queue, and one that is stopped leaves no ticket; a
# land outlives its caller. One throwaway repository per case: the real land and lock.sh, a stub
# scripts/check fast that records "full WHO" and waits for the file $GATE/WHO, a stub nowcheck (run
# by land's short check) that records "notes WHO". Lands run detached, as they do for real (the
# shell that started one only follows it). Every case runs; every failure is named.
#   1 fifo      two full-check waiters land in arrival order, the later one polling 15x as often
#   2 notes     a notes-only waiter that came after two full-check waiters goes next once the
#               running check ends, and does not take the lock while it runs
#   3 killed    a waiter killed (SIGKILL) while waiting does not block the next one
#   4 stale     tickets whose pid is dead, or reused by an unrelated live process, are removed
#   5 requeue   a notes-only waiter whose branch gets a code commit while waiting goes back in the
#               queue as a full check, in its own arrival place
#   6 untick    a taker with no ticket (tidy's cache trim) yields to a live ticket
#   7 first     a branch on editor's notes/LAND-FIRST goes before notes-only and full-check waiters
#               that came earlier, and its landing's commit takes its line off; a branch that
#               adds itself to the file on its own branch is not marked (class 2)
#   8 signals   a waiter stopped by TERM, INT or HUP removes its own ticket
#   9 caller    the shell that started a land is killed while the land waits: the land goes on,
#               lands, and writes its exit code for the caller to read
#  10 direct    a bare scripts/check fast writes a check-direct line to land's run log, naming the
#               branch, or the short sha on a detached HEAD (never a path)
#  11 landrate  check-fast and notes-only landings are counted apart, each with its first-try rate
#  12 nostart   the detached land never starts (a perl that does nothing): the caller says so
#               and fails within seconds, never waits forever
set -eu
# a caller's environment (a land runs scans with LAND_DETACHED=1, check with CHECK_LOCKED=1) never reaches the lands here
unset CHECK_LOCKED CHECK_NOLOCK CHECK_LOCK_BAIL LOCK KAAGAZ_CHECK_LOCK KAAGAZ_LAND_LOG KAAGAZ_LAND_RUNS KAAGAZ_LAND_TREE LOCK_TICKET LOCK_ARRIVAL LAND_DETACHED LAND_FOREGROUND LAND_LOCK_POLL
ROOT=$(cd "$(dirname "$0")/.." && pwd)
. "$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)/internal/gitenv.sh" || exit 2
. "$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)/internal/absent.sh" || exit 2 # what the public tree leaves out
T=$(mktemp -d)
cleanup() { # every background process this test started, killed by the pid it recorded
	local p
	for p in $(cat "$T/pids" $(find "$T" -path '*/kaagaz-land-out/*.pid') 2>/dev/null); do kill -KILL "$p" 2>/dev/null || :; done
	chmod -R u+w "$T" 2>/dev/null; rm -rf "$T" 2>/dev/null || :
}
trap cleanup EXIT
export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_SYSTEM=/dev/null GIT_AUTHOR_NAME=t GIT_AUTHOR_EMAIL=t@x GIT_COMMITTER_NAME=t GIT_COMMITTER_EMAIL=t@x
export TMPDIR="$T/tmp"; mkdir -p "$TMPDIR"
export GOWORK=off
bad() { echo "FAIL [$CASE]: $*"; echo "$CASE" >>"$T/failed"; }

# setup NAME BRANCH...: $M (main checkout on editor), one worktree $T/NAME/BRANCH per branch, each
# on its own branch at editor; a lock of the case's own.
setup() {
	local b
	CASE=$1; shift
	M="$T/$CASE/main"
	export RAN="$T/$CASE/ran" GATE="$T/$CASE/gate" KAAGAZ_CHECK_LOCK="$T/$CASE/check.lock"
	Q="$KAAGAZ_CHECK_LOCK.q"
	mkdir -p "$GATE"
	git init -q -b editor "$M"
	(
		cd "$M"
		mkdir -p scripts/internal notes
		cp "$ROOT/scripts/land" scripts/
		cp "$ROOT/scripts/internal/lock.sh" "$ROOT/scripts/internal/gitenv.sh" scripts/internal/
		printf '#!/bin/sh\necho "full $WHO" >>"$RAN"\nwhile [ ! -e "$GATE/$WHO" ] && kill -0 $PPID 2>/dev/null; do sleep 0.1; done\nexit 0\n' >scripts/check
		printf '#!/bin/sh\necho "notes $WHO" >>"$RAN"\nexit 0\n' >scripts/nowcheck
		chmod +x scripts/check scripts/nowcheck
		printf '# NEXT\n' >notes/NEXT.md; printf '# CHECK\n' >notes/CHECK.md; echo a >a.txt
		git add . && git commit -q -m base
	)
	for b in "$@"; do git -C "$M" worktree add -q -b "$b" "$T/$CASE/$b" editor; done
	: >"$RAN"
}
commit() { # commit BRANCH FILE: a change to FILE on BRANCH
	mkdir -p "$(dirname "$T/$CASE/$1/$2")"; echo "$1" >>"$T/$CASE/$1/$2"
	git -C "$T/$CASE/$1" add -A && git -C "$T/$CASE/$1" commit -q -m "$1 $2"
}
# land WHO POLL: scripts/land on branch WHO in the background, polling every POLL s; the pid of the
# shell that follows it in pid_WHO (lpid WHO: the detached land's own), its output in
# $T/CASE/WHO.out; reap WHO sets rc_WHO once it has ended
land() {
	(cd "$T/$CASE/$1" && WHO=$1 LAND_LOCK_POLL=$2 exec scripts/land) >"$T/$CASE/$1.out" 2>&1 &
	eval "pid_$1=$!"
	echo $! >>"$T/pids"
}
reap() { # a land still running here has failed its case: it is killed (137), never waited on forever
	local r=0 p; p=$(pidof_ "$1")
	finished "$1" || kill -KILL "$p" 2>/dev/null
	wait "$p" 2>/dev/null || r=$?; eval "rc_$1=$r"
}
pidof_() { eval "echo \$pid_$1"; }
lpid() { cat "$M/.git/kaagaz-land-out/$1.$(pidof_ "$1").pid" 2>/dev/null; }
# until_ SECONDS CMD...: true once CMD is, polled every 0.1 s
until_() { local n=$(($1 * 10)); shift; while [ $n -gt 0 ]; do "$@" && return 0; sleep 0.1; n=$((n - 1)); done; return 1; }
ticket_of() { local p; p=$(lpid "$1") && [ -n "$p" ] && ls "$Q" 2>/dev/null | grep -E "^[012][0-9]{19}\.$p\$"; }
has_ticket() { [ -n "$(ticket_of "$1")" ]; }
ran_has() { grep -qx "$1" "$RAN"; }
finished() { local p; p=$(pidof_ "$1"); ! kill -0 "$p" 2>/dev/null || ps -o stat= -p "$p" | grep -q Z; } # ended, reaped or not
hold() { sleep 300 & holder=$!; echo $holder >>"$T/pids"; mkdir "$KAAGAZ_CHECK_LOCK"; echo $holder >"$KAAGAZ_CHECK_LOCK/pid"; }
release() { rm -rf "$KAAGAZ_CHECK_LOCK"; kill "$holder" 2>/dev/null || :; wait "$holder" 2>/dev/null || :; }
order() { tr '\n' ',' <"$RAN"; }

# 1. A came first and looks every 1.5 s; B came second and looks every 0.1 s: A still goes first.
setup 1-fifo A B
(
	commit A a1.txt; commit B b1.txt; touch "$GATE/A" "$GATE/B"
	hold
	land A 1.5; until_ 10 has_ticket A || bad "A has no ticket"
	land B 0.1; until_ 10 has_ticket B || bad "B has no ticket"
	case "$(ticket_of A)" in 2*) ;; *) bad "A's ticket is not class 2: $(ticket_of A)" ;; esac
	release
	until_ 30 finished A && until_ 30 finished B || bad "did not finish: $(order)"
	reap A; reap B
	[ "$rc_A$rc_B" = 00 ] || bad "exit A $rc_A B $rc_B: $(cat "$T/$CASE/A.out" "$T/$CASE/B.out")"
	[ "$(order)" = "full A,full B," ] || bad "order $(order)"
	[ -z "$(ls "$Q")" ] || bad "tickets left: $(ls "$Q")"
) || bad "case crashed"

# 2. A is in its check; B and C (full) wait, then N (notes only). N waits while A's check runs and
# goes next when it ends; B and C follow in their order.
setup 2-notes A B C N
(
	commit A a.go; commit B b.txt; commit C c.txt; commit N notes/lead.md; touch "$GATE/B" "$GATE/C"
	land A 0.1; until_ 10 ran_has "full A" || bad "A's check did not start"
	land B 0.1; until_ 10 has_ticket B || bad "B has no ticket"
	land C 0.1; until_ 10 has_ticket C || bad "C has no ticket"
	land N 0.1; until_ 10 has_ticket N || bad "N has no ticket"
	case "$(ticket_of N)" in 1*) ;; *) bad "N's ticket is not class 1: $(ticket_of N)" ;; esac
	sleep 1 # ten looks by each waiter while A's check runs
	[ "$(cat "$KAAGAZ_CHECK_LOCK/pid" 2>/dev/null)" = "$(lpid A)" ] || bad "the lock is not A's during its check: $(cat "$KAAGAZ_CHECK_LOCK/pid" 2>/dev/null)"
	has_ticket N && [ "$(order)" = "full A," ] || bad "N moved during A's check: $(order), tickets $(ls "$Q")"
	touch "$GATE/A"
	for w in A B C N; do until_ 30 finished $w || bad "$w did not finish"; done
	for w in A B C N; do reap $w; [ "$(eval echo \$rc_$w)" = 0 ] || bad "$w exit $(eval echo \$rc_$w): $(cat "$T/$CASE/$w.out")"; done
	[ "$(order)" = "full A,notes N,full B,full C," ] || bad "order $(order)"
	for f in a.go b.txt c.txt notes/lead.md; do git -C "$M" cat-file -e "editor:$f" || bad "$f did not land"; done
) || bad "case crashed"

# 3. A (first) is killed while waiting; B, behind it, lands once the lock is free.
setup 3-killed A B
(
	commit A a.txt; commit B b.txt; touch "$GATE/A" "$GATE/B"
	hold
	land A 0.1; until_ 10 has_ticket A || bad "A has no ticket"
	land B 0.1; until_ 10 has_ticket B || bad "B has no ticket"
	kill -KILL "$(lpid A)"; until_ 10 finished A || bad "A did not die"
	release
	until_ 15 finished B || bad "B is still waiting: tickets $(ls "$Q")"
	reap B
	[ "$rc_B" = 0 ] && [ "$(order)" = "full B," ] || bad "B exit $rc_B, order $(order): $(cat "$T/$CASE/B.out")"
	[ -z "$(ls "$Q")" ] || bad "tickets left: $(ls "$Q")"
) || bad "case crashed"

# 4. Two tickets ahead of A: one whose pid is dead, one whose pid now belongs to an unrelated live
# process (its start time differs from the ticket's). Both are removed and A lands.
setup 4-stale A
(
	commit A a.txt; touch "$GATE/A"
	mkdir -p "$Q"
	sleep 300 & u=$!; echo $u >>"$T/pids"
	(exit 0) & d=$!; wait $d # a pid that has just ended
	echo "Thu Jan  1 00:00:00 1970" >"$Q/10000000000000000001.$u"
	echo "Thu Jan  1 00:00:00 1970" >"$Q/00000000000000000001.$d"
	land A 0.1
	until_ 15 finished A || bad "A is still waiting: tickets $(ls "$Q")"
	reap A
	[ "$rc_A" = 0 ] && [ "$(order)" = "full A," ] || bad "A exit $rc_A, order $(order): $(cat "$T/$CASE/A.out")"
	[ -z "$(ls "$Q")" ] || bad "tickets left: $(ls "$Q")"
	kill $u 2>/dev/null || :
) || bad "case crashed"

# 5. B (full) waits; N (notes only, came second) is ahead of it; N's branch then gets a code commit.
# N takes the lock, gives it back as a full check, and goes after B, which came first.
setup 5-requeue B N
(
	commit B b.txt; commit N notes/lead.md; touch "$GATE/B" "$GATE/N"
	hold
	land B 0.1; until_ 10 has_ticket B || bad "B has no ticket"
	land N 0.1; until_ 10 has_ticket N || bad "N has no ticket"
	commit N n.go
	release
	until_ 30 finished B && until_ 30 finished N || bad "did not finish: $(order)"
	reap B; reap N
	[ "$rc_B$rc_N" = 00 ] || bad "exit B $rc_B N $rc_N: $(cat "$T/$CASE/N.out")"
	[ "$(order)" = "full B,full N," ] || bad "order $(order)"
	grep -q 'no longer notes-only' "$T/$CASE/N.out" || bad "N did not say so: $(cat "$T/$CASE/N.out")"
	git -C "$M" cat-file -e editor:n.go || bad "N's code commit did not land"
) || bad "case crashed"

# 6. A live ticket (a process that waits and never polls, made by hand) and a taker with none.
setup 6-untick
(
	mkdir -p "$Q"
	sleep 300 & u=$!; echo $u >>"$T/pids"
	LC_ALL=C TZ=UTC ps -o lstart= -p $u >"$Q/11796000000000000000.$u"
	if (LOCK=$KAAGAZ_CHECK_LOCK; . "$ROOT/scripts/internal/lock.sh"; lock_take); then bad "took the lock past a live ticket"; fi
	[ ! -e "$KAAGAZ_CHECK_LOCK" ] || bad "the lock directory was made"
	kill $u; wait $u 2>/dev/null || :
	(LOCK=$KAAGAZ_CHECK_LOCK; . "$ROOT/scripts/internal/lock.sh"; lock_take && lock_drop) || bad "no lock once the ticket's process ended"
	[ -z "$(ls "$Q")" ] || bad "tickets left: $(ls "$Q")"
) || bad "case crashed"

# 7. editor's LAND-FIRST names X; F (full) and N (notes only) came before X. X goes first, then N, F.
# S adds itself to LAND-FIRST on its own branch: still class 2.
setup 7-first F N X S
(
	printf 'other\nX\n' >"$M/notes/LAND-FIRST"; git -C "$M" add notes/LAND-FIRST; git -C "$M" commit -qm "front: X first"
	for w in F N X S; do git -C "$T/$CASE/$w" merge -q --ff-only editor; done
	commit F f.txt; commit N notes/n.md; commit X x.txt; touch "$GATE/F" "$GATE/X" "$GATE/S"
	echo S >>"$T/$CASE/S/notes/LAND-FIRST"; commit S s.txt
	hold
	land F 0.1; until_ 10 has_ticket F || bad "F has no ticket"
	land N 0.1; until_ 10 has_ticket N || bad "N has no ticket"
	land S 0.1; until_ 10 has_ticket S || bad "S has no ticket"
	land X 0.1; until_ 10 has_ticket X || bad "X has no ticket"
	for c in F2 N1 S2 X0; do case "$(ticket_of ${c%?})" in ${c#?}*) ;; *) bad "${c%?}'s ticket: $(ticket_of ${c%?}), want class ${c#?}" ;; esac; done
	kill -TERM "$(lpid S)"; until_ 10 finished S || bad "S did not stop" # its own LAND-FIRST line would conflict with X's removal
	release
	for w in F N X; do until_ 30 finished $w || bad "$w did not finish"; reap $w; [ "$(eval echo \$rc_$w)" = 0 ] || bad "$w exit: $(cat "$T/$CASE/$w.out")"; done
	[ "$(order)" = "full X,notes N,full F," ] || bad "order $(order)"
	git -C "$M" log --format=%s editor | grep -q '^CHECK fast: X PASS' || bad "X did not land"
	x=$(git -C "$M" log --format=%H -1 --grep='^CHECK fast: X PASS' editor)
	[ "$(git -C "$M" show "$x:notes/LAND-FIRST")" = other ] || bad "X's landing left LAND-FIRST as: $(git -C "$M" show "$x:notes/LAND-FIRST")"
	[ "$(git -C "$M" show "$x^:notes/LAND-FIRST" | tr '\n' ' ')" = "other X " ] || bad "the line went before the landing's own commit"
) || bad "case crashed"

# 8. A waits alone; TERM, INT or HUP stops it, and it removes its own ticket (nobody else looks).
for sig in TERM INT HUP; do
	setup "8-$sig" A
	(
		commit A a.txt
		hold
		land A 0.1; until_ 10 has_ticket A || bad "A has no ticket"
		t=$(ticket_of A)
		kill -"$sig" "$(lpid A)"
		until_ 10 finished A || bad "A did not stop"
		reap A
		[ "$rc_A" != 0 ] || bad "A exit 0"
		[ ! -e "$Q/$t" ] || bad "its ticket is left: $t"
		release
	) || bad "case crashed"
done

# 9. The shell that started A is killed while A waits; A lands once the lock is free and writes 0.
setup 9-caller A
(
	commit A a.txt; touch "$GATE/A"
	hold
	land A 0.1; until_ 10 has_ticket A || bad "A has no ticket"
	p=$(lpid A) f=$(ls "$M/.git/kaagaz-land-out/A.$pid_A".??????.pid 2>/dev/null); f=${f%.pid}
	until_ 5 grep -q "running detached as pid $p" "$T/$CASE/A.out" || bad "the pid line: $(cat "$T/$CASE/A.out")"
	kill -KILL "$pid_A"; wait "$pid_A" 2>/dev/null || :
	kill -0 "$p" 2>/dev/null || bad "the land died with its caller"
	release
	until_ 30 test -e "$f.rc" || bad "no exit code written"
	[ "$(cat "$f.rc" 2>/dev/null)" = 0 ] || bad "exit code $(cat "$f.rc" 2>/dev/null): $(cat "$f.err")"
	git -C "$M" cat-file -e editor:a.txt || bad "A did not land"
	grep -q '^land: editor is now' "$f.out" || bad "no landing line in $f.out"
) || bad "case crashed"

# 10. A bare scripts/check fast (the real one, a module with one test) holds the lock and logs it.
setup 10-direct
(
	cd "$M"
	cp "$ROOT/scripts/check" scripts/check
	mkdir -p p; printf 'module t\n\ngo 1.21\n' >go.mod; printf 'package p\n\nimport "testing"\n\nfunc TestP(t *testing.T) {}\n' >p/p_test.go
	git add -A && git commit -qm "real check"
	rc=0; out=$(scripts/check fast 2>&1) || rc=$?
	line=$(tail -n 1 .git/kaagaz-land-runs.log 2>/dev/null)
	[ $rc = 0 ] || bad "check exit $rc: $(tail -5 <<<"$out")"
	awk -F'\t' 'NF == 6 && $3 == "check-direct" && $4 == "editor" && $5 == "pass" && $6 ~ /^[0-9]+$/ { ok = 1 } END { exit !ok }' <<<"$line" || bad "run log line: '$line'"
	# on a detached HEAD: the short sha, never a path (the log goes into git)
	git checkout -q --detach; scripts/check fast >/dev/null 2>&1 || bad "detached check failed"
	line=$(tail -n 1 .git/kaagaz-land-runs.log 2>/dev/null)
	[ "$(cut -f4 <<<"$line")" = "$(git rev-parse --short HEAD)" ] || bad "detached HEAD logged as '$(cut -f4 <<<"$line")'"
	git checkout -q editor
	[ ! -e "$KAAGAZ_CHECK_LOCK" ] && [ -z "$(ls "$Q" 2>/dev/null)" ] || bad "lock or ticket left"
) || bad "case crashed"

skipped=""
if absent_skip land_fairqueue_test "case 11-landrate" landrate; then skipped=" 11-landrate"; else
	# 11. Two fast landings (one after a failed check), three notes-only (all first try), a check-direct
	# line: landrate gives each kind its own count and first-try rate.
	CASE=11-landrate
	(
		r="$T/runs11"; : >"$T/fail11"
		l() { printf '2026-12-08T0%s:00:00+0000\t2026-12-08T0%s:10:00+0000\t%s\t%s\t5\t%s\t1%s\n' "$1" "$1" "$2" "$3" "$4" "${5:+	$5}" >>"$r"; }
		l 1 a check 600; l 2 a landed 600; l 3 b landed 1200; l 4 n1 landed 10 notes; l 5 n2 landed 12 notes; l 6 n3 landed 14 notes
		printf '2026-12-08T07:00:00+0000\t2026-12-08T07:30:00+0000\tcheck-direct\teditor\tpass\t1800\n' >>"$r"
		out=$(KAAGAZ_LAND_RUNS="$r" KAAGAZ_LAND_LOG="$T/fail11" python3 "$ROOT/scripts/landrate" 20)
		grep -q '^last 5 landings: check fast 2, first try 1/2 (50%), median landing run 15.0 min; notes-only 3, first try 3/3 (100%), median 0.2 min$' <<<"$out" || bad "landrate: $out"
	) || bad "case crashed"
fi

# 12. perl on PATH exits 0 and starts nothing: no pid file, so the caller fails after 10 s.
setup 12-nostart A
(
	commit A a.txt
	mkdir -p "$T/fakebin"; printf '#!/bin/sh\nexit 0\n' >"$T/fakebin/perl"; chmod +x "$T/fakebin/perl"
	t0=$(date +%s)
	rc=0; out=$(cd "$T/$CASE/A" && PATH="$T/fakebin:$PATH" scripts/land 2>&1) || rc=$?
	[ $rc = 2 ] && grep -q 'the detached land did not start' <<<"$out" || bad "exit $rc: $out"
	[ $(($(date +%s) - t0)) -lt 20 ] || bad "took $(($(date +%s) - t0)) s"
) || bad "case crashed"

if [ -s "$T/failed" ]; then
	echo "land_fairqueue_test: FAIL ($(sort -u "$T/failed" | tr '\n' ' '))"
	exit 1
fi
if [ -n "$skipped" ]; then echo "land_fairqueue_test: PASS (12 cases, 1 skipped:$skipped)"; else echo "land_fairqueue_test: PASS (12 cases)"; fi
