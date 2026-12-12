#!/usr/bin/env bash
# Self-test of scripts/check.nocache (adapted from the rev-mech reviewer's pinned3 proof). A
# throwaway repository with the three ways a test reads what Go's test cache does not track:
#   sub   a nested module reading ../docs/README.md (view/mdstyle/oracle reads view/testdata)
#   sub2  a nested module climbing out by filepath.Dir of its cwd (embed/fyne reads embed/README.md)
#   guard a test listing ../pkg/... by `go list` and reading those files (view's guard tests)
# Control: with no list, check fast passes, the inputs break, and check fast still passes from
# the cache (the hole). Listed (pkg lines), each fails, through
# the plain path and through a shard (CHECK_SHARD_PKGS). The nocache tripwire of scripts/scans
# names all three when they are not listed and is quiet when they are.
set -eu
unset CHECK_LOCKED CHECK_NOLOCK LOCK KAAGAZ_CHECK_LOCK CHECK_NOCACHE CHECK_SHARD_PKGS CHECK_SHARDS
ROOT=$(cd "$(dirname "$0")/.." && pwd)
. "$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)/internal/gitenv.sh" || exit 2
T=$(mktemp -d)
trap 'chmod -R u+w "$T" 2>/dev/null; rm -rf "$T" 2>/dev/null || :' EXIT
fail() { echo "FAIL: $*"; exit 1; }
export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_SYSTEM=/dev/null GIT_AUTHOR_NAME=t GIT_AUTHOR_EMAIL=t@x GIT_COMMITTER_NAME=t GIT_COMMITTER_EMAIL=t@x
export TMPDIR="$T/tmp"; mkdir -p "$TMPDIR"
export KAAGAZ_CHECK_LOCK="$TMPDIR/kaagaz-check.lock" CHECK_NOLOCK=1
TAG=$(basename "$T" | tr -cd '[:alnum:]') # a module path of its own: no cache entry from another run
R="$T/r"
mkdir -p "$R"
cd "$R"
git init -q -b editor .
mkdir -p scripts/internal notes docs p pkg guard sub sub2
cp "$ROOT/scripts/check" scripts/
cp "$ROOT/scripts/internal/lock.sh" "$ROOT/scripts/internal/gitenv.sh" scripts/internal/
printf '# CHECK\n' >notes/CHECK.md
printf 'module example.com/nc_%s\n\ngo 1.21\n' "$TAG" >go.mod
printf 'package p\n\nimport "testing"\n\nfunc TestP(t *testing.T) {}\n' >p/p_test.go
printf 'GOOD\n' >docs/README.md
printf 'package pkg\n\nfunc Ok() {}\n' >pkg/ok.go
printf 'module example.com/nc_%s/sub\n\ngo 1.21\n' "$TAG" >sub/go.mod
cat >sub/doc_test.go <<'EOF'
package sub

import (
	"os"
	"strings"
	"testing"
)

func TestDoc(t *testing.T) {
	b, err := os.ReadFile("../docs/README.md")
	if err != nil || strings.Contains(string(b), "BROKEN") {
		t.Fatalf("doc: %q %v", b, err)
	}
}
EOF
printf 'module example.com/nc_%s/sub2\n\ngo 1.21\n' "$TAG" >sub2/go.mod
cat >sub2/doc_test.go <<'EOF'
package sub2

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDoc(t *testing.T) {
	here, err := filepath.Abs(".")
	if err != nil {
		t.Fatal(err)
	}
	repo := filepath.Dir(here)
	b, err := os.ReadFile(filepath.Join(repo, "docs", "README.md"))
	if err != nil || strings.Contains(string(b), "BROKEN") {
		t.Fatalf("doc: %q %v", b, err)
	}
}
EOF
cat >guard/guard_test.go <<'EOF'
package guard

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestPlain(t *testing.T) {}

func TestGuard(t *testing.T) {
	out, err := exec.Command("go", "list", "-f", "{{.Dir}}:{{join .GoFiles \",\"}}", "../pkg/...").Output()
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		dir, files, _ := strings.Cut(line, ":")
		for _, f := range strings.Split(files, ",") {
			b, err := os.ReadFile(filepath.Join(dir, f))
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(string(b), "FORBIDDEN") {
				t.Fatalf("forbidden in %s", f)
			}
		}
	}
}
EOF
git add . && git commit -q -m base
sleep 2.2 # pkg/ok.go older than Go's 2 s modTimeCutoff, so guard's pass is cached

