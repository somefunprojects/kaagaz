#!/usr/bin/env bash
# Self-contained test (Machinery, 2026-12-12): a queued scripts/bprobe prints its arrival as a
# ready line (LOCK_ARRIVAL=<19 digits> and the same command), says it again when stopped while
# queued, and a rerun with that LOCK_ARRIVAL queues with the same arrival (lock.sh keeps the place);
# a LOCK_ARRIVAL that is not 19 digits is refused. scripts/btest is not in the fair queue: when it
# waits (its own lockf, or the full tier) it says so and prints no LOCK_ARRIVAL; when it does not
# wait it says nothing about it. Private locks and TMPDIR; kills only the pids it recorded.
set -eu
unset CHECK_LOCKED CHECK_NOLOCK LOCK KAAGAZ_CHECK_LOCK KAAGAZ_BTEST_LOCK KAAGAZ_LAND_LOG KAAGAZ_LAND_RUNS LOCK_TICKET LOCK_ARRIVAL BTEST_LOCKED BTEST_T0 BTEST_MAX
ROOT=$(cd "$(dirname "$0")/.." && pwd)
. "$ROOT/scripts/internal/gitenv.sh" || exit 2
T=$(mktemp -d)
PIDS=()
cleanup() {
	local p
	for p in "${PIDS[@]+"${PIDS[@]}"}"; do kill -9 "$p" 2>/dev/null || :; wait "$p" 2>/dev/null || :; done
	rm -rf "$T" 2>/dev/null || :
}
trap cleanup EXIT
CASE=""
fail() { echo "FAIL: $CASE: $*"; exit 1; }
export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_SYSTEM=/dev/null
export TMPDIR="$T/tmp" GOWORK=off BTEST_FULL_POLL=1
mkdir -p "$TMPDIR"
export KAAGAZ_CHECK_LOCK="$TMPDIR/kaagaz-check.lock" KAAGAZ_BTEST_LOCK="$TMPDIR/kaagaz-btest.lock" KAAGAZ_LAND_RUNS="$T/runs.log"
case " ${GOFLAGS:-} " in *" -trimpath "*) ;; *) export GOFLAGS="${GOFLAGS:+$GOFLAGS }-trimpath" ;; esac
[ -n "${GOROOT:-}" ] || export GOROOT="$(go env GOROOT)"
Q="$KAAGAZ_CHECK_LOCK.q"
BP="$ROOT/scripts/bprobe"
waitfor() { local i; for i in $(seq 1 "$2"); do grep -q "$1" "$3" 2>/dev/null && return 0; sleep 0.1; done; return 1; }
waitgone() { local i; for i in $(seq 1 "$2"); do kill -0 "$1" 2>/dev/null || return 0; sleep 0.1; done; return 1; }

# The check lock is held by a live holder for the bprobe cases: bprobe only queues.
sleep 300 & holder=$!; PIDS+=("$holder")
mkdir "$KAAGAZ_CHECK_LOCK"; echo "$holder" >"$KAAGAZ_CHECK_LOCK/pid"

# 1. the ready line, as soon as it queues; its arrival is the ticket's; it pastes back as the same command
CASE="queued line"
"$BP" ./x 'TestA|Test B' -count=2 2>"$T/e1" & bp=$!; PIDS+=("$bp")
waitfor '^bprobe: queued' 50 "$T/e1" || fail "no queued line: $(cat "$T/e1")"
line=$(grep '^bprobe: queued' "$T/e1")
[[ $line =~ LOCK_ARRIVAL=([0-9]{19})\  ]] || fail "no LOCK_ARRIVAL=<19 digits>: $line"
a=${BASH_REMATCH[1]}
[ -e "$Q/2$a.$bp" ] || fail "ticket is not 2$a.$bp: $(ls "$Q")"
eval "set -- ${line#*rerun: }"
[ "$1" = "LOCK_ARRIVAL=$a" ] && [ "$2" = "$BP" ] && [ "$3" = ./x ] && [ "$4" = 'TestA|Test B' ] && [ "$5" = -count=2 ] && [ $# = 5 ] ||
	fail "the line does not paste back as the same command: $line"

# 2. stopped while queued: says how to keep the place, with the same arrival; no ticket left
CASE="stopped while queued"
kill -TERM "$bp"
waitgone "$bp" 50 || fail "did not stop"
rc=0; wait "$bp" || rc=$?
[ $rc = 130 ] || fail "exit $rc, want 130"
grep -qF "bprobe: stopped while queued; to keep its place, rerun: LOCK_ARRIVAL=$a " "$T/e1" || fail "no stop line with the arrival: $(cat "$T/e1")"
! ls "$Q" 2>/dev/null | grep -q "\.$bp\$" || fail "ticket left: $(ls "$Q")"

# 3. rerun with that LOCK_ARRIVAL: the same arrival, printed back unchanged
CASE="resumed"
LOCK_ARRIVAL=$a "$BP" ./x 'TestA|Test B' -count=2 2>"$T/e3" & bp=$!; PIDS+=("$bp")
waitfor '^bprobe: queued' 50 "$T/e3" || fail "no queued line: $(cat "$T/e3")"
grep -qF "LOCK_ARRIVAL=$a " "$T/e3" || fail "a new arrival printed: $(cat "$T/e3")"
[ -e "$Q/2$a.$bp" ] || fail "ticket is not 2$a.$bp: $(ls "$Q")"
kill -TERM "$bp"; waitgone "$bp" 50 || fail "did not stop"

# 4. a LOCK_ARRIVAL that is not 19 digits: refused before any ticket
CASE="bad arrival"
rc=0; LOCK_ARRIVAL=12345 "$BP" ./x TestA -count=2 2>"$T/e4" || rc=$?
[ $rc = 2 ] || fail "exit $rc, want 2: $(cat "$T/e4")"
grep -q 'LOCK_ARRIVAL must be' "$T/e4" || fail "$(cat "$T/e4")"
[ -z "$(ls "$Q" 2>/dev/null | grep -E '^[012]')" ] || fail "ticket written: $(ls "$Q")"

# 5. a stop while the ticket is being written (before the queued line): the stop line still has the arrival.
# A ps stub holds bprobe inside lock_queue's ticket write (ps -o lstart=) until the TERM is sent.
CASE="stop during the ticket write"
mkdir -p "$T/bin"
REAL_PS=$(command -v ps)
cat >"$T/bin/ps" <<EOF
#!/usr/bin/env bash
case " \$* " in *" -o lstart= "*) touch "$T/inps"; for _ in \$(seq 1 30); do [ -e "$T/termd" ] && break; sleep 0.1; done ;; esac
exec "$REAL_PS" "\$@"
EOF
chmod +x "$T/bin/ps"
PATH="$T/bin:$PATH" "$BP" ./x TestA -count=2 2>"$T/e5" & bp=$!; PIDS+=("$bp")
for _ in $(seq 1 50); do [ -e "$T/inps" ] && break; sleep 0.1; done
[ -e "$T/inps" ] || fail "never wrote a ticket: $(cat "$T/e5")"
kill -TERM "$bp"; touch "$T/termd"
waitgone "$bp" 50 || fail "did not stop"
grep -qE '^bprobe: stopped while queued; to keep its place, rerun: LOCK_ARRIVAL=[0-9]{19} ' "$T/e5" || fail "no stop line with an arrival: $(cat "$T/e5")"
! ls "$Q" 2>/dev/null | grep -qE "^[012][0-9]{19}\.$bp\$" || fail "ticket left: $(ls "$Q")"
kill -9 "$holder" 2>/dev/null || :; wait "$holder" 2>/dev/null || :; rm -rf "$KAAGAZ_CHECK_LOCK" "$Q"

