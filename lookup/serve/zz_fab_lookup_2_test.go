package serve

// Review (Fable, rv/fable-lookup), R64 across two editors of one process on
// one worktree (front.Shared: one folder, one set of overlays).
//
// Editor B has x.go unsaved; its feed gives gopls that text. Editor A has
// no unsaved file: x.go is, for A, the bytes on disk. A's question is
// answered by the same gopls, in B's unsaved text. A's finish knows only
// A's own Dirty set, so it takes x.go for a disk file, finds the disk bytes
// unchanged since its walk, and judges gopls's line (counted in B's
// buffer) against the disk's text: where that line spells the name, the
// place is shown as the fresh definition. Nothing says "unsaved".
//
// lookup/front DECISIONS and embed README know the two editors share the
// overlays ("the last one sent wins"); neither says the editor that has the
// file clean is sent to a wrong line with no mark.

import (
	"context"
	"testing"

	"github.com/somefunprojects/kaagaz/index/lookup"
	"github.com/somefunprojects/kaagaz/index/lookup/lookupwire"
	"github.com/somefunprojects/kaagaz/index/workspace"
	"github.com/somefunprojects/kaagaz/lookup/front"
	"github.com/somefunprojects/kaagaz/ui"
)

func TestZZFabLookup2OtherEditorsUnsavedTextAnswersAsDisk(t *testing.T) {
	const (
		use = "package p\n\nvar _ = A{}.Do\n" // Do at 3:13
		// on disk: A.Do on line 6, B.Do on line 7
		disk = "package p\n\ntype A struct{}\ntype B struct{}\n\nfunc (A) Do() {}\nfunc (B) Do() {}\n"
		// editor B's unsaved buffer: the two swapped, A.Do on line 7
		unsaved = "package p\n\ntype A struct{}\ntype B struct{}\n\nfunc (B) Do() {}\nfunc (A) Do() {}\n"
	)
	r := newFastRepo(t, map[string]string{"go.mod": afMod, "a.go": use, "x.go": disk}) // editor A: no unsaved buffer
	r.warm("a.go", 3, 13, "Do", "x.go:6")
	ctx := context.Background()

	// Editor B: the same process (one Front), the same worktree, x.go unsaved.
	hB := r.fr.Handle(r.root, front.ModeGopls, nil)
	defer hB.Release()
	wsB, err := workspace.Open(ctx, r.root)
	if err != nil {
		t.Fatal(err)
	}
	buf := snap(unsaved)
	fB := &feed{bufs: func() []ui.Unsaved { return []ui.Unsaved{{Path: "x.go", Text: buf}} }, ov: hB, mode: hB.ModeNow, root: r.root}
	lB := lookupwire.NewFedTracked(offGate{lookup.New(wsB, hB), hB}, &lookupwire.FedTracker{}, fB.update)
	vB, err := lB.DefAt(ctx, "a.go", 3, 13, "Do") // any question of B's: its feed goes first
	if err != nil {
		t.Fatal(err)
	}
	if got := hitsOf(vB); got != "x.go:7 stale" { // B's own answer, in its buffer (a fed file's hit: Stale, Fed its revision): right for B
		t.Fatalf("editor B, in its unsaved text: hits %q, want x.go:7 stale", got)
	}

	// Editor A asks. Its x.go is the disk's: A.Do is on line 6 there.
	v := r.today("a.go", 3, 13, "Do")
	if got := hitsOf(v); got != "x.go:6" && (got != "x.go:7 stale" || v.Groups[0].Hits[0].Fed != lookup.FedMoved) { // or refused as changed (front, 2026-12-10)
		t.Errorf("editor A (x.go clean, as on disk): hits %q, stale %v, changed %v, notes %q\n"+
			"want x.go:6, or a mark: x.go:7 is func (B) Do on disk, counted in another editor's unsaved text", got, v.Stale, v.Changed, v.Notes)
	}
}
