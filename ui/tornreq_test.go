package ui

import (
	"context"
	"fmt"
	"path/filepath"
	"sync"
	"testing"

	"github.com/somefunprojects/kaagaz/review/changeset"
)

// The torn retry count lives on the load request (reviewPane.torn): cmd-R
// and "Use HEAD as base" start a request at 0 even while a load is under
// way, a retry inherits its request's count, and nothing keys it on again.

const tornReqBase = "0000000000000000000000000000000000000001"

// tornReqCS is the rig's change set with m/a.go torn or edited (v0).
func tornReqCS(dir, base, oldA string, peers []*changeset.FileChange, torn bool, v0 int) *changeset.ChangeSet {
	a := xfamFileChange("m/a.go", oldA, xfamBodyA(v0, 1))
	if torn {
		a = xfamTornA()
	}
	out := append([]*changeset.FileChange{}, peers[:10]...)
	out = append(out, a)
	out = append(out, peers[10:]...)
	return xfamCS(dir, base, base, torn, out...)
}

// tornGate holds the loads it is asked for until released.
type tornGate struct {
	mu      sync.Mutex
	entered map[int32]chan struct{}
	release map[int32]chan struct{}
	freed   map[int32]bool
}

func newTornGate(t *testing.T) *tornGate {
	g := &tornGate{entered: map[int32]chan struct{}{}, release: map[int32]chan struct{}{}, freed: map[int32]bool{}}
	t.Cleanup(func() {
		g.mu.Lock()
		defer g.mu.Unlock()
		for n, c := range g.release {
			if !g.freed[n] {
				g.freed[n] = true
				close(c)
			}
		}
	})
	return g
}

func (g *tornGate) chans(n int32) (chan struct{}, chan struct{}) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.entered[n] == nil {
		g.entered[n], g.release[n] = make(chan struct{}), make(chan struct{})
	}
	return g.entered[n], g.release[n]
}

