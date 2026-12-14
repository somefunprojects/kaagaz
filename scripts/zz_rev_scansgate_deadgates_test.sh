#!/usr/bin/env bash
# Reviewer test (rev-scansgate): scripts/scans' text must not describe or keep what the single gate
# made unreachable. Past the gate noeditor is 1, so every narrow gate's else-branch ("skipped
# (... as on editor)") can never print.
set -u
ROOT=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
f="$ROOT/scripts/scans"
bad=0
n=$(grep -c 'printf "scans: %-9s skipped (' "$f")
[ "$n" = 0 ] || { echo "FAIL: $n dead else-branches printing 'skipped (... as on editor)', unreachable once the gate is open"; bad=1; }
[ $bad = 0 ] || exit 1
echo "zz_rev_scansgate_deadgates: ok"
