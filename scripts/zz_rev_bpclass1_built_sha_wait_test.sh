#!/usr/bin/env bash
# Reviewer test (rev-bpclass1, BIG): class-1 bprobe snapshots HEAD and clean/dirty BEFORE
# waiting on $KAAGAZ_BTEST_LOCK for `go test -c`. If HEAD advances or the tree is edited while
# waiting for $KAAGAZ_BTEST_LOCK, the binary is built from the new commit/tree while the "held"
# line falsely reports the old clean commit.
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
export GOLOG="$T/go.log" PKGDIR="$T/pkg" FAKE_TESTS="TestA"
BP="$ROOT/scripts/bprobe"

git init -q "$T/pkg"
echo "v1" >"$T/pkg/code.go"
git -C "$T/pkg" add code.go && git -C "$T/pkg" commit -q -m v1
sha1=$(git -C "$T/pkg" rev-parse --short HEAD)

cat >"$T/bin/go" <<'EOF'
#!/usr/bin/env bash
echo "go $*" >>"$GOLOG"
case "$1 $2" in
"test -list") for n in $FAKE_TESTS; do [[ $n =~ $3 ]] && echo "$n"; done; echo "ok fake 0.01s" ;;
"list -f") echo "$PKGDIR" ;;
"test -c")
	while [ "$1" != -o ]; do shift; done
	bsha=$(git -C "$PKGDIR" rev-parse --short HEAD)
	cat >"$2" <<BIN
#!/usr/bin/env bash
echo "compiled_at=$bsha"
echo PASS
BIN
	chmod +x "$2" ;;
*) exit 2 ;;
esac
EOF
chmod +x "$T/bin/go"
export PATH="$T/bin:$PATH"

# Hold BTEST_LOCK before starting bprobe so go test -c blocks after bprobe snapshots `built`.
lockf -k "$KAAGAZ_BTEST_LOCK" sh -c 'echo $$ >"$1"; exec sleep 300' _ "$T/bth.pid" & lf=$!; PIDS+=("$lf")
for _ in $(seq 1 50); do [ -s "$T/bth.pid" ] && break; sleep 0.1; done
[ -s "$T/bth.pid" ] || { echo "SETUP FAIL: could not hold btest lock"; exit 1; }
bth=$(cat "$T/bth.pid"); PIDS+=("$bth")

(cd "$T/pkg" && exec "$BP" ./x '^(TestA)$' -count=2) >"$T/out" 2>"$T/err" & bp=$!; PIDS+=("$bp")
for _ in $(seq 1 100); do grep -q '^go list -f ' "$GOLOG" 2>/dev/null && break; sleep 0.1; done
grep -q '^go list -f ' "$GOLOG" 2>/dev/null || { echo "SETUP FAIL: go list never ran: $(cat "$T/err")"; exit 1; }
sleep 0.3
! grep -q '^go test -c ' "$GOLOG" 2>/dev/null || { echo "SETUP FAIL: go test -c ran while btest lock was held"; exit 1; }

# Advance HEAD while bprobe is waiting on BTEST_LOCK to build the test binary.
echo "v2" >"$T/pkg/code.go"
git -C "$T/pkg" add code.go && git -C "$T/pkg" commit -q -m v2
sha2=$(git -C "$T/pkg" rev-parse --short HEAD)
[ "$sha1" != "$sha2" ] || { echo "SETUP FAIL: sha2 == sha1"; exit 1; }

kill "$bth" 2>/dev/null; wait "$lf" 2>/dev/null || :
wait "$bp"; rc=$?
[ "$rc" = 0 ] || { echo "SETUP FAIL: bprobe exited $rc: $(cat "$T/err")"; exit 1; }
grep -qx "compiled_at=$sha2" "$T/out" || { echo "SETUP FAIL: binary was not compiled at $sha2: $(cat "$T/out")"; exit 1; }
echo "SETUP OK: binary was compiled at $sha2 after waiting on btest lock (bprobe started at $sha1)"

held=$(grep '^bprobe: held the check lock' "$T/err" || :)
if ! grep -q "test binary built at $sha2 (tree clean)" <<<"$held"; then
	echo "FAIL: held line misreports build commit (want $sha2, got): $held"
	exit 1
fi
echo "PASS: built_sha_wait"
