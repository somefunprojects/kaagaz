#!/usr/bin/env bash
# Self-test of how scripts/check fast tells a lost job of the first phase (lostjob in scripts/check):
# a job's done file, never wait's status, says whether it reached its end. A throwaway Go module
# (real go test, as check_failfast_test.sh): ui (sharded, three tests, one per shard), b (the root
# module's chain), modules m2 and m3 (the other chain, in that order). Every case runs; every
# failure is named.
#   1 waits    every test passes, each ui test taking 1.5 s: fast, fast with CHECK_FAILFAST=0 and the
#              part run fast ./ui (both without the fail-fast poll) wait for every job and PASS; the
#              round-1 hook CHECK_TEST_WAITPID is gone from check, land and scans, and set in the
#              environment it changes nothing. (A status bash forgot cannot be forced here without a
#              hook; check reads no status at all now. Case 3 shows the loss itself.)
#   2 killed   one ui test kills its own process group (its job's shell included) with SIGKILL:
#              FAIL, that job named as not finished (no done file), the others ok; m3's test does
#              the same to the other chain after m2 passed: the lost job quotes m2's "ok" line
#   3 repro    (only with LOSTJOB_REPRO=1, ~1 min of forking) the cause, without scripts/check: the
#              shell's own later child reuses a finished job's pid after the pids wrap, and wait
#              on that job says 127 although it exited 0. Needs perl. Passes on any bash that
#              keeps the status; it says which it saw.
set -eu
unset CHECK_LOCKED CHECK_NOLOCK LOCK KAAGAZ_CHECK_LOCK CHECK_SHARDS CHECK_JOBS CHECK_P CHECK_SHARD_TIMEOUT CHECK_FAILFAST CHECK_FAILFAST_GRACE CHECK_TEST_WAITPID
ROOT=$(cd "$(dirname "$0")/.." && pwd)
. "$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)/internal/gitenv.sh" || exit 2
T=$(mktemp -d)
cleanup() { chmod -R u+w "$T" 2>/dev/null || :; rm -rf "$T" 2>/dev/null || :; }
trap cleanup EXIT
export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_SYSTEM=/dev/null GIT_AUTHOR_NAME=t GIT_AUTHOR_EMAIL=t@x GIT_COMMITTER_NAME=t GIT_COMMITTER_EMAIL=t@x
export TMPDIR="$T/tmp" KILLTEST=""
export CHECK_NOLOCK=1 CHECK_NOCACHE=1 CHECK_SHARD_PKGS=ui CHECK_SHARDS=3 CHECK_JOBS=2 CHECK_P=1
mkdir -p "$TMPDIR"
bad() { echo "FAIL [$CASE]: $*"; echo "$CASE" >>"$T/failed"; }
cd "$T"; git init -q -b editor repo; cd repo
mkdir -p scripts/internal notes ui b m2 m3
cp "$ROOT/scripts/check" scripts/; cp "$ROOT/scripts/internal/lock.sh" "$ROOT/scripts/internal/gitenv.sh" scripts/internal/
printf 'module example.com/t\n\ngo 1.21\n' >go.mod
{
	printf 'package ui\n\nimport (\n\t"fmt"\n\t"os"\n\t"syscall"\n\t"testing"\n\t"time"\n)\n'
	printf '\n// run: with SLOW=1 a test takes 1.5 s; the test named by KILLTEST prints a line, then kills\n// its process group (its job).\n'
	printf 'func run(t *testing.T) {\n\tif os.Getenv("SLOW") == "1" {\n\t\ttime.Sleep(1500 * time.Millisecond)\n\t}\n\tif t.Name() == os.Getenv("KILLTEST") {\n'
	printf '\t\tfmt.Println("about to kill my group")\n\t\tos.Stdout.Sync()\n\t\tsyscall.Kill(0, syscall.SIGKILL)\n\t}\n}\n'
	for i in 1 2 3; do printf '\nfunc TestU%d(t *testing.T) { run(t) }\n' $i; done
} >ui/ui_test.go
printf 'package b\n\nimport "testing"\n\nfunc TestB(t *testing.T) {}\n' >b/b_test.go
printf 'module example.com/m2\n\ngo 1.21\n' >m2/go.mod
printf 'package m2\n\nimport "testing"\n\nfunc TestM2(t *testing.T) {}\n' >m2/m2_test.go
printf 'module example.com/m3\n\ngo 1.21\n' >m3/go.mod
printf 'package m3\n\nimport (\n\t"os"\n\t"syscall"\n\t"testing"\n)\n\nfunc TestM3(t *testing.T) {\n\tif os.Getenv("KILLTEST") == "TestM3" {\n\t\tsyscall.Kill(0, syscall.SIGKILL)\n\t}\n}\n' >m3/m3_test.go
gofmt -l . | grep . && { echo "rig not gofmt-clean"; exit 1; }
git add . && git commit -q -m x
runcheck() { rc=0; out=$(scripts/check "$@" 2>&1) || rc=$?; }

