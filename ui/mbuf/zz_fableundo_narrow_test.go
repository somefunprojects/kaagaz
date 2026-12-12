package mbuf

import (
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/backend/textsurface"
	"github.com/somefunprojects/kaagaz/port"
)

// Reviewer (fix-undo). R60a(2): no press sequence loops.
// view/DECISIONS.md says TestListUndoNeverLoops covers "views under a row
// high or narrower than the gutter"; it runs at 80 columns only. A wrapping
// multibuffer (ui sets List.Wrap) 9 columns wide or less (no text column,
// or one or two: a side dragged nearly shut) never paints the change's
// column inside its sides, an item's editor is never "too small"
// (tooSmall excuses only a view of its own), so markShown is never true
// and cmd-Z says "press again" for ever. SMALL for the size, BIG by the
// ruling's letter.
func TestZZFableUndoNarrowWrappedListLoops(t *testing.T) {
	for _, cols := range []int{5, 9} {
		v := fableEntered(t, 80, 12)
		v.m.Back()
		for range 3 {
			v.frame()
		}
		id := v.item("f3")
		v.l.FocusItem(v.sf, id)
		v.frame()
		doc := v.d.docs["f3"]
		at := doc.Buf.Snapshot().Text().LineStart(3) + 3
		v.l.EditorOf(id).SelectRange(v.sf, at, at)
		v.sf.Type("BBB ")
		v.frame()
		v.sf = textsurface.New(v.l, textsurface.Options{Cols: cols, Rows: 8}) // the side is dragged narrow
		v.sf.Send(port.FocusEvent{Focused: true})
		for range 6 {
			v.frame()
		}
		press := 1
		for ; press <= 6; press++ {
			v.sf.Send(key(false))
			for range 12 {
				v.frame()
			}
			if !strings.Contains(v.text("f3"), "BBB ") {
				break
			}
		}
		if press > 2 {
			t.Errorf("%d columns, wrapped: not undone after %d presses with no person's event between (pending %v)", cols, press-1, v.l.UndoPending())
		}
	}
}
