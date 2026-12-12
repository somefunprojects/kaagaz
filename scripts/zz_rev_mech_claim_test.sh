#!/usr/bin/env bash
# Reviewer test (rev-mech): scripts/claim must not say "landed" for a commit that is not on
# editor. On this repository every agent commits as the same git author, and 31 subjects
# repeat on editor ("gofmt" six times), so "same subject and author" is not evidence.
set -u
ROOT=$(cd "$(dirname "$0")/.." && pwd)
. "$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)/internal/gitenv.sh" || exit 2
CLAIM="$ROOT/scripts/claim"
T=$(mktemp -d)
trap 'rm -rf "$T" 2>/dev/null || :' EXIT  # cleanup never decides the verdict (land try 3: rm hit "Directory not empty" under load)
cd "$T"
export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_SYSTEM=/dev/null
export GIT_AUTHOR_NAME=alice GIT_AUTHOR_EMAIL=alice@x GIT_COMMITTER_NAME=alice GIT_COMMITTER_EMAIL=alice@x
git init -q -b editor .
bad=0
fail() { echo "FAIL: $*"; bad=1; }
echo a >a.txt && git add a.txt && git commit -q -m base
# editor already has an old "gofmt" by alice
echo old >g.txt && git add g.txt && git commit -q -m gofmt
git checkout -q -b feature
# a new, different "gofmt" commit by alice that never lands
echo new >h.txt && git add h.txt && git commit -q -m gofmt
unlanded=$(git rev-parse HEAD)
git checkout -q editor
if out=$("$CLAIM" landed "$unlanded" 2>&1); then
	fail "an unlanded commit whose subject and author repeat an older editor commit is reported landed: $(echo "$out" | tail -1)"
fi
# a subject with a backslash, rebased: awk -v turns "\t" into a tab and the twin is missed
git checkout -q -b f2 editor~1
printf 'x\n' >w.txt && git add w.txt && git commit -q -m 'paths: C:\temp is not split'
old=$(git rev-parse HEAD)
git checkout -q editor
git cherry-pick "$old" >/dev/null 2>&1 || fail "setup: cherry-pick"
if ! out=$("$CLAIM" landed "$old" 2>&1); then
	fail "a rebased commit whose subject has a backslash is reported not landed: $(echo "$out" | tail -1)"
fi
[ $bad -eq 0 ] && echo "zz_rev_mech_claim_test: ok"
exit $bad
