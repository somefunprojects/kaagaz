package view

import (
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/buffer"
)

// Attack 5: excerpt zoom mid-walk, unzoom, then zoom again.
// measureWraps (view/listwrap.go:177-179) drops wk.redo ranges outside
// [first, last] when the window shrinks without adjusting wk.from/wk.next.
// Unzooming while wk.redo still holds [64, 149] discards those lines while
// leaving wk.from = 0, so zooming back out skips lines 64..149 forever.
func TestZZHyd2FisWrapWalkExcerptZoomMidWalk(t *testing.T) {
	const lines = 300
	long := strings.Repeat("word ", 40)
	doc := NewDocument(strings.Repeat(long+"\n", lines), buffer.Options{})
	t.Cleanup(doc.Close)
	win := Window{First: 150, Last: 170}
	items := []Item{
		{ID: 1, Kind: TextWindow, EstLines: 21, Text: &TextItem{
			Doc: doc,
			Window: func(*buffer.Snapshot) (Window, bool) {
				return win, true
			},
		}},
		{ID: 2, Kind: TextWindow, EstLines: 1, Text: &TextItem{Doc: NewDocument("tail\n", buffer.Options{})}},
	}
	l := NewList(&lazyPerfSource{items: items}, port.FontSpec{Size: 13})
	l.Wrap = true
	h := &nopHost{}
	sh := fakeShaper{W: 8}
	now := time.Date(2026, 11, 27, 12, 0, 0, 0, time.UTC)
	frame := func() {
		l.Frame(h, port.FrameInfo{Now: now, Size: port.Point{X: 400, Y: 200}, Scale: 1}, &recCanvas{}, sh)
	}
	frame() // finishes 150..170

	// Zoom to whole file (0..299)
	win = Window{First: 0, Last: lines - 1}
	l.Rewindow()
	frame() // mid-walk: lays out 0..63, leaves [64, 149] in wk.redo

	// Unzoom mid-walk back to [150..170]
	win = Window{First: 150, Last: 170}
	l.Rewindow()
	frame()
	for n := 0; l.LaneSettling(); n++ {
		if n > 200 {
			t.Fatalf("still settling after unzoom (%d frames)", n)
		}
		frame()
	}

	// Zoom again to whole file and wait to settle
	win = Window{First: 0, Last: lines - 1}
	l.Rewindow()
	frame()
	for n := 0; l.LaneSettling(); n++ {
		if n > 200 {
			t.Fatalf("still settling after second zoom (%d frames)", n)
		}
		frame()
	}

	got := l.heights.prefix(1)
	ed := l.EditorOf(1)
	for i := 0; i < lines; i++ {
		ed.ln(i)
	}
	frame()
	if want := l.heights.prefix(1); got != want {
		t.Fatalf("settled height %v != laid-out height %v", got.Px(), want.Px())
	}
}
