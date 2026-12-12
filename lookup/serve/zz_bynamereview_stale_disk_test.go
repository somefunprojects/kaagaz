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

// notRunningThenReadyLS is gopls not started yet: DefinitionAsIs reports
// "gopls not running" until Definition has been called once (simulating gopls
// starting on the first walk/confirm), after which it answers hit.
type notRunningThenReadyLS struct {
	top   string
	line  int
	asked atomic.Int32
}

func (g *notRunningThenReadyLS) Definition(_ context.Context, _ lookup.Loc, _ *workspace.Snapshot) (lookup.Answer, error) {
	g.asked.Add(1)
	return lookup.Answer{Locs: []lookup.Loc{{Path: filepath.Join(g.top, "b.go"), Line: g.line, Col: 6}}}, nil
}

func (g *notRunningThenReadyLS) DefinitionAsIs(ctx context.Context, at lookup.Loc, snap *workspace.Snapshot) (lookup.Answer, error) {
	if g.asked.Load() == 0 {
		return lookup.Answer{}, &lookup.NotAsIs{Why: "gopls not running"}
	}
	return g.Definition(ctx, at, snap)
}

func (*notRunningThenReadyLS) References(context.Context, lookup.Loc, *workspace.Snapshot) (lookup.Answer, error) {
	return lookup.Answer{}, lookup.ErrOff
}

// BIG (user-visible permanent deadlock): When ws.Last() exists (e.g. from quick
// open, search, or before gopls idle-dropped), gopls is not running, and b.go
// changed on disk since Last while a.go stayed unchanged:
//  1. byName returns stale b.go:3 stamped with b.go's old Disk hash (R64).
//  2. ui's openAt reads b.go's new bytes from disk, notShown refuses it as
//     "not shown: changed", and w.confirm is NEVER called — so ws never
//     refreshes and gopls never starts.
//  3. Every subsequent cmd-click/cmd-B on Helper hits the exact same stale
//     Last and fails with "not shown: changed" forever.
func TestZZByNameReviewStaleTargetSticksNotShownChanged(t *testing.T) {
	r := revmapWindow(t, "a.go", map[string]string{"a.go": afUse, "b.go": afDef})
	ws, err := workspace.Open(context.Background(), r.top)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ws.Refresh(context.Background()); err != nil { // Last from quick open / search / idle drop
		t.Fatal(err)
	}
	// b.go changes on disk so Helper moves to line 6; a.go is untouched.
	r.disk("b.go", "package p\n\n\n\n\nfunc Helper() {}\n")

	ls := &notRunningThenReadyLS{top: r.top, line: 6}
	f := &feed{bufs: ui.NewControl(r.l.W, wire.NewHub(nil)).Unsaved, ov: &fakeOv{}, root: r.top}
	lk := lookupwire.New(lookup.New(ws, ls), f.sync).(lookupwire.Fast)
	r.l.W.SetDefFast(defFastFunc(lk, context.Background()))

	for click := 1; click <= 2; click++ {
		msg := r.def()
		if r.l.W.Summary().File != "b.go" || strings.Contains(msg, "not shown: changed") {
			t.Errorf("click %d permanently refused stale by-name target: file=%q strip=%q goplsAsked=%d",
				click, r.l.W.Summary().File, msg, ls.asked.Load())
		}
	}
}
