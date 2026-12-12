package serve

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/index/lookup"
	"github.com/somefunprojects/kaagaz/index/lookup/lookupwire"
	"github.com/somefunprojects/kaagaz/index/workspace"
	"github.com/somefunprojects/kaagaz/ui"
	"github.com/somefunprojects/kaagaz/wire"
)

// revr75RefuseOne is the front's answer to a buffer whose directory is gone:
// every send of that one file is refused, every other is taken.
type revr75RefuseOne struct {
	*r75Gopls
	path string
}

func (o revr75RefuseOne) Open(p string, v int64, text string) error {
	if p == o.path {
		return errors.New("no such directory")
	}
	return o.r75Gopls.Open(p, v, text)
}

// New: a send that stays refused changes nothing gopls holds, yet it raises
// the generation at every request, so any two at once drop the first.
func TestZZRevR75RefusedSendIsNotAMove(t *testing.T) {
	r := revmapWindow(t, "c.go", map[string]string{
		"go.mod": "module example.com/p\n\ngo 1.21\n", "a.go": "package p\n\nvar u = A{}.Helper\n", "b.go": revcalibTwins, "c.go": r75C,
	})
	r.put(r.l.W.Document().Buf, "", "// typed\n")
	r.open("a.go")
	ws, err := workspace.Open(context.Background(), r.top)
	if err != nil {
		t.Fatal(err)
	}
	g := &r75Gopls{root: r.top, overlay: map[string]string{}, entered: make(chan struct{}, 1), release: make(chan struct{})}
	g.answer = func(g *r75Gopls, at lookup.Loc) lookup.Answer {
		text := g.text("b.go")
		i := strings.Index(text, "(A) Helper")
		return lookup.Answer{Locs: []lookup.Loc{{Path: filepath.Join(g.root, "b.go"), Line: strings.Count(text[:i], "\n") + 1, Col: len("func (A) ") + 1}}}
	}
	f := &feed{bufs: ui.NewControl(r.l.W, wire.NewHub(nil)).Unsaved, ov: revr75RefuseOne{g, filepath.Join(r.top, "c.go")}, root: r.top}
	lk := lookupwire.NewFed(lookup.New(ws, g), f.update)
	r.l.W.SetDef(func(ctx context.Context, q ui.DefRequest) (wire.LookupResult, error) {
		return lk.DefAt(ctx, q.Path, q.Line, q.Col, q.Name)
	})
	r.ask("}.Helper")
	<-g.entered
	if _, err := lk.Search(context.Background(), wire.SearchRequest{Pattern: "func"}); err != nil {
		t.Fatal(err)
	}
	close(g.release)
	if msg := r.land(); !strings.HasPrefix(msg, "definition of Helper") {
		t.Fatalf("gopls held the same texts throughout: %q", msg)
	}
}
