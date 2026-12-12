package lookup_test

// What the person sees is the wire's order: lookupwire puts the code
// group's hits before the test group's (convert), and ui and kgz read
// Groups in that order. A proven test-file hit moved first in Result.Hits
// still shows after every unproven code hit, while the Fallback says
// "N first". These clicks are the builder's own cases, read as shown.

import (
	"context"
	"strconv"
	"strings"
	"testing"

	. "github.com/somefunprojects/kaagaz/index/lookup"
	"github.com/somefunprojects/kaagaz/index/lookup/lookupwire"
)

// zzO2At is the 1-based line and byte column of word in the nth needle of src.
func zzO2At(t *testing.T, src, needle, word string, nth int) (int, int) {
	t.Helper()
	off := -1
	for i := 0; i < nth; i++ {
		j := strings.Index(src[off+1:], needle)
		if j < 0 {
			t.Fatalf("no %q", needle)
		}
		off += 1 + j
	}
	off += strings.Index(needle, word)
	return 1 + strings.Count(src[:off], "\n"), off - strings.LastIndex(src[:off], "\n")
}

func TestZZByOrderReview2ShownOrderMatchesFirst(t *testing.T) {
	_, fast := nrRepo(t, nrModule)
	lw := lookupwire.New(fast.(Service), nil).(lookupwire.Fast)
	for _, c := range []struct{ name, file, needle, word, first string }{
		{"external test package: its own helper", "pkg/own/x_test.go", "\tExtHelper()", "ExtHelper", "pkg/own/ext_test.go"},
		{"external test package: New of its own", "pkg/own/x_test.go", "\tNew()", "New", "pkg/own/ext_test.go"},
		{"external test: the package's test files too", "pkg/own/x_test.go", "own.TestHelper()", "TestHelper", "pkg/own/b_test.go"},
	} {
		line, col := zzO2At(t, nrModule[c.file], c.needle, c.word, 1)
		v, _, err := lw.AtFast(context.Background(), c.file, line, col, c.word)
		if err != nil {
			t.Fatal(err)
		}
		var shown []string
		for _, g := range v.Groups {
			for _, h := range g.Hits {
				shown = append(shown, h.Path)
			}
		}
		_, says, _ := strings.Cut(v.Fallback, " · gopls loading · ")
		n, _ := strconv.Atoi(strings.Fields(says + " 0")[0])
		if n < 1 || len(shown) == 0 || shown[0] != c.first {
			t.Errorf("%s: the Fallback says %q, shown in the order %v; want %s first", c.name, v.Fallback, shown, c.first)
		}
	}
}
