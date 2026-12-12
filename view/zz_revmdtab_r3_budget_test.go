package view

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/view/decor"
)

// r3List is a review List of a Markdown item 10 (window: all of text) and a
// plain item 20 under it.
type r3List struct {
	l     *List
	st    *mdRevItem
	d     *Document
	h     *nopHost
	W, H  float32
	frame func()
}

func newR3List(t *testing.T, text string, W, H float32) *r3List {
	t.Helper()
	n := strings.Count(text, "\n") + 1
	st := &mdRevItem{win: Window{First: 0, Last: n - 1}}
	d0 := NewDocument(text, buffer.Options{})
	d0.Path = "a.md"
	d1 := NewDocument("second item line 0\nsecond item line 1\n", buffer.Options{})
	d1.Path = "b.txt"
	item10 := Item{ID: 10, Kind: TextWindow, EstLines: n, Text: &TextItem{Doc: d0, Path: "a.md",
		Window:  func(*buffer.Snapshot) (Window, bool) { return st.win, true },
		Decor:   func(_ *buffer.Snapshot, _, _ int) []decor.Span { return st.decs },
		Loading: func(*buffer.Snapshot, int, int) bool { return st.loading },
	}}
	item20 := Item{ID: 20, Kind: TextWindow, EstLines: 2, Text: &TextItem{Doc: d1, Path: "b.txt"}}
	src := &listSrc{snap: &listSnap{items: []Item{item10, item20}}}
	l := NewList(src, port.FontSpec{Family: "mono", Size: 12})
	l.Tables, l.Wrap = true, true
	t.Cleanup(l.Close)
	x := &r3List{l: l, st: st, d: d0, h: &nopHost{}, W: W, H: H}
	x.frame = func() {
		x.h.invalidations = 0
		l.Frame(x.h, port.FrameInfo{Now: time.Unix(1000, 0), Size: port.Point{X: x.W, Y: x.H}, Scale: 1}, &recCanvas{}, fakeShaper{W: 8})
	}
	return x
}

// bigTable is a Markdown table of rows rows and cols columns.
func bigTable(b *strings.Builder, tag string, rows, cols int) {
	for c := range cols {
		fmt.Fprintf(b, "| %s%d ", tag, c)
	}
	b.WriteString("|\n")
	for range cols {
		b.WriteString("|---")
	}
	b.WriteString("|\n")
	for r := range rows {
		for c := range cols {
			fmt.Fprintf(b, "| %s %d %d ", tag, r, c)
		}
		b.WriteString("|\n")
	}
}

// TestZZRevMdTabR3ThemedListSharesGridBudgetPerFrame: the grid budget a
// review's item editors share is the List's ShapeCache's, reset by its
// EndFrame (mdtable.go lookupGrid). An item editor made under a List theme
// other than NewEditor's default (another interface size, as the host
// sets) must still count against a budget that is reset each frame: an
// item whose tables together cost more than one frame's budget shows all
// of them within a few frames, and then stops asking for frames.
func TestZZRevMdTabR3ThemedListSharesGridBudgetPerFrame(t *testing.T) {
	var b strings.Builder
	b.WriteString("# Tables\n\n")
	for k := range 5 {
		bigTable(&b, fmt.Sprintf("x%d", k), 60, 4) // 61*4 cells + 62 lines each: 306
		b.WriteString("\n")
	}
	b.WriteString("end\n")
	x := newR3List(t, b.String(), 900, 4000)
	th := DefaultTheme(true)
	th.Code = x.l.Font
	th.Interface.Size = 15 // the host's interface size, not NewEditor's default
	x.l.SetTheme(th)
	frames := 0
	for frames < 30 {
		x.frame()
		frames++
		if x.h.invalidations == 0 {
			break
		}
	}
	ed := x.l.EditorOf(10)
	got := 0
	for _, bx := range ed.boxes {
		if strings.HasPrefix(bx.Key, "mdgrid:") {
			got++
		}
	}
	if got != 5 || x.h.invalidations != 0 {
		t.Fatalf("after %d frames: %d of 5 table boxes, still asking for frames: %v (item editor's cache is the List's: %v)",
			frames, got, x.h.invalidations != 0, ed.cache == x.l.cache)
	}
}

// TestZZRevMdTabR3ThemedListTableSurvivesResizes: one table, well under a
// frame's grid budget, in a List themed as the host themes it. Each new
// width lays its grid out again (the width is in the grid's key). After a
// handful of resizes the table must still show its box and the List must
// come to rest (no frame asked for ever after).
func TestZZRevMdTabR3ThemedListTableSurvivesResizes(t *testing.T) {
	var b strings.Builder
	b.WriteString("# T\n\n")
	bigTable(&b, "r", 60, 4) // 306 a layout
	b.WriteString("\nend\n")
	x := newR3List(t, b.String(), 900, 4000)
	th := DefaultTheme(true)
	th.Code = x.l.Font
	th.Interface.Size = 15
	x.l.SetTheme(th)
	for i, w := range []float32{900, 860, 820, 780, 740, 700} {
		x.W = w
		frames := 0
		for frames < 20 {
			x.frame()
			frames++
			if x.h.invalidations == 0 {
				break
			}
		}
		ed := x.l.EditorOf(10)
		if len(ed.boxes) != 1 || x.h.invalidations != 0 {
			t.Fatalf("resize %d (width %v): %d table boxes, still asking for frames after %d: %v", i, w, len(ed.boxes), frames, x.h.invalidations != 0)
		}
	}
}
