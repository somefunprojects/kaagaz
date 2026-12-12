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

type r75NoSend struct{ *r75Gopls }

func (r75NoSend) Open(string, int64, string) error { return errors.New("refused") }

// A send the front refused was not fed: gopls read the disk, so neither the
// question's column nor the answer's line is the buffer's.
func TestR75ASendRefusedIsNotFed(t *testing.T) {
	for _, unsaved := range []string{"a.go", "b.go"} { // asked in, answered in
		t.Run(unsaved, func(t *testing.T) {
			r := revmapWindow(t, unsaved, map[string]string{"go.mod": "module example.com/p\n\ngo 1.21\n", "a.go": "package p\n\nvar u = A{}.Helper\n", "b.go": revcalibTwins})
			r.put(r.l.W.Document().Buf, "", "// typed\n")
			if unsaved != "a.go" {
				r.open("a.go")
			}
			ws, err := workspace.Open(context.Background(), r.top)
			if err != nil {
				t.Fatal(err)
			}
			g := &r75Gopls{root: r.top, overlay: map[string]string{}, answer: func(g *r75Gopls, at lookup.Loc) lookup.Answer {
				return lookup.Answer{Locs: []lookup.Loc{{Path: filepath.Join(g.root, "b.go"), Line: 3, Col: 10}}}
			}}
			f := &feed{bufs: ui.NewControl(r.l.W, wire.NewHub(nil)).Unsaved, ov: r75NoSend{g}, root: r.top}
			lk := lookupwire.NewFed(lookup.New(ws, g), f.update)
			r.l.W.SetDef(func(ctx context.Context, q ui.DefRequest) (wire.LookupResult, error) {
				return lk.DefAt(ctx, q.Path, q.Line, q.Col, q.Name)
			})
			r.ask("}.Helper")
			msg := ""
			r.until("the answer", func() bool {
				msg = r.l.W.Message()
				return strings.HasPrefix(msg, "not shown") || strings.HasPrefix(msg, "definition of")
			})
			if msg != "not shown: changed" || r.l.W.Summary().File != "a.go" {
				t.Fatalf("shown as counted in the buffer: %q", msg)
			}
		})
	}
}
