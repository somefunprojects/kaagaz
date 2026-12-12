package view

import (
	"testing"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/buffer"
)

// Reviewer (Opus 5.5) attacks on a review item's table box (List.Tables):
// keyboard moves, copy, a document swap (reload) and a narrow pane.

// Down from the table's last row lands on the line under it (the box is no
// text), and Up comes back; the caret never sits "in" the box.
func TestRevMdTabCaretStepsOverBox(t *testing.T) {
	st := &mdRevItem{win: Window{First: 0, Last: 9}}
	x, docs := mdRevList(t, "a.md", mdRevText, true, st)
	wantGrid(t, x, 10, true, "premise")
	x.l.Event(x.h, port.FocusEvent{Focused: true})
	x.l.FocusItem(x.h, 10)
	ed := x.l.EditorOf(10)
	tx := docs[0].Buf.Snapshot().Text()
	ed.SelectRange(x.h, tx.LineStart(5)+2, tx.LineStart(5)+2) // "| two | 2 |", col 2
	x.frame()
	x.key(port.KeyDown, 0)
	if h := ed.Selections().Main().Head; tx.OffsetToPoint(h).Line != 6 {
		t.Fatalf("Down from the table's last row: caret on line %d, want 6 (under the box)", tx.OffsetToPoint(h).Line)
	}
	x.key(port.KeyDown, 0)
	if h := ed.Selections().Main().Head; tx.OffsetToPoint(h).Line != 7 {
		t.Fatalf("Down again: caret on line %d, want 7", tx.OffsetToPoint(h).Line)
	}
	x.key(port.KeyUp, 0)
	x.key(port.KeyUp, 0)
	if h := ed.Selections().Main().Head; tx.OffsetToPoint(h).Line != 5 {
		t.Fatalf("Up twice: caret on line %d, want 5 (the table's last row)", tx.OffsetToPoint(h).Line)
	}
	if got := gridKeys(x, 10); len(got) != 1 {
		t.Fatalf("moving the caret through the table changed its box: %v", got)
	}
}

// A selection across the table and the line under it copies the source:
// the box adds nothing to the text.
func TestRevMdTabCopyAcrossBox(t *testing.T) {
	st := &mdRevItem{win: Window{First: 0, Last: 9}}
	x, docs := mdRevList(t, "a.md", mdRevText, true, st)
	wantGrid(t, x, 10, true, "premise")
	x.l.Event(x.h, port.FocusEvent{Focused: true})
	x.l.FocusItem(x.h, 10)
	ed := x.l.EditorOf(10)
	tx := docs[0].Buf.Snapshot().Text()
	from, to := tx.LineStart(1), tx.LineEnd(7)
	ed.SelectRange(x.h, from, to)
	x.frame()
	x.l.Event(x.h, port.Stroke{Key: port.KeyRune, Rune: 'C', Mods: port.ModCmd})
	x.frame()
	if want := tx.String()[from:to]; x.h.clip != want {
		t.Fatalf("copied %q, want the source %q", x.h.clip, want)
	}
	if got := gridKeys(x, 10); len(got) != 1 {
		t.Fatalf("a selection over the table took its box away: %v (the box draws no selection, the source does)", got)
	}
}

// A reload that hands the item a document whose table sits lower: the box
// is the new table's, keyed by its new header line; the old key is gone and
// the item is as tall as its text and the new box.
func TestRevMdTabReloadMovesBox(t *testing.T) {
	st := &mdRevItem{win: Window{First: 0, Last: 11}}
	x, _ := mdRevList(t, "a.md", mdRevText, true, st)
	wantGrid(t, x, 10, true, "premise")
	moved := "# Title\n\nnew 2\nnew 3\n" + mdRevText[len("# Title\n\n"):] // the table on lines 4..7
	d := NewDocument(moved, buffer.Options{})
	d.Path = "a.md"
	x.src.snap = &listSnap{items: []Item{{ID: 10, Kind: TextWindow, EstLines: 3, Text: &TextItem{Doc: d, Path: "a.md",
		Window:  func(*buffer.Snapshot) (Window, bool) { return st.win, true },
		Loading: func(*buffer.Snapshot, int, int) bool { return st.loading },
	}}}}
	x.l.Rewindow()
	x.frame()
	got := gridKeys(x, 10)
	if len(got) != 1 || got[0] != "mdgrid:4" {
		t.Fatalf("after the reload, grid boxes %v, want [mdgrid:4]", got)
	}
	ed := x.l.EditorOf(10)
	if _, ok := ed.BoxRect("mdgrid:2"); ok {
		t.Fatal("the old document's box is still painted")
	}
}

