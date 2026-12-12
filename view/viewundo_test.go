package view

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/backend/textsurface"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
)

func cmdZ(redo bool) port.Stroke {
	s := port.Stroke{Key: port.KeyRune, Rune: 'Z', Mods: port.ModCmd}
	if redo {
		s.Mods |= port.ModShift
	}
	return s
}

// rowOf is the row of the grid whose text holds needle, or -1.
func rowOf(g *textsurface.Grid, needle string) int {
	for r := 0; r < g.Rows; r++ {
		if strings.Contains(g.RowText(r), needle) {
			return r
		}
	}
	return -1
}

// anyBG reports whether any cell (of row r, or of every row for r < 0) has
// background c.
func anyBG(g *textsurface.Grid, r int, c port.Color) bool {
	for row := 0; row < g.Rows; row++ {
		if r >= 0 && row != r {
			continue
		}
		for col := 0; col < g.Cols; col++ {
			if g.At(row, col).BG == c {
				return true
			}
		}
	}
	return false
}

// bgCols returns the columns on row r whose background equals c.
func bgCols(g *textsurface.Grid, r int, c port.Color) []int {
	var out []int
	for col := 0; col < g.Cols; col++ {
		if g.At(r, col).BG == c {
			out = append(out, col)
		}
	}
	return out
}

// barCols returns the columns on row r that carry a MarkBar of colour c.
func barCols(g *textsurface.Grid, r int, c port.Color) []int {
	var out []int
	for col := 0; col < g.Cols; col++ {
		for _, m := range g.At(r, col).Marks {
			if m.Kind == textsurface.MarkBar && m.Color == c {
				out = append(out, col)
				break
			}
		}
	}
	return out
}

// holdView, lineAbove and r94Pending are setup shared with zz_* tests.
func holdView(t *testing.T, wrap bool) (doc *Document, ed *Editor, sf *textsurface.Surface, frame func(), row int) {
	t.Helper()
	doc, ed, sf, frame = rev3View(t, rev3Lines(200), wrap)
	ed.Aside = true
	at := doc.Buf.Snapshot().Text().LineStart(100)
	ed.SelectRange(sf, at, at)
	sf.Type("XYZ")
	frame()
	ed.SelectRange(sf, 0, 0)
	frame()
	sf.Send(cmdZ(false))
	frame()
	frame()
	row = rowOf(sf.Grid(), "XYZ")
	return doc, ed, sf, frame, row
}

func r94Pending(t *testing.T) (*Document, *Editor, *textsurface.Surface, func()) {
	t.Helper()
	doc, ed, sf, frame, _ := holdView(t, false)
	return doc, ed, sf, frame
}

func lineAbove(doc *Document, n int) int {
	tx := doc.Buf.Snapshot().Text()
	i := strings.Index(tx.String(), "XYZ")
	if i < 0 {
		return 0
	}
	return tx.LineStart(max(0, tx.OffsetToPoint(i).Line-n))
}

func onePressView(t *testing.T, text string) (*Document, *Editor, *textsurface.Surface, func()) {
	t.Helper()
	doc := NewDocument(text, buffer.Options{})
	t.Cleanup(doc.Close)
	ed := NewEditor(doc, port.FontSpec{Family: "Go Mono", Size: 14})
	t.Cleanup(ed.Close)
	ed.SetTheme(Theme{Code: ed.Font, SolidCaret: true})
	sf := textsurface.New(ed, textsurface.Options{Cols: 80, Rows: 20})
	now := time.Now().Add(time.Minute)
	frame := func() { now = now.Add(time.Second); sf.Frame(now) }
	sf.Send(port.FocusEvent{Focused: true})
	frame()
	return doc, ed, sf, frame
}

