package view

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/view/rowtree"
)

// A refusal of the row tree (ruling R11) is a state of the view that can be
// seen: the strip names it, nothing is painted from a tree that is not this
// text's layout, nothing panics while it lasts, and it ends when the cause
// does.
func TestTreeRefusalIsAVisibleState(t *testing.T) {
	x := &harness{t: t, host: &nopHost{}, now: time.Unix(1_700_000_000, 0)}
	x.doc = NewDocument(strings.Repeat("line\n", 1_000_000), buffer.Options{Now: func() time.Time { return x.now }})
	x.ed = NewEditor(x.doc, port.FontSpec{Family: "Mono", Size: 1e8})
	e := x.ed
	for range 2 {
		x.frame()
		if !errors.Is(e.treeErr, rowtree.ErrTooTall) || e.tree.Err() == nil || e.tree.Count() != 0 {
			t.Fatalf("treeErr %v, tree %d lines, Err %v; want a refused tree without lines", e.treeErr, e.tree.Count(), e.tree.Err())
		}
		if s, warn := e.StatusText(); !warn || !strings.Contains(s, "Layout error (cannot display file)") || !strings.Contains(s, "MaxTotalHeight") {
			t.Errorf("status %q (warn %v) does not say that there is no layout", s, warn)
		}
	}
	// Everything a user can do while nothing is shown.
	x.typ("a")
	x.key(port.KeyDown, 0)
	x.key(port.KeyEnter, 0)
	x.do("cursor.pageDown")
	x.do("cursor.docEnd")
	x.press(3, 2, 1, 0)
	x.dragTo(5, 1)
	x.release()
	x.ed.Event(x.host, port.ScrollEvent{Delta: port.Point{Y: 500}})
	x.frame()
	if e.rebuilds != 0 {
		t.Errorf("%d rebuilds: a refusal is not a miscount", e.rebuilds)
	}

	// The cause goes (most of the text is deleted): the next frame has a
	// layout again and the strip is quiet.
	x.do("select.all")
	x.typ("one\ntwo\n")
	x.frame()
	if e.treeErr != nil || e.tree.Err() != nil || e.tree.Count() != e.text.LineCount() {
		t.Fatalf("after the text shrank: treeErr %v, tree Err %v, %d lines of %d", e.treeErr, e.tree.Err(), e.tree.Count(), e.text.LineCount())
	}
	if s, _ := e.StatusText(); strings.Contains(s, "LAY OUT") || strings.Contains(s, "LAYOUT") {
		t.Errorf("status still says %q", s)
	}
	if got := float32(e.tree.DefaultRowHeight()); got != e.lineH {
		t.Errorf("rows of %v px on a tree of %v px", e.lineH, got)
	}
}

// A refused row count leaves the tree as it was, shows, and does not keep
// a frame from coming to rest.
func TestRefusedRowCountShows(t *testing.T) {
	x := newHarness(t, "a\nb\nc\n")
	x.frame()
	e := x.ed
	// 2^30 px short of the limit: that many rows more are refused.
	e.tree = e.tree.SetRowHeight(1, rowtree.MaxHeight).SetWrap(1, 1<<17-1)
	if e.tree.Err() != nil {
		t.Fatal(e.tree.Err())
	}
	before := e.gen
	e.setRows(0, (1<<30)/int(e.lineH)+10)
	if !errors.Is(e.treeErr, rowtree.ErrTooTall) || e.tree.Err() != nil || e.gen != before || e.tree.Line(0).Rows != 1 {
		t.Fatalf("treeErr %v, tree Err %v, gen %d (was %d), rows %d", e.treeErr, e.tree.Err(), e.gen, before, e.tree.Line(0).Rows)
	}
	if s, warn := e.statusText(); !warn || !strings.Contains(s, "Layout error (some rows omitted)") {
		t.Errorf("status %q (warn %v)", s, warn)
	}
}
