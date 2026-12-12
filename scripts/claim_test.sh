#!/usr/bin/env bash
# Self-contained test of scripts/claim in a throwaway repository: a landed commit passes
# (exit 0, the two evidence commands printed), an unlanded one, a rebased twin (same patch-id)
# change, a same-subject commit with a different change, an unknown sha and a branch that is not there each get
# the right answer.
set -eu
ROOT=$(cd "$(dirname "$0")/.." && pwd)
. "$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)/internal/gitenv.sh" || exit 2
CLAIM="$ROOT/scripts/claim"
T=$(mktemp -d)
trap 'rm -rf "$T" 2>/dev/null || :' EXIT  # cleanup never decides the verdict (land try 3: rm hit "Directory not empty" under load)
fail() { echo "FAIL: $*"; exit 1; }
cd "$T"
export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_SYSTEM=/dev/null
git init -q -b editor .
commit() { # commit AUTHOR MESSAGE FILE
	GIT_AUTHOR_NAME=$1 GIT_AUTHOR_EMAIL=$1@x GIT_COMMITTER_NAME=$1 GIT_COMMITTER_EMAIL=$1@x \
		bash -c "echo \"\$RANDOM\$RANDOM\" >$3 && git add $3 && git commit -q -m '$2'"
}
commit alice "base" base.txt
landed=$(git rev-parse HEAD)
git checkout -q -b feature
commit alice "unlanded work" f1.txt
unlanded=$(git rev-parse HEAD)
commit alice "will be rebased" f2.txt
rebased_old=$(git rev-parse HEAD)
commit bob "same subject, other author" f3.txt
bob_old=$(git rev-parse HEAD)
git checkout -q editor
# alice's "will be rebased" lands as a different commit (same subject, same author)
GIT_COMMITTER_NAME=alice GIT_COMMITTER_EMAIL=alice@x git cherry-pick -x "$rebased_old" >/dev/null
rebased_new=$(git rev-parse HEAD)
[ "$rebased_new" != "$rebased_old" ] || fail "setup: cherry-pick kept the sha"
# a commit by carol on editor that bob's subject also names, but bob's own never landed
commit carol "same subject, other author" g.txt

out=$("$CLAIM" landed "$landed") || fail "landed commit: exit $?"
echo "$out" | grep -q 'is-ancestor .* editor; echo \$?' || fail "landed: evidence command not printed: $out"
echo "$out" | grep -qx '0' || fail "landed: the 0 not printed: $out"
echo "$out" | grep -q 'git log --oneline -1 editor' || fail "landed: log command not printed: $out"
echo "$out" | grep -q "$(git log --oneline -1 editor)" || fail "landed: editor's tip not printed: $out"
out=$("$CLAIM" landed "${landed:0:8}") || fail "landed by short sha: exit $?"

if out=$("$CLAIM" landed "$unlanded"); then fail "unlanded commit passed: $out"; fi
echo "$out" | grep -q 'NOT on editor' || fail "unlanded: wrong message: $out"
echo "$out" | grep -qx '1' || fail "unlanded: the 1 not printed: $out"

out=$("$CLAIM" landed "$rebased_old") || fail "rebased twin: exit $?"
echo "$out" | grep -q 'rebased (matched by patch-id, not by sha)' || fail "rebased: the match is not said: $out"
echo "$out" | grep -q "${rebased_new:0:7}" || fail "rebased: the twin is not named: $out"

if out=$("$CLAIM" landed "$bob_old"); then fail "same subject by another author passed: $out"; fi

if out=$("$CLAIM" landed deadbeefdeadbeef); then fail "unknown sha passed: $out"; fi
echo "$out" | grep -q 'no such commit' || fail "unknown: wrong message: $out"

git branch -m editor elsewhere
rc=0; "$CLAIM" landed "$landed" >/dev/null 2>&1 || rc=$?
[ $rc -eq 2 ] || fail "no editor branch: exit $rc, want 2"
rc=0; "$CLAIM" >/dev/null 2>&1 || rc=$?
[ $rc -eq 2 ] || fail "no arguments: exit $rc, want 2"
echo "claim_test: ok"
