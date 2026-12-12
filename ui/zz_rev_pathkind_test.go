package ui

// Reviewer's listing (11757e4f): where ui/results.go's classify and
// review/pathkind.GroupOf disagree, over this repository's paths and a
// few common ones. Logs only (the disagreement is a recorded Doubt in
// review/gitlist/DECISIONS.md, not a promise).

import (
	"sort"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/internal/testgit"
	"github.com/somefunprojects/kaagaz/review/pathkind"
)

func TestZZRevResultsVsPathkind(t *testing.T) {
	out, err := testgit.Command("", "ls-files", "-z", "--full-name", ":/").Output()
	if err != nil {
		t.Skip(err)
	}
	ps := strings.Split(strings.TrimSuffix(string(out), "\x00"), "\x00")
	ps = append(ps, "tests/x.go", "spec/a_spec.rb", "test/helper.js", "README", "LICENSE", "CHANGELOG",
		"CMakeLists.txt", "requirements.txt", "a/docs/x.go", "docs/x.go", "foo_test.py", "test_util.go",
		"x.markdown", "guide.adoc", "a.spec.ts", "a.test.js", "contest/x.go", "doc.go", "notes.MD")
	byPair := map[string][]string{}
	for _, p := range ps {
		a, b := classNames[classify(p)], pathkind.GroupOf(p).String()
		if a != b {
			k := "results " + a + " / pathkind " + b
			byPair[k] = append(byPair[k], p)
		}
	}
	keys := make([]string, 0, len(byPair))
	for k := range byPair {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		ex := byPair[k]
		t.Logf("%s: %d paths, e.g. %q", k, len(ex), ex[:min(6, len(ex))])
	}
}
