#!/usr/bin/env bash
# Reviewer test (rev-mech, eb4fe006f): a commit made on the branch AFTER land's post-check guard
# (scripts/land:193) but before `tip=$(git rev-parse HEAD)` (:220) reaches editor unchecked.
# The window is land's own CHECK.md commit: a post-commit hook (standing in for another agent
# committing in that moment) commits code on top of it. tip then names the unchecked commit, the
# ref check at :232 agrees with it, and editor is fast-forwarded onto it. Throwaway repo, stub check.
set -eu
unset CHECK_LOCKED CHECK_NOLOCK LOCK KAAGAZ_CHECK_LOCK KAAGAZ_LAND_LOG KAAGAZ_LAND_RUNS
ROOT=$(cd "$(dirname "$0")/.." && pwd)
. "$ROOT/scripts/internal/gitenv.sh" || exit 2
T=$(mktemp -d)
trap 'rm -rf "$T" 2>/dev/null || :' EXIT
export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_SYSTEM=/dev/null GIT_AUTHOR_NAME=t GIT_AUTHOR_EMAIL=t@x GIT_COMMITTER_NAME=t GIT_COMMITTER_EMAIL=t@x
export TMPDIR="$T/tmp"; mkdir -p "$TMPDIR"
export KAAGAZ_CHECK_LOCK="$TMPDIR/kaagaz-check.lock"
M="$T/main"
git init -q -b editor "$M"; cd "$M"
mkdir -p scripts/internal notes
cp "$ROOT/scripts/land" scripts/; cp "$ROOT/scripts/internal/lock.sh" "$ROOT/scripts/internal/gitenv.sh" scripts/internal/
printf '#!/bin/sh\necho "| row $(date +%%s%%N) |" >>notes/CHECK.md\nexit 0\n' >scripts/check
chmod +x scripts/check
printf '# NEXT\n' >notes/NEXT.md; echo '# CHECK' >notes/CHECK.md; echo a >a; git add . && git commit -q -m base
cat >.git/hooks/post-commit <<'HOOK'
#!/bin/sh
git log -1 --format=%s | grep -q '^CHECK fast' || exit 0
echo 'package late' >late.go && git add late.go && git commit -q -m "unchecked code commit"
HOOK
chmod +x .git/hooks/post-commit
W="$T/wt"
git worktree add -q -b f "$W" editor
(cd "$W" && echo b >b && git add b && git commit -q -m b)
out=$(cd "$W" && scripts/land 2>&1) || :
if git -C "$M" log --format=%s editor | grep -q 'unchecked code commit'; then
	echo "FAIL: a commit made after the check (during land's CHECK.md commit) reached editor: $(git -C "$M" log --oneline -3 editor | tr '\n' ';') land said: $out"
	exit 1
fi
echo "zz_rev_mech_pinned: ok"
