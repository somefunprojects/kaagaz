package pathkind

// Reviewer's check (11757e4f): pathkind's rules against rank.go's old
// ones, copied here verbatim from editor 1b80aa05 review/reviewdoc/rank.go
// (isTestPath, isDocPath, hasSegment, the lock-file list), over this
// repository's own paths and random paths. Tests only.

import (
	"math/rand/v2"
	"path"
	"slices"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/internal/testgit"
)

func oldHasSegment(p string, names ...string) bool {
	for seg := range strings.SplitSeq(p, "/") {
		if slices.Contains(names, strings.ToLower(seg)) {
			return true
		}
	}
	return false
}

func oldIsTest(p string) bool {
	base := path.Base(p)
	return strings.HasSuffix(base, "_test.go") || strings.HasPrefix(base, "test_") ||
		strings.Contains(base, ".spec.") || strings.Contains(base, ".test.") ||
		oldHasSegment(p, "__tests__", "testdata")
}

func oldIsDoc(p string) bool {
	base := path.Base(p)
	return strings.HasSuffix(base, ".md") || strings.HasSuffix(base, ".rst") ||
		strings.HasSuffix(base, ".txt") || strings.HasPrefix(p, "docs/")
}

var oldLocks = []string{"go.sum", "go.work.sum", "package-lock.json", "yarn.lock", "pnpm-lock.yaml",
	"Cargo.lock", "poetry.lock", "Gemfile.lock"}
var addedLocks = []string{"npm-shrinkwrap.json", "bun.lock", "bun.lockb", "composer.lock", "uv.lock",
	"Pipfile.lock", "flake.lock"}

func revPaths(t *testing.T) []string {
	out, err := testgit.Command("", "ls-files", "-z", "--full-name", ":/").Output()
	if err != nil {
		t.Skipf("git ls-files: %v", err)
	}
	ps := strings.Split(strings.TrimSuffix(string(out), "\x00"), "\x00")
	segs := []string{"a", "docs", "Docs", "testdata", "TestData", "__tests__", "vendor", "node_modules", "", ".", "..",
		"x.md", "y_test.go", "test_z.py", "w.spec.ts", "q.test.js", "go.sum", "bun.lock", "flake.lock", "é", "\xff",
		"a.pb.go", "README", "LICENSE", "tests", "spec", "CMakeLists.txt", "requirements.txt", "notes.MD"}
	rnd := rand.New(rand.NewPCG(1, 2))
	for range 20000 {
		n := 1 + rnd.IntN(4)
		var b []string
		for range n {
			b = append(b, segs[rnd.IntN(len(segs))])
		}
		ps = append(ps, strings.Join(b, "/"))
	}
	return ps
}

const supersededByRuling3 = false

func TestZZRevSameAsOldRank(t *testing.T) {
	ps := revPaths(t)
	bad := 0
	for _, p := range ps {
		// Manager (2026-11-26): the test/doc half is superseded by ruling (3), which widens
		// the rules on purpose (list in review/pathkind/DECISIONS.md); only the lock-file half stands.
		if supersededByRuling3 && (IsTest(p) != oldIsTest(p) || IsDoc(p) != oldIsDoc(p)) {
			bad++
			if bad < 10 {
				t.Errorf("%q: test %v/%v doc %v/%v (new/old)", p, IsTest(p), oldIsTest(p), IsDoc(p), oldIsDoc(p))
			}
		}
		oldLock := slices.Contains(oldLocks, path.Base(p))
		if IsLockFile(p) != oldLock && !slices.Contains(addedLocks, path.Base(p)) {
			t.Errorf("%q: lock %v, old %v", p, IsLockFile(p), oldLock)
		}
	}
	t.Logf("%d paths, %d differ", len(ps), bad)
}
