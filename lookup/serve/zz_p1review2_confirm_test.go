package serve

import (
	"context"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/somefunprojects/kaagaz/index/lookup"
	"github.com/somefunprojects/kaagaz/index/lookup/lookupwire"
	"github.com/somefunprojects/kaagaz/index/workspace"
	"github.com/somefunprojects/kaagaz/ui"
	"github.com/somefunprojects/kaagaz/wire"
)

type confirmFailLS struct {
	top   string
	mode  string // "crash" or "dropped"
	calls atomic.Int32
}

func (g *confirmFailLS) Definition(_ context.Context, _ lookup.Loc, _ *workspace.Snapshot) (lookup.Answer, error) {
	n := g.calls.Add(1)
	hit := lookup.Loc{Path: filepath.Join(g.top, "b.go"), Line: 3, Col: 6}
	if n <= 2 { // call 1: warmup walk; call 2: leg 1 fast
		return lookup.Answer{Locs: []lookup.Loc{hit}}, nil
	}
	if g.mode == "crash" {
		return lookup.Answer{}, &lookup.RetryError{Reason: "crashed"}
	}
	// "dropped": hit in a gitignored file -> Dropped=1, Hits=nil, Outside=0.
	return lookup.Answer{Locs: []lookup.Loc{{Path: filepath.Join(g.top, "ignored.go"), Line: 3, Col: 6}}}, nil
}

func (*confirmFailLS) References(context.Context, lookup.Loc, *workspace.Snapshot) (lookup.Answer, error) {
	return lookup.Answer{}, lookup.ErrOff
}

// TestZZP1Review2ConfirmFallbackDoesNotReportNoDefinition reproduces the false
// "no definition found" message in service.LookupFast + ui/defconfirm.go
// (index/lookup/service.go:168-172, ui/defconfirm.go:117-118): when confirm's
// re-ask fails with a gopls refusal/fallback (e.g. crashed, timed out / not
// ready, ErrElsewhere, RPC error) or drops the hit (e.g. gitignored file,
// Dropped=1, Hits=nil), askGopls returns (Result{Hits: nil, Fallback/Dropped}, nil),
// service.go:169 skips its guard because len(again.Hits) == 0, and
// ui/defconfirm.go:117 prints "Stale · Helper · no definition found for Helper"
// instead of why confirm failed or dropped the hit.
func TestZZP1Review2ConfirmFallbackDoesNotReportNoDefinition(t *testing.T) {
	for _, tc := range []struct {
		name string
		mode string
	}{
		{"gopls crashed on confirm re-ask", "crash"},
		{"hit dropped in gitignored file on confirm re-ask", "dropped"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := revmapWindow(t, "a.go", map[string]string{
				".gitignore": "ignored.go\n",
				"ignored.go": afDef,
				"a.go":       afUse,
				"b.go":       afDef,
				"c.go":       "package p\n\n// v1\n",
			})
			ws, err := workspace.Open(context.Background(), r.top)
			if err != nil {
				t.Fatal(err)
			}
			ls := &confirmFailLS{top: r.top, mode: tc.mode}
			f := &feed{bufs: ui.NewControl(r.l.W, wire.NewHub(nil)).Unsaved, ov: &fakeOv{}, root: r.top}
			lk := lookupwire.New(lookup.New(ws, ls), f.sync).(lookupwire.Fast)
			r.l.W.SetDefFast(defFastFunc(lk, context.Background()))

			// Warmup (establishes Last).
			r.def()
			// Modify c.go on disk so confirm walks and re-asks gopls.
			r.disk("c.go", "package p\n\n// v2\n")
			msg := r.def()
			if !strings.Contains(msg, "Stale") {
				t.Fatalf("expected Stale mark, got %q", msg)
			}
			if strings.Contains(msg, "no definition found") {
				t.Fatalf("confirm %s falsely reported 'no definition found': strip=%q", tc.mode, msg)
			}
		})
	}
}
