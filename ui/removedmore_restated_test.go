package ui

import (
	"fmt"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/view"
)

// Restates TestRemovedMoreControl (R117 A): a removed run over 200 rows owned
// by one item paints its first 10 and "⋯ N more removed lines", a control; a
// press on it, or the show-more key with the caret on the line the run is
// above, shows the rest.
func TestRemovedMoreControlRestated(t *testing.T) {
	var gone strings.Builder
	gone.WriteString("var (\n")
	for i := 1; i <= 298; i++ {
		fmt.Fprintf(&gone, "\tgone%d = %d\n", i, i)
	}
	gone.WriteString(")\n")
	base, now := "package demo\n\n"+gone.String()+"var z = 1\n", "package demo\n\nvar z = 1\n"
	for _, how := range []string{"press", "key"} {
		t.Run(how, func(t *testing.T) {
			l, s := chgLoop(t, map[string]string{"demo.go": base}, map[string]string{"demo.go": now}, "demo.go")
			w := l.W
			s.until("the review", func() bool { return !w.Busy() && len(w.ReviewItems()) > 0 })
			s.settle()
			if got := len(w.ReviewItems()); got != 1 {
				t.Fatalf("premise: %d review items, want 1", got)
			}
			rows := func() (shown, runItems, noteItems int) {
				t.Helper()
				snap := w.rv.code.src.Current()
				for i := 0; i < snap.Len(); i++ {
					it := snap.Item(i)
					if it.Kind != view.TextWindow || it.Text == nil || it.Text.Window == nil {
						continue
					}
					win, ok := it.Text.Window(it.Text.Doc.Buf.Snapshot())
					if !ok {
						continue
					}
					var hasRun, hasNote bool
					for _, b := range win.Blocks {
						if b.Note && strings.Contains(strings.Join(b.Lines, ""), "more removed lines") {
							hasNote = true
						} else if !b.Note && len(b.Lines) > 0 && strings.HasPrefix(b.Lines[0], "var (") {
							shown = len(b.Lines)
							hasRun = true
						}
					}
					if hasRun {
						runItems++
					}
					if hasNote {
						noteItems++
					}
				}
				return
			}
			if n, runs, notes := rows(); n != 10 || runs != 1 || notes != 1 {
				t.Fatalf("premise: %d rows painted across %d items, note in %d items; want 10 rows in 1 item and 1 note", n, runs, notes)
			}
			rl, body := w.ReviewList(), reviewBody(w)
			switch how {
			case "press":
				p, ok := rl.NotePoint(func(_ view.ItemID, _ uint64, text string) bool { return strings.Contains(text, "more removed lines") })
				if !ok {
					t.Fatal("premise: the note row is not painted")
				}
				click(s, port.Point{X: body.Min.X + p.X, Y: body.Min.Y + p.Y})
			case "key":
				placed := false
				for _, pi := range rl.PaintedItems() {
					ed := rl.EditorOf(pi.ID)
					vt, ok := rl.TextOrigin(pi.ID)
					if pi.Head || ed == nil || !ok {
						continue
					}
					_, lines := ed.PaintedRows()
					for _, ln := range lines {
						if ln.Line == 2 { // var z = 1: the run is right above it
							click(s, port.Point{X: body.Min.X + body.Dx()*0.6, Y: body.Min.Y + vt + ln.Y + 2})
							placed = true
						}
					}
				}
				if !placed {
					t.Fatal("premise: the line the run is above is not painted")
				}
				if !w.Run(s.h, CmdExcerptAbove) {
					t.Fatal("the key did nothing")
				}
			}
			s.settle()
			if n, runs, notes := rows(); n != 300 || runs != 1 || notes != 0 {
				t.Fatalf("after the %s: %d rows across %d items, note in %d items; want all 300 in 1 item and no note", how, n, runs, notes)
			}
			ed := rl.EditorOf(xcItemOf(t, rl, body).id)
			if _, painted := ed.PaintedRows(); len(painted) == 0 {
				t.Fatal("nothing painted after the reveal")
			}
		})
	}
}

