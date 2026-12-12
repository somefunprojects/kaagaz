package reviewcomp

import (
	"testing"

	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/view"
)

// panicBuffers wraps memBuffers, tracks host holds/releases, and panics once
// when Acquire is called for panicOn.
type panicBuffers struct {
	*memBuffers
	held     map[string]bool
	releases map[string]int
	panicOn  string
	panicked bool
}

func newPanicBuffers(docs map[string]*view.Document) *panicBuffers {
	return &panicBuffers{
		memBuffers: &memBuffers{docs: docs},
		held:       map[string]bool{},
		releases:   map[string]int{},
	}
}

func (p *panicBuffers) Acquire(name string) (*view.Document, error) {
	if p.panicOn != "" && name == p.panicOn && !p.panicked {
		p.panicked = true
		panic("injected Acquire panic on " + name)
	}
	d, err := p.memBuffers.Acquire(name)
	if err == nil && d != nil {
		p.held[name] = true
	}
	return d, err
}

func (p *panicBuffers) Release(name string) {
	delete(p.held, name)
	p.releases[name]++
}

// TestZZXfamR2PanicMidPatchReloadLeavesCapStateAndHostHoldLeaked: when a panic
// (recovered by the host under R100) unwinds PatchReload after PatchFile has
// already read and acquired an earlier file, abandon/PatchUndo is never called.
// The refused reload leaves mbuf's cap state mutated (c.go placed, doneCounted
// incremented, breaking LiveSetSame), leaks the host hold on c.go, and leaves
// stale undo entries that a subsequent succeeding Patch permanently commits
// via PatchKeep.
func TestZZXfamR2PanicMidPatchReloadLeavesCapStateAndHostHoldLeaked(t *testing.T) {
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
	if src.mb.Held("c.go") || bufs.held["c.go"] {
		t.Errorf("panicked PatchReload leaked host hold on c.go: mb.Held=%v hostHeld=%v releases=%d",
			src.mb.Held("c.go"), bufs.held["c.go"], bufs.releases["c.go"])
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
}

// TestZZXfamR2PanicMidPatchDuringSlicedBuildCorruptsCommittedBuild: if Patch
// panics after PatchFile while a sliced full build is in progress, its stale
// undo entry survives the build's Step -> commit -> mbuf.Builder.Done(). When
// a subsequent PatchReload refuses on the new snapshot, PatchUndo replays the
// old build's undo closure against the committed build, corrupting cap state.
func TestZZXfamR2PanicMidPatchDuringSlicedBuildCorruptsCommittedBuild(t *testing.T) {
	old := map[string]string{
		"a.go": sbBody("a.go", false),
		"b.go": sbBody("b.go", false),
		"c.go": sbBody("c.go", false),
		"d.go": sbBody("d.go", false),
		"e.go": sbBody("e.go", false),
		"f.go": sbBody("f.go", false),
	}
	now1 := map[string]string{
		"a.go": sbBody("a.go", true),
		"b.go": sbBody("b.go", true),
		"c.go": sbBody("c.go", false),
		"d.go": sbBody("d.go", false),
		"e.go": sbBody("e.go", false),
		"f.go": sbBody("f.go", false),
	}
	docs := map[string]*view.Document{}
	for p, body := range now1 {
		docs[p] = view.NewDocument(body, buffer.Options{})
	}
	t.Cleanup(func() {
		for _, d := range docs {
			d.Close()
		}
	})
	// Build 1: a.go has unsaved edits (uncounted), b.go is clean (doneCounted = 1).
	xfamDirty(t, docs["a.go"])
	bufs := newPanicBuffers(docs)
	opts := Options{MaxFiles: 5}
	doc1 := buildReviewDocWithDeletes(t, old, now1)
	src := New(bufs)
	t.Cleanup(src.Close)
	src.Update(doc1, opts)

	// User saves a.go (now clean), and c.go, d.go change on disk for build 2.
	docs["a.go"].Close()
	docs["a.go"] = view.NewDocument(now1["a.go"], buffer.Options{})
	now2 := map[string]string{
		"a.go": sbBody("a.go", true),
		"b.go": sbBody("b.go", true),
		"c.go": sbBody("c.go", true),
		"d.go": sbBody("d.go", true),
		"e.go": sbBody("e.go", false),
		"f.go": sbBody("f.go", false),
	}
	docs["c.go"].Close()
	docs["d.go"].Close()
	docs["c.go"] = view.NewDocument(now2["c.go"], buffer.Options{})
	docs["d.go"] = view.NewDocument(now2["d.go"], buffer.Options{})
	doc2 := buildReviewDocWithDeletes(t, old, now2)

	// Start a sliced build of doc2 and pause partway.
	src.Begin(doc2, opts)
	if src.Step(1, 0) {
		t.Fatal("premise: sliced build finished in 1 tick")
	}

	// While build 2 is in progress, Patch runs on doc1 for [a.go, b.go]:
	// a.go (entry before b.go) calls PatchFile("a.go") (recording wasCounted=1,
	// wasUncounted=true, old.counted=false); then b.go panics in Acquire.
	bufs.panicOn = "b.go"
	var caught any
	func() {
		defer func() { caught = recover() }()
		src.Patch(doc1, opts, Change{Tail: -1, Names: []string{"a.go", "b.go"}})
	}()
	if caught == nil {
		t.Fatal("premise: expected injected panic on b.go")
	}

	// Build 2 finishes and commits doc2 (a.go, b.go, c.go, d.go all clean and live).
	if !src.Step(0, 0) {
		t.Fatal("premise: build 2 did not finish")
	}
	if !src.mb.LivePlaced("a.go") {
		t.Fatal("premise: build 2 did not place clean a.go live")
	}

	// Now a normal PatchReload adds e.go and f.go (exceeding MaxFiles=5) and refuses.
	now3 := map[string]string{
		"a.go": sbBody("a.go", true),
		"b.go": sbBody("b.go", true),
		"c.go": sbBody("c.go", true),
		"d.go": sbBody("d.go", true),
		"e.go": sbBody("e.go", true),
		"f.go": sbBody("f.go", true),
	}
	docs["e.go"].Close()
	docs["f.go"].Close()
	docs["e.go"] = view.NewDocument(now3["e.go"], buffer.Options{})
	docs["f.go"] = view.NewDocument(now3["f.go"], buffer.Options{})
	doc3 := buildReviewDocWithDeletes(t, old, now3)
	if _, ok := src.PatchReload(opts, PlanReload(doc2, doc3)); ok {
		t.Fatal("premise: expected PatchReload past MaxFiles=5 to refuse")
	}

	// The refused PatchReload must not have corrupted build 2's cap state.
	if !src.mb.LivePlaced("a.go") {
		t.Errorf("stale undo from pre-Done panicked Patch corrupted build 2: LivePlaced(a.go)=false on clean live file")
	}
}
