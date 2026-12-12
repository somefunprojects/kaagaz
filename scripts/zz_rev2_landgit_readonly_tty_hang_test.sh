#!/usr/bin/env bash
# Reviewer test (round 2, land-runs-in-git): when the shared run log exists and is read-only
# (chmod 444) and stdin is a terminal/PTY, scripts/land's final `mv "$runlog.$$" "$runlog"`
# (without -f, under 2>/dev/null) prompts on stderr for confirmation and blocks forever reading
# stdin -- while holding the check lock and with INT/TERM/HUP ignored.
set -eu
unset CHECK_LOCKED CHECK_NOLOCK LOCK KAAGAZ_CHECK_LOCK KAAGAZ_LAND_LOG KAAGAZ_LAND_RUNS KAAGAZ_LAND_TREE
ROOT=$(cd "$(dirname "$0")/.." && pwd)
. "$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)/internal/gitenv.sh" || exit 2
T=$(mktemp -d)
trap 'chmod -R u+w "$T" 2>/dev/null; rm -rf "$T" 2>/dev/null || :' EXIT
export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_SYSTEM=/dev/null GIT_AUTHOR_NAME=t GIT_AUTHOR_EMAIL=t@x GIT_COMMITTER_NAME=t GIT_COMMITTER_EMAIL=t@x
export TMPDIR="$T/tmp"; mkdir -p "$TMPDIR"
export KAAGAZ_CHECK_LOCK="$TMPDIR/kaagaz-check.lock"

M="$T/main"
RUNS="$M/.git/kaagaz-land-runs.log"
git init -q -b editor "$M"; cd "$M"
mkdir -p scripts/internal notes
cp "$ROOT/scripts/land" scripts/
cp "$ROOT/scripts/internal/lock.sh" "$ROOT/scripts/internal/gitenv.sh" scripts/internal/
cp "$ROOT/.gitattributes" .
printf '#!/bin/sh\nexit 0\n' >scripts/check; chmod +x scripts/check
printf '# NEXT\n' >notes/NEXT.md; echo a >a; git add . && git commit -q -m base

: >"$RUNS"
git -C "$M" worktree add -q -b b0 "$T/b0" editor
(cd "$T/b0" && echo 0 >f0 && git add f0 && git commit -q -m b0 && scripts/land >/dev/null 2>&1) || { echo "SETUP FAIL b0"; exit 1; }

git -C "$M" worktree add -q -b b1 "$T/b1" editor
(cd "$T/b1" && echo 1 >f1 && git add f1 && git commit -q -m b1)

chmod 444 "$RUNS"
rc=0
python3 - "$T/b1" "$KAAGAZ_CHECK_LOCK" <<'PY' || rc=$?
import os, pty, select, signal, subprocess, sys, time

wt, lock = sys.argv[1], sys.argv[2]
master, slave = pty.openpty()
p = subprocess.Popen(
    ["scripts/land"],
    cwd=wt,
    stdin=slave,
    stdout=slave,
    stderr=slave,
    start_new_session=True,
    close_fds=True,
)
os.close(slave)

def drain():
    out = bytearray()
    while select.select([master], [], [], 0.05)[0]:
        try:
            chunk = os.read(master, 4096)
        except OSError:
            break
        if not chunk:
            break
        out.extend(chunk)
    return out.decode("utf-8", "replace")

deadline = time.monotonic() + 8.0
buf = ""
while p.poll() is None and time.monotonic() < deadline:
    buf += drain()
    time.sleep(0.05)

if p.poll() is None:
    held = os.path.isdir(lock)
    # Show whether SIGTERM is also ignored while mv blocks holding the lock.
    os.killpg(p.pid, signal.SIGTERM)
    time.sleep(0.5)
    ignored_term = (p.poll() is None)
    try:
        os.killpg(p.pid, signal.SIGKILL)
    except ProcessLookupError:
        pass
    p.wait()
    buf += drain()
    os.close(master)
    print(f"FAIL: scripts/land hung on read-only shared log with PTY stdin (lock_held={held}, ignored_SIGTERM={ignored_term}); output: {buf!r}")
    sys.exit(1)

buf += drain()
os.close(master)
if p.returncode != 0:
    print(f"FAIL: scripts/land exited {p.returncode}: {buf!r}")
    sys.exit(1)
if os.path.isdir(lock):
    print(f"FAIL: lock left behind: {lock}")
    sys.exit(1)
PY
chmod 644 "$RUNS" 2>/dev/null || true

[ $rc -eq 0 ] || exit 1
echo PASS
