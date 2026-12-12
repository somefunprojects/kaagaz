package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/view"
)

// SMALL (a ghost inside its own file's run loses its file's pin and its own
// card pin; the file's pin pops back over the next item's head):
// segs.go PinHead now returns false for every ghost row. A ghost left for the
// reader's item B2 after B1 sits in b/b.go's own run (leaveGhost: after its
// predecessor B1), so "another file's head" is not what would pin over it:
// b/b.go's own head is. While the ghost's excerpt is the top row, no pin is
// painted at all: neither b/b.go's head nor the ghost's heading (meet only
// pins a card under the group's head). Before the branch both pinned here.
func TestZZP8LastGhostInOwnFileKeepsPins(t *testing.T) {
	pad := strings.Repeat("// pad line\n", 30)
	oldB := "package b\n\nfunc B1() int { return 1 }\n\n" + pad + "func B2() int {\n\tv := 2\n\treturn v\n}\n\n" + pad + "func B3() int { return 3 }\n"
	allB := "package b\n\nfunc B1() int { return 10 }\n\n" + pad + "func B2() int {\n\tv := 20\n\treturn v\n}\n\n" + pad + "func B3() int { return 30 }\n"
	noB2 := "package b\n\nfunc B1() int { return 10 }\n\n" + pad + "func B2() int {\n\tv := 2\n\treturn v\n}\n\n" + pad + "func B3() int { return 30 }\n"
	base := map[string]string{"a/a.go": tintFile(1, false), "b/b.go": oldB}
	now := map[string]string{"a/a.go": tintFile(1, true), "b/b.go": allB}
	r := newTintRigFiles(t, base, now, 2)
	r.toTop()

	tb := r.w.tabs["b/b.go"]
	if tb == nil {
		t.Fatal("premise: b/b.go not open")
	}
	comp := r.w.ReviewComposite()
	var bHead view.ItemID
	var bTexts []view.ItemID
	for i := range comp.Len() {
		it := comp.Item(i)
		if it.Kind == view.Header && it.Head != nil && it.Head.Kind == view.HeadFile {
			if ci := comp.ItemOf(it.ID); ci != nil && ci.Header.Title == "b/b.go" {
				bHead = it.ID
			}
		}
		if it.Text != nil && it.Text.Doc == tb.doc {
			bTexts = append(bTexts, it.ID)
		}
	}
	if bHead == 0 || len(bTexts) != 3 {
		t.Fatalf("premise: want b/b.go head and 3 text items, got head=%v texts=%v", bHead, bTexts)
	}
	b2 := bTexts[1]
	l := r.w.ReviewList()
	l.ScrollToItem(b2)
	r.frame()
	r.frame()
	if rr, ok := l.ReaderRow(); !ok || rr != b2 {
		t.Fatalf("premise: ReaderRow = %v (%v), want B2 %v", rr, ok, b2)
	}

	loads := r.w.rv.loads
	if err := os.WriteFile(filepath.Join(r.root, "b", "b.go"), []byte(noB2), 0o644); err != nil {
		t.Fatal(err)
	}
	r.w.CheckDisk("b/b.go")
	deadline := time.Now().Add(10 * time.Second)
	for !(r.w.rv.loads > loads && !r.w.Busy() && !r.w.codeBuilding()) {
		r.frame()
		if time.Now().After(deadline) {
			t.Fatal("reload timed out")
		}
		time.Sleep(time.Millisecond)
	}
	r.frame()

	comp = r.w.ReviewComposite()
	gi, ok := comp.Index(b2)
	if !ok {
		t.Fatal("premise: no ghost of B2 after reverting it")
	}
	ghostCard := comp.Item(gi).Card
	hi, _ := comp.Index(bHead)
	if hi > gi {
		t.Fatalf("premise: ghost of B2 (index %d) is not inside b/b.go's run (head at %d)", gi, hi)
	}
	rg, ok := l.ItemRect(b2)
	if !ok || rg.Dy() < 40 {
		t.Fatalf("premise: ghost excerpt rect %v (%v), want painted and several rows tall", rg, ok)
	}
	// Scroll the ghost's own heading off the top: its excerpt is the top row.
	r.scroll(rg.Min.Y + 6)
	r.frame()
	r.frame()
	if rg2, ok := l.ItemRect(b2); !ok || rg2.Min.Y >= 0 || rg2.Max.Y <= 40 {
		t.Fatalf("premise: ghost excerpt not the top row after scroll: %v (%v)", rg2, ok)
	}
	pid, _, pok := l.PinnedHead()
	cid, _, cok := l.PinnedCard()
	if !pok || pid != bHead || !cok || cid != ghostCard {
		t.Errorf("reading the ghost of B2 inside b/b.go: pinned head %v (%v) want b/b.go %v; pinned card %v (%v) want ghost heading %v",
			pid, pok, bHead, cid, cok, ghostCard)
	}
}
