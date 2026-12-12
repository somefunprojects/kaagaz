package ui

import (
	"fmt"
	"github.com/somefunprojects/kaagaz/port"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

// MUST BE TRUE (the promise: no line is green that is not added): the reader
// is viewing a/a.go's item. An agent writes the exact base text back to
// a/a.go on disk, and the review reloads. Because the reader was at a/a.go,
// a ghost excerpt is kept on screen. In the new review document a/a.go has
// no FileChange (fc == nil), so builder.tintFor sets b.tints[doc] = nil and
// tintDecor falls back to lv.Decor (the ghost's focus marker), painting the
// reverted base line green as added.
func TestProbeGhostPointerNoFalseGreen(t *testing.T) {
	oldA := "package a\n\nfunc A() int {\n\tx := 1 // BASE a\n\treturn x\n}\n"
	newA := "package a\n\nfunc A() int {\n\tx := 2 // ADDED a\n\treturn x\n}\n"
	base := map[string]string{
		"a/a.go": oldA,
		"b/b.go": tintFile(1, false),
	}
	now := map[string]string{
		"a/a.go": newA,
		"b/b.go": tintFile(1, true),
	}
	r := newTintRigFiles(t, base, now, 2)
	r.toTop()

	// Ensure a/a.go is open and the reader is positioned on a/a.go's item so
	// a reload after reverting a/a.go keeps it as a ghost.
	ta := r.w.tabs["a/a.go"]
	if ta == nil {
		t.Fatal("premise: a/a.go is not open for the review")
	}
	comp := r.w.ReviewComposite()
	var aItemID = comp.Item(0).ID
	found := false
	for i := range comp.Len() {
		if it := comp.Item(i); it.Text != nil && it.Text.Doc == ta.doc {
			aItemID = it.ID
			found = true
			r.w.ReviewList().ScrollToItem(it.ID)
			break
		}
	}
	if !found {
		t.Fatal("premise: a/a.go live excerpt not in composite")
	}
	r.frame()
	if rc, ok := r.w.ReviewList().ItemRect(aItemID); ok { // place kept by a resting pointer, not by ScrollToItem
		r.w.Event(r.h, port.PointerEvent{Kind: port.PointerMove, Pos: screenOf(r.w, port.Point{X: rc.Min.X + rc.Dx()/2, Y: (rc.Min.Y + rc.Max.Y) / 2})})
	}
	r.frame()
	if rr, ok := r.w.ReviewList().ReaderRow(); !ok || rr != aItemID {
		t.Fatalf("premise: ReaderRow %v (%v), want a/a.go item %v", rr, ok, aItemID)
	}
	if miss, a, _ := r.c.check(r.w, "ADDED a", "BASE a"); a == 0 || len(miss) > 0 {
		t.Fatalf("premise: a/a.go added line painted %d times, %d unmarked", a, len(miss))
	}
	// Verify ReaderRow points at a/a.go so the reload leaves a ghost.
	if rr, ok := r.w.ReviewList().ReaderRow(); !ok || rr == 0 {
		t.Fatalf("premise: no ReaderRow (got %v, %v; aItemID=%v)", rr, ok, aItemID)
	}

	// Agent writes the exact base text back to a/a.go on disk.
	loads := r.w.rv.loads
	if err := os.WriteFile(filepath.Join(r.root, "a", "a.go"), []byte(oldA), 0o644); err != nil {
		t.Fatal(err)
	}
	r.w.CheckDisk("a/a.go")
	baseLine := regexp.MustCompile(`x := 1 // BASE a`)
	deadline := time.Now().Add(10 * time.Second)
	seenBase := false
	var bad []string
	for {
		r.frame()
		if r.w.rv.loads > loads && !r.w.Busy() && !r.w.codeBuilding() {
			ov, n := r.c.over(r.w, baseLine)
			if n > 0 {
				seenBase = true
				if len(ov) > 0 {
					bad = append(bad, fmt.Sprintf("reverted base line in ghost painted as added: %q", ov))
				}
			}
			if seenBase {
				break
			}
		}
		if time.Now().After(deadline) {
			break
		}
		time.Sleep(time.Millisecond)
	}
	if !seenBase {
		t.Fatal("premise: reverted base line was never painted in the ghost after reload")
	}
	if len(bad) > 0 {
		t.Fatal(strings.Join(bad, "\n"))
	}
}
