package lookup

// Review finding (b: cost per hover on unchanged tree):
// service.LookupHover calls s.ws.Refresh(ctx) unconditionally on every hover,
// walking and stat'ing the entire worktree even when gopls is up and nothing
// changed on disk. On this repository's own tree, measure one warm hover and
// ten consecutive hovers with a zero-latency stub Hoverer.

import (
	"context"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/index/workspace"
)

type instantHoverer struct{}

func (instantHoverer) Definition(context.Context, Loc, *workspace.Snapshot) (Answer, error) {
	return Answer{}, nil
}
func (instantHoverer) References(context.Context, Loc, *workspace.Snapshot) (Answer, error) {
	return Answer{}, nil
}
func (instantHoverer) Hover(context.Context, Loc, *workspace.Snapshot) (string, error) {
	return "func New(ws *workspace.Workspace, ls Answerer) Service", nil
}

func TestZZHoverCostOnOwnRepo(t *testing.T) {
	root, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	ws, err := workspace.Open(context.Background(), root)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	// Warm the workspace manifest before measuring steady-state hovers.
	snap, err := ws.Refresh(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if snap, err = ws.Refresh(ctx); err != nil {
		t.Fatal(err)
	}

	svc := New(ws, instantHoverer{}).(Hovers)
	req := Request{Pos: &Pos{Path: "index/lookup/service.go", Line: 34, Col: 6}, Seen: snap.Files["index/lookup/service.go"]}

	before := ws.Stats()
	const N = 10
	durs := make([]time.Duration, N)
	t0 := time.Now()
	for i := range N {
		s := time.Now()
		text, why, err := svc.LookupHover(ctx, req)
		durs[i] = time.Since(s)
		if err != nil || text == "" {
			t.Fatalf("hover %d: text=%q why=%q err=%v", i, text, why, err)
		}
	}
	total := time.Since(t0)
	after := ws.Stats()

	sorted := slices.Clone(durs)
	slices.Sort(sorted)
	med := sorted[N/2]
	refreshes := after.Refreshes - before.Refreshes
	statsPer := (after.Stats - before.Stats) / N
	hashedPer := (after.Hashed - before.Hashed) / N

	t.Logf("own repo (%d files): 10 steady-state hovers took %v total (median %v/hover, min %v, max %v); +%d refreshes, %d files stat'ed/hover, %d hashed/hover",
		len(snap.Files), total.Round(time.Millisecond), med.Round(time.Microsecond), sorted[0].Round(time.Microsecond), sorted[N-1].Round(time.Microsecond),
		refreshes, statsPer, hashedPer)

	if refreshes > 0 || statsPer > 1 {
		t.Fatalf("BIG (cost): each unchanged hover walks the whole worktree (%d files stat'ed/hover, %d hashed/hover, median %v/hover, %v for 10 hovers in %d-file repo); want no full walk when nothing changed",
			statsPer, hashedPer, med.Round(time.Microsecond), total.Round(time.Millisecond), len(snap.Files))
	}
}