// R110: cmd-Z undoes on the first press, always (in-sight, out-of-sight,
// before a frame painted, Aside / comment box), scrolls to the change, and
// highlights what the undo changed steadily (no timers/animation). Redo the same.
func TestR110OnePressUndoAndRedoOutOfSight(t *testing.T) {
	var b strings.Builder
	for i := 1; i <= 100; i++ {
		fmt.Fprintf(&b, "line %d\n", i)
	}
	for _, aside := range []bool{false, true} {
		t.Run(fmt.Sprintf("aside=%v", aside), func(t *testing.T) {
			doc, ed, sf, frame := onePressView(t, b.String())
			ed.Aside = aside
			hl := ed.Theme.Tints.UndoTarget

			// Delete "line" on line 80 without a selection so undo restores "line"
			// with a caret (not a selection covering the highlight).
			at := doc.Buf.Snapshot().Text().LineStart(79)
			ed.SelectRange(sf, at, at)
			ed.Exec(sf, "delete.wordRight", Args{})
			frame()
			// Scroll back to top so line 80 is out of sight.
			ed.SelectRange(sf, 0, 0)
			frame()
			if rowOf(sf.Grid(), "80") >= 0 {
				t.Fatal("setup: line 80 should be out of sight")
			}

			// First press undoes immediately, scrolls to line 80, highlights "line".
			sf.Send(cmdZ(false))
			frame()
			if !strings.Contains(doc.Buf.Snapshot().Text().String(), "line 80\n") {
				t.Fatal("first cmd-Z did not undo out-of-sight deletion")
			}
			if ed.UndoPending() {
				t.Fatal("R110: UndoPending must always be false")
			}
			g := sf.Grid()
			r := rowOf(g, "line 80")
			if r < 0 {
				t.Fatalf("first cmd-Z did not scroll to line 80:\n%s", sf.Dump())
			}
			cols := bgCols(g, r, hl)
			if len(cols) == 0 {
				t.Fatalf("restored text 'line' is not highlighted:\n%s", sf.Dump())
			}
			// Only "line" (4 cells) should be highlighted, NOT " 80" or the rest of the row.
			if len(cols) != 4 {
				t.Fatalf("highlight cols %v (want exactly 4 cells for 'line'):\n%s", cols, sf.Dump())
			}
			for _, col := range cols {
				ch := g.At(r, col).Text
				if ch == " " || ch == "8" || ch == "0" {
					t.Fatalf("highlight bled onto untouched char %q at col %d:\n%s", ch, col, sf.Dump())
				}
			}
			// Steady: no animation timers.
			frame()
			if sf.Dirty() || !sf.WakeAt().IsZero() {
				t.Fatalf("highlight asked for frames (dirty=%v wake=%v)", sf.Dirty(), sf.WakeAt())
			}

			// Redo on the first press, even after scrolling away.
			ed.SelectRange(sf, 0, 0)
			frame()
			if anyBG(sf.Grid(), -1, hl) {
				t.Fatal("host jump did not clear post-undo highlight")
			}
			sf.Send(cmdZ(true))
			frame()
			if strings.Contains(doc.Buf.Snapshot().Text().String(), "line 80\n") {
				t.Fatal("first cmd-shift-Z did not redo out-of-sight deletion")
			}
			if rowOf(sf.Grid(), "80") < 0 {
				t.Fatalf("redo did not scroll back to line 80:\n%s", sf.Dump())
			}
		})
	}
}

// R110: undoing a newline (Enter) marks only the join at the end of the line
// above — NEVER painting the whole line above red.
func TestR110UndoneNewlineMarksOnlyTheJoin(t *testing.T) {
	for _, tc := range []struct {
		name string
		text string
		at   int // offset to press Enter
	}{
		{"end of line", "hello world\nnext line\n", len("hello world")},
		{"indented line", "\tfoo := bar()\n\tbaz()\n", len("\tfoo := bar()")},
		{"after opening brace", "func f() {\n}\n", len("func f() {")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			doc, ed, sf, frame := onePressView(t, tc.text)
			hl := ed.Theme.Tints.UndoTarget
			ed.SelectRange(sf, tc.at, tc.at)
			sf.Send(port.Stroke{Key: port.KeyEnter})
			frame()

			sf.Send(cmdZ(false))
			frame()
			if got := doc.Buf.Snapshot().Text().String(); got != tc.text {
				t.Fatalf("first cmd-Z did not undo Enter: got %q, want %q", got, tc.text)
			}
			g := sf.Grid()
			r := rowOf(g, strings.TrimSpace(strings.Split(tc.text, "\n")[0]))
			if r < 0 {
				t.Fatalf("line 0 not visible:\n%s", sf.Dump())
			}
			if cols := bgCols(g, r, hl); len(cols) != 0 {
				t.Fatalf("undone Enter tinted %d character cells (%v) on the line above:\n%s", len(cols), cols, sf.Dump())
			}
			bars := barCols(g, r, ed.Theme.Removed)
			if len(bars) != 1 {
				t.Fatalf("undone Enter drew %d join bars (%v), want 1 at line end:\n%s", len(bars), bars, sf.Dump())
			}
			// No other row highlighted or barred.
			for row := 0; row < g.Rows; row++ {
				if row != r && (anyBG(g, row, hl) || len(barCols(g, row, ed.Theme.Removed)) > 0) {
					t.Fatalf("untouched row %d was highlighted:\n%s", row, sf.Dump())
				}
			}
		})
	}
}