brk() { printf 'BROKEN\n' >docs/README.md; printf 'package pkg\n\nfunc Bad() { /* FORBIDDEN */ }\n' >pkg/bad.go; }
fix() { printf 'GOOD\n' >docs/README.md; rm -f pkg/bad.go; }
check() { local rc=0; out=$(scripts/check fast "$@" 2>&1) || rc=$?; return $rc; }
# failed PKG...: the check's failure list names each package
failed() { local p; for p in "$@"; do grep -qE "(^|[[:space:]|])$p([[:space:]|:]|$)" <<<"$out" || return 1; done; }

# the tripwire: all three named when unlisted
cp "$ROOT/scripts/scans" scripts/scans.copy # not scripts/scans: check fast would run the whole of it
rc=0; sout=$(bash scripts/scans.copy nocache 2>&1) || rc=$?
[ $rc -eq 1 ] || fail "tripwire, nothing listed: exit $rc, want 1: $sout"
for f in sub/doc_test.go sub2/doc_test.go guard/guard_test.go; do grep -q "^$f: " <<<"$sout" || fail "tripwire missed $f: $sout"; done
grep -q "^p/" <<<"$sout" && fail "tripwire named the plain package p: $sout"

# control: no list, the hole is there
check || fail "control: first run failed: $out"
brk
check || :
grep -q 'FAIL' <<<"$out" && fail "control: the broken inputs failed without the list, so this rig no longer shows the cache hole (has Go started tracking them?): $out"

# listed: each fails, plain and sharded
fix
# (sub's reason starts with a test-shaped word: the kind is the keyword, never inferred)
printf 'pkg sub  Testing reads ../docs\npkg sub2  climbs to docs\npkg guard  go list ../pkg\n' >scripts/check.nocache
git add -A && git commit -q -m list
sout=$(bash scripts/scans.copy nocache 2>&1) || fail "tripwire with the list: $sout"
check || fail "listed, good inputs: failed: $out"
brk
check && fail "listed, broken inputs: check passed (from the cache?): $out"
failed sub sub2 guard || fail "listed, broken inputs: not all of sub, sub2, guard named: $out"
rc=0; CHECK_SHARD_PKGS=guard check || rc=$?
[ $rc -ne 0 ] && failed guard || fail "listed, guard sharded: exit $rc: $out"
# a line that is not exactly right fails check fast, the parser and the tripwire alike, naming it:
# no keyword (the old form), no reason, a path not as git lists it, a dir or file that is not there,
# a single-test line (that layer is gone)
for bad in 'sub  reads ../docs' 'pkg sub' 'pkg sub/  r' 'pkg ./sub  r' 'pkg sub//  r' 'pkg ./  r' 'pkg nosuch  r' \
	'ok guard/none_test.go  r' 'test guard TestGuard  r'; do
	git checkout -q scripts/check.nocache
	printf '%s\n' "$bad" >>scripts/check.nocache
	check && fail "line '$bad': check fast passed: $out"
	grep -qF "scripts/check.nocache:4: " <<<"$out" || fail "line '$bad': check did not name it: $out"
	scripts/check nocache-list >/dev/null 2>&1 && fail "line '$bad': nocache-list accepted it"
	bash scripts/scans.copy nocache >/dev/null 2>&1 && fail "line '$bad': the tripwire passed"
done
git checkout -q scripts/check.nocache
# an untracked serial test runs in the serial phase (its lookup reads tracked and untracked files)
fix
printf 'p TestP\nguard TestSerialUntracked\n' >scripts/check.serial # tracked TestP, in another package, keeps the serial phase on
printf 'package guard\n\nimport "testing"\n\nfunc TestSerialUntracked(t *testing.T) { t.Fatal("ran") }\n' >guard/serial_test.go
check && fail "an untracked serial test: check fast passed (it ran zero times): $out"
grep -q 'TestSerialUntracked' <<<"$out" || fail "an untracked serial test: not named: $out"
rm scripts/check.serial guard/serial_test.go
# CHECK_NOCACHE=1 still runs everything uncached
fix
CHECK_NOCACHE=1 check || fail "CHECK_NOCACHE=1, good inputs: $out"
echo "check_nocache_test: ok"
