#!/usr/bin/env bash
# Self-test (Machinery, 2026-12-13): scripts/bprobe's class 1, with a stand-in go
# (go test -list, go list, go test -c writing a stand-in binary, go test for class 2), a check lock,
# btest lock and run log of its own. Kills only the pids it recorded.
#   1 a narrow run is class 1: built before it queues, ticket 1..., the binary runs in the package
#     dir with -test.* flags, the "held" line names the commit, the run-log line says class1
#   2 an overstaying class-1 run is stopped at the cap: exit 124, its group gone (TERM ignored,
#     so KILL), the lock freed, the run-log line says cap
#   3 class 2 as before, one line why: a regex RUN, a whole package, an unlisted flag, -timeout,
#     a name go test -list does not find, --long
set -u
unset CHECK_LOCKED CHECK_NOLOCK CHECK_LOCK_BAIL LOCK KAAGAZ_CHECK_LOCK KAAGAZ_BTEST_LOCK KAAGAZ_LAND_LOG KAAGAZ_LAND_RUNS LOCK_TICKET LOCK_ARRIVAL BTEST_MAX BTEST_LOCKED BPROBE_CAP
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
fails=0
bad() { echo "FAIL [$CASE]: $*"; fails=$((fails + 1)); }
export TMPDIR="$T/tmp" GOROOT="$T/goroot" GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_SYSTEM=/dev/null
mkdir -p "$TMPDIR" "$T/bin" "$T/pkg"
export KAAGAZ_CHECK_LOCK="$T/check.lock" KAAGAZ_BTEST_LOCK="$T/btest.lock" KAAGAZ_LAND_RUNS="$T/runs.log"
export GOLOG="$T/go.log" PKGDIR="$T/pkg" FAKE_TESTS="TestA TestB TestC"
Q="$KAAGAZ_CHECK_LOCK.q"
BP="$ROOT/scripts/bprobe"
git init -q "$T/pkg" && git -C "$T/pkg" commit -q --allow-empty -m base
sha=$(git -C "$T/pkg" rev-parse --short HEAD)

# The stand-in go. Its test binary logs its args and cwd; FAKE_MODE=hang ignores TERM, starts a
# child (also ignoring it) and never ends.
cat >"$T/bin/go" <<'EOF'
#!/usr/bin/env bash
echo "go $*" >>"$GOLOG"
case "$1 $2" in
"test -list") for n in $FAKE_TESTS; do [[ $n =~ $3 ]] && echo "$n"; done; echo "ok fake 0.01s" ;;
"list -f") echo "$PKGDIR" ;;
"test -c")
	while [ "$1" != -o ]; do shift; done
	cat >"$2" <<'BIN'
#!/usr/bin/env bash
echo "bin $* cwd=$PWD" >>"$GOLOG"
echo $$ >"$GOLOG.binpid"
if [ "${FAKE_MODE:-}" = hang ]; then trap '' TERM; sleep 300 & echo $! >"$GOLOG.child"; while :; do sleep 1; done; fi
echo PASS
BIN
	chmod +x "$2" ;;
"test "*) echo "class2 $*" >>"$GOLOG"; echo "ok fake" ;;
*) exit 2 ;;
esac
EOF
chmod +x "$T/bin/go"
export PATH="$T/bin:$PATH"
waitfor() { local i; for i in $(seq 1 "$2"); do grep -q "$1" "$3" 2>/dev/null && return 0; sleep 0.1; done; return 1; }
hold() { sleep 300 & holder=$!; PIDS+=("$holder"); mkdir "$KAAGAZ_CHECK_LOCK"; echo "$holder" >"$KAAGAZ_CHECK_LOCK/pid"; }
release() { rm -rf "$KAAGAZ_CHECK_LOCK"; kill "$holder" 2>/dev/null; wait "$holder" 2>/dev/null; }
probe() { (cd "$T/pkg" && exec "$BP" "$@") 2>"$T/err" >"$T/out"; }

CASE=1-class1
: >"$GOLOG"
hold
(cd "$T/pkg" && exec "$BP" ./x '^(TestA|TestB)$' -race -v -short -count=3 -cpu=1,2) >"$T/out" 2>"$T/err" & bp=$!; PIDS+=("$bp")
waitfor '^bprobe: queued' 100 "$T/err" || bad "not queued: $(cat "$T/err")"
grep -q '^go test -c -race -o .* ./x$' "$GOLOG" || bad "not built before it queued, with -race: $(cat "$GOLOG")"
ls "$Q" | grep -qE "^1[0-9]{19}\.$bp\$" || bad "no class-1 ticket: $(ls "$Q")"
release
wait "$bp"; rc=$?
[ $rc = 0 ] || bad "exit $rc: $(cat "$T/err")"
grep -qxF "bin -test.run ^(TestA|TestB)$ -test.timeout=125s -test.paniconexit0 -test.v -test.short -test.count=3 -test.cpu=1,2 cwd=$T/pkg" "$GOLOG" ||
	bad "binary args or cwd: $(cat "$GOLOG")"