# 1. waits: every job is waited for, with and without the fail-fast poll; the removed hook is inert
CASE=1-waits
(
	for f in scripts/check scripts/land scripts/scans; do
		! grep -q CHECK_TEST_WAITPID "$ROOT/$f" || bad "$f still reads CHECK_TEST_WAITPID"
	done
	export SLOW=1 CHECK_TEST_WAITPID=1
	runcheck fast
	[ $rc = 0 ] || bad "fast: exit $rc: $out"
	grep -qx 'modules (3; packages that ran tests): . PASS (4), m2 PASS (1), m3 PASS (1)' <<<"$out" || bad "fast: modules line: $(grep '^modules' <<<"$out")"
	CHECK_FAILFAST=0 runcheck fast
	[ $rc = 0 ] || bad "CHECK_FAILFAST=0: exit $rc: $out"
	grep -qx 'modules (3; packages that ran tests): . PASS (4), m2 PASS (1), m3 PASS (1)' <<<"$out" || bad "CHECK_FAILFAST=0: modules line: $(grep '^modules' <<<"$out")"
	runcheck fast ./ui
	[ $rc = 0 ] || bad "fast ./ui: exit $rc: $out"
	grep -qx 'modules (1; packages that ran tests): . PASS (3)' <<<"$out" || bad "fast ./ui: modules line: $(grep '^modules' <<<"$out")"
	! grep -q 'check-job\|did not finish' <<<"$out" || bad "a finished job named lost: $out"
) || bad "case crashed"

# 2. killed: TestU2's job dies by SIGKILL before its end: FAIL, named as not finished; the rest ran
CASE=2-killed
(
	lostre='check: job "shard 0 [0-2]" of the first phase did not finish \(no done file: killed or its shell stopped early\)'
	KILLTEST=TestU2 runcheck fast
	[ $rc = 1 ] || bad "exit $rc: $out"
	grep -qE "^  check-job: no test named; last output: $lostre\$" <<<"$out" || bad "what failed does not name the job: $out"
	log=$(ls -t "$TMPDIR"/check-fast-*.log 2>/dev/null | head -n 1)
	[ -n "$log" ] || { bad "no kept log in $TMPDIR"; exit; }
	grep -qE "^$lostre\$" "$log" || bad "no lost line in the log: $(grep -n 'check: job' "$log")"
	[ "$(grep -c '^ok[[:space:]]' "$log")" = 5 ] || bad "want 5 ok lines (b, two shards, m2, m3): $(grep '^ok' "$log")"
	grep -qx 'modules (3; packages that ran tests): . NOT ALL RUN (3), m2 PASS (1), m3 PASS (1)' <<<"$out" || bad "modules line: $(grep '^modules' <<<"$out")"
	KILLTEST=TestM3 runcheck fast # the other chain: m2 printed "ok", then m3's test killed the job
	[ $rc = 1 ] || bad "chains: exit $rc: $out"
	grep -qx '  check-job: no test named; last output: check: job "chains" of the first phase did not finish (no done file: killed or its shell stopped early)' <<<"$out" || bad "chains: what failed: $out"
	log=$(ls -t "$TMPDIR"/check-fast-*.log | head -n 1)
	grep -A1 -x 'check: job "chains" (the other modules and go vet): the last lines of 0-01-rest:' "$log" |
		grep -qx '  | ok  	example.com/m2	[0-9.]*s' || bad "chains: m2's ok line not quoted: $(grep -A3 'check: job' "$log")"
	[ "$(grep -c '^ok[[:space:]]' "$log")" = 5 ] || bad "chains: want 5 ok lines (b, three shards, m2; the quote not counted): $(grep '^ok' "$log")"
	grep -q '^static: go vet not run in full' <<<"$out" || bad "chains: go vet is not marked not run: $(grep '^static' <<<"$out")"
	grep -qx 'modules (3; packages that ran tests): . PASS (4), m2 NOT ALL RUN (1), m3 NOT ALL RUN (0)' <<<"$out" || bad "chains: modules line: $(grep '^modules' <<<"$out")"
	! grep -q 'stopped after first failure' <<<"$out" || bad "chains: a lost job is not a fail-fast stop: $out"
) || bad "case crashed"