# btest: a tiny module
MOD="$T/mod"; mkdir -p "$MOD"
printf 'module tmp.test/bresume\n\ngo 1.21\n' >"$MOD/go.mod"
printf 'package bresume\n\nimport "testing"\n\nfunc TestOne(t *testing.T) {}\n' >"$MOD/a_test.go"

# 6. btest with nothing to wait for: no word about queues
CASE="btest, nothing busy"
(cd "$MOD" && "$ROOT/scripts/btest" . TestOne) >"$T/o6" 2>&1 || fail "exit $?: $(cat "$T/o6")"
! grep -qE 'fair queue|LOCK_ARRIVAL' "$T/o6" || fail "a queue line when nothing waited: $(cat "$T/o6")"

# 7. btest lock busy: says it is not queued, no LOCK_ARRIVAL; runs once the lock is free
CASE="btest, btest lock busy"
lockf -k "$KAAGAZ_BTEST_LOCK" sh -c 'echo $$ >"$1"; exec sleep 300' _ "$T/lh.pid" & lf=$!; PIDS+=("$lf")
for _ in $(seq 1 50); do [ -s "$T/lh.pid" ] && break; sleep 0.1; done
lh=$(cat "$T/lh.pid"); PIDS+=("$lh") # the holder under lockf: killing it ends lockf too
(cd "$MOD" && exec "$ROOT/scripts/btest" . TestOne) >"$T/o7" 2>&1 & bt=$!; PIDS+=("$bt")
waitfor 'not in the fair queue' 50 "$T/o7" || fail "no not-queued line: $(cat "$T/o7")"
! grep -q 'LOCK_ARRIVAL=[0-9]' "$T/o7" || fail "a LOCK_ARRIVAL printed for btest: $(cat "$T/o7")"
kill "$lh"; wait "$lf" 2>/dev/null || :
waitgone "$bt" 300 || fail "did not run once the lock was free: $(cat "$T/o7")"
wait "$bt" || fail "exit $?: $(cat "$T/o7")"

# 8. btest waiting for the full tier: says so; a TERM then says it again
CASE="btest, full tier"
sleep 300 & fh=$!; PIDS+=("$fh")
mkdir "$KAAGAZ_CHECK_LOCK"; echo "$fh" >"$KAAGAZ_CHECK_LOCK/pid"; : >"$KAAGAZ_CHECK_LOCK/full"
(cd "$MOD" && exec "$ROOT/scripts/btest" . TestOne) >"$T/o8" 2>&1 & bt=$!; PIDS+=("$bt")
waitfor 'not in the fair queue' 50 "$T/o8" || fail "no not-queued line: $(cat "$T/o8")"
kill -TERM "$bt"
waitgone "$bt" 50 || fail "did not stop"
grep -q 'stopped while waiting for the full tier; not in the fair queue' "$T/o8" || fail "no stop line: $(cat "$T/o8")"
! grep -q 'LOCK_ARRIVAL=[0-9]' "$T/o8" || fail "a LOCK_ARRIVAL printed for btest: $(cat "$T/o8")"
echo "PASS bprobe_resume_test"
