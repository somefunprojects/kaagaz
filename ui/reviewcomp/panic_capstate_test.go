package reviewcomp

import (
	"testing"

	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/view"
)

// TestPanicMidPatchReloadPutsBackCapStateHoldTillNextBuild restates
// TestZZXfamR2PanicMidPatchReloadLeavesCapStateAndHostHoldLeaked: a patch
// that panics after reading a file (R100 recovers it) changes no file's
// place against the cap; the hold it took is let go by the next build.
func TestPanicMidPatchReloadPutsBackCapStateHoldTillNextBuild(t *testing.T) {
	old := map[string]string{
		"a.go":  sbBody("a.go", false),
		"b0.go": sbBody("b0.go", false),
		"b1.go": sbBody("b1.go", false),
		"c.go":  sbBody("c.go", false),
		"d.go":  sbBody("d.go", false),
	}
	now := map[string]string{
		"a.go":  sbBody("a.go", true),
		"b0.go": sbBody("b0.go", true),
		"b1.go": sbBody("b1.go", true),
		"c.go":  sbBody("c.go", false),
		"d.go":  sbBody("d.go", false),
	}
	docs := map[string]*view.Document{}
	for p, body := range now {
		docs[p] = view.NewDocument(body, buffer.Options{})
	}
	t.Cleanup(func() {
		for _, d := range docs {
			d.Close()
		}
	})
	// b0.go and b1.go have unsaved edits: uncounted in initial build (doneCounted = 1).
	xfamDirty(t, docs["b0.go"])
	xfamDirty(t, docs["b1.go"])

	bufs := newPanicBuffers(docs)
	opts := Options{MaxFiles: 4}
	store := buildReviewDocWithDeletes(t, old, now)
	src := New(bufs)
	t.Cleanup(src.Close)
	src.Update(store, opts)

	if src.mb.Placed("c.go") || bufs.held["c.go"] {
		t.Fatalf("premise: c.go already placed=%v held=%v", src.mb.Placed("c.go"), bufs.held["c.go"])
	}

	// Reload adds two new clean files c.go and d.go: c.go passes PatchCap
	// (1+0+1 < 4) and runs PatchFile (mutating doneCounted to 2 and acquiring
	// c.go on the host); d.go passes PatchCap (2+0+1 < 4) and panics in Acquire.
	now["c.go"] = sbBody("c.go", true)
	now["d.go"] = sbBody("d.go", true)
	docs["c.go"].Close()
	docs["d.go"].Close()
	docs["c.go"] = view.NewDocument(now["c.go"], buffer.Options{})
	docs["d.go"] = view.NewDocument(now["d.go"], buffer.Options{})
	doc2 := buildReviewDocWithDeletes(t, old, now)
	plan := PlanReload(store, doc2)

	bufs.panicOn = "d.go"
	var caught any
	func() {
		defer func() { caught = recover() }()
		src.PatchReload(opts, plan)
	}()
	if caught == nil {
		t.Fatal("premise: expected injected panic on d.go")
	}

	if src.mb.Placed("c.go") || src.mb.LivePlaced("c.go") {
		t.Errorf("panicked PatchReload left c.go in mbuf cap state: Placed=%v LivePlaced=%v",
			src.mb.Placed("c.go"), src.mb.LivePlaced("c.go"))
	}
	// Saving b0.go and b1.go leaves doneCounted(1)+gone(2) < 4 on the unchanged
	// snapshot, so LiveSetSame must still be true.
	docs["b0.go"].Close()
	docs["b1.go"].Close()
	docs["b0.go"] = view.NewDocument(now["b0.go"], buffer.Options{})
	docs["b1.go"] = view.NewDocument(now["b1.go"], buffer.Options{})
	if !src.mb.LiveSetSame(nil) {
		t.Errorf("panicked PatchReload corrupted doneCounted so LiveSetSame returned false on the unchanged snapshot")
	}
	// the hold the patch took stays until the next build, which lets go of
	// a file it does not show (released at once, the host could read it
	// again and rebuild for ever: ui's TestZZCRSaidBadgeReset...)
	src.Update(store, opts)
	if src.mb.Held("c.go") || bufs.held["c.go"] {
		t.Errorf("the next build kept the panicked patch's hold on c.go: mb.Held=%v hostHeld=%v",
			src.mb.Held("c.go"), bufs.held["c.go"])
	}
}
