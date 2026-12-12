package reviewcomp

import (
	"fmt"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/view"
)

// b3Stray is a Go file of n functions; with stray, one carries a Latin-1
// byte (an agent's stray write into a UTF-8 file).
func b3Stray(n int, stray bool) string {
	var b strings.Builder
	b.WriteString("package p\n\n")
	for i := range n {
		if stray && i == n/2 {
			fmt.Fprintf(&b, "func F%d() int { return %d } // caf\xe9\n", i, i)
			continue
		}
		fmt.Fprintf(&b, "func F%d() int { return %d }\n", i, i)
	}
	return b.String()
}

// R81a: binary files never cost him scrolling. The case the ruling makes
// common: an agent writes one stray invalid byte into a 300-line UTF-8 Go
// file. The file is now "text → binary or not UTF-8", and its text side
// (the whole base, 302 lines) is shown unpainted; on editor the change was
// one line diffed, with the byte escaped (R14).
func TestZZB3StrayByteNoWholeFileWall(t *testing.T) {
	doc := buildReviewDocWithDeletes(t,
		map[string]string{"src/main.go": b3Stray(300, false)},
		map[string]string{"src/main.go": b3Stray(300, true)})
	src := New(&memBuffers{docs: map[string]*view.Document{}})
	t.Cleanup(src.Close)
	opts := tintOpts(tintTheme())
	src.Update(doc, opts)
	snap := ubSettle(t, src, doc, opts)
	its := b3Items(doc, "src/main.go")
	if len(its) == 0 {
		t.Fatal("no item")
	}
	total := 0
	for _, it := range its {
		_, n := nbShownLines(snap, it)
		total += n
		t.Logf("head %q: %d lines", bbItemHead(snap, it.Content), n)
	}
	if total > 20 {
		t.Errorf("one stray byte in a 300-line Go file shows %d unchanged lines of it; want the change, not the file", total)
	}
}
