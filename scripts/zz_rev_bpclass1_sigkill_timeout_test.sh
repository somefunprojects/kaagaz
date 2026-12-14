#!/usr/bin/env bash
# Reviewer test (rev-bpclass1, SMALL): class-1 bprobe runs the compiled test binary directly
# without -test.timeout (unlike `go test`'s 10m default, a standalone Go test binary defaults
# to timeout=0s, i.e. infinite). If bprobe itself is SIGKILLed mid-run, the orphaned test
# binary stays alive indefinitely and holds $KAAGAZ_BTEST_LOCK forever.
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
export TMPDIR="$T/tmp" GOROOT="$T/goroot" GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_SYSTEM=/dev/null
export GIT_AUTHOR_NAME=t GIT_AUTHOR_EMAIL=t@x GIT_COMMITTER_NAME=t GIT_COMMITTER_EMAIL=t@x
mkdir -p "$TMPDIR" "$T/bin" "$T/pkg"
export KAAGAZ_CHECK_LOCK="$T/check.lock" KAAGAZ_BTEST_LOCK="$T/btest.lock" KAAGAZ_LAND_RUNS="$T/runs.log"
export PKGDIR="$T/pkg" FAKE_TESTS="TestC" BINPID="$T/bin.pid"
BP="$ROOT/scripts/bprobe"

git init -q "$T/pkg" && git -C "$T/pkg" commit -q --allow-empty -m base
# Stand-in test binary mirrors real Go's testing binary: honors -test.timeout=<N>s, and hangs
# with no timeout when -test.timeout is omitted or 0s.
cat >"$T/bin/go" <<'EOF'
#!/usr/bin/env bash
case "$1 $2" in
"test -list") for n in $FAKE_TESTS; do [[ $n =~ $3 ]] && echo "$n"; done; echo "ok fake 0.01s" ;;
"list -f") echo "$PKGDIR" ;;
"test -c")
	while [ "$1" != -o ]; do shift; done
	cat >"$2" <<'BIN'
#!/usr/bin/env bash
echo $$ >"$BINPID"
t=0
prev=""
for a in "$@"; do
	if [ "$prev" = -test.timeout ]; then t=${a%s}; prev=""; continue; fi
	case "$a" in
	-test.timeout=*) t=${a#-test.timeout=}; t=${t%s} ;;
	-test.timeout) prev=-test.timeout ;;
	esac
done
if [[ $t =~ ^[1-9][0-9]*$ ]]; then sleep "$t"; exit 2; fi
sleep 300
BIN
	chmod +x "$2" ;;
*) exit 2 ;;
esac
EOF
chmod +x "$T/bin/go"
export PATH="$T/bin:$PATH"

(cd "$T/pkg" && BPROBE_CAP=2 exec "$BP" ./x '^(TestC)$' -count=2) >"$T/out" 2>"$T/err" & bp=$!; PIDS+=("$bp")
for _ in $(seq 1 100); do [ -s "$BINPID" ] && break; sleep 0.1; done
[ -s "$BINPID" ] || { echo "SETUP FAIL: test binary never started: $(cat "$T/err")"; exit 1; }
binpid=$(cat "$BINPID"); PIDS+=("$binpid")
[ "$(cat "$KAAGAZ_CHECK_LOCK/pid" 2>/dev/null)" = "$bp" ] || { echo "SETUP FAIL: bprobe did not hold check lock"; exit 1; }
! lockf -t 0 "$KAAGAZ_BTEST_LOCK" true 2>/dev/null || { echo "SETUP FAIL: btest lock not held by running test binary"; exit 1; }
echo "SETUP OK: bprobe $bp and test binary $binpid running under check and btest locks"

kill -KILL "$bp" 2>/dev/null || :
wait "$bp" 2>/dev/null || :

# Give cap (2 s) + generous grace (6 s) for the binary to self-terminate if bounded.
for _ in $(seq 1 80); do
	kill -0 "$binpid" 2>/dev/null || break
	sleep 0.1
done

still_alive=0; kill -0 "$binpid" 2>/dev/null && still_alive=1
btest_free=0; lockf -t 0 "$KAAGAZ_BTEST_LOCK" true 2>/dev/null && btest_free=1
if [ "$still_alive" = 1 ] || [ "$btest_free" = 0 ]; then
	echo "FAIL: after SIGKILL of bprobe, orphaned test binary $binpid stayed alive past cap (alive=$still_alive btest_free=$btest_free)"
	exit 1
fi
echo "PASS: sigkill_timeout"
