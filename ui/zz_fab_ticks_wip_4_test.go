package ui

import (
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/review/reviewdoc"
)

// Lead 3 probe (Fable 5.2, 2026-12-10, second reviewer): can two changes
// with the same bytes share one tick? Held: 18 twin items, every content id
// distinct, each tick marks one item, a moved twin lapses.
func TestZZFabProbeTwinsShareTick(t *testing.T) {
	t.Skip("wip: probe of lead 3, held (ends in t.Error only to print its log)")
	lines := func(n int) string {
		var b strings.Builder
		for i := 1; i <= n; i++ {
			b.WriteString("line " + string(rune('a'+i)) + "\n")
		}
		return b.String()
	}
	goBase := "package a\n\nfunc P() {}\n\nfunc Q() {}\n"
	base := map[string]string{
		"n.txt": lines(14), "g1.go": goBase, "g2.go": goBase, "d1.txt": "gone\nfile\n", "d2.txt": "gone\nfile\n",
		"e1.txt": "one\ntwo\n", "e2.txt": "one\ntwo\n", "b1.txt": "one\ntwo\n", "b2.txt": "one\ntwo\n",
		"r1.txt": lines(9), "r2.txt": lines(9), "keep.txt": "k\n",
	}
	r := fabNew(t, "feat", base)
	twice := strings.Replace(strings.Replace(lines(14), "line c\n", "line c\nsame\n", 1), "line k\n", "line k\nsame\n", 1)
	r.write("n.txt", twice)
	goNew := "package a\n\nfunc P() {}\n\nfunc X() int {\n\treturn 1\n}\n\nfunc Q() {}\n"
	r.write("g1.go", goNew)
	r.write("g2.go", goNew)
	r.git("rm", "-q", "d1.txt", "d2.txt")
	r.write("e1.txt", "one\r\ntwo\r\n")
	r.write("e2.txt", "one\r\ntwo\r\n")
	r.write("b1.txt", "\xef\xbb\xbfone\ntwo\n")
	r.write("b2.txt", "\xef\xbb\xbfone\ntwo\n")
	r.git("mv", "r1.txt", "s1.txt")
	r.git("mv", "r2.txt", "s2.txt")
	r.write("new1.txt", "brand\nnew\n")
	r.write("new2.txt", "brand\nnew\n")
	r.write("empty1.txt", "")
	r.write("empty2.txt", "")
	r.open("keep.txt")
	defer r.close()
	r.check("open")
	w := r.l.W
	seen := map[reviewdoc.ContentID]string{}
	for _, it := range w.rv.shown.Items {
		if was, dup := seen[it.Content]; dup {
			t.Errorf("two items share a content id: %q and %q", was, it.Header.Title)
		}
		seen[it.Content] = it.Header.Title
	}
	// tick each item alone: exactly that one is reviewed
	n := len(w.rv.shown.Items)
	for i := 0; i < n; i++ {
		it := w.rv.shown.Items[i]
		if it.Unmarkable != "" {
			continue
		}
		r.s.frame()
		w.markItem(it)
		r.s.settle()
		var got []string
		for _, x := range w.rv.shown.Items {
			if x.State == reviewdoc.Reviewed {
				got = append(got, x.Header.Title)
			}
		}
		if len(got) != 1 {
			t.Errorf("ticking item %d (%s old=%s new=%s) left %d reviewed: %v", i, it.Header.Title, it.OldPath, it.NewPath, len(got), got)
		}
		cur, _ := w.rv.shown.Item(it.Content)
		w.markItem(cur)
		r.s.settle()
	}
	t.Logf("%d items, all ids distinct=%v\n%s", n, len(seen) == n, r.summary())

	// over time: tick the first "same" and X in g1.go; the agent then moves each
	r.tickAll()
	r.write("n.txt", strings.Replace(strings.Replace(lines(14), "line e\n", "line e\nsame\n", 1), "line k\n", "line k\nsame\n", 1))
	r.write("g1.go", "package a\n\nfunc P() {}\n\nfunc Z() int {\n\treturn 1\n}\n\nfunc X() int {\n\treturn 1\n}\n\nfunc Q() {}\n")
	r.write("g2.go", "package a\n\nfunc P() {}\n\nfunc Q() {}\n\nfunc X() int {\n\treturn 1\n}\n")
	r.write("new1.txt", "brand\nnew\nmore\n")
	r.reload()
	r.check("after the moves")
	for _, p := range []string{"n.txt", "g1.go", "g2.go", "new1.txt"} {
		for _, it := range r.items(p) {
			t.Logf("%s: %v %q excerpts=%d", p, it.State, it.Header.Title, len(it.Excerpts))
		}
	}
	t.Error("probe output")
}
