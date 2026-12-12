package serve

// rev-calib, promise 2 with two requests: gopls has one overlay a file, so
// a second request's feed can change the text the first is answered in.

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/index/lookup"
	"github.com/somefunprojects/kaagaz/index/lookup/lookupwire"
	"github.com/somefunprojects/kaagaz/index/workspace"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/ui"
	"github.com/somefunprojects/kaagaz/view"
	"github.com/somefunprojects/kaagaz/wire"
)

const revcalibTwins = "package p\n\nfunc (A) Helper() {}\nfunc (B) Helper() {}\n\ntype A struct{}\ntype B struct{}\n"

// revcalibGopls answers A.Helper in the text it holds when it answers: the
// overlay last fed, else the disk's. That is gopls's rule.
type revcalibGopls struct {
	entered, release chan struct{}
	overlay          map[string]string
}

func (g *revcalibGopls) Open(path string, _ int64, text string) error {
	g.overlay[path] = text
	return nil
}

func (g *revcalibGopls) Close(path string) error {
	delete(g.overlay, path)
	return nil
}

func (g *revcalibGopls) Definition(ctx context.Context, at lookup.Loc, _ *workspace.Snapshot) (lookup.Answer, error) {
	g.entered <- struct{}{}
	<-g.release
	b := filepath.Join(filepath.Dir(at.Path), "b.go")
	text, ok := g.overlay[b]
	if !ok {
		text = revcalibTwins
	}
	i := strings.Index(text, "(A) Helper")
	line := strings.Count(text[:i], "\n") + 1
	return lookup.Answer{Locs: []lookup.Loc{{Path: b, Line: line, Col: len("func (A) ") + 1}}}, nil
}

func (g *revcalibGopls) References(context.Context, lookup.Loc, *workspace.Snapshot) (lookup.Answer, error) {
	return lookup.Answer{}, lookup.ErrOff
}

// BIG, older, reproduced with stock gopls too: Fed is the first request's
// feed, though gopls answers in the overlay a later feed sent before the
// query (lookup/serve/serve.go, sync; index/lookup/finish.go, finish).
func TestZZRevcalibSecondRequestsFeedIsNotTheFirstsText(t *testing.T) {
	for _, second := range []bool{false, true} {
		name := map[bool]string{false: "control, one request", true: "dt search meanwhile"}[second]
		t.Run(name, func(t *testing.T) {
			r := revmapWindow(t, "a.go", map[string]string{"a.go": "package p\n\nvar u = A{}.Helper\n", "b.go": revcalibTwins})
			r.open("b.go")
			b := r.l.W.Document().Buf
			r.open("a.go")
			g := &revcalibGopls{entered: make(chan struct{}, 1), release: make(chan struct{}), overlay: map[string]string{}}
			ws, err := workspace.Open(context.Background(), r.top)
			if err != nil {
				t.Fatal(err)
			}
			f := &feed{bufs: ui.NewControl(r.l.W, wire.NewHub(nil)).Unsaved, ov: g, root: r.top}
			lk := lookupwire.New(lookup.New(ws, g), f.sync)
			r.l.W.SetDef(func(ctx context.Context, q ui.DefRequest) (wire.LookupResult, error) {
				return lk.DefAt(ctx, q.Path, q.Line, q.Col, q.Name)
			})
			r.ask("}.Helper")
			select {
			case <-g.entered:
			case <-time.After(15 * time.Second):
				t.Fatal("gopls never asked")
			}
			agent := func(a, z int, s string) {
				snap := b.Snapshot()
				cs, err := change.New(snap.Text().Len(), change.Replace{Start: a, End: z, Text: s})
				if err != nil {
					t.Fatal(err)
				}
				if _, err := b.Apply(buffer.Tx{Actor: view.Agent, Base: snap.Rev(), Changes: cs}); err != nil {
					t.Fatal(err)
				}
				r.frame()
			}
			agent(0, 0, "// agent\n")
			if second {
				if _, err := lk.Search(context.Background(), wire.SearchRequest{Pattern: "struct"}); err != nil {
					t.Fatal(err)
				}
			}
			agent(0, len("// agent\n"), "") // the agent takes it back
			close(g.release)
			msg := r.land()
			r.landed(msg, "b.go", "func (A) Helper")
		})
	}
}
