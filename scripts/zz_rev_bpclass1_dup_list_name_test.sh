#!/usr/bin/env bash
# Reviewer test (rev-bpclass1, SMALL): go test -list emits duplicate lines when internal
# (`package x`) and external (`package x_test`) tests define the same test name. class1()
# compares raw `grep -c '^Test'` against unique names in RUN, so ^(TestA|TestNone)$ matches
# count 2 == 2 and runs as class 1 even though TestNone does not exist.
set -u
unset CHECK_LOCKED CHECK_NOLOCK CHECK_LOCK_BAIL LOCK KAAGAZ_CHECK_LOCK KAAGAZ_BTEST_LOCK KAAGAZ_LAND_LOG KAAGAZ_LAND_RUNS LOCK_TICKET LOCK_ARRIVAL BTEST_MAX BTEST_LOCKED BPROBE_CAP
ROOT=$(cd "$(dirname "$0")/.." && pwd)
. "$ROOT/scripts/internal/gitenv.sh" || exit 2
T=$(mktemp -d)
trap 'rm -rf "$T" 2>/dev/null || :' EXIT
export TMPDIR="$T/tmp" GOROOT="$T/goroot" GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_SYSTEM=/dev/null
export GIT_AUTHOR_NAME=t GIT_AUTHOR_EMAIL=t@x GIT_COMMITTER_NAME=t GIT_COMMITTER_EMAIL=t@x
mkdir -p "$TMPDIR" "$T/bin" "$T/pkg"
export KAAGAZ_CHECK_LOCK="$T/check.lock" KAAGAZ_BTEST_LOCK="$T/btest.lock" KAAGAZ_LAND_RUNS="$T/runs.log"
export GOLOG="$T/go.log" PKGDIR="$T/pkg"
BP="$ROOT/scripts/bprobe"

git init -q "$T/pkg" && git -C "$T/pkg" commit -q --allow-empty -m base
# Stand-in go reproducing real Go's output when both package x and package x_test have TestA.
cat >"$T/bin/go" <<'EOF'
#!/usr/bin/env bash
echo "go $*" >>"$GOLOG"
case "$1 $2" in
"test -list")
	for n in TestA TestA; do [[ $n =~ $3 ]] && echo "$n"; done
	echo "ok fake 0.01s" ;;
"list -f") echo "$PKGDIR" ;;
"test -c")
	while [ "$1" != -o ]; do shift; done
	printf '#!/usr/bin/env bash\necho PASS\n' >"$2"
	chmod +x "$2" ;;
"test "*) echo "class2 $*" >>"$GOLOG"; echo "ok fake" ;;
*) exit 2 ;;
esac
EOF
chmod +x "$T/bin/go"
export PATH="$T/bin:$PATH"

listed=$(cd "$T/pkg" && go test -list '^(TestA|TestNone)$' ./x)
[ "$(grep -cx 'TestA' <<<"$listed")" = 2 ] && ! grep -q 'TestNone' <<<"$listed" || {
	echo "SETUP FAIL: unexpected go test -list output: $listed"
	exit 1
}
echo "SETUP OK: go test -list returned duplicate TestA and no TestNone"

: >"$GOLOG"
(cd "$T/pkg" && exec "$BP" ./x '^(TestA|TestNone)$' -count=2) >"$T/out" 2>"$T/err" || {
	echo "SETUP FAIL: bprobe exited $?: $(cat "$T/err")"
	exit 1
}
if grep -q '^go test -c' "$GOLOG" || ! grep -q '^bprobe: class 2:' "$T/err"; then
	echo "FAIL: ^(TestA|TestNone)$ ran as class 1 despite TestNone not existing (log: $(tr '\n' ';' <"$GOLOG"); err: $(cat "$T/err"))"
	exit 1
fi
echo "PASS: dup_list_name"
