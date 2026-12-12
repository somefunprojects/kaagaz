package ui

import (
	"fmt"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/ui/reviewcomp"
	"github.com/somefunprojects/kaagaz/view"
)

// TestCRLFGoFileTicksAll22ItemsAndUnticksOnShownEdit exercises the real UI
// review loop on an all-CRLF Go file with 22 changed functions: all 22 items
// must tick cleanly (0 refused as unsaved), and editing a shown line (including
// removing only '\r' on a shown context line) must un-tick that item.
func TestCRLFGoFileTicksAll22ItemsAndUnticksOnShownEdit(t *testing.T) {
	const items = 22
	makeGo := func(v int) string {
		var b strings.Builder
		b.WriteString("package p\r\n\r\n")
		for i := range items {
			fmt.Fprintf(&b, "// pad %02d a\r\n// pad %02d b\r\n// pad %02d c\r\n// pad %02d d\r\n", i, i, i, i)
			fmt.Fprintf(&b, "func F%02d() int {\r\n\treturn %d\r\n}\r\n", i, v+i)
			fmt.Fprintf(&b, "// after %02d a\r\n// after %02d b\r\n// after %02d c\r\n// after %02d d\r\n", i, i, i, i)
		}
		return b.String()
	}

	l, s := chgLoop(t, map[string]string{"many.go": makeGo(1)}, map[string]string{"many.go": makeGo(100)}, "many.go")
	w := l.W
	for range 4 {
		s.frame()
	}

	snap := w.ReviewComposite()
	if snap == nil || snap.Doc == nil || len(snap.Doc.Items) != items {
		got := 0
		if snap != nil && snap.Doc != nil {
			got = len(snap.Doc.Items)
		}
		t.Fatalf("premise: got %d items, want %d", got, items)
	}
	for i, it := range snap.Doc.Items {
		if snap.Drifted(it.Content) {
			t.Fatalf("item %d (%v) falsely drifted before any edit", i, it.Decls)
		}
	}

	// Tick all 22 items through the real UI action path.
	for i, it := range snap.Doc.Items {
		head, ok := snap.Head(it.Content)
		if !ok {
			t.Fatalf("item %d: no head", i)
		}
		w.codeAction(s.h, head, reviewcomp.ActMark)
		s.frame()
		if strings.Contains(w.Message(), "Unsaved") {
			t.Fatalf("item %d tick refused: %q", i, w.Message())
		}
		snap = w.ReviewComposite()
	}
	if got := w.Summary().Reviewed; got != items {
		t.Fatalf("Summary().Reviewed = %d, want %d (msg=%q)", got, items, w.Message())
	}
	if got := w.ReviewComposite().ReviewedDrifted(); got != 0 {
		t.Fatalf("ReviewedDrifted() = %d after ticking 22/22, want 0", got)
	}

	// Pick a middle item (item 10, neither first nor last) and edit one of its
	// shown context lines in the open live buffer; it must drift and un-tick.
	mid := snap.Doc.Items[10]
	doc := w.Document()
	if doc == nil {
		t.Fatal("premise: many.go document not open")
	}
	edit := func(needle, repl string) {
		t.Helper()
		bs := doc.Buf.Snapshot()
		txt := bs.Text().String()
		off := strings.Index(txt, needle)
		if off < 0 {
			t.Fatalf("premise: %q not found", needle)
		}
		cs, err := change.New(bs.Text().Len(), change.Replace{Start: off, End: off + len(needle), Text: repl})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := doc.Buf.Apply(buffer.Tx{Actor: view.Human, Base: bs.Rev(), Changes: cs, Group: buffer.GroupNew}); err != nil {
			t.Fatal(err)
		}
		s.frame()
	}
	// Hidden line 4 below the changed return line ("// after 10 c\r\n"):
	// removing '\r' must NOT drift item 10.
	edit("// after 10 c\r\n", "// after 10 c\n")
	if w.ReviewComposite().Drifted(mid.Content) {
		t.Errorf("removing '\\r' on hidden line '// after 10 c' falsely drifted item 10")
	}
	edit("// after 10 c\n", "// after 10 c\r\n")

	// Last shown context line 3 below the changed return line ("// after 10 b\r\n"):
	// removing only '\r' must drift and un-tick item 10.
	edit("// after 10 b\r\n", "// after 10 b\n")
	snap = w.ReviewComposite()
	if !snap.Drifted(mid.Content) {
		t.Errorf("removing '\\r' on last shown context line did not drift item 10")
	}
	if got := snap.ReviewedDrifted(); got != 1 {
		t.Errorf("after removing '\\r' on shown line: ReviewedDrifted() = %d, want 1", got)
	}
	if head, ok := snap.Head(mid.Content); ok {
		if idx, iok := snap.Index(head); iok {
			if h := snap.Item(idx).Head; h == nil || h.Cells[0].Mark == view.MarkDone {
				t.Errorf("item 10 head box stayed MarkDone after shown '\\r' removal")
			}
		}
	}

	// Restore '\r', confirm item 10 is clean again, then edit text on a shown line.
	edit("// after 10 b\n", "// after 10 b\r\n")
	if w.ReviewComposite().Drifted(mid.Content) {
		t.Fatalf("restoring '\\r' left item 10 drifted")
	}
	edit("// after 10 a", "// after 10 EDITED")
	snap = w.ReviewComposite()
	if !snap.Drifted(mid.Content) {
		t.Errorf("editing shown context line did not drift item 10")
	}
	if got := snap.ReviewedDrifted(); got != 1 {
		t.Errorf("after editing shown line: ReviewedDrifted() = %d, want 1", got)
	}
	if it := snap.Doc.Items[10]; it.State != reviewdoc.Reviewed {
		t.Fatalf("premise: stored review state changed unexpectedly: %v", it.State)
	}
	if head, ok := snap.Head(mid.Content); ok {
		if idx, iok := snap.Index(head); iok {
			if h := snap.Item(idx).Head; h == nil || h.Cells[0].Mark == view.MarkDone {
				t.Errorf("item 10 head box stayed MarkDone after shown line edit")
			}
		}
	}
}
