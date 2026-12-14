#!/usr/bin/env bash
# Self-contained test of scripts/prequeue and scripts/scans --only in a throwaway repository.
# Uses stand-in go, guards, testedits, nextrows and scan tests so neither real Go guards nor
# real scans run.
set -eu
ROOT=$(cd "$(dirname "$0")/.." && pwd)
. "$ROOT/scripts/internal/gitenv.sh" || exit 2
T=$(mktemp -d)
trap 'rm -rf "$T" 2>/dev/null || :' EXIT
fail() { echo "FAIL: $*"; exit 1; }
export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_SYSTEM=/dev/null GIT_AUTHOR_NAME=t GIT_AUTHOR_EMAIL=t@x GIT_COMMITTER_NAME=t GIT_COMMITTER_EMAIL=t@x
export TMPDIR="$T/tmp"
mkdir -p "$TMPDIR" "$T/bin" "$T/r/scripts/internal" "$T/r/notes"

cat >"$T/bin/go" <<EOF
#!/bin/sh
[ ! -f "$T/log_go" ] || echo "go \$*" >>"$T/go.log"
case "\${2:-}" in
./scripts/dropcheck) [ ! -f "$T/fail-dropcheck" ] || { echo "dropcheck planted fail"; exit 1; } ;;
./scripts/clockscan) [ ! -f "$T/fail-clockscan" ] || { echo "clockscan planted fail"; exit 1; } ;;
esac
exit 0
EOF
chmod +x "$T/bin/go"
export PATH="$T/bin:$PATH"

cd "$T/r"
git init -q -b editor .
cp "$ROOT/scripts/prequeue" "$ROOT/scripts/scans" scripts/
cp "$ROOT/scripts/internal/gitenv.sh" "$ROOT/scripts/internal/absent.sh" scripts/internal/
printf '#!/bin/sh\nexit 0\n' >scripts/check
cat >scripts/absent_test.sh <<EOF
#!/bin/sh
[ ! -f "$T/log_ran" ] || echo "absent" >>"$T/ran"
[ ! -f "$T/fail-absent" ] || { echo "absent planted fail"; exit 1; }
EOF
cat >scripts/claim_test.sh <<EOF
#!/bin/sh
[ ! -f "$T/log_ran" ] || echo "claim" >>"$T/ran"
EOF
cat >scripts/guards <<EOF
#!/bin/sh
echo "guards ok"
[ ! -f "$T/fail-guards" ] || { echo "guards planted fail"; exit 1; }
EOF
cat >scripts/testedits <<EOF
#!/usr/bin/env python3
import os, sys
with open("$T/args", "a") as f: f.write("testedits " + " ".join(sys.argv[1:]) + "\n")
if os.path.exists("$T/fail-testedits"):
    print("testedits planted fail")
    sys.exit(1)
EOF
cat >scripts/nextrows <<EOF
#!/bin/sh
echo "nextrows \$NEXTROWS_LANDING \$*" >>"$T/args"
[ ! -f "$T/fail-nextrows" ] || { echo "nextrows planted fail"; exit 1; }
EOF
chmod +x scripts/check scripts/absent_test.sh scripts/claim_test.sh scripts/guards scripts/testedits scripts/nextrows
printf 'package p\n' >good.go
: >notes/NEXT.md
git add . && git commit -q -m base

git checkout -q -b feat
printf 'package p\n\nfunc F() {}\n' >feat.go
git add feat.go && git commit -q -m feat
mb=$(git merge-base editor HEAD)

run_pq() { pq_rc=0; : >"$T/args"; pq_out=$(scripts/prequeue 2>&1) || pq_rc=$?; }

# 1. All pass gives exit 0, no not-rebased warning, right args to testedits and nextrows.
run_pq
[ $pq_rc = 0 ] || fail "1 all pass: exit $pq_rc: $pq_out"
for k in tree guards scans gofmt testedits nextrows; do
	grep -qx "prequeue: $k ok" <<<"$pq_out" || fail "1 missing '$k ok': $pq_out"
done
grep -q "not rebased on editor" <<<"$pq_out" && fail "1 unexpected warning: $pq_out"
grep -qx "testedits $mb HEAD" "$T/args" || fail "1 testedits args: $(cat "$T/args")"
grep -qx "nextrows feat check editor HEAD" "$T/args" || fail "1 nextrows args: $(cat "$T/args")"

# 2. Each item failing alone gives non-zero, names it, prints failure output, and runs all items.
check_fail_alone() {
	local item=$1 needle=$2 k
	run_pq
	[ $pq_rc -ne 0 ] || fail "2 $item: expected non-zero: $pq_out"
	grep -qx "prequeue: $item FAIL" <<<"$pq_out" || fail "2 $item: missing FAIL line: $pq_out"
	grep -q "$needle" <<<"$pq_out" || fail "2 $item: missing failing output '$needle': $pq_out"
	for k in tree guards scans gofmt testedits nextrows; do
		[ "$k" = "$item" ] || grep -qx "prequeue: $k ok" <<<"$pq_out" || fail "2 $item: skipped/failed $k: $pq_out"
	done
}

