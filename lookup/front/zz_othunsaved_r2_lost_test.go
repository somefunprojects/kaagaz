package front

// Review round 2 (other-unsaved): Handle.Lost() defects.
//
// 1. Wrong handle: close() (overlay.go:102) and dropOverlays() (handle.go:286)
//    skip overlays owned by another handle (o.by != h) without deleting h from
//    o.fed. When A feeds x.go, B overwrites x.go, A closes x.go (or leaves
//    ModeGopls / is released), and B later closes x.go, o.lose still appends
//    x.go to hA.lost, reporting it to a handle that already closed or dropped
//    it (and o.fed retains released *Handle pointers until B closes x.go).
//
// 2. Unbounded growth: o.lose appends abs to g.lost with no deduplication
//    (and open() never removes abs from h.lost), so repeated Open/overwrite/
//    Close cycles on one file without draining Lost() grow h.lost linearly with
//    identical copies of the same path.

import (
	"context"
	"path/filepath"
	"testing"
	"time"
)

func TestZZOthUnsavedR2LostReportedToClosedHandle(t *testing.T) {
	fk := newFake(t)
	fr := newHooked(t, fk.options())
	root := newRepo(t)
	xPath := filepath.Join(root, "a.go")

	hA := fr.Handle(root, ModeGopls, nil)
	defer hA.Release()
	hB := fr.Handle(root, ModeGopls, nil)
	defer hB.Release()

	// Warm gopls so the folder is loaded.
	if _, err := hA.Definition(context.Background(), atCall(root), snapOf(t, xPath)); err != nil {
		t.Fatal(err)
	}

	if err := hA.Open(xPath, 1, srcA+"\n// A\n"); err != nil {
		t.Fatalf("hA.Open: %v", err)
	}
	if err := hB.Open(xPath, 1, srcA+"\n// B\n"); err != nil {
		t.Fatalf("hB.Open: %v", err)
	}
	// A saves/closes x.go while B owns the overlay: A no longer holds x.go unsaved.
	if err := hA.Close(xPath); err != nil {
		t.Fatalf("hA.Close: %v", err)
	}
	// Later B closes x.go: A already closed x.go, so Lost() must NOT report x.go to A.
	if err := hB.Close(xPath); err != nil {
		t.Fatalf("hB.Close: %v", err)
	}
	if lost := hA.Lost(); len(lost) != 0 {
		t.Errorf("hA.Lost() after hA already closed x.go = %v, want empty", lost)
	}
}

func TestZZOthUnsavedR2LostRetainsReleasedAndModeOffHandle(t *testing.T) {
	fk := newFake(t)
	fr := newHooked(t, fk.options())
	root := newRepo(t)
	xPath := filepath.Join(root, "a.go")
	yPath := filepath.Join(root, "y.go")
	write(t, yPath, "package a\n\nfunc Y() {}\n")

	hA := fr.Handle(root, ModeGopls, nil)
	defer hA.Release()
	hB := fr.Handle(root, ModeGopls, nil)
	defer hB.Release()

	if _, err := hA.Definition(context.Background(), atCall(root), snapOf(t, xPath)); err != nil {
		t.Fatal(err)
	}

	// A opens both x.go and y.go; B overwrites x.go only.
	if err := hA.Open(xPath, 1, srcA+"\n// A\n"); err != nil {
		t.Fatal(err)
	}
	if err := hA.Open(yPath, 1, "package a\n\nfunc Y() { _ = 1 }\n"); err != nil {
		t.Fatal(err)
	}
	if err := hB.Open(xPath, 1, srcA+"\n// B\n"); err != nil {
		t.Fatal(err)
	}

	// A leaves ModeGopls; wait until dropOverlays(f, hA) has definitely completed
	// by observing y.go (owned by hA) leave f.ov.
	hA.SetMode(ModeIndex)
	var f *folder
	withLock(&fr.mu, func() { f = fr.folders[root] })
	deadline := time.Now().Add(5 * time.Second)
	for {
		var hasY bool
		withLock(&f.mu, func() { hasY = f.ov[yPath] != nil })
		if !hasY {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("dropOverlays did not remove hA's y.go overlay")
		}
		time.Sleep(2 * time.Millisecond)
	}

	// Now B closes x.go and A returns to ModeGopls: A already dropped all its
	// overlays when leaving ModeGopls, so hA.Lost() must not report x.go.
	if err := hB.Close(xPath); err != nil {
		t.Fatal(err)
	}
	hA.SetMode(ModeGopls)
	if lost := hA.Lost(); len(lost) != 0 {
		t.Errorf("hA.Lost() after dropOverlays (SetMode(ModeIndex)) = %v, want empty", lost)
	}
}

func TestZZOthUnsavedR2LostGrowsWithoutBound(t *testing.T) {
	fk := newFake(t)
	fr := newHooked(t, fk.options())
	root := newRepo(t)
	xPath := filepath.Join(root, "a.go")

	hA := fr.Handle(root, ModeGopls, nil)
	defer hA.Release()
	hB := fr.Handle(root, ModeGopls, nil)
	defer hB.Release()

	if _, err := hA.Definition(context.Background(), atCall(root), snapOf(t, xPath)); err != nil {
		t.Fatal(err)
	}

	const cycles = 50
	for i := int64(1); i <= cycles; i++ {
		if err := hA.Open(xPath, i, srcA+"\n// A\n"); err != nil {
			t.Fatalf("cycle %d hA.Open: %v", i, err)
		}
		if err := hB.Open(xPath, i, srcA+"\n// B\n"); err != nil {
			t.Fatalf("cycle %d hB.Open: %v", i, err)
		}
		if err := hB.Close(xPath); err != nil {
			t.Fatalf("cycle %d hB.Close: %v", i, err)
		}
	}
	lost := hA.Lost()
	if len(lost) > 1 {
		t.Errorf("hA.Lost() after %d cycles on 1 file has %d duplicate entries, want at most 1", cycles, len(lost))
	}
}
