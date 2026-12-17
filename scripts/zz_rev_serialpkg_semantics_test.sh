#!/usr/bin/env bash
# Reviewer test (serial-perpkg): the per-package -run/-skip keeps check.serial's meaning.
# A serial name runs, once, in the serial phase of every listed package that defines it,
# whatever its PKG column says; a name that is a prefix of another does not take the other;
# a package with only serial tests still runs them; a nocache package's serial test too.
# Each test runs exactly once per check fast, unsharded and sharded. No GOCACHE is set.
set -eu
unset CHECK_LOCKED CHECK_NOLOCK LOCK KAAGAZ_CHECK_LOCK CHECK_NOCACHE CHECK_SHARD_PKGS CHECK_SHARDS CHECK_FAILFAST CHECK_JOBS CHECK_P
ROOT=$(cd "$(dirname "$0")/.." && pwd)
. "$ROOT/scripts/internal/gitenv.sh" || exit 2
REAL_GO=$(command -v go)
T=$(mktemp -d)
trap 'chmod -R u+w "$T" 2>/dev/null || :; rm -rf "$T" 2>/dev/null || :' EXIT
fail() { printf 'FAIL: %b\n' "$*"; exit 1; }
export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_SYSTEM=/dev/null GIT_AUTHOR_NAME=t GIT_AUTHOR_EMAIL=t@x GIT_COMMITTER_NAME=t GIT_COMMITTER_EMAIL=t@x
export TMPDIR="$T/tmp" GOLOG="$T/go.log" RUNS="$T/runs" REAL_GO CHECK_NOLOCK=1
mkdir -p "$TMPDIR" "$T/bin"
cat >"$T/bin/go" <<'SH'
#!/bin/sh
[ "${1:-}" = test ] && printf '%s\n' "$*" >>"$GOLOG"
exec "$REAL_GO" "$@"
SH
chmod +x "$T/bin/go"; export PATH="$T/bin:$PATH"
TAG=$(basename "$T" | tr -cd '[:alnum:]')
cd "$T"; git init -q -b editor repo; cd repo
mkdir -p scripts/internal notes a b d e n
cp "$ROOT/scripts/check" scripts/
cp "$ROOT/scripts/internal/lock.sh" "$ROOT/scripts/internal/gitenv.sh" scripts/internal/
printf 'module example.com/sem_%s\n\ngo 1.21\n' "$TAG" >go.mod
mk() { # mk PKG TEST... : a test file whose tests record "PKG.TEST PHASE"
	local p=$1; shift
	{ printf 'package %s\n\nimport (\n\t"os"\n\t"testing"\n)\n\n' "$p"
	  printf 'func rec(n string) {\n\tf, _ := os.OpenFile(os.Getenv("RUNS"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)\n\tf.WriteString("%s." + n + "\\n")\n\tf.Close()\n}\n' "$p"
	  for t in "$@"; do printf '\nfunc %s(t *testing.T) { rec("%s") }\n' "$t" "$t"; done; } >"$p/${p}_test.go"
}
mk a TestPlainA TestShared TestP TestPLong
mk b TestPlainB TestShared
mk d TestPlainD TestElsewhere
mk e TestOnlySerialE
mk n TestPlainN TestSerialN
gofmt -w */*_test.go
# TestShared listed once (under a) but defined in a and b; TestElsewhere listed under a, defined in d.
printf 'a TestShared\na TestP\na TestElsewhere\ne TestOnlySerialE\nn TestSerialN\n' >scripts/check.serial
printf 'pkg n  reads unseen inputs\n' >scripts/check.nocache
git add . && git commit -q -m base
want_once() { local c; c=$(grep -cxF "$1" "$RUNS" || true); [ "$c" = 1 ] || fail "$2: $1 ran $c times, want 1\nruns:\n$(cat "$RUNS")\ngo test calls:\n$(cat "$GOLOG")"; }
serial_has() { # serial_has PKG TEST: some -p 1 -run call for ./PKG names TEST
	grep -E " -p 1 -run .*\./$1\$" "$GOLOG" | grep -qE "[(|]$2[|)]" || fail "$3: no serial call of ./$1 names $2:\n$(cat "$GOLOG")"
}
check() { # check LABEL ENV...
	local label=$1; shift
	: >"$GOLOG"; : >"$RUNS"
	rc=0; out=$(env "$@" scripts/check fast 2>&1) || rc=$?
	[ $rc -eq 0 ] || fail "$label: exit $rc: $out"
	for t in a.TestPlainA a.TestShared a.TestP a.TestPLong b.TestPlainB b.TestShared d.TestPlainD d.TestElsewhere e.TestOnlySerialE n.TestPlainN n.TestSerialN; do want_once "$t" "$label"; done
	serial_has a TestShared "$label"; serial_has b TestShared "$label"; serial_has a TestP "$label"
	serial_has d TestElsewhere "$label"; serial_has e TestOnlySerialE "$label"; serial_has n TestSerialN "$label"
	grep -E " -p 1 -run .*\./a\$" "$GOLOG" | grep -q TestPLong && fail "$label: prefix: TestPLong in a's serial -run:\n$(cat "$GOLOG")"
	grep -E -- '-run \^\(\)\$' "$GOLOG" && fail "$label: an empty -run:\n$(cat "$GOLOG")"
	grep -E -- '-skip \^\(\)\$' "$GOLOG" && fail "$label: an empty -skip:\n$(cat "$GOLOG")"
	return 0
}
check unsharded
check sharded CHECK_NOCACHE=1 CHECK_SHARD_PKGS="a d" CHECK_SHARDS=2 CHECK_JOBS=2
echo "ok: zz_rev_serialpkg_semantics"
