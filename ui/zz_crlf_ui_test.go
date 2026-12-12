package ui

import (
	"fmt"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/ui/reviewcomp"
	"github.com/somefunprojects/kaagaz/view"
)

func makeCRLFGoForReview(items, v int) string {
	var b strings.Builder
	b.WriteString("package p\r\n\r\n")
	for i := range items {
		fmt.Fprintf(&b, "// pad %02d a\r\n// pad %02d b\r\n// pad %02d c\r\n// pad %02d d\r\n", i, i, i, i)
		fmt.Fprintf(&b, "func F%02d() int {\r\n\treturn %d\r\n}\r\n", i, v+i)
		fmt.Fprintf(&b, "// after %02d a\r\n// after %02d b\r\n// after %02d c\r\n// after %02d d\r\n", i, i, i, i)
	}
	return b.String()
}

// TestZZCRLFUIRemovedLineCommentRefused checks Open Questions (d) & (e) through
// the real UI: clicking the gutter of a removed line in a CRLF Go file calls
// BaseBlock.RowRange, which hardcodes "\n" and refuses with
// "Base file changed — reload the review".
func TestZZCRLFUIRemovedLineCommentRefused(t *testing.T) {
	l, s := chgLoop(t, map[string]string{"a.go": makeCRLFGoForReview(3, 1)}, map[string]string{"a.go": makeCRLFGoForReview(3, 100)}, "a.go")
	w := l.W
	s.size.Y = 3000
	for range 4 {
		s.frame()
	}
	p, ok := w.CodeRemovedPoint("return 2")
	if !ok {
		t.Fatal("premise: CodeRemovedPoint(\"return 2\") not visible")
	}
	s.driver().Click(p, 1)
	s.frame()
	if w.comp == nil {
		t.Errorf("clicking removed line gutter in CRLF Go file refused to open comment composer: msg=%q", w.Message())
	}
}

// TestZZCRLFUITopBoundaryEditStaysTickedAndFolded checks Open Questions (b) & (e)
// through the real UI (ActMark, dropDriftedFolds, and ReviewedDrifted): ticking
// and folding a middle item in a CRLF Go file, then prepending "// " to its
// first shown context line (or deleting the EOL of the unshown line above it),
// leaves the item unticked-free (Drifted=false, ReviewedDrifted=0) and still
// folded in the workspace.
func TestZZCRLFUITopBoundaryEditStaysTickedAndFolded(t *testing.T) {
	l, s := chgLoop(t, map[string]string{"a.go": makeCRLFGoForReview(3, 1)}, map[string]string{"a.go": makeCRLFGoForReview(3, 100)}, "a.go")
	w := l.W
	for range 4 {
		s.frame()
	}
	snap := w.ReviewComposite()
	if snap == nil || snap.Doc == nil || len(snap.Doc.Items) != 3 {
		t.Fatalf("premise: expected 3 items")
	}
	mid := snap.Doc.Items[1]
	head, ok := snap.Head(mid.Content)
	if !ok {
		t.Fatal("premise: no head for mid")
	}
	w.codeAction(s.h, head, reviewcomp.ActMark)
	s.frame()
	if strings.Contains(w.Message(), "Unsaved") {
		t.Fatalf("premise: tick refused before edit: %q", w.Message())
	}
	if !w.rv.code.fold[mid.Content] {
		w.setFolds(true, mid.Content)
		s.frame()
	}

	// With default Context=3 around "\treturn 101\r\n", the 3 shown context lines
	// above are "// pad 01 c\r\n", "// pad 01 d\r\n", "func F01() int {\r\n".
	// Prepend "// " to the first shown line "// pad 01 c".
	doc := w.Document()
	bs := doc.Buf.Snapshot()
	p := strings.Index(bs.Text().String(), "// pad 01 c")
	if p < 0 {
		t.Fatal("premise: first shown line not found")
	}
	cs, err := change.New(bs.Text().Len(), change.Replace{Start: p, End: p, Text: "// "})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := doc.Buf.Apply(buffer.Tx{Actor: view.Human, Base: bs.Rev(), Changes: cs, Group: buffer.GroupNew}); err != nil {
		t.Fatal(err)
	}
	s.frame()

	snap = w.ReviewComposite()
	if !snap.Drifted(mid.Content) {
		t.Errorf("prepending '// ' to first shown line of CRLF Go item left Drifted=false, want true")
	}
	if got := snap.ReviewedDrifted(); got != 1 {
		t.Errorf("prepending '// ' to first shown line of CRLF Go item left ReviewedDrifted()=%d, want 1", got)
	}
	if w.rv.code.fold[mid.Content] {
		t.Errorf("prepending '// ' to first shown line of CRLF Go item left fold closed (dropDriftedFolds did not reopen)")
	}
}
