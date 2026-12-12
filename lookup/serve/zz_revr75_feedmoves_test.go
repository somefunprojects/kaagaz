package serve

// rev-r75, promise 2's other side and what must still be true (R72, two
// requests at once): a generation moves with the text gopls holds, not with
// the snapshot that carries it.

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/index/lookup"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/marker"
	"github.com/somefunprojects/kaagaz/wire"
)

func revr75Tall() string {
	return "package p\n\nvar u = A{}.Helper\n" + strings.Repeat("// line\n", 200)
}

// BIG, new: a marker (the scroll anchor, a comment, an excerpt) is published
// as a new snapshot of the same text; feed.update compares the pointers,
// sends again and raises the generation, so a scroll while cmd-B waits and
// any dt request forfeit the jump R72 keeps.
func TestZZRevR75ScrollForfeitsAPendingDefinition(t *testing.T) {
	for _, c := range []struct {
		name           string
		scroll, second bool
	}{
		{"control, a second request", false, true},
		{"control, a scroll", true, false},
		{"a scroll and a second request", true, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := revmapWindow(t, "a.go", map[string]string{
				"go.mod": "module example.com/p\n\ngo 1.21\n", "a.go": revr75Tall(), "b.go": revcalibTwins,
			})
			a := r.l.W.Document()
			r.put(a.Buf, "", "// typed\n")
			g := &r75Gopls{entered: make(chan struct{}, 1), release: make(chan struct{})}
			g.answer = func(g *r75Gopls, at lookup.Loc) lookup.Answer {
				text := g.text("b.go")
				i := strings.Index(text, "(A) Helper")
				return lookup.Answer{Locs: []lookup.Loc{{Path: filepath.Join(g.root, "b.go"), Line: strings.Count(text[:i], "\n") + 1, Col: len("func (A) ") + 1}}}
			}
			lk := r75Lookups(t, r, g)
			r.ask("}.Helper")
			select {
			case <-g.entered:
			case <-time.After(15 * time.Second):
				t.Fatal("gopls never asked")
			}
			was := a.Buf.Snapshot()
			if c.scroll {
				r.sf.Send(port.ScrollEvent{Pos: r.sf.CellCenter(5, 8), Delta: port.Point{Y: 420}})
				r.frame()
				r.frame()
			}
			if now := a.Buf.Snapshot(); now.Rev() != was.Rev() || now.Text().String() != was.Text().String() {
				t.Fatal("setup: the text moved")
			}
			if c.second {
				if _, err := lk.Search(context.Background(), wire.SearchRequest{Pattern: "struct"}); err != nil {
					t.Fatal(err)
				}
			}
			close(g.release)
			if msg := r.land(); !strings.HasPrefix(msg, "definition of Helper") {
				t.Fatalf("no text changed, only the scroll anchor: %q", msg)
			}
		})
	}
}

// BIG, new: the same at the other callers: dt refs is told the fed text
// changed when only a marker did.
func TestZZRevR75MarkerIsNotAChangedFeed(t *testing.T) {
	r := revmapWindow(t, "b.go", map[string]string{"go.mod": "module example.com/p\n\ngo 1.21\n", "b.go": revcalibTwins, "c.go": r75C})
	b := r.l.W.Document()
	r.put(b.Buf, "", "// typed\n")
	g := &r75Gopls{entered: make(chan struct{}, 1), release: make(chan struct{})}
	g.answer = func(g *r75Gopls, at lookup.Loc) lookup.Answer {
		return lookup.Answer{Locs: []lookup.Loc{{Path: filepath.Join(g.root, "c.go"), Line: 3, Col: 6}}}
	}
	lk := r75Lookups(t, r, g)
	done := make(chan wire.LookupResult, 1)
	go func() {
		v, err := lk.Refs(context.Background(), wire.SymbolRequest{Name: "other"})
		if err != nil {
			t.Error(err)
		}
		done <- v
	}()
	<-g.entered
	if _, err := b.Buf.AddMarker(marker.Spec{Start: 1, End: 1, Stick: marker.GrowsAfter}); err != nil {
		t.Fatal(err)
	}
	if _, err := lk.Search(context.Background(), wire.SearchRequest{Pattern: "func"}); err != nil {
		t.Fatal(err)
	}
	close(g.release)
	if v := <-done; v.Changed {
		t.Fatalf("nothing fed changed, yet dt is told it did: %q", v.Fallback)
	}
}
