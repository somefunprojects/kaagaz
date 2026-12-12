#!/usr/bin/env bash
# Reviewer test (mach/public-absent-scripts, round 3, SMALL):
# scripts/scans step() filters forwarded `absent: ` lines with
# `awk -v last="$(printf '%s\n' "$out" | tail -1)" '$0 != last && !s[$0]++' >&2`.
# When a passing test's last (or only) output line is an `absent: ` line -- which is true of every
# absent_self test that remains in the public export (scripts/land_notessplit_test.sh and
# scripts/land_oldcopy_test.sh) -- `$0 != last` drops it from scans' stderr completely.
# Fix (deletion): drop `-v last=...` and `$0 != last &&` from scripts/scans step().
set -eu
unset CHECK_LOCKED CHECK_NOLOCK CHECK_LOCK_BAIL LOCK KAAGAZ_CHECK_LOCK KAAGAZ_BTEST_LOCK KAAGAZ_LAND_LOG KAAGAZ_LAND_RUNS KAAGAZ_LAND_TREE
ROOT=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
. "$ROOT/scripts/internal/gitenv.sh" || exit 2
T=$(mktemp -d)
trap 'chmod -R u+w "$T" 2>/dev/null || :; rm -rf "$T" 2>/dev/null || :' EXIT
export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_SYSTEM=/dev/null GIT_AUTHOR_NAME=t GIT_AUTHOR_EMAIL=t@x GIT_COMMITTER_NAME=t GIT_COMMITTER_EMAIL=t@x
export TMPDIR="$T/tmp" GOWORK=off; mkdir -p "$TMPDIR"
export KAAGAZ_CHECK_LOCK="$TMPDIR/kaagaz-check.lock" KAAGAZ_LAND_LOG="$T/fail.log" KAAGAZ_LAND_RUNS="$T/runs.log"
case " ${GOFLAGS:-} " in *" -trimpath "*) ;; *) export GOFLAGS="${GOFLAGS:+$GOFLAGS }-trimpath" ;; esac
[ -n "${GOROOT:-}" ] || export GOROOT="$(go env GOROOT)"

PRIV=$(printf '%s%s' next rows)
R="$T/repo"
git init -q -b main "$R"
mkdir -p "$R/scripts/internal" "$R/scripts/dropcheck" "$R/scripts/clockscan"
cp "$ROOT/scripts/scans" "$R/scripts/"
cp "$ROOT/scripts/internal/absent.sh" "$ROOT/scripts/internal/gitenv.sh" "$R/scripts/internal/"
printf 'module tmp.test/selfstderr\n\ngo 1.21\n' >"$R/go.mod"
printf 'package main\nfunc main() {}\n' >"$R/scripts/dropcheck/main.go"
printf 'package main\nfunc main() {}\n' >"$R/scripts/clockscan/main.go"
cat >"$R/scripts/land_notessplit_test.sh" <<EOF
#!/usr/bin/env bash
set -eu
. "\$(CDPATH= cd -- "\$(dirname -- "\$0")" && pwd)/internal/absent.sh" || exit 2
absent_self "\$0" "$PRIV"
echo "should not run"
exit 1
EOF
chmod +x "$R/scripts/scans" "$R/scripts/land_notessplit_test.sh"
(cd "$R" && git add -A && git commit -qm base)

rc=0
(cd "$R" && scripts/scans) >"$T/out" 2>"$T/err" || rc=$?
[ "$rc" -eq 0 ] || { echo "FAIL: scans exited $rc: $(cat "$T/out" "$T/err")"; exit 1; }
grep -q '^scans: notessplit ok' "$T/out" || { echo "FAIL: notessplit step did not run: $(cat "$T/out")"; exit 1; }
if ! grep -q '^absent: land_notessplit_test\.sh: ' "$T/err"; then
	echo "FAIL: scans dropped absent_self skip line for land_notessplit_test.sh from stderr"
	echo "--- stdout (notessplit) ---"
	grep 'notessplit' "$T/out" || true
	echo "--- stderr ---"
	cat "$T/err"
	exit 1
fi
echo "zz_rev3_pubabsent_self_stderr_test: ok"
