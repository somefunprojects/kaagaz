package mbuf

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/backend/textsurface"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/view"
)

func r110ListBars(g *textsurface.Grid, col port.Color) int {
	n := 0
	for r := 0; r < g.Rows; r++ {
		for c := 0; c < g.Cols; c++ {
			for _, m := range g.At(r, c).Marks {
				if m.Kind == textsurface.MarkBar && m.Color == col {
					n++
					break
				}
			}
		}
	}
	return n
}

// Replaces retired TestZZFableUndoEnteredFileSecondPressUndoes under R110:
// in a file entered whole from a wrapping multibuffer, typing at line 28,
// wheeling back to the top, and pressing cmd-Z once undoes immediately and
// scrolls all the way to line 28 (never stopping short on estimated wrapped
// heights) with its join mark visible.
func TestR110EnteredFileWrappedScrollsToUndo(t *testing.T) {
	v := fableEntered(t, 39, 11)
	_, ed := v.l.Focused()
	if ed == nil {
		t.Fatal("setup: no editor has the keys")
	}
	tx := v.d.docs["f1"].Buf.Snapshot().Text()
	at := tx.LineStart(27) + 7
	ed.SelectRange(v.sf, at, at)
	for range 12 {
		v.frame()
	}
	v.sf.Type("BBB ")
	for range 12 {
		v.frame()
	}
	for range 40 {
		v.sf.Send(port.ScrollEvent{Delta: port.Point{Y: -400}, Pos: port.Point{X: 10, Y: 5}})
		v.frame()
	}
	if strings.Contains(v.sf.Dump(), "BBB") || !strings.Contains(v.sf.Dump(), "f1 line 1 ") {
		t.Fatalf("setup: not wheeled to the top:\n%s", v.sf.Dump())
	}

	v.sf.Send(key(false))
	for range 4 {
		v.frame()
	}
	if strings.Contains(v.text("f1"), "BBB ") {
		t.Fatal("first cmd-Z did not undo BBB")
	}
	if !strings.Contains(v.sf.Dump(), "f1 line 28") {
		t.Fatalf("undo did not scroll all the way to line 28 in wrapped entered file:\n%s", v.sf.Dump())
	}
	if n := r110ListBars(v.sf.Grid(), v.l.Theme.Removed); n == 0 {
		t.Fatalf("no join mark painted at line 28 after undo:\n%s", v.sf.Dump())
	}
}

// Replaces the removed-excerpt half of retired
// TestZZNeonR94S2FoldedOrReplacedBeforeThirdPressDoesNotUndo under R110:
// when the excerpt where an edit was made is removed while another excerpt
// of the same file remains in the multibuffer, one cmd-Z either grows the
// sibling excerpt via Reveal (when within Step) or enters the file whole
// via EnterFile (when farther), undoes immediately, scrolls to line 5, and
// paints the join mark.
func TestR110RemovedExcerptUndoRevealsInSibling(t *testing.T) {
	for _, tc := range []struct {
		name      string
		sibFrom   int
		sibTo     int
		enterFile bool
	}{
		{"nearby sibling grows via Reveal", 7, 14, false},
		{"far sibling enters file via EnterFile", 24, 30, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			texts := map[string]string{}
			var es []Entry
			var files []string
			for i := range 3 {
				f := fmt.Sprintf("f%d", i)
				var b strings.Builder
				for j := 1; j <= 40; j++ {
					fmt.Fprintf(&b, "%s line %d\n", f, j)
				}
				texts[f], files = b.String(), append(files, f)
				es = append(es,
					Entry{Key: "h" + f, Head: &view.HeadRow{Kind: view.HeadFile, Cells: []view.HeadCell{{Role: view.CellPath, Text: f}}}, Of: "c" + f},
					code("c"+f, f, 2, 10),
				)
			}
			es = append(es,
				Entry{Key: "hf1b", Head: &view.HeadRow{Kind: view.HeadFile, Cells: []view.HeadCell{{Role: view.CellPath, Text: "f1:sib"}}}, Of: "cf1b"},
				code("cf1b", "f1", tc.sibFrom, tc.sibTo),
			)
			v := &revView{t: t, d: newDisk(texts), now: time.Unix(1_000_000, 0), files: files}
			v.m = New(v.d)
			t.Cleanup(v.m.Close)
			v.m.Set(es)
			v.l = view.NewList(v.m, font)
			t.Cleanup(v.l.Close)
			v.l.ViewUndo, v.l.KeepCaret = true, true
			if tc.enterFile {
				v.l.EnterFile = func(_ port.Host, id view.ItemID) bool {
					_, ok := v.m.Enter(id)
					return ok
				}
			}
			v.sf = textsurface.New(v.l, textsurface.Options{Cols: 60, Rows: 12})
			v.sf.Send(port.FocusEvent{Focused: true})
			v.m.Rebuild()
			v.frame()
			v.frame()

			v.typeAt("f1", 5, "AAA ")
			// Drop hf1/cf1, keeping hf1b/cf1b.
			var next []Entry
			for _, e := range es {
				if e.Key != "hf1" && e.Key != "cf1" {
					next = append(next, e)
				}
			}
			v.m.Set(next)
			v.m.Rebuild()
			v.l.FocusItem(v.sf, v.item("f0"))
			v.frame()
			v.frame()

			v.sf.Send(key(false))
			v.frame()
			v.frame()
			if strings.Contains(v.text("f1"), "AAA ") {
				t.Fatal("first cmd-Z did not undo AAA after its excerpt was removed")
			}
			if !strings.Contains(v.sf.Dump(), "f1 line 6") {
				t.Fatalf("remaining excerpt/entered file did not reveal and scroll to f1 line 6:\n%s", v.sf.Dump())
			}
			if n := r110ListBars(v.sf.Grid(), v.l.Theme.Removed); n == 0 {
				t.Fatalf("no join mark painted at f1 line 6 after undo:\n%s", v.sf.Dump())
			}
		})
	}
}
