package view

import (
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/selection"
)

// The promise (mdtable-grid, front 2026-12-10): in prose mode every
// recognised top-level table within the caps shows a grid (in place, or in
// the box under its source, cells cut with "…" when even the narrowest split
// does not fit), and a table that gets none says why in one dim line.

func gridOf(r *prose1bRig, first int) *gridBox {
	if t := r.ed.gridTabAt(first); t != nil {
		return t.b
	}
	return nil
}

func noteBox(r *prose1bRig) (string, bool) {
	for _, b := range r.ed.boxes {
		if strings.HasPrefix(b.Key, "mdnote:") {
			return strings.Join(b.Dump(), "\n"), true
		}
	}
	return "", false
}

func drew(c *colorCanvas, text string) bool {
	for _, g := range c.glyphs {
		if g.text == text {
			return true
		}
	}
	return false
}

// The words fit the room but a narrow column, given its whole width first,
// left the wide column less than its widest word: the table must still get
// a grid, and no word is cut.
func TestGridGreedySplitWordsFit(t *testing.T) {
	probe := gridRig(t, "x\n")
	avail := probe.ed.wrapW - 4*probe.ed.gridPad()
	// 'x' is 8 px, a blank 4.4 px in the rig's prose face
	n0 := int(0.45 * avail / 28.4)                                        // "xxx " words: column 0 about 0.45 of the room, words 24 px
	w1 := int(0.6 * avail / 8)                                            // column 1's widest word: 0.6 of the room
	a := strings.TrimSpace(strings.Repeat("xxx ", n0))                    // natural width under half the room
	b := strings.Repeat("x", w1) + " and a few more words after the word" // its words: 0.6 of the room
	src := "| A | B |\n|---|---|\n| " + a + " | " + b + " |\n\nafter\n"
	r := gridRig(t, src)
	r.ed.setSel(0, selection.Caret(r.ed.text.Len()))
	c := r.settle()
	gb := gridOf(r, 0)
	if gb == nil {
		t.Fatal("the words fit the room (greedy order failed): no grid")
	}
	for _, row := range gb.rows {
		for _, cl := range row {
			if cl.cut != nil {
				t.Fatalf("cell %q cut although every word fits", cl.text)
			}
		}
	}
	if note, ok := noteBox(r); ok {
		t.Fatalf("a dim line %q under a table with a grid", note)
	}
	if drew(c, "…") {
		t.Fatal("an ellipsis drawn although every word fits")
	}
}

// A table with a path far wider than a 500 px pane: the box under the source,
// the path's cell cut with "…" on one row (not wrapped letter by letter), the
// other cells whole.
func TestGridLongTokenBoxCut(t *testing.T) {
	path := "`" + strings.Repeat("internal/very/long/path/", 8) + "file.go`"
	src := "| File | What |\n|---|---|\n| " + path + " | the reader's own words here |\n| short | ok |\n\nafter\n"
	r := newProse1bRig(t, src, 500, 800)
	r.ed.setSel(0, selection.Caret(r.ed.text.Len()))
	c := r.settle()
	if !hasGridBox(r.ed) {
		t.Fatal("a table with a long token has no grid box")
	}
	if _, ok := noteBox(r); ok {
		t.Fatal("a dim line under a table that has a grid")
	}
	gb := gridOf(r, 0)
	if gb == nil || !gb.boxed {
		t.Fatal("premise: boxed grid")
	}
	cl := gb.rows[1][0]
	if cl.cut == nil || cl.wr.rows() != 1 || cl.cut[0].end <= 0 || cl.cut[0].end >= len(cl.text) {
		t.Fatalf("the path's cell: rows %d cut %v, want one row cut inside it", cl.wr.rows(), cl.cut)
	}
	if !drew(c, "…") {
		t.Fatal("no ellipsis drawn for the cut cell")
	}
	if right := gb.boxX[len(gb.boxX)-1]; right > r.ed.wrapW+1 {
		t.Fatalf("the grid is %v px wide, the pane %v", right, r.ed.wrapW)
	}
	if gb.rows[1][1].cut != nil {
		t.Fatal("the column of ordinary words is cut")
	}
}

