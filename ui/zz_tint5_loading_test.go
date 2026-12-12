package ui

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// SMALL (real defect in fileTint.loading, ui/reviewcomp/tint.go:558):
// fileTint.loading searches t.hunks with BinarySearchFunc using h.t1 - from - 1,
// which yields -1 when h.t0 == h.t1 == from and skips the unknown hunk despite
// the loop's (h.t1 > from || h.t0 >= from) check. When a >128 KB whole-file
// deletion collapses the buffer to "" while Patch is refused (here because a
// ghost stands in the composite), the excerpt's window is [0, 0) and
// TextItem.Loading returns false — painting the old removed row instead of
// "loading…" while the whole-file diff is still unknown.
func TestZZTint5ZeroLenUnknownHunkAtWindowStartBypassesLoading(t *testing.T) {
	oldGhost := "package g\n\nfunc G() int {\n\tx := 1 // BASE g\n\treturn x\n}\n"
	newGhost := "package g\n\nfunc G() int {\n\tx := 2 // ADDED g\n\treturn x\n}\n"

	var oldBig, newBig strings.Builder
	oldBig.WriteString("line_00000 GONE\n")
	newBig.WriteString("line_00000 ADDED\n")
	for i := 1; i < 30000; i++ { // ~360 KB so background diff takes longer than one frame
		fmt.Fprintf(&oldBig, "line_%05d\n", i)
		fmt.Fprintf(&newBig, "line_%05d\n", i)
	}

	tries := 0
again: // a try whose diff landed within the frame is built again (premise below)
	r := newTintRigFiles(t,
		map[string]string{"a/g.go": oldGhost, "b/b.txt": oldBig.String()},
		map[string]string{"a/g.go": newGhost, "b/b.txt": newBig.String()},
		2,
	)
	r.toTop()

	// Create a ghost for a/g.go so Patch is refused ("nothing shown, or a ghost")
	// and b/b.txt keeps its live TextWindow item across the edit.
	tg := r.w.tabs["a/g.go"]
	if tg == nil {
		t.Fatal("premise: a/g.go not open")
	}
	comp := r.w.ReviewComposite()
	for i := range comp.Len() {
		if it := comp.Item(i); it.Text != nil && it.Text.Doc == tg.doc {
			r.w.ReviewList().ScrollToItem(it.ID)
			break
		}
	}
	r.frame()
	r.frame()

	loads := r.w.rv.loads
	if err := os.WriteFile(filepath.Join(r.root, "a", "g.go"), []byte(oldGhost), 0o644); err != nil {
		t.Fatal(err)
	}
	r.w.CheckDisk("a/g.go")
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		r.frame()
		if r.w.rv.loads > loads && !r.w.Busy() && !r.w.codeBuilding() {
			break
		}
		time.Sleep(time.Millisecond)
	}

	// Scroll to b/b.txt so its live excerpt is on screen.
	tb := r.w.tabs["b/b.txt"]
	if tb == nil {
		t.Fatal("premise: b/b.txt not open")
	}
	comp = r.w.ReviewComposite()
	for i := range comp.Len() {
		if it := comp.Item(i); it.Text != nil && it.Text.Doc == tb.doc {
			r.w.ReviewList().ScrollToItem(it.ID)
			break
		}
	}
	r.frame()
	if _, a, _ := r.c.check(r.w, "ADDED", "GONE"); a == 0 {
		t.Fatal("premise: b/b.txt not painted before delete")
	}

	// Delete all of b/b.txt (>128 KB): t.hunks becomes [{t0:0, t1:0, unknown:true}]
	// and the excerpt's window is [0, 0). Patch is refused (ghost present), so
	// List.Frame relies on TextItem.Loading(snap, 0, 0).
	text := tb.doc.Buf.Snapshot().Text().String()
	human(t, tb.doc, 0, len(text), "")
	r.frame()

	loading := false
	for _, l := range r.c.lines(r.w.reviewRect().Min.X) {
		if strings.Contains(l.text, "loading") {
			loading = true
		}
	}
	_, _, rm := r.c.check(r.w, "ADDED", "GONE")
	// Premise: b/b.txt's diff still unknown at the paint. Its job, started at
	// the frame's start (SettleTints), can end before the paint takes it in:
	// then no "loading…" is owed. A job still held after the frame proves it.
	if !loading && !r.w.rv.code.src.TintsBusy() {
		if tries++; tries < 5 {
			goto again
		}
		t.Fatalf("premise: b/b.txt's diff known at the frame after the delete, %d tries", tries)
	}
	if !loading {
		t.Fatalf("zero-length unknown hunk at [0, 0) skipped by fileTint.loading BinarySearchFunc: loading=%v, removed_painted=%d", loading, rm)
	}
}