// hold blocks load n (called by the loader) until free(n).
func (g *tornGate) hold(ctx context.Context, n int32) error {
	in, out := g.chans(n)
	close(in)
	select {
	case <-out:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (g *tornGate) free(n int32) {
	_, out := g.chans(n)
	g.mu.Lock()
	defer g.mu.Unlock()
	if !g.freed[n] {
		g.freed[n] = true
		close(out)
	}
}

func (g *tornGate) waitIn(r *xfamRig, n int32) {
	in, _ := g.chans(n)
	r.s.until(fmt.Sprintf("load %d under way", n), func() bool {
		select {
		case <-in:
			return true
		default:
			return false
		}
	})
}

// still checks that no further load starts: the pane is at rest at want.
func tornStill(t *testing.T, r *xfamRig, want int32) {
	t.Helper()
	for i := 0; i < 20; i++ {
		r.s.frame()
	}
	r.s.settle()
	if got := r.loadN.Load(); got != want {
		t.Fatalf("loads = %d, want %d (a retry past the cap, or one owed and not run)", got, want)
	}
}

// cmd-R pressed while a torn load (past the cap) is under way: its own
// request gets the retries, and the load under way does not use them up.
func TestTornReqCmdRMidTornLoad(t *testing.T) {
	g := newTornGate(t)
	r := newXfamRig(t, "HEAD", func(ctx context.Context, n int32, _, dir, oldA string, peers []*changeset.FileChange) (*changeset.ChangeSet, error) {
		switch {
		case n == 1:
			return tornReqCS(dir, tornReqBase, oldA, peers, false, 1), nil
		case n <= 7: // 2..7: the cap reached, 7 let in torn
			return tornReqCS(dir, tornReqBase, oldA, peers, true, 0), nil
		case n == 8: // a load past the cap, held while cmd-R is pressed
			if err := g.hold(ctx, n); err != nil {
				return nil, err
			}
			return tornReqCS(dir, tornReqBase, oldA, peers, true, 0), nil
		case n <= 10: // cmd-R's load and its first retry: torn
			return tornReqCS(dir, tornReqBase, oldA, peers, true, 0), nil
		default:
			return tornReqCS(dir, tornReqBase, oldA, peers, false, 2), nil
		}
	})
	r.s.until("load 1", func() bool { return r.loadN.Load() >= 1 && xfamRest(r.w) })
	r.w.reviewDirty.Store(true)
	r.s.until("the cap", func() bool { return r.loadN.Load() >= 7 && xfamRest(r.w) })
	tornStill(t, r, 7)
	if !r.w.rv.shown.Progress().Torn || r.w.rv.torn != 5 {
		t.Fatalf("premise: load 7 let in torn at the cap (torn=%d)", r.w.rv.torn)
	}
	r.w.reviewDirty.Store(true)
	g.waitIn(r, 8)
	r.w.Run(r.s.h, CmdReviewReload)
	g.free(8)
	r.s.until("cmd-R's loads", func() bool { return r.loadN.Load() >= 11 && xfamRest(r.w) })
	tornStill(t, r, 11)
	if r.w.rv.shown.Progress().Torn || r.w.rv.torn != 0 {
		t.Errorf("cmd-R mid torn load: still torn (loads=%d, torn=%d)", r.loadN.Load(), r.w.rv.torn)
	}
}

// "Use HEAD as base" pressed while a load is under way: the HEAD request
// starts at 0, whatever the old base's loads had used.
func TestTornReqUseHeadMidLoad(t *testing.T) {
	const oldBase = "1111111111111111111111111111111111111111"
	const headBase = "2222222222222222222222222222222222222222"
	g := newTornGate(t)
	r := newXfamRig(t, oldBase, func(ctx context.Context, n int32, reqBase, dir, oldA string, peers []*changeset.FileChange) (*changeset.ChangeSet, error) {
		switch {
		case n == 1:
			return tornReqCS(dir, oldBase, oldA, peers, false, 1), nil
		case n <= 6:
			return tornReqCS(dir, oldBase, oldA, peers, true, 0), nil
		case n == 7:
			return nil, changeset.ErrBaseMissing
		case n == 8: // the old base's load, held while Use HEAD is pressed
			if err := g.hold(ctx, n); err != nil {
				return nil, err
			}
			return nil, changeset.ErrBaseMissing
		}
		if reqBase != "HEAD" {
			return nil, fmt.Errorf("load %d asked for %q, want HEAD", n, reqBase)
		}
		return tornReqCS(dir, headBase, oldA, peers, n <= 10, 2), nil // 9, 10 torn
	})
	r.s.until("load 1", func() bool { return r.loadN.Load() >= 1 && xfamRest(r.w) })
	r.w.reviewDirty.Store(true)
	r.s.until("base gone", func() bool { return r.loadN.Load() >= 7 && xfamRest(r.w) })
	if r.w.rv.baseGone == "" || r.w.rv.torn != 5 {
		t.Fatalf("premise: base gone at the cap (baseGone=%q torn=%d)", r.w.rv.baseGone, r.w.rv.torn)
	}
	r.w.reviewDirty.Store(true)
	g.waitIn(r, 8)
	r.w.UseHeadAsBase(r.s.h)
	g.free(8)
	r.s.until("HEAD's loads", func() bool { return r.loadN.Load() >= 11 && xfamRest(r.w) })
	tornStill(t, r, 11)
	if r.w.rv.shown.Progress().Torn || r.w.rv.torn != 0 || r.w.rv.err != "" {
		t.Errorf("Use HEAD mid load: torn=%v count=%d err=%q", r.w.rv.shown.Progress().Torn, r.w.rv.torn, r.w.rv.err)
	}
}

// A retry chain reaches the cap and stops there; a load the tree asks for
// after it inherits the cap (as before); a fresh request gets 5 retries
// again and stops at the cap too.
func TestTornReqChainToCapThenFresh(t *testing.T) {
	r := newXfamRig(t, "HEAD", func(_ context.Context, n int32, _, dir, oldA string, peers []*changeset.FileChange) (*changeset.ChangeSet, error) {
		return tornReqCS(dir, tornReqBase, oldA, peers, n > 1, 1), nil
	})
	r.s.until("load 1", func() bool { return r.loadN.Load() >= 1 && xfamRest(r.w) })
	r.w.reviewDirty.Store(true)
	r.s.until("the cap", func() bool { return r.loadN.Load() >= 7 && xfamRest(r.w) })
	tornStill(t, r, 7) // 2 and its 5 retries
	r.w.reviewDirty.Store(true)
	r.s.until("a load past the cap", func() bool { return r.loadN.Load() >= 8 && xfamRest(r.w) })
	tornStill(t, r, 8) // no retries: the count carries, as before
	if !r.w.rv.shown.Progress().Torn {
		t.Fatal("a torn load past the cap is let in")
	}
	r.w.Run(r.s.h, CmdReviewReload)
	r.s.until("cmd-R and its retries", func() bool { return r.loadN.Load() >= 14 && xfamRest(r.w) })
	tornStill(t, r, 14) // 9 and its 5 retries, then rest
	if r.w.rv.torn != 5 || !r.w.rv.shown.Progress().Torn {
		t.Errorf("after the fresh request's chain: torn=%d shown torn=%v", r.w.rv.torn, r.w.rv.shown.Progress().Torn)
	}
}

// CheckDisk during every load (an agent writing all the time): the torn
// loads past the cap are let in, the pane does not freeze, and when the
// writing stops the loads stop (no retry loop of the pane's own).
func TestTornReqCheckDiskEveryLoad(t *testing.T) {
	const held = 10
	g := newTornGate(t)
	r := newXfamRig(t, "HEAD", func(ctx context.Context, n int32, _, dir, oldA string, peers []*changeset.FileChange) (*changeset.ChangeSet, error) {
		if n == 1 {
			return tornReqCS(dir, tornReqBase, oldA, peers, false, 1), nil
		}
		if n <= held {
			if err := g.hold(ctx, n); err != nil {
				return nil, err
			}
		}
		return tornReqCS(dir, tornReqBase, oldA, peers, true, 0), nil
	})
	r.s.until("load 1", func() bool { return r.loadN.Load() >= 1 && xfamRest(r.w) })
	r.w.reviewDirty.Store(true)
	for n := int32(2); n <= held; n++ {
		g.waitIn(r, n)
		r.w.CheckDisk(filepath.Join(r.dir, "m/a.go"))
		r.s.until(fmt.Sprintf("CheckDisk on load %d", n), func() bool { return r.w.rv.again })
		// and its disk check (checkTabDisk, off the UI goroutine) has landed
		// while load n is held: a check landing after the owed load began
		// costs one more load, kept on purpose (tornreq_latecheck_test.go)
		r.s.until(fmt.Sprintf("CheckDisk's disk check on load %d", n), func() bool {
			r.w.mu.Lock()
			defer r.w.mu.Unlock()
			return r.w.checks == 0
		})
		g.free(n)
		r.s.until(fmt.Sprintf("load %d landed", n), func() bool { return r.w.rv.loads >= int(n) })
		if n >= 7 && !r.w.rv.shown.Progress().Torn {
			t.Fatalf("load %d past the cap not let in", n)
		}
	}
	// the writing stopped: CheckDisk's one owed load runs, past the cap, and then none
	r.s.until("rest", func() bool { return r.loadN.Load() >= held+1 && xfamRest(r.w) })
	tornStill(t, r, held+1)
	if r.w.rv.torn != 5 {
		t.Errorf("count after CheckDisk's loads = %d, want 5 (the cap, carried)", r.w.rv.torn)
	}
}

// A base switch and back (A→B→A, as a remote loader's moving base gives):
// no ghost from either old base survives a switch, and a ghost made within
// one base is kept while that base is rebuilt (another file changing).
func TestTornReqBaseSwitchAndBackGhosts(t *testing.T) {
	const baseA = "1111111111111111111111111111111111111111"
	const baseB = "2222222222222222222222222222222222222222"
	gone := map[int32]bool{2: true, 4: true, 6: true, 7: true}
	r := newXfamRig(t, baseA, func(_ context.Context, n int32, _, dir, oldA string, peers []*changeset.FileChange) (*changeset.ChangeSet, error) {
		base := baseA
		if n == 3 || n == 4 {
			base = baseB
		}
		a := xfamFileChange("m/a.go", oldA, xfamBodyA(1, 1))
		if gone[n] {
			a = xfamFileChange("m/a.go", oldA, "")
		}
		out := append([]*changeset.FileChange{}, peers[:10]...)
		out = append(out, a)
		for i, p := range peers[10:] {
			if n == 7 && i == 0 { // 7: the same base rebuilt, another file changed
				oldB := "package zz00\n\n" + gfunc("G00000", 8, 0, "zz00/f.go")
				p = xfamFileChange("zz00/f.go", oldB, "package zz00\n\n"+gfunc("G00000", 8, 3, "zz00/f.go"))
			}
			out = append(out, p)
		}
		return xfamCS(dir, base, base, false, out...), nil
	})
	reveal := func() {
		t.Helper()
		if err := r.w.CodeReveal(xfamItemIdx(t, r.w, xfamLastItemIn(t, r.w, "m/a.go"))); err != nil {
			t.Fatal(err)
		}
		r.s.settle()
	}
	load := func(n int32) {
		t.Helper()
		if n > 1 {
			r.w.reviewDirty.Store(true)
		}
		r.s.until(fmt.Sprintf("load %d", n), func() bool { return r.loadN.Load() >= n && xfamRest(r.w) })
		r.s.settle()
	}
	ghosts := func(n int32, want bool) {
		t.Helper()
		if g := xfamGhostTexts(r.w); (len(g) > 0) != want {
			t.Fatalf("after load %d: ghosts %v, want any: %v", n, g, want)
		}
	}
	load(1)
	reveal()
	load(2) // A: a.go's item gone under the reader
	ghosts(2, true)
	load(3) // B
	ghosts(3, false)
	reveal()
	load(4) // B: gone again under the reader
	ghosts(4, true)
	load(5) // back to A
	ghosts(5, false)
	reveal()
	load(6) // A: gone under the reader
	ghosts(6, true)
	load(7) // A rebuilt: kept
	ghosts(7, true)
}
