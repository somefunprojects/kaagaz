#!/usr/bin/env bash
# scripts/check's go vet runs once, without -trimpath (2026-12-17): under -trimpath the cgo step's output came
# from the shared cache with //line naming a removed checkout ("can't parse raw cgo file", three false reds:
# t3/onstate-close-rule, t3/conflict-away-2, t3/open-after-crash). A stand-in go whose vet fails only with
# -trimpath, on code vet finds clean: the tier passes. Restated twice on 2026-12-17 (first: such a run failed the
# tier with the first run's words; then: it passed with a note).
set -u
unset CHECK_LOCKED CHECK_NOLOCK LOCK KAAGAZ_CHECK_LOCK CHECK_NOCACHE CHECK_SHARD_PKGS CHECK_SHARDS CHECK_FAILFAST CHECK_FAILFAST_GRACE CHECK_JOBS CHECK_P
ROOT=$(cd "$(dirname "$0")/.." && pwd)
. "$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)/internal/gitenv.sh" || exit 2
REAL_GO=$(command -v go)
T=$(mktemp -d)
trap 'chmod -R u+w "$T" 2>/dev/null || :; rm -rf "$T" 2>/dev/null || :' EXIT
fail() { echo "FAIL: $*"; exit 1; }

export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_SYSTEM=/dev/null GIT_AUTHOR_NAME=t GIT_AUTHOR_EMAIL=t@x GIT_COMMITTER_NAME=t GIT_COMMITTER_EMAIL=t@x
export HOME="$T/home"
export TMPDIR="$T/caller-tmp"
export REAL_GO VETCALLS="$T/vetcalls"
mkdir -p "$HOME" "$TMPDIR" "$T/bin"

cat >"$T/bin/go" <<'SH'
#!/bin/sh
[ "${1:-}" != vet ] || echo vet >>"$VETCALLS"
if [ "${1:-}" = vet ] && [ "${GOFLAGS#*trimpath}" != "${GOFLAGS:-}" ]; then
	echo "vet-first-run-said: a transient failure" >&2
	exit 1
fi
exec "$REAL_GO" "$@"
SH
chmod +x "$T/bin/go"
export PATH="$T/bin:$PATH"

TAG=$(basename "$T" | tr -cd '[:alnum:]')
R="$T/repo"
git init -q -b editor "$R"
cd "$R" || exit 2
mkdir -p scripts/internal notes ui
cp "$ROOT/scripts/check" scripts/
cp "$ROOT/scripts/internal/lock.sh" "$ROOT/scripts/internal/gitenv.sh" scripts/internal/
printf 'module example.com/rv_%s\n\ngo 1.21\n' "$TAG" >go.mod
printf 'package ui\n\nimport "testing"\n\nfunc TestOk(t *testing.T) {}\n' >ui/ui_test.go
git add . && git commit -q -m base

rc=0
out=$(CHECK_NOLOCK=1 CHECK_SHARD_PKGS=ui CHECK_SHARDS=2 CHECK_JOBS=2 scripts/check fast 2>&1) || rc=$?
[ $rc -eq 0 ] || fail "go vet must run without -trimpath, and so pass here (rc=$rc): $out"
printf '%s\n' "$out" | grep -q 'vet-first-run-said' && fail "a -trimpath go vet ran: $out"
[ "$(grep -c . "$T/vetcalls" 2>/dev/null)" = 1 ] || fail "go vet must run once for the one module, ran $(grep -c . "$T/vetcalls" 2>/dev/null) times: $out"
echo "ok: check_vet_rerun_test"
