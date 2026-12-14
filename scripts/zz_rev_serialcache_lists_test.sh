#!/usr/bin/env bash
# Reviewer: (1) scripts/check.serial has no duplicate PKG TEST line (a repeated line is a stale
# copy: nothing reads it twice, but the 439-line list is hand-edited and a copy hides a rename);
# (2) scripts/check_serial_cache_test.sh is run by scripts/scans like its sibling check_*_test.sh
# (a test nothing runs guards nothing).
set -eu
ROOT=$(cd "$(dirname "$0")/.." && pwd)
d=$(grep -v '^#' "$ROOT/scripts/check.serial" | awk 'NF' | sort | uniq -d)
[ -z "$d" ] || { echo "FAIL: duplicate lines in scripts/check.serial:"; echo "$d"; exit 1; }
grep -q 'check_serial_cache_test.sh' "$ROOT/scripts/scans" || { echo "FAIL: scripts/scans never runs scripts/check_serial_cache_test.sh"; exit 1; }
echo "ok: zz_rev_serialcache_lists"
