package serve

// rev-r75's feed findings, attacked: what republishes a buffer's snapshot
// without another text is no move; another text is one, also taken back.

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/index/lookup"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/marker"
	"github.com/somefunprojects/kaagaz/view"
	"github.com/somefunprojects/kaagaz/wire"
)

func TestR75OnlyAnotherTextIsAMove(t *testing.T) {
	type world struct {
		r  *revmapWin
		lk interface {
			wire.Lookups
		}
		a, c *view.Document
	}
	none := func(*world) {}
	search := func(w *world) {
		if _, err := w.lk.Search(context.Background(), wire.SearchRequest{Pattern: "func"}); err != nil {
			w.r.t.Fatal(err)
		}
	}
	scroll := func(w *world) {
		w.r.sf.Send(port.ScrollEvent{Pos: w.r.sf.CellCenter(5, 8), Delta: port.Point{Y: 420}})
		w.r.frame()
		w.r.frame()
	}
	mark := func(w *world, d *view.Document, a, z int) {
		if _, err := d.Buf.AddMarker(marker.Spec{Start: a, End: z, Stick: marker.GrowsAfter}); err != nil {
			w.r.t.Fatal(err)
		}
	}
	edit := func(w *world) { w.r.put(w.c.Buf, "", "// agent\n") }
	undo := func(w *world) { w.r.put(w.c.Buf, "// agent\n", "") }
	for _, c := range []struct {
		name     string
		do, then func(w *world) // before and after the second request
		moves    bool
	}{
		{"nothing", none, none, false},
		{"scroll", scroll, none, false},
		{"scroll twice, a request between", scroll, scroll, false},
		{"selection", func(w *world) { w.r.l.W.FileEditor().SelectRange(w.r.sf, 2, 30) }, none, false},
		{"caret", func(w *world) { w.r.l.W.FileEditor().SelectRange(w.r.sf, 40, 40); w.r.frame() }, none, false},
		{"a marker in the file asked", func(w *world) { mark(w, w.a, 1, 1) }, none, false},
		{"a decoration's range in another", func(w *world) { mark(w, w.c, 3, 12) }, none, false},
		{"pointer", func(w *world) {
			p := w.r.sf.CellCenter(5, 8)
			w.r.sf.Send(port.PointerEvent{Kind: port.PointerPress, Pos: p, Clicks: 1}, port.PointerEvent{Kind: port.PointerRelease, Pos: p})
			w.r.frame()
		}, none, false},
		{"edit and undo to the same text", func(w *world) { edit(w); undo(w) }, none, false},
		{"input before the next frame", func(w *world) {
			w.r.sf.Send(port.ScrollEvent{Pos: w.r.sf.CellCenter(5, 8), Delta: port.Point{Y: 200}})
		}, none, false},
		{"an edit fed", edit, none, true},
		{"an edit fed, then undone", edit, undo, true},
		{"an edit fed, undone and fed again", edit, func(w *world) { undo(w); search(w) }, true},
	} {
		for _, n := range []int{1, 2} { // requests meanwhile
			for _, refs := range []bool{false, true} {
				t.Run(c.name+"/"+strings.Repeat("+request", n)+map[bool]string{false: "/cmd-B", true: "/dt refs"}[refs], func(t *testing.T) {
					r := revmapWindow(t, "c.go", map[string]string{
						"go.mod": "module example.com/p\n\ngo 1.21\n", "a.go": revr75Tall(), "b.go": revcalibTwins, "c.go": r75C,
						"d.go": "package p\n\nfunc lone() {}\n", // dt refs': in a saved file, or gopls is not asked (R67a)
					})
					w := &world{r: r, c: r.l.W.Document()}
					r.put(w.c.Buf, "", "// typed\n")
					r.open("a.go")
					w.a = r.l.W.Document()
					r.put(w.a.Buf, "", "// typed\n")
					g := &r75Gopls{entered: make(chan struct{}, 1), release: make(chan struct{})}
					g.answer = func(g *r75Gopls, at lookup.Loc) lookup.Answer {
						return lookup.Answer{Locs: []lookup.Loc{{Path: filepath.Join(g.root, "b.go"), Line: 3, Col: 10}}}
					}
					w.lk = r75Lookups(t, r, g)
					done := make(chan wire.LookupResult, 1)
					if refs {
						go func() {
							v, err := w.lk.Refs(context.Background(), wire.SymbolRequest{Name: "lone"})
							if err != nil {
								t.Error(err)
							}
							done <- v
						}()
					} else {
						r.ask("}.Helper")
					}
					select {
					case <-g.entered:
					case <-time.After(15 * time.Second):
						t.Fatal("gopls never asked")
					}
					c.do(w)
					for range n {
						search(w)
					}
					c.then(w)
					close(g.release)
					if refs {
						if v := <-done; v.Changed != c.moves {
							t.Fatalf("changed %v, want %v: %q", v.Changed, c.moves, v.Fallback)
						}
						return
					}
					msg := r.land()
					if landed := strings.HasPrefix(msg, "definition of Helper"); landed == c.moves {
						t.Fatalf("a move %v, and said %q", c.moves, msg)
					}
				})
			}
		}
	}
}
