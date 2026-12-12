package reviewcomp

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/backend/textsurface"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/view"
)

// windowsOf is the windows of the snapshot's excerpts of doc, in order.
func windowsOf(snap *Snapshot, doc *view.Document) []view.Window {
	var ws []view.Window
	for i := 0; i < snap.Len(); i++ {
		it := snap.Item(i)
		if it.Kind == view.TextWindow && it.Text != nil && it.Text.Doc == doc && it.Text.Window != nil {
			if w, ok := it.Text.Window(doc.Buf.Snapshot()); ok {
				ws = append(ws, view.Window{First: w.First, Last: w.Last})
			}
		}
	}
	return ws
}

// itemAtLine is the excerpt of doc whose window holds line, at the head.
func itemAtLine(snap *Snapshot, doc *view.Document, line int) (view.ItemID, bool) {
	for i := 0; i < snap.Len(); i++ {
		it := snap.Item(i)
		if it.Kind == view.TextWindow && it.Text != nil && it.Text.Doc == doc && it.Text.Window != nil {
			if w, ok := it.Text.Window(doc.Buf.Snapshot()); ok && w.First <= line && line <= w.Last {
				return it.ID, true
			}
		}
	}
	return 0, false
}

func gridRowOf(g *textsurface.Grid, needle string) int {
	for r := 0; r < g.Rows; r++ {
		if strings.Contains(g.RowText(r), needle) {
			return r
		}
	}
	return -1
}

// TestReloadExcerptIsAFreshBuilds: after a file reloads in the review, its
// excerpts are exactly what a fresh build of that file shows (default
// counts around the review's changes), whatever order the buffer's merge of
// the agent's write and the review's rebuild land in, and whatever the old
// excerpt showed. On screen, the line the caret is on stays on its row.
func TestReloadExcerptIsAFreshBuilds(t *testing.T) {
	const n = 200
	base := fisLines(n, nil)
	// the review's changes: lines 20, 60, 100, 140, 180, each an excerpt
	at1 := map[int]string{20: "C020", 60: "C060", 100: "C100", 140: "C140", 180: "C180"}
	with := func(extra map[int]string) string {
		m := map[int]string{}
		for k, v := range at1 {
			m[k] = v
		}
		for k, v := range extra {
			m[k] = v
		}
		return fisLines(n, m)
	}
	v1 := with(nil)
	edits := map[string]string{
		// the focused item grows below (as an agent appends to a part)
		"grow": with(map[int]string{101: "D101", 102: "D102"}),
		// the focused item grows above, lines inserted before it
		"insert": strings.Replace(v1, "l099\nC100\n", "l099\nNEW1\nNEW2\nC100\n", 1),
		// the lines before the focus are deleted: the item changes
		"delete": strings.Replace(v1, "l097\nl098\nl099\n", "", 1),
		// the item above the focus grows
		"above": with(map[int]string{61: "D061", 62: "D062"}),
		// only a far item changes: the focused one is the same
		"far": with(map[int]string{181: "D181"}),
	}
	type step int
	const (
		merge    step = iota // the open buffer takes in the agent's write
		buildNew             // the review read the write and builds
		buildOld             // a build of the review read before the write
	)
	orders := map[string][]step{
		"merge,build":             {merge, buildNew},
		"build,merge,build":       {buildNew, merge, buildNew},
		"merge,buildold,build":    {merge, buildOld, buildNew},
		"merge,build,build":       {merge, buildNew, buildNew},
		"build,build,merge,build": {buildNew, buildNew, merge, buildNew},
	}
	fresh := func(t *testing.T, v2 string) []view.Window {
		path := filepath.Join(t.TempDir(), "a.txt")
		vd := openFile(t, path, v2)
		src := New(&memBuffers{docs: map[string]*view.Document{"a.txt": vd}})
		t.Cleanup(src.Close)
		return windowsOf(src.Update(reviewOf(t, "a.txt", base, v2), Options{}), vd)
	}
	for en, v2 := range edits {
		want := fresh(t, v2)
		if len(want) == 0 {
			t.Fatalf("%s: a fresh build shows no excerpt", en)
		}
		for on, order := range orders {
			t.Run(en+"/"+on, func(t *testing.T) {
				path := filepath.Join(t.TempDir(), "a.txt")
				vd := openFile(t, path, v1)
				src := New(&memBuffers{docs: map[string]*view.Document{"a.txt": vd}})
				t.Cleanup(src.Close)
				rv1, rv2 := reviewOf(t, "a.txt", base, v1), reviewOf(t, "a.txt", base, v2)
				snap := src.Update(rv1, Options{})

				l := view.NewList(src, port.FontSpec{Family: "Go Mono", Weight: 400, Size: 14})
				t.Cleanup(l.Close)
				sf := textsurface.New(l, textsurface.Options{Cols: 80, Rows: 16})
				sf.Send(port.FocusEvent{Focused: true})
				now := time.Unix(1_000_000, 0)
				frame := func() { // as the pane does (R115: nothing is noted of what it painted)
					now = now.Add(time.Second)
					sf.Frame(now)
				}
				frame()
				id, ok := itemAtLine(snap, vd, 100)
				if !ok {
					t.Fatal("premise: no excerpt holds line 100")
				}
				l.ScrollToItemAt(id, 0)
				frame()
				l.FocusItem(sf, id)
				frame()
				l.EditorOf(id).SelectRange(sf, vd.Buf.Snapshot().Text().LineStart(100), vd.Buf.Snapshot().Text().LineStart(100))
				frame()
				frame()
				row := gridRowOf(sf.Grid(), "C100")
				if row < 0 {
					t.Fatalf("premise: line 100 is not on screen:\n%s", sf.Dump())
				}
				for _, s := range order {
					switch s {
					case merge:
						writeAndReload(t, vd, path, v2)
					case buildNew, buildOld:
						rv := rv2
						if s == buildOld {
							rv = rv1
						}
						// as the pane does: the reader's row goes into the
						// build (ui refreshCode), the caret's line is held
						// at its end (stepCode)
						var o Options
						o.Reader, _ = l.ReaderRow()
						src.Update(rv, o)
						l.HoldCaret()
					}
					frame()
					frame()
				}
				got := windowsOf(src.Current(), vd)
				if fmt.Sprint(got) != fmt.Sprint(want) {
					t.Errorf("excerpts after the reload %v, a fresh build's %v", got, want)
				}
				// A build of the review that read the write before the buffer
				// took it in shows the changed item as a read-only copy: the
				// caret's excerpt leaves, and the List keeps the next item of
				// the old order at the top, not the copy in its place (the
				// line goes off screen; as before the painted window went).
				// Not this test's promise: the row is checked where the item
				// stays an excerpt.
				viaCopy := en != "far" && en != "above" && order[0] == buildNew
				if r := gridRowOf(sf.Grid(), "C100"); r != row && !viaCopy {
					t.Errorf("the caret's line C100 moved from row %d to %d:\n%s", row, r, sf.Dump())
				}
			})
		}
	}
}