// A table inside a list or a quote, and one past the caps, gets one dim line
// under it saying why there is no grid.
func TestGridNoteWhenNoGrid(t *testing.T) {
	var big strings.Builder
	big.WriteString("| a | b |\n|---|---|\n")
	for range 300 {
		big.WriteString("| x | y |\n")
	}
	for _, tc := range []struct{ name, src, want string }{
		{"list", "- item\n\n  | a | b |\n  |---|---|\n  | x | y |\n\nafter\n", gridWhyList},
		{"quote", "> | a | b |\n> |---|---|\n> | x | y |\n\nafter\n", gridWhyQuote},
		{"caps", big.String() + "\nafter\n", gridWhyLarge},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newProse1bRig(t, tc.src, 600, 800)
			r.ed.setSel(0, selection.Caret(r.ed.text.Len()))
			r.settle()
			note, ok := noteBox(r)
			if !ok || note != tc.want {
				t.Fatalf("dim line %q (%v), want %q", note, ok, tc.want)
			}
			c := &colorCanvas{}
			for _, b := range r.ed.boxes {
				if strings.HasPrefix(b.Key, "mdnote:") {
					b.Paint(c, r.shaper, port.R(0, 0, 600, b.Height), port.R(0, 0, 600, 800))
				}
			}
			if !drew(c, tc.want) {
				t.Fatalf("%q not drawn", tc.want)
			}
			if hasGridBox(r.ed) {
				t.Fatal("a grid box too")
			}
		})
	}
}

// A row height change (the theme's leading) lays the box out again: its
// height is the new rows', not the old ones'.
func TestGridBoxRelaysOnRowHeight(t *testing.T) {
	src := "| Area | Decision |\n|---|---|\n| Toolkit | " + strings.Repeat("words that wrap ", 12) + "|\n\nafter\n"
	r := newProse1bRig(t, src, 600, 800)
	r.ed.setSel(0, selection.Caret(r.ed.text.Len()))
	r.settle()
	if gridOf(r, 0) == nil {
		t.Fatal("premise: a box")
	}
	for _, step := range []func(th *Theme){
		func(th *Theme) { th.Space.Leading = 2 },
		func(th *Theme) { th.Code.Size = 18 },
	} {
		th := r.ed.Theme
		step(&th)
		r.ed.SetTheme(th)
		r.settle()
		gb := gridOf(r, 0)
		if gb == nil {
			t.Fatal("no box after the change")
		}
		want := r.ed.snapPx(r.ed.lineH/2) + max(1, r.ed.Theme.Space.Unit)
		for _, n := range gb.rowN {
			want += float32(n) * r.ed.lineH
		}
		if gb.h != want {
			t.Fatalf("box height %v after the change, want %v (row height %v)", gb.h, want, r.ed.lineH)
		}
		var bh float32
		for _, b := range r.ed.boxes {
			if strings.HasPrefix(b.Key, "mdgrid:") {
				bh = b.Height
			}
		}
		if bh != want {
			t.Fatalf("the Box is %v tall, want %v", bh, want)
		}
	}
}