// R110: undoing a mid-line newline or mid-line typing marks the exact join
// with a narrow vertical bar without tinting any untouched character cell.
func TestR110UndoneMidLineEditMarksExactJoin(t *testing.T) {
	doc, ed, sf, frame := onePressView(t, "abcdef\nsecond\n")
	hl := ed.Theme.Tints.UndoTarget
	ed.SelectRange(sf, 3, 3) // between 'c' and 'd'
	sf.Send(port.Stroke{Key: port.KeyEnter})
	frame()

	sf.Send(cmdZ(false))
	frame()
	if got := doc.Buf.Snapshot().Text().String(); got != "abcdef\nsecond\n" {
		t.Fatalf("first cmd-Z did not undo mid-line Enter: got %q", got)
	}
	g := sf.Grid()
	r := rowOf(g, "abcdef")
	if r < 0 {
		t.Fatalf("line 0 not visible:\n%s", sf.Dump())
	}
	if cols := bgCols(g, r, hl); len(cols) != 0 {
		t.Fatalf("mid-line join tinted character cells %v:\n%s", cols, sf.Dump())
	}
	bars := barCols(g, r, ed.Theme.Removed)
	if len(bars) != 1 {
		t.Fatalf("expected 1 join bar at mid-line join, got %v:\n%s", bars, sf.Dump())
	}
}

// R110: undoing a deleted line break (Backspace joining two lines) marks only
// the restored line break (1 cell at end of line 0), not the text of either line.
func TestR110RestoredLineBreakMarksOnlyTheBreak(t *testing.T) {
	doc, ed, sf, frame := onePressView(t, "alpha\nbeta\n")
	hl := ed.Theme.Tints.UndoTarget
	ed.SelectRange(sf, 6, 6) // start of "beta"
	sf.Send(port.Stroke{Key: port.KeyBackspace})
	frame()
	if got := doc.Buf.Snapshot().Text().String(); got != "alphabeta\n" {
		t.Fatalf("setup: %q", got)
	}

	sf.Send(cmdZ(false))
	frame()
	if got := doc.Buf.Snapshot().Text().String(); got != "alpha\nbeta\n" {
		t.Fatalf("first cmd-Z did not restore line break: got %q", got)
	}
	g := sf.Grid()
	r0 := rowOf(g, "alpha")
	r1 := rowOf(g, "beta")
	if r0 < 0 || r1 < 0 {
		t.Fatalf("lines not visible:\n%s", sf.Dump())
	}
	cols0 := bgCols(g, r0, hl)
	if len(cols0) != 1 {
		t.Fatalf("restored line break highlighted %d cells on line 0 (%v), want 1 cell at end of 'alpha':\n%s", len(cols0), cols0, sf.Dump())
	}
	if ch := g.At(r0, cols0[0]).Text; ch != "" && ch != " " {
		t.Fatalf("restored line break covered char %q:\n%s", ch, sf.Dump())
	}
	if anyBG(g, r1, hl) {
		t.Fatalf("restored line break highlighted untouched line 1 ('beta'):\n%s", sf.Dump())
	}
}

