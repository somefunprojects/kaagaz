package view

import (
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/backend/textsurface"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/buffer"
)

func fableView(t *testing.T, text string, wrap, aside bool, cols, rows int) (*Document, *Editor, *textsurface.Surface, func()) {
	t.Helper()
	doc := NewDocument(text, buffer.Options{})
	t.Cleanup(doc.Close)
	ed := NewEditor(doc, port.FontSpec{Family: "Go Mono", Size: 14})
	ed.Wrap, ed.Aside = wrap, aside
	t.Cleanup(ed.Close)
	sf := textsurface.New(ed, textsurface.Options{Cols: cols, Rows: rows})
	now := time.Now().Add(time.Minute)
	frame := func() { now = now.Add(time.Second); sf.Frame(now) }
	sf.Send(port.FocusEvent{Focused: true})
	frame()
	return doc, ed, sf, frame
}

// Reviewer (fix-undo). R60a(2), hard requirement: no press sequence
// loops. tooSmall excuses a view with no text column (narrower than a
// character) or no row. A wrapping view one or two characters wide, two
// rows or more high, is not excused, and its rows are cut at the side
// (the wrap width has a floor wider than the view): the change's column is
// never inside the view's sides, markShown is never true, and every press
// is a first press for ever. Classed SMALL for the size (a text area 8 to
// 16 px wide), BIG by the ruling's letter.
func TestZZFableUndoNarrowWrappedViewLoops(t *testing.T) {
	for _, cols := range []int{8, 9} {
		for _, rows := range []int{3, 4, 8} {
			doc, ed, sf, frame := fableView(t, rev3Lines(100), true, true, cols, rows)
			at := doc.Buf.Snapshot().Text().LineStart(40)
			ed.SelectRange(sf, at+3, at+3)
			sf.Type("XYZ")
			frame()
			ed.SelectRange(sf, 0, 0)
			frame()
			press := 1
			for ; press <= 6; press++ {
				sf.Send(cmdZ(false))
				for range 4 {
					frame()
				}
				if !strings.Contains(doc.Buf.Snapshot().Text().String(), "XYZ") {
					break
				}
			}
			if press > 2 {
				t.Errorf("%d columns, %d rows, wrapped: not undone after %d presses with no person's event between (pending %v, %q)", cols, rows, press-1, ed.UndoPending(), ed.Message())
			}
		}
	}
}
