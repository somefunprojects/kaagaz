#!/usr/bin/env bash
# Review re-check (SMALL): Go's go/build compiles .sx (cgo preprocessed assembly) alongside .S
# (go/build/build.go: fileListForExt). notesonly() in scripts/land enumerates Go/cgo/asm source
# extensions under notes/ but omits *.sx, so a branch touching only a .sx file in a cgo package
# under notes/ takes the notes-only short check instead of scripts/check fast and lands even
# when `go test -short ./...` fails to build.
set -eu
unset CHECK_LOCKED CHECK_NOLOCK LOCK KAAGAZ_CHECK_LOCK KAAGAZ_LAND_LOG KAAGAZ_LAND_RUNS KAAGAZ_LAND_TREE
ROOT=$(cd "$(dirname "$0")/.." && pwd)
. "$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)/internal/gitenv.sh" || exit 2
T=$(mktemp -d)
trap 'chmod -R u+w "$T" 2>/dev/null; rm -rf "$T" 2>/dev/null || :' EXIT
export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_SYSTEM=/dev/null GIT_AUTHOR_NAME=t GIT_AUTHOR_EMAIL=t@x GIT_COMMITTER_NAME=t GIT_COMMITTER_EMAIL=t@x
export TMPDIR="$T/tmp"; mkdir -p "$TMPDIR"
export KAAGAZ_CHECK_LOCK="$TMPDIR/kaagaz-check.lock" GOWORK=off

M="$T/main"; W="$T/wt"; RAN="$T/ran"
export RAN
git init -q -b editor "$M"
(
	cd "$M"
	mkdir -p scripts/internal notes/cgo
	cp "$ROOT/scripts/land" scripts/
	cp "$ROOT/scripts/internal/lock.sh" "$ROOT/scripts/internal/gitenv.sh" scripts/internal/
	printf '#!/bin/sh\necho FULL >>"$RAN"\ngo test -short ./...\n' >scripts/check
	printf '#!/bin/sh\necho nowcheck >>"$RAN"\nexit 0\n' >scripts/nowcheck
	chmod +x scripts/check scripts/nowcheck
	printf 'module t\n\ngo 1.21\n' >go.mod
	printf 'package cgo\n\nimport "C"\n\nfunc F() {}\n' >notes/cgo/a.go
	printf '# NEXT\n' >notes/NEXT.md
	printf '# CHECK\n\n## fast\n\nlast\n' >notes/CHECK.md
	printf '# NOW\n' >notes/NOW.md
	git add . && git commit -q -m base
	git worktree add -q -b feat "$W" editor
)
: >"$RAN"

# Add a broken .sx assembly file to the cgo package under notes/: go test -short ./... must fail.
printf 'not valid assembly\n' >"$W/notes/cgo/bad.sx"
git -C "$W" add notes/cgo/bad.sx && git -C "$W" commit -q -m "add broken .sx"

# Confirm premise: go test -short ./... fails on the branch tree.
if (cd "$W" && go test -short ./... >/dev/null 2>&1); then
	echo "FAIL [premise]: go test -short ./... passed with broken .sx under notes/cgo"
	exit 1
fi

rc=0
out=$(cd "$W" && scripts/land 2>&1) || rc=$?
if ! grep -qx FULL "$RAN"; then
	echo "FAIL: notes/cgo/bad.sx took the notes-only short check instead of check fast (rc=$rc, ran=$(tr '\n' ' ' <"$RAN")): $out"
	exit 1
fi
if [ "$rc" -eq 0 ]; then
	echo "FAIL: broken notes/cgo/bad.sx landed on editor (false green): $out"
	exit 1
fi
echo "zz_rev2_landnotes_sx_test: ok"