// A cut never lands inside a grapheme cluster (a letter and its combining
// mark), and a CRLF table is cut the same way.
func TestGridCutGraphemeCRLF(t *testing.T) {
	word := strings.Repeat("é", 120) // é as e + combining acute: one grapheme, two runes
	src := "| A | B |\r\n|---|---|\r\n| " + word + " | ok |\r\n\r\nafter\r\n"
	r := newProse1bRig(t, src, 500, 800)
	r.ed.setSel(0, selection.Caret(r.ed.text.Len()))
	r.settle()
	gb := gridOf(r, 0)
	if gb == nil || !gb.boxed {
		t.Fatal("no boxed grid for a CRLF table with a long word")
	}
	cl := gb.rows[1][0]
	if cl.cut == nil || cl.cut[0].end <= 0 {
		t.Fatalf("the long word is not cut: %v", cl.cut)
	}
	if e := cl.cut[0].end; strings.HasPrefix(cl.text[e:], "́") {
		t.Fatalf("cut at %d, between a letter and its mark", e)
	}
	for _, row := range gb.rows {
		for _, c := range row {
			if strings.Contains(c.text, "\r") {
				t.Fatalf("a cell holds the CR: %q", c.text)
			}
		}
	}
}

// Wrap off in prose mode: no width to fit a grid to, so each table gets the
// dim line, and gets its grid back when wrap comes on.
func TestGridWrapOffSaysWhy(t *testing.T) {
	r := newProse1bRig(t, gridSrc, 600, 800)
	r.ed.Wrap = false
	r.ed.setSel(0, selection.Caret(r.ed.text.Len()))
	r.settle()
	if r.ed.gridShown(4) != nil || hasGridBox(r.ed) {
		t.Fatal("a grid with wrap off")
	}
	if note, ok := noteBox(r); !ok || note != gridWhyWrap {
		t.Fatalf("dim line %q (%v), want %q", note, ok, gridWhyWrap)
	}
	r.ed.Wrap = true
	r.settle()
	if r.ed.gridShown(4) == nil {
		t.Fatal("wrap on again: no grid")
	}
	if _, ok := noteBox(r); ok {
		t.Fatal("wrap on again: the dim line stayed")
	}
}

// The dim line is not drawn under a band over the view's top (vis starts
// below its row), and a press and drag on the read-only box copies nothing
// of it: the selection stays what it was.
func TestGridNoteUnderBandAndBoxCopy(t *testing.T) {
	r := newProse1bRig(t, "- item\n\n  | a | b |\n  |---|---|\n  | x | y |\n\nafter\n", 600, 800)
	r.settle()
	for _, b := range r.ed.boxes {
		if strings.HasPrefix(b.Key, "mdnote:") {
			c := &colorCanvas{}
			b.Paint(c, r.shaper, port.R(0, 10, 600, 10+b.Height), port.R(0, 20, 600, 800))
			if len(c.glyphs) > 0 {
				t.Fatal("the dim line is drawn above the visible text area")
			}
		}
	}

	src := "| Area | Decision |\n|---|---|\n| Toolkit | " + strings.Repeat("words that wrap ", 12) + "|\n\nafter\n"
	r = newProse1bRig(t, src, 600, 800)
	at := strings.Index(src, "after")
	r.ed.setSel(0, selection.Range{Anchor: at, Head: at + 5})
	r.settle()
	rect, ok := r.ed.BoxRect("mdgrid:0")
	if !ok {
		t.Fatal("premise: the grid box is painted")
	}
	mid := port.Point{X: rect.Min.X + 80, Y: (rect.Min.Y + rect.Max.Y) / 2}
	r.ed.Event(r.host, port.PointerEvent{Kind: port.PointerPress, Pos: mid, Button: port.ButtonPrimary})
	r.ed.Event(r.host, port.PointerEvent{Kind: port.PointerDrag, Pos: port.Point{X: mid.X + 200, Y: rect.Max.Y - 2}, Button: port.ButtonPrimary})
	r.ed.Event(r.host, port.PointerEvent{Kind: port.PointerRelease, Pos: port.Point{X: mid.X + 200, Y: rect.Max.Y - 2}, Button: port.ButtonPrimary})
	r.settle()
	r.runCmd("clipboard.copy", Args{})
	if r.host.clip != "after" {
		t.Fatalf("copy after a drag on the box: %q, want the selection as it was (\"after\")", r.host.clip)
	}
}