grep -q '^class2' "$GOLOG" && bad "go test ran (class 2): $(cat "$GOLOG")"
grep -q "^bprobe: held the check lock (class 1, stopped at 120 s): test binary built at $sha (tree clean)\$" "$T/err" || bad "held line: $(cat "$T/err")"
grep -q 'PASS' "$T/out" || bad "binary output: $(cat "$T/out")"
[ "$(cut -f3,5 "$KAAGAZ_LAND_RUNS" | tail -1)" = "$(printf 'probe\t./x class1')" ] || bad "run log: $(cat "$KAAGAZ_LAND_RUNS")"
[ ! -d "$KAAGAZ_CHECK_LOCK" ] || bad "check lock left"
[ -z "$(ls "$TMPDIR" | grep bprobe-bin)" ] || bad "binary dir left: $(ls "$TMPDIR")"

CASE=2-cap
: >"$GOLOG"
s=$(date +%s)
(cd "$T/pkg" && FAKE_MODE=hang BPROBE_CAP=2 exec "$BP" ./x '^(TestC)$' -count=2) >"$T/out" 2>"$T/err" & bp=$!; PIDS+=("$bp")
waitfor . 100 "$GOLOG.child" || bad "binary never started: $(cat "$T/err")"
bin=$(cat "$GOLOG.binpid" 2>/dev/null) child=$(cat "$GOLOG.child" 2>/dev/null)
PIDS+=(${bin:+"$bin"} ${child:+"$child"})
wait "$bp"; rc=$?
[ $rc = 124 ] || bad "exit $rc, want 124: $(cat "$T/err")"
[ $(($(date +%s) - s)) -le 15 ] || bad "took $(($(date +%s) - s)) s"
grep -qx 'bprobe: stopped at the 2 s class-1 cap; run again as class 2 with --long' "$T/err" || bad "no cap line: $(cat "$T/err")"
for p in "$bin" "$child"; do [ -n "$p" ] && ! kill -0 "$p" 2>/dev/null || bad "pid ${p:-?} of the group alive"; done
[ ! -d "$KAAGAZ_CHECK_LOCK" ] || bad "check lock left"
[ "$(cut -f3,5 "$KAAGAZ_LAND_RUNS" | tail -1)" = "$(printf 'probe\t./x class1 cap')" ] || bad "run log: $(tail -1 "$KAAGAZ_LAND_RUNS")"

CASE=3-class2
c2() { # c2 WHY PKG ARGS...: class 2, one line saying WHY, go test ran, no binary built, PKG logged
	local why=$1 lp=$2; shift 2
	: >"$GOLOG"
	probe "$@" || bad "$*: exit $?: $(cat "$T/err")"
	[ "$(grep -c '^bprobe: class 2:' "$T/err")" = 1 ] && grep '^bprobe: class 2: ' "$T/err" | grep -qF -- "$why" || bad "$*: want one 'class 2: $why' line: $(cat "$T/err")"
	grep -q '^class2' "$GOLOG" && ! grep -q '^go test -c' "$GOLOG" || bad "$*: not run as class 2: $(cat "$GOLOG")"
	[ "$(cut -f3,5 "$KAAGAZ_LAND_RUNS" | tail -1)" = "$(printf 'probe\t%s' "$lp")" ] || bad "$*: run log: $(tail -1 "$KAAGAZ_LAND_RUNS")"
}
c2 'or RUN is not' ./x ./x 'TestA|TestB' -count=2
c2 'or RUN is not' ./x ./x '^(TestA|TestB.*)$' -count=2
c2 'or RUN is not' ./x ./x '^(TestA/sub)$' -count=2
c2 'not one package, or' ./... ./... '^(TestA)$' -count=2
c2 '-x is not one of' ./x ./x '^(TestA)$' -count=2 -x
c2 '-count=6 is not one of' ./x ./x '^(TestA)$' -count=6
c2 '-timeout=1m is not one of' ./x ./x '^(TestA)$' -count=2 -timeout=1m
c2 'go test -list finds 1 of the 2 names' ./x ./x '^(TestA|TestNone)$' -count=2
c2 '--long' ./x --long ./x '^(TestA)$' -count=2

[ "$fails" = 0 ] || exit 1
echo "bprobe_class1_test: ok"
