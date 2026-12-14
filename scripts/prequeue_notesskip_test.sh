#!/usr/bin/env bash
# scripts/prequeue skips guards for a notes-only branch (land's own notesonly test, read from scripts/land), and
# runs it otherwise. Throwaway repository; stand-in go, guards, testedits, nextrows.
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
cp "$ROOT/scripts/prequeue" "$ROOT/scripts/scans" "$ROOT/scripts/land" scripts/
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
printf 'package p\n' >good.go
: >notes/NEXT.md
: >notes/CHECK.md
git add . && git commit -q -m base
run_pq() { pq_rc=0; pq_out=$(scripts/prequeue 2>&1) || pq_rc=$?; }
touch "$T/fail-guards" # a guards run would fail: a skip shows as a pass
# 1. notes only: guards skipped, named.
git checkout -q -b notes1 editor; printf 'x\n' >>notes/NEXT.md; git commit -qam n
run_pq
[ $pq_rc = 0 ] || fail "1 notes-only: exit $pq_rc: $pq_out"
grep -q '^prequeue: guards skipped (notes only' <<<"$pq_out" || fail "1 no skip line: $pq_out"
# 2. code: guards runs (and fails here).
git checkout -q -b code1 editor; printf '// x\n' >>good.go; git commit -qam c
run_pq
grep -q '^prequeue: guards FAIL' <<<"$pq_out" || fail "2 code branch: guards did not run: $pq_out"
# 3. notes plus code: guards runs.
git checkout -q -b mix1 editor; printf 'x\n' >>notes/NEXT.md; printf '// x\n' >>good.go; git commit -qam m
run_pq
grep -q '^prequeue: guards FAIL' <<<"$pq_out" || fail "3 mixed: guards did not run: $pq_out"
# 4. notes/CHECK.md, which land counts as code: guards runs.
git checkout -q -b chk1 editor; printf 'x\n' >>notes/CHECK.md; git commit -qam k
run_pq
grep -q '^prequeue: guards FAIL' <<<"$pq_out" || fail "4 notes/CHECK.md: guards did not run: $pq_out"
echo "prequeue_notesskip_test: ok"
