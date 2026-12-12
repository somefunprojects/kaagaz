package mbuf

import (
	"testing"

	"github.com/somefunprojects/kaagaz/view"
)

// TestZZXfamR2DoneClearsStalePatchUndo verifies that Builder.Done discards any
// pending patch undo recorded before the build finished. If a PatchFile ran
// while a full build was in progress and its patch did not reach PatchKeep or
// PatchUndo before Done committed the new build, a later PatchUndo must not
// replay the previous build's undo closures against the newly committed build
// (corrupting doneCounted, deleting a live file from done, and releasing its
// host hold while the new build shows it).
func TestZZXfamR2DoneClearsStalePatchUndo(t *testing.T) {
	d := newDisk(map[string]string{"a": five, "b": five, "c": five, "d": five})
	b := NewBuilder[*Excerpt](d)
	t.Cleanup(b.Close)

	// Build 1: only "a" is placed and held (doneCounted = 1).
	b.Begin(5)
	fa := b.File("a")
	if fa.Err != nil {
		t.Fatal(fa.Err)
	}
	b.Add("a", "k-a", view.ItemID(1), &Excerpt{Doc: fa.Doc})
	b.Done()

	// Build 2 starts (Begin clears b.undo) and has read "a" and "b", not "c" yet.
	b.Begin(5)
	fa2 := b.File("a")
	fb2 := b.File("b")
	if fa2.Err != nil || fb2.Err != nil {
		t.Fatalf("build 2 File errors: a=%v b=%v", fa2.Err, fb2.Err)
	}
	b.Add("a", "k-a", view.ItemID(1), &Excerpt{Doc: fa2.Doc})
	b.Add("b", "k-b", view.ItemID(2), &Excerpt{Doc: fb2.Doc})

	// Mid-build-2: a patch calls PatchFile("c") against build 1's state
	// (recording in=false, wasCounted=1, wasHeld=false) and unwinds without
	// calling PatchKeep or PatchUndo.
	if fcPatch := b.PatchFile("c"); fcPatch.Err != nil {
		t.Fatal(fcPatch.Err)
	}

	// Build 2 continues, reads and adds "c", and commits via Done().
	fc2 := b.File("c")
	if fc2.Err != nil {
		t.Fatal(fc2.Err)
	}
	b.Add("c", "k-c", view.ItemID(3), &Excerpt{Doc: fc2.Doc})
	b.Done()

	before := capState(b, d)
	if !b.LivePlaced("c") || !b.Held("c") || !d.held["c"] || b.doneCounted != 3 {
		t.Fatalf("premise: build 2 state unexpected: %s", before)
	}

	// A later patch refuses before reading any file and calls PatchUndo().
	b.PatchUndo()

	after := capState(b, d)
	if after != before {
		t.Errorf("Done() left stale patch undo that corrupted build 2 on the next PatchUndo:\nbefore %s\nafter  %s", before, after)
	}
}
