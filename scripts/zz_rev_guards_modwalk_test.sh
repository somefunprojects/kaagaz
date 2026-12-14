#!/usr/bin/env bash
# Reviewer test (SMALL): scripts/guards never validates that a listed package path stays inside the
# repo and its module-boundary loop (`while [ "$m" != . ] && [ ! -f "$m/go.mod" ]`) has no stop at `/`:
#   1 escape: `../outside TestOut` walks up to `../go.mod` above the repo, cd's into the parent
#             directory, runs btest there, and reports `ok`.
#   2 hang:   an absolute path with no ancestor `go.mod` loops forever (`dirname /` is `/`).
set -u
ROOT=$(cd "$(dirname "$0")/.." && pwd)
T=$(cd "$(mktemp -d)" && pwd -P)
child_pid=""
child_sig=""
kill_child() {
	if [ -n "$child_pid" ] && kill -0 "$child_pid" 2>/dev/null; then
		if [ "$(LC_ALL=C ps -o lstart=,command= -p "$child_pid" 2>/dev/null)" = "$child_sig" ]; then
			kill "$child_pid" 2>/dev/null || :
			wait "$child_pid" 2>/dev/null || :
		fi
	fi
	child_pid="" child_sig=""
}
trap 'kill_child; rm -rf "$T"' EXIT
fails=0
bad() { echo "FAIL [$CASE]: $*" >&2; fails=$((fails + 1)); }

# Repo lives inside $T/parent/repo; $T/parent has a go.mod and sibling pkg outside.
mkdir -p "$T/parent/repo/scripts" "$T/parent/outside" "$T/nomod/pkg"
cp "$ROOT/scripts/guards" "$T/parent/repo/scripts/guards"
printf 'module example.com/parent\n' >"$T/parent/go.mod"
printf 'module example.com/repo\n' >"$T/parent/repo/go.mod"
printf 'func TestOut(t *testing.T) {}\n' >"$T/parent/outside/a_test.go"
printf 'func TestAbs(t *testing.T) {}\n' >"$T/nomod/pkg/a_test.go"

cat >"$T/fakebtest" <<'EOF'
#!/usr/bin/env bash
echo "$(pwd -P)|$1|$2" >>"$CALLS"
printf 'ok  \texample.com/pkg\t0.004s\n'
exit 0
EOF
chmod +x "$T/fakebtest"
export GUARDS_BTEST="$T/fakebtest" CALLS="$T/calls"

CASE=dotdot-escapes-above-repo
printf '../outside TestOut\n' >"$T/parent/repo/scripts/guards.txt"
: >"$CALLS"
out=$("$T/parent/repo/scripts/guards" 2>&1)
rc=$?
[ "$rc" -ne 0 ] || bad "exit 0 on ../outside walking above repo: $out"
[ ! -s "$CALLS" ] || bad "btest ran above repo: $(cat "$CALLS")"

CASE=abspath-infinite-loop
# Ensure no ancestor of $T/nomod/pkg has a go.mod; otherwise skip the hang check loudly.
has_anc=0
d="$T/nomod/pkg"
while [ "$d" != / ]; do
	[ -f "$d/go.mod" ] && { has_anc=1; break; }
	d=$(dirname "$d")
done
if [ "$has_anc" -eq 0 ]; then
	printf '%s TestAbs\n' "$T/nomod/pkg" >"$T/parent/repo/scripts/guards.txt"
	: >"$CALLS"
	"$T/parent/repo/scripts/guards" >"$T/abs.out" 2>&1 &
	child_pid=$!
	child_sig=$(LC_ALL=C ps -o lstart=,command= -p "$child_pid" 2>/dev/null)
	hung=1
	for _ in $(seq 20); do
		if ! kill -0 "$child_pid" 2>/dev/null; then
			hung=0
			break
		fi
		sleep 0.1
	done
	if [ "$hung" -eq 1 ]; then
		kill_child
		bad "absolute path hung in module-boundary loop (dirname / == /)"
	else
		wait "$child_pid"
		rc=$?
		child_pid="" child_sig=""
		[ "$rc" -ne 0 ] || bad "exit 0 on absolute path outside repo: $(cat "$T/abs.out")"
		[ ! -s "$CALLS" ] || bad "btest ran for absolute path outside repo: $(cat "$CALLS")"
	fi
fi

[ "$fails" -eq 0 ] || { echo "zz_rev_guards_modwalk_test: $fails failed"; exit 1; }
echo "zz_rev_guards_modwalk_test: PASS"
