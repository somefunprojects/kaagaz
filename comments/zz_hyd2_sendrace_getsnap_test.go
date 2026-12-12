package comments

import (
	"sync"
	"testing"
)

// GetSnap must return a View and the exact buffer Snapshot that View was read
// from (View.Rev) under one lock, and nil when detached or orphaned.
func TestZZHyd2SendraceGetSnapConsistency(t *testing.T) {
	b := g84Book(t)
	buf := newBuf("one\ntwo\ntarget\nfour\n")
	if _, err := b.Attach("a.go", buf); err != nil {
		t.Fatal(err)
	}
	v, err := b.Add("a.go", sel(buf, 8, 14), "words", Human)
	if err != nil {
		t.Fatal(err)
	}

	gotV, snap, ok := b.GetSnap(v.ID)
	if !ok || snap == nil || uint64(snap.Rev()) != gotV.Rev {
		t.Fatalf("attached GetSnap = (%+v, %v, %v), want rev match", gotV, snap, ok)
	}
	if got := snap.Text().Slice(gotV.Start, gotV.End).String(); got != "target" {
		t.Fatalf("snapshot slice = %q, want target", got)
	}

	// Concurrent edits and attach/detach churn must never return a mismatched
	// view and snapshot revision.
	var wg sync.WaitGroup
	stop := make(chan struct{})
	wg.Add(2)
	go func() {
		defer wg.Done()
		for i := 0; ; i++ {
			select {
			case <-stop:
				return
			default:
				if i%2 == 0 {
					edit(t, buf, 0, 3, "ONE")
				} else {
					edit(t, buf, 0, 3, "one")
				}
			}
		}
	}()
	go func() {
		defer wg.Done()
		for i := 0; i < 100; i++ {
			_ = b.Detach("a.go")
			_, _ = b.Attach("a.go", buf)
		}
		close(stop)
	}()

	for range 200 {
		gv, gs, gok := b.GetSnap(v.ID)
		if !gok {
			t.Fatalf("GetSnap returned ok=false for live comment")
		}
		if gs != nil && uint64(gs.Rev()) != gv.Rev {
			t.Fatalf("GetSnap returned mismatched rev: view.Rev=%d snap.Rev=%d", gv.Rev, gs.Rev())
		}
		if gv.Status == Unchecked && gs != nil {
			t.Fatalf("GetSnap returned non-nil snap for Unchecked view")
		}
		if (gv.Status == Current || gv.Status == Moved || gv.Status == Changed) && gs == nil {
			t.Fatalf("GetSnap returned nil snap for %s view", gv.Status)
		}
	}
	wg.Wait()

	if err := b.Detach("a.go"); err != nil {
		t.Fatal(err)
	}
	dv, dsnap, dok := b.GetSnap(v.ID)
	if !dok || dv.Status != Unchecked || dsnap != nil {
		t.Fatalf("detached GetSnap = (%s, %v, %v), want (unchecked, nil, true)", dv.Status, dsnap, dok)
	}
}