// R110: post-undo highlight clears on any subsequent non-undo action in this
// editor or another editor sharing its UndoSlot, and moves with agent edits.
func TestR110HighlightLifecycle(t *testing.T) {
	for _, c := range []struct {
		name string
		do   func(ed *Editor, sf *textsurface.Surface)
	}{
		{"arrow", func(_ *Editor, sf *textsurface.Surface) { sf.Send(port.Stroke{Key: port.KeyRight}) }},
		{"click", func(_ *Editor, sf *textsurface.Surface) {
			sf.Send(port.PointerEvent{Kind: port.PointerPress, Pos: port.Point{X: 200, Y: 30}, Clicks: 1},
				port.PointerEvent{Kind: port.PointerRelease, Pos: port.Point{X: 200, Y: 30}})
		}},
		{"scroll", func(_ *Editor, sf *textsurface.Surface) {
			sf.Send(port.ScrollEvent{Delta: port.Point{Y: 20}, Pos: port.Point{X: 50, Y: 50}})
		}},
		{"cancel", func(ed *Editor, _ *textsurface.Surface) { ed.CancelUndo() }},
	} {
		t.Run(c.name, func(t *testing.T) {
			_, ed, sf, frame := onePressView(t, "hello world\nsecond\n")
			hl := ed.Theme.Tints.UndoTarget
			ed.SelectRange(sf, 6, 6)
			ed.Exec(sf, "delete.wordRight", Args{})
			frame()
			sf.Send(cmdZ(false))
			frame()
			if !anyBG(sf.Grid(), -1, hl) {
				t.Fatal("setup: undo did not highlight restored text")
			}
			// Pointer move and KeyRelease do not clear the highlight.
			sf.Send(port.PointerEvent{Kind: port.PointerMove, Pos: port.Point{X: 60, Y: 20}})
			sf.Send(port.KeyRelease{Key: port.KeyRune, Rune: 'Z'})
			frame()
			if !anyBG(sf.Grid(), -1, hl) {
				t.Fatal("pointer move or key release cleared undo highlight")
			}
			c.do(ed, sf)
			frame()
			if anyBG(sf.Grid(), -1, hl) {
				t.Fatalf("%s did not clear undo highlight", c.name)
			}
		})
	}

	// Agent edit above moves the highlight with the restored text.
	doc, ed, sf, frame := onePressView(t, "alpha\nbeta world\n")
	hl := ed.Theme.Tints.UndoTarget
	ed.SelectRange(sf, 11, 11) // "world"
	ed.Exec(sf, "delete.wordRight", Args{})
	frame()
	sf.Send(cmdZ(false))
	frame()
	snap := doc.Buf.Snapshot()
	cs, _ := change.New(snap.Text().Len(), change.Replace{Start: 0, End: 0, Text: "agent\n"})
	doc.Buf.Apply(buffer.Tx{Actor: Agent, Base: snap.Rev(), Changes: cs})
	frame()
	g := sf.Grid()
	r := rowOf(g, "beta world")
	if r < 0 || len(bgCols(g, r, hl)) != 5 {
		t.Fatalf("agent edit broke undo highlight tracking (row %d, cols %v):\n%s", r, bgCols(g, r, hl), sf.Dump())
	}
	if anyBG(g, rowOf(g, "agent"), hl) {
		t.Fatalf("highlight bled onto agent line:\n%s", sf.Dump())
	}

	// Shared UndoSlot: typing in pane 2 clears pane 1's highlight.
	var slot UndoSlot
	ed.ShareUndo(&slot)
	doc2, ed2, sf2, frame2 := onePressView(t, "pane2\n")
	_ = doc2
	ed2.ShareUndo(&slot)
	ed.SelectRange(sf, 17, 17)
	ed.Exec(sf, "delete.wordRight", Args{})
	frame()
	sf.Send(cmdZ(false))
	frame()
	if !anyBG(sf.Grid(), -1, hl) {
		t.Fatal("setup: pane 1 highlight missing")
	}
	sf2.Type("x")
	frame2()
	frame()
	if anyBG(sf.Grid(), -1, hl) {
		t.Fatal("typing in pane 2 did not clear pane 1's undo highlight")
	}
}