# 3. repro (opt-in): bash's own bookkeeping after a pid wrap, no scripts/check involved
CASE=3-repro
if [ "${LOSTJOB_REPRO:-}" = 1 ]; then
	(
		# burn LO HI: fork until a child gets a pid in [LO, HI) (machine-wide, so it wraps)
		cat >"$T/burn.pl" <<'PL'
my ($lo, $hi) = @ARGV; my $n = 0;
while (1) { my $p = fork; die "fork: $!" unless defined $p; if (!$p) { POSIX::_exit(0) } waitpid($p, 0); $n++;
	exit 0 if $p >= $lo && $p < $hi; die "gave up\n" if $n > 400000 }
PL
		cat >"$T/repro.sh" <<'SH'
B="perl -MPOSIX $(dirname "$0")/burn.pl"
cpid() { c=$(exec /bin/sh -c 'echo $$'); } # a child of this shell; prints its pid
spawn() { set -m; "$@" </dev/null & set +m; } # as scripts/check
cpid; first=$c
$B $((first + 50)) $((first + 200))
p=() # 30 jobs: each ends at once, status 0
for i in $(seq 30); do spawn eval 'exit 0'; p+=($!); done
sleep 0.5
lo=${p[0]} hi=${p[29]}
[ "$hi" -gt "$lo" ] || { echo "wrapped while spawning"; exit; }
$B 300 $((first - 1000)); cpid # past the wrap: this shell's child below its first
$B $((lo - 40)) $((lo - 5)); n=0 seen=" "
while cpid; [ "$c" -le "$hi" ] && [ $n -lt 2000 ]; do n=$((n + 1)); seen="$seen$c "; done
reused=0 lost=0
for q in "${p[@]}"; do
	r=0; wait "$q" 2>/dev/null || r=$?
	case $seen in
	*" $q "*) reused=$((reused + 1)); [ $r = 127 ] && lost=$((lost + 1)); [ $r = 0 ] || [ $r = 127 ] || echo "odd: wait $q said $r" ;;
	*) [ $r = 0 ] || echo "odd: pid $q not reused, wait said $r" ;; # the control
	esac
done
echo "reused=$reused lost=$lost"
SH
		res=$(/bin/bash "$T/repro.sh")
		echo "repro (bash $(/bin/bash -c 'echo $BASH_VERSION')): of 30 finished jobs (status 0), whose pid the shell's own child took after a wrap, wait said 127 for: $res"
		case $res in
		*odd*) bad "$res" ;;
		"reused=0 "*) echo "  other processes took every pid first; not shown this run" ;;
		reused=*" lost=0") echo "  this bash keeps the status" ;;
		reused=*" lost="*) ;; # bash 3.2: the status is gone
		*) bad "unexpected: $res" ;;
		esac
	) || bad "case crashed"
fi

if [ -s "$T/failed" ]; then
	echo "check_lostjob_test: FAIL ($(sort -u "$T/failed" | tr '\n' ' '))"
	exit 1
fi
echo "check_lostjob_test: PASS (2 cases$([ "${LOSTJOB_REPRO:-}" = 1 ] && echo ' and the repro'))"
