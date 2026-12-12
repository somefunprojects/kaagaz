package ui

// Fresh review of R103 Stage 0 part 3 (7d29c99e), promise 3: scroll and
// caret never jump when a file's rows change height above or below the
// viewport. Attacked past the builder's 50 lines: a file above grows by
// 1000 lines and shrinks back, in a pane narrow enough that every line
// wraps; a file below grows by 1000; the caret's own file gets lines
// inserted above the caret's line (its item where it is).

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/view"
)

func TestZZRevInplaceScrollHold1000Rows(t *testing.T) {
	for _, width := range []float32{1200, 260} {
		t.Run(fmt.Sprint(width), func(t *testing.T) {
			g, sc := inplaceRig(t, 60)
			g.size.X = width
			g.rest()
			heads := g.w.codeHeads()
			itB := g.w.ReviewComposite().ItemOf(heads[39])
			numOf := func(c reviewdoc.ContentID) int {
				hd, _ := g.w.ReviewComposite().Head(c)
				for i, h := range g.w.codeHeads() {
					if h == hd {
						return i + 1
					}
				}
				t.Fatal("no head")
				return 0
			}
			if err := g.w.CodeReveal(40); err != nil {
				t.Fatal(err)
			}
			g.rest()
			r := g.w.reviewRect()
			g.w.Event(g.h, port.ScrollEvent{Pos: port.Point{X: (r.Min.X + r.Max.X) / 2, Y: (r.Min.Y + r.Max.Y) / 2}, Delta: port.Point{Y: -120}, Precise: true})
			g.rest()
			y0, ok := g.w.CodeMarkPoint(numOf(itB.Content))
			if !ok { // under the pinned file header (view/listpin.go): B's head just below it, the anchor above it
				g.w.ReviewList().ScrollToItem(heads[39])
				g.rest()
				y0, ok = g.w.CodeMarkPoint(numOf(itB.Content))
			}
			if !ok {
				t.Fatal("premise: B's head on screen")
			}
			l := g.w.ReviewList()
			idB := g.w.ReviewComposite().Texts(itB.Content)[0]
			l.FocusItem(paneHost{g.h}, idB)
			g.frame()
			caret := func() (view.ItemID, int) {
				id, _ := l.Focused()
				if e := l.EditorOf(id); e != nil {
					a, _ := e.Selection()
					return id, a
				}
				return id, -1
			}
			id0, c0 := caret()
			if id0 != idB {
				t.Fatalf("premise: the caret in B's text")
			}
			check := func(what string) {
				t.Helper()
				g.rest()
				y, ok := g.w.CodeMarkPoint(numOf(itB.Content))
				if !ok || y.Y != y0.Y {
					t.Errorf("%s: B's head moved on the screen: y %v → %v (on screen %v; built whole: %v %q)", what, y0.Y, y.Y, ok, g.w.codeBuilding(), g.w.rv.code.src.Refusal())
				}
				if id, c := caret(); id != id0 || c != c0 {
					t.Errorf("%s: the caret moved: item %d at %d → item %d at %d", what, id0, c0, id, c)
				}
			}
			edit := func(c reviewdoc.ContentID, lines int) {
				it, _ := g.w.rv.shown.Item(c)
				rel := it.NewPath
				text := gfile(filepath.Dir(rel), rel, 2, 8, 0) + gfunc("F00002", lines, 1, rel)
				if err := os.WriteFile(filepath.Join(sc.root, rel), []byte(text), 0o644); err != nil {
					t.Fatal(err)
				}
				g.w.reviewDirty.Store(true)
				g.frame()
				g.awaitLoad()
				g.frame()
			}
			above := g.w.ReviewComposite().ItemOf(g.w.codeHeads()[9]).NewPath
			below := g.w.ReviewComposite().ItemOf(g.w.codeHeads()[49]).NewPath
			itemOf := func(rel string) reviewdoc.ContentID {
				for _, it := range g.w.rv.shown.Items {
					if it.NewPath == rel {
						return it.Content
					}
				}
				t.Fatalf("%s has no item", rel)
				return reviewdoc.ContentID{}
			}
			edit(itemOf(above), 1008)
			check("a file above grew by 1000 lines")
			edit(itemOf(above), 8)
			check("a file above shrank by 1000 lines")
			edit(itemOf(below), 1008)
			check("a file below grew by 1000 lines")
		})
	}
}
