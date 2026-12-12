package view

import (
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/buffer"
)

// Ruling R11: the row tree refuses an edit it cannot answer and reports it
// with Err(). view/rowtree/DECISIONS.md decision 21: "a caller who never
// asks Err learns nothing; the view must ask (once a frame is enough)".
// The view never asks. With a text and a row height whose product passes
// the tree's limit (2^53 units: here a million lines at a font size that a
// mistyped setting gives), the tree it paints from is one that refused.
func TestZZReview3ViewAsksTheTreeForItsError(t *testing.T) {
	x := &harness{t: t, host: &nopHost{}, now: time.Unix(1_700_000_000, 0)}
	x.doc = NewDocument(strings.Repeat("line\n", 1_000_000), buffer.Options{Now: func() time.Time { return x.now }})
	x.ed = NewEditor(x.doc, port.FontSpec{Family: "Mono", Size: 1e8})
	x.frame()
	e := x.ed
	t.Logf("tree: %d lines, row height %v, total %v, err %v; text %d lines, lineH %v, rebuilds %d, msg %q",
		e.tree.Count(), e.tree.DefaultRowHeight(), e.tree.TotalHeight(), e.tree.Err(), e.text.LineCount(), e.lineH, e.rebuilds, e.msg)
	// (The font size is absurd; it is the one way found to reach a refusal
	// from the view today. The point is what the view does when it happens.)
	if err := e.tree.Err(); err != nil {
		if got := float32(e.tree.DefaultRowHeight()); got != e.lineH {
			t.Errorf("the view lays out rows of %v px on a tree whose rows are %v px", e.lineH, got)
		}
	}
}