// A 300-line deleted function next to a changed item paints its cut run (10
// rows) and "⋯ N more removed lines" note in exactly one item (its own, not
// the changed neighbour), and opening it reveals all 300 rows in that one item.
func TestRemovedMoreDeletedFuncNextToChangedItem(t *testing.T) {
	var gone strings.Builder
	gone.WriteString("func gone() {\n")
	for i := 1; i <= 298; i++ {
		fmt.Fprintf(&gone, "\t_ = %d\n", i)
	}
	gone.WriteString("}\n")
	base := "package demo\n\nfunc keep0() {}\n" + gone.String() + "func chg() int {\n\tx := 1\n\treturn x\n}\nfunc tail0() {}\n"
	now := "package demo\n\nfunc keep0() {}\nfunc chg() int {\n\tx := 2\n\treturn x\n}\nfunc tail0() {}\n"

	l, s := chgLoop(t, map[string]string{"demo.go": base}, map[string]string{"demo.go": now}, "demo.go")
	w := l.W
	s.until("the review", func() bool { return !w.Busy() && len(w.ReviewItems()) > 0 })
	s.settle()
	if got := len(w.ReviewItems()); got != 2 {
		t.Fatalf("premise: %d review items, want 2 (gone and chg)", got)
	}

	inspect := func() (goneShown, goneItems, noteItems int) {
		t.Helper()
		snap := w.rv.code.src.Current()
		for i := 0; i < snap.Len(); i++ {
			it := snap.Item(i)
			if it.Kind != view.TextWindow || it.Text == nil || it.Text.Window == nil {
				continue
			}
			win, ok := it.Text.Window(it.Text.Doc.Buf.Snapshot())
			if !ok {
				continue
			}
			var hasGone, hasNote bool
			for _, b := range win.Blocks {
				if b.Note && strings.Contains(strings.Join(b.Lines, ""), "more removed lines") {
					hasNote = true
				} else if !b.Note && len(b.Lines) > 0 && strings.HasPrefix(b.Lines[0], "func gone()") {
					goneShown = len(b.Lines)
					hasGone = true
				}
			}
			if hasGone {
				goneItems++
			}
			if hasNote {
				noteItems++
			}
		}
		return
	}

	if n, items, notes := inspect(); n != 10 || items != 1 || notes != 1 {
		t.Fatalf("initial: %d rows in %d items, note in %d items; want 10 rows in 1 item and note in 1 item", n, items, notes)
	}

	rl, body := w.ReviewList(), reviewBody(w)
	p, ok := rl.NotePoint(func(_ view.ItemID, _ uint64, text string) bool { return strings.Contains(text, "more removed lines") })
	if !ok {
		t.Fatal("premise: the note row is not painted")
	}
	click(s, port.Point{X: body.Min.X + p.X, Y: body.Min.Y + p.Y})
	s.settle()

	if n, items, notes := inspect(); n != 300 || items != 1 || notes != 0 {
		t.Fatalf("after press: %d rows in %d items, note in %d items; want 300 rows in 1 item and 0 notes", n, items, notes)
	}
}

// Companion to skipped TestRemovedMoreControl: 300 separate deleted top-level
// var declarations are 300 pure-deletion items, each painting only its own
// single removed row with no repetition and no "more removed lines" note.
func TestRemovedMoreSeparateDeclsPaintOneRowEach(t *testing.T) {
	var gone strings.Builder
	for i := 1; i <= 300; i++ {
		fmt.Fprintf(&gone, "var gone%d = %d\n", i, i)
	}
	base, now := "package demo\n\n"+gone.String()+"var z = 1\n", "package demo\n\nvar z = 1\n"

	l, s := chgLoop(t, map[string]string{"demo.go": base}, map[string]string{"demo.go": now}, "demo.go")
	w := l.W
	s.until("the review", func() bool { return !w.Busy() && len(w.ReviewItems()) > 0 })
	s.settle()
	if got := len(w.ReviewItems()); got != 300 {
		t.Fatalf("premise: %d review items, want 300", got)
	}

	snap := w.rv.code.src.Current()
	seen := map[string]int{}
	var textWindows, noteCount int
	for i := 0; i < snap.Len(); i++ {
		it := snap.Item(i)
		if it.Kind != view.TextWindow || it.Text == nil || it.Text.Window == nil {
			continue
		}
		win, ok := it.Text.Window(it.Text.Doc.Buf.Snapshot())
		if !ok {
			continue
		}
		textWindows++
		var itemRows int
		for _, b := range win.Blocks {
			if b.Note {
				noteCount++
				continue
			}
			for _, ln := range b.Lines {
				seen[strings.TrimSpace(ln)]++
				itemRows++
			}
		}
		if itemRows != 1 {
			t.Errorf("item %d painted %d removed rows, want 1", it.ID, itemRows)
		}
	}
	if textWindows != 300 {
		t.Fatalf("saw %d text windows, want 300", textWindows)
	}
	if noteCount != 0 {
		t.Errorf("saw %d cut-block notes, want 0", noteCount)
	}
	if len(seen) != 300 {
		t.Errorf("saw %d distinct removed lines, want 300", len(seen))
	}
	for i := 1; i <= 300; i++ {
		want := fmt.Sprintf("var gone%d = %d", i, i)
		if c := seen[want]; c != 1 {
			t.Errorf("%q painted %d times across 300 items, want 1", want, c)
		}
	}
}