: >stray.txt
check_fail_alone tree "commit or remove these first; land checks the commit"
rm stray.txt

touch "$T/fail-guards"
check_fail_alone guards "guards planted fail"
rm "$T/fail-guards"

touch "$T/fail-dropcheck"
check_fail_alone scans "dropcheck planted fail"
rm "$T/fail-dropcheck"

touch "$T/fail-absent"
check_fail_alone scans "absent planted fail"
rm "$T/fail-absent"

printf 'package p\nfunc Bad( ) {}\n' >bad.go
git add bad.go && git commit -q -m badfmt
check_fail_alone gofmt "bad.go"
git reset -q --hard HEAD~1

touch "$T/fail-testedits"
check_fail_alone testedits "testedits planted fail"
rm "$T/fail-testedits"

touch "$T/fail-nextrows"
check_fail_alone nextrows "nextrows planted fail"
rm "$T/fail-nextrows"

# Deleting a .go file does not break gofmt.
git rm -q good.go && git commit -q -m delgo
run_pq
[ $pq_rc = 0 ] || fail "2b deleted go file: exit $pq_rc: $pq_out"
git reset -q --hard HEAD~1

# 3. Guards absent is skipped, not passed.
git rm -q scripts/guards && git commit -q -m noguards
run_pq
[ $pq_rc = 0 ] || fail "3 guards absent: exit $pq_rc: $pq_out"
grep -qx "prequeue: guards skipped (not on this branch)" <<<"$pq_out" || fail "3 missing skipped line: $pq_out"
grep -q "prequeue: guards ok" <<<"$pq_out" && fail "3 guards counted as ok: $pq_out"

# 4. Not-rebased warning (warning, not failure).
git checkout -q editor
echo a >a && git add a && git commit -q -m ed1
echo b >b && git add b && git commit -q -m ed2
git checkout -q feat
run_pq
[ $pq_rc = 0 ] || fail "4 not-rebased warning failed exit $pq_rc: $pq_out"
grep -q "not rebased on editor: 2 commits behind; results may differ from the land's" <<<"$pq_out" || fail "4 missing warning: $pq_out"
first_line=$(printf '%s\n' "$pq_out" | head -1)
grep -q "not rebased on editor: 2 commits behind" <<<"$first_line" || fail "4 warning not first: $pq_out"

# 5. scans --only with an unknown name exits 2.
for bad in "--only nosuchstep" "--only nocache,nosuchstep" "--only" "--only ''" "--only '*'"; do
	rc=0; out=$(eval "scripts/scans $bad" 2>&1) || rc=$?
	[ $rc = 2 ] || fail "5 scans $bad: exit $rc, want 2: $out"
done

# 6. scans --only nocache runs only nocache.
touch "$T/log_go" "$T/log_ran"
rm -f "$T/go.log" "$T/ran"
rc=0; out=$(scripts/scans --only nocache 2>&1) || rc=$?
[ $rc = 0 ] || fail "6 scans --only nocache: exit $rc: $out"
grep -q '^scans: nocache   ok' <<<"$out" || fail "6 nocache did not run: $out"
[ ! -e "$T/go.log" ] || fail "6 dropcheck/clockscan ran: $(cat "$T/go.log")"
[ ! -e "$T/ran" ] || fail "6 other tests ran: $(cat "$T/ran")"
grep -qE 'scans: (dropcheck|clockscan|absent|claim|landpin|failfast)' <<<"$out" && fail "6 printed other steps: $out"
grep -q 'skipping it' <<<"$out" && fail "6 printed skipping it: $out"

# 7. scans with no args unchanged.
rm -f "$T/go.log" "$T/ran"
rc=0; out=$(scripts/scans 2>&1) || rc=$?
[ $rc = 0 ] || fail "7 scans no args: exit $rc: $out"
for s in dropcheck nocache clockscan absent claim; do
	grep -q "^scans: $s[[:space:]]*ok" <<<"$out" || fail "7 missing $s ok: $out"
done
grep -q './scripts/dropcheck' "$T/go.log" && grep -q './scripts/clockscan' "$T/go.log" || fail "7 go.log: $(cat "$T/go.log")"
grep -qx 'absent' "$T/ran" && grep -qx 'claim' "$T/ran" || fail "7 ran: $(cat "$T/ran")"

# 8. scans nocache still runs nocachewire alone, identically to before.
rm -f "$T/go.log" "$T/ran"
rc=0; out=$(scripts/scans nocache 2>&1) || rc=$?
[ $rc = 0 ] || fail "8 scans nocache: exit $rc: $out"
grep -qx 'no test reads what the cache cannot see, by this tripwire' <<<"$out" || fail "8 scans nocache output: $out"
[ ! -e "$T/go.log" ] && [ ! -e "$T/ran" ] || fail "8 scans nocache ran other steps"

echo "prequeue_test: ok"
