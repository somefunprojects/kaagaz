package ui

import (
	"fmt"
	"sort"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/comments"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/view"
)

// In a Markdown file's review item a table the item shows whole and the
// review marks in no part (all bars or none, no removed rows on it or under
// it) draws as the read-only box under its source; any other table is its
// source, with no dim line (front, 2026-12-10).

func mdRevFiller(p string) string {
	var b strings.Builder
	for k := range 10 {
		fmt.Fprintf(&b, "%s%d\n", p, k)
	}
	return b.String()
}

// mdRevTexts: table A unchanged under a changed heading (all of it in the
// hunk's three lines of context), B wholly added, C one row changed, D its
// last row deleted.
func mdRevTexts() (base, neu string) {
	head := "# Doc\n\nintro\n%s\n| a | b |\n|---|---|\n| 1 | 2 |\n\n" + mdRevFiller("f")
	b := "\n| c | d |\n|---|---|\n| 3 | 4 |\n"
	rest := "\n" + mdRevFiller("g") + "\n| e | f |\n|---|---|\n%s\n| 8 | 9 |\n\n" + mdRevFiller("h") + "\n| g | h |\n|---|---|\n| 10 | 11 |\n%s\n" + mdRevFiller("k")
	base = fmt.Sprintf(head, "## sec old") + fmt.Sprintf(rest, "| 5 | 6 |", "| 12 | 13 |\n")
	neu = fmt.Sprintf(head, "## sec new") + b + fmt.Sprintf(rest, "| 5 | 7 |", "")
	return base, neu
}

// mdRevWant is the boxes of tables A and B, keyed by their header lines.
func mdRevWant() string {
	_, neu := mdRevTexts()
	var out []string
	for k, l := range strings.Split(neu, "\n") {
		if l == "| a | b |" || l == "| c | d |" {
			out = append(out, fmt.Sprintf("mdgrid:%d", k))
		}
	}
	sort.Strings(out)
	return strings.Join(out, " ")
}

// mdRevBoxes is the grid boxes the review's items of path painted, sorted.
func mdRevBoxes(r *fabRig, path string) []string {
	r.t.Helper()
	l := r.l.W.ReviewList()
	snap := r.l.W.ReviewComposite()
	var out []string
	for i := 0; i < snap.Len(); i++ {
		it := snap.Item(i)
		if it.Kind != view.TextWindow || it.Text == nil || it.Text.Path != path {
			continue
		}
		ed := l.EditorOf(it.ID)
		if ed == nil {
			continue
		}
		for k := range it.Text.Doc.Buf.Snapshot().Text().LineCount() { // every line a table may start on
			for _, p := range []string{"mdgrid:", "mdnote:"} {
				if rc, ok := ed.BoxRect(fmt.Sprintf("%s%d", p, k)); ok {
					if rc.Dy() <= 0 {
						r.t.Fatalf("%s%d painted %v tall", p, k, rc.Dy())
					}
					out = append(out, fmt.Sprintf("%s%d", p, k))
				}
			}
		}
	}
	sort.Strings(out)
	return out
}

func mdRevRig(t *testing.T) *fabRig {
	t.Helper()
	base, neu := mdRevTexts()
	r := fabNew(t, "feat", map[string]string{"n.txt": "one\n", "doc.md": base})
	r.write("doc.md", neu)
	r.open("n.txt")
	r.s.size = port.Point{X: 1100, Y: 8000} // every item on the screen
	r.s.settle()
	return r
}

func TestMdReviewTablesInTheReview(t *testing.T) {
	r := mdRevRig(t)
	defer r.close()
	// A unchanged in context, B wholly added: boxes; C one row changed, D its
	// last row deleted: source, nothing said
	if got, want := strings.Join(mdRevBoxes(r, "doc.md"), " "), mdRevWant(); got != want {
		t.Fatalf("grid boxes %q, want %q\n%s", got, want, strings.Join(r.l.W.ReviewList().Dump(), "\n"))
	}
}

// Ticking an item whose table shows its box, then a lapse: the tick is
// taken (the box hides no row from being seen) and the box is back, the
// item as tall as before.
func TestMdReviewTableTickAndLapse(t *testing.T) {
	r := mdRevRig(t)
	defer r.close()
	w := r.l.W
	if got := mdRevBoxes(r, "doc.md"); len(got) != 2 {
		t.Fatalf("premise: grid boxes %v", got)
	}
	n := 0
	for _, it := range r.items("doc.md") {
		r.s.frame()
		w.markItem(it)
		r.s.settle()
		if cur, _ := w.rv.shown.Item(it.Content); cur.State != reviewdoc.Reviewed {
			t.Fatalf("tick refused with a table's box shown: state %v, strip %q", cur.State, w.Message())
		}
		n++
	}
	if n == 0 {
		t.Fatal("premise: no item of doc.md")
	}
	// an edit in the file's tab, in table B's item, lapses its tick; the
	// items show again
	r.edit("doc.md", "g1\n", "g1 edited\n")
	r.s.settle()
	if !strings.Contains(r.cov(), "1 lapsed") {
		t.Fatalf("premise: the edit lapsed no tick: %s", r.summary())
	}
	for _, it := range r.items("doc.md") {
		if w.rv.code.fold[it.Content] {
			w.setFolds(false, it.Content)
		}
	}
	r.s.settle()
	if got, want := strings.Join(mdRevBoxes(r, "doc.md"), " "), mdRevWant(); got != want {
		t.Fatalf("after the lapse, grid boxes %q, want %q", got, want)
	}
}

// A comment on a table's last row: its box and the table's both under the
// row, the comment's first, neither over the other; the table keeps its box.
func TestMdReviewTableCommentBox(t *testing.T) {
	base, neu := mdRevTexts()
	r := fabNew(t, "feat", map[string]string{"n.txt": "one\n", "doc.md": base})
	defer r.close()
	r.write("doc.md", neu)
	r.open("doc.md")
	r.s.size = port.Point{X: 1100, Y: 8000}
	r.s.settle()
	id := zzComment(t, r.s, r.l, "| 1 | 2 |", "say the units")
	if r.l.W.box.open == nil {
		r.l.W.box.open = map[comments.ID]bool{}
	}
	r.l.W.box.open[id] = true // its box open, as a press on its mark opens it
	r.s.settle()
	if got, want := strings.Join(mdRevBoxes(r, "doc.md"), " "), mdRevWant(); got != want {
		t.Fatalf("with a comment on table A, grid boxes %q, want %q", got, want)
	}
	l := r.l.W.ReviewList()
	snap := r.l.W.ReviewComposite()
	key := "mdgrid:" + strings.Fields(mdRevWant())[1][len("mdgrid:"):] // table A's
	for i := 0; i < snap.Len(); i++ {
		it := snap.Item(i)
		if it.Kind != view.TextWindow || it.Text == nil || it.Text.Path != "doc.md" || l.EditorOf(it.ID) == nil {
			continue
		}
		ed := l.EditorOf(it.ID)
		g, ok := ed.BoxRect(key)
		if !ok {
			continue
		}
		c, ok := ed.BoxRect("c:" + string(id))
		if !ok {
			t.Fatalf("the comment's box is not in the item with table A's box\n%s", strings.Join(l.Dump(), "\n"))
		}
		if c.Max.Y > g.Min.Y {
			t.Fatalf("comment box %v, table box %v: want the comment's above, apart", c, g)
		}
		return
	}
	t.Fatalf("no item painted %s", key)
}
