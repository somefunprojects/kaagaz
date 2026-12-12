#!/usr/bin/env bash
# Reviewer test (mach/trim-not-skipped, round 3, SMALL):
# scripts/zz_rev2_trimheld_scansgate_test.sh guards scripts/scans' tidywt gate (its only subject is
# scripts/scans), yet scripts/scans runs scripts/zz_rev*_trimheld_*_test.sh only under the trimheld
# gate, whose git diff path list omits scripts/scans (unlike the pubabsent gate below it). A branch
# that edits only scripts/scans — for example, dropping scripts/land from the tidywt gate or
# removing step tidywt — keeps the trimheld gate shut, skips zz_rev2_trimheld_scansgate_test.sh, and
# passes scans green.
# Fix (swap): include scripts/scans in the trimheld gate's git diff path list in scripts/scans.
# Reads scripts/scans' trimheld gate and evaluates it in a throwaway repository; takes no lock,
# touches no Go cache.
set -u
ROOT=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
. "$ROOT/scripts/internal/gitenv.sh" || exit 2
T=$(mktemp -d)
trap 'rm -rf "$T"' EXIT
export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_SYSTEM=/dev/null GIT_AUTHOR_NAME=t GIT_AUTHOR_EMAIL=t@x GIT_COMMITTER_NAME=t GIT_COMMITTER_EMAIL=t@x

n=$(grep -n 'for t in scripts/zz_rev\*_trimheld_\*_test\.sh' "$ROOT/scripts/scans" | head -1 | cut -d: -f1)
[ -n "$n" ] || { echo "FAIL: scripts/scans has no loop running scripts/zz_rev*_trimheld_*_test.sh"; exit 1; }

# Find the enclosing gate (an `if ...; then` above the loop, before any preceding `fi`).
cond=""
i=$((n - 1))
while [ "$i" -ge 1 ]; do
	line=$(sed -n "${i}p" "$ROOT/scripts/scans")
	case $line in
		"if "*"; then") cond=$line; break ;;
		"fi" | "fi "*) break ;;
	esac
	i=$((i - 1))
done
# If the loop is ungated, zz_rev2_trimheld_scansgate_test.sh always runs.
if [ -z "$cond" ]; then
	echo "zz_rev3_trimheld_scansgate_self: ok (ungated)"
	exit 0
fi

M="$T/r"
git init -q -b editor "$M"
cd "$M" || exit 2
mkdir -p scripts/internal
for f in scripts/scans scripts/land scripts/internal/lock.sh scripts/land_trimheld_test.sh; do echo base >"$f"; done
git add -A && git commit -qm base
git checkout -qb feat

gate() { # gate FILE: does the trimheld gate open when only FILE differs from editor?
	git checkout -q -- . && git clean -qfd
	echo changed >>"$1"
	noeditor=0
	eval "$cond echo open; else echo shut; fi"
}

[ "$(gate scripts/land)" = open ] || { echo "FAIL: setup: the trimheld gate stays shut when scripts/land changes; gate: $cond"; exit 1; }
if [ "$(gate scripts/scans)" != open ]; then
	echo "FAIL: a branch changing only scripts/scans skips scripts/zz_rev2_trimheld_scansgate_test.sh (the only test of the tidywt gate); gate: $cond"
	exit 1
fi
echo "zz_rev3_trimheld_scansgate_self: trimheld gate opens when scripts/scans changes"