// A reload that starts loading again (its tints recomputed): the box goes
// at once, even with the same document and editor, and comes back once
// loaded.
func TestRevMdTabReloadLoadingDropsBox(t *testing.T) {
	st := &mdRevItem{win: Window{First: 0, Last: 9}}
	x, docs := mdRevList(t, "a.md", mdRevText, true, st)
	wantGrid(t, x, 10, true, "premise")
	ed := x.l.EditorOf(10)
	h1 := ed.embedHeight()
	loading := true
	x.src.snap = &listSnap{items: []Item{{ID: 10, Kind: TextWindow, EstLines: 3, Text: &TextItem{Doc: docs[0], Path: "a.md",
		Window:  func(*buffer.Snapshot) (Window, bool) { return st.win, true },
		Loading: func(*buffer.Snapshot, int, int) bool { return loading },
	}}}}
	x.l.Rewindow()
	x.frame()
	if got := gridKeys(x, 10); len(got) != 0 {
		t.Fatalf("a reloaded item that is loading keeps its box: %v", got)
	}
	loading = false
	x.frame()
	if got := gridKeys(x, 10); len(got) != 1 {
		t.Fatalf("loaded again: grid boxes %v", got)
	}
	if ed2 := x.l.EditorOf(10); ed2.embedHeight() != h1 {
		t.Fatalf("height %v after the reload, %v before", ed2.embedHeight(), h1)
	}
}

// A narrow pane: the box reflows to the width in the same frame (the item's
// height counts the new box), and no dim line is said.
func TestRevMdTabNarrowPane(t *testing.T) {
	wide := "# T\n\n| name of the thing | size in bytes | where it lives |\n|---|---|---|\n| one thing here | 1 | over there somewhere |\n| two | 2 | here |\n\ntail\n"
	st := &mdRevItem{win: Window{First: 0, Last: 7}}
	x, _ := mdRevList(t, "a.md", wide, true, st)
	wantGrid(t, x, 10, true, "premise")
	ed := x.l.EditorOf(10)
	box := func() float32 {
		for _, b := range ed.boxes {
			if b.Key == "mdgrid:2" {
				return b.Height
			}
		}
		return -1
	}
	h600 := box()
	x.W = 160 // too narrow for a grid: source only, nothing said
	x.frame()
	if got := gridKeys(x, 10); len(got) != 0 {
		t.Fatalf("160 px: want source only, nothing said; got %v", got)
	}
	x.W = 330
	x.frame()
	h160 := box()
	if h160 < 0 {
		t.Fatalf("no box at 330 px: %v", gridKeys(x, 10))
	}
	if h160 <= h600 {
		t.Fatalf("box %v tall at 330 px, %v at 600: its cells did not wrap", h160, h600)
	}
	r, ok := ed.BoxRect("mdgrid:2")
	if !ok || r.Dy() < h160-1 {
		t.Fatalf("painted box %v (%v), want %v tall", r, ok, h160)
	}
}

// "Seen" reads PaintedRows: with the box half on the screen, the lines
// under the box are off it and not painted whole; the table's own rows are.
func TestRevMdTabPaintedRowsUnderBox(t *testing.T) {
	st := &mdRevItem{win: Window{First: 0, Last: 9}}
	x, _ := mdRevList(t, "a.md", mdRevText, true, st)
	wantGrid(t, x, 10, true, "premise")
	ed := x.l.EditorOf(10)
	r, ok := ed.BoxRect("mdgrid:2")
	if !ok || r.Dy() < 4 {
		t.Fatalf("premise: box painted %v (%v)", r, ok)
	}
	x.H = r.Min.Y + r.Dy()/2
	x.frame()
	_, pl := ed.PaintedRows()
	whole := map[int]bool{}
	for _, p := range pl {
		if p.R0 <= p.R1 {
			whole[p.Line] = true
		}
		if p.Line >= 6 && p.R0 <= p.R1 {
			t.Fatalf("line %d (under the box, off the screen at H=%v) painted whole at y %v", p.Line, x.H, p.Y)
		}
	}
	for k := 0; k <= 5; k++ {
		if !whole[k] {
			t.Fatalf("line %d (above the box, on the screen) not painted whole: %+v", k, pl)
		}
	}
}
