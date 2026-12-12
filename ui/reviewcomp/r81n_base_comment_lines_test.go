package reviewcomp

import (
	"testing"

	"github.com/somefunprojects/kaagaz/comments"
)

// A comment on removed rows keeps, once saved (Book.AddBase), the lines its
// box showed while typed (RowRange+1): both the diff's (ruling 3). The
// reviewer's TestZZR81NReview3SavedBaseCommentLinesAreRowRanges asks this of
// comments.MakeAnchor, which a file's own (now-side) text also uses; here it
// is asked of the base comment's own path.
func TestR81NSavedBaseCommentLinesAreRowRanges(t *testing.T) {
	for _, oldText := range []string{
		"a\rb\rc\nd\n", "p\r\r\nq\r\nr\n", "x\r\r\ry\nz\n", "m\r\nn\ro\r\np\r", "l\nm\r\nn\n",
	} {
		snap, it := r81nDeletedSnap(t, "gone.txt", oldText)
		d := it.Text.EnsureDoc()
		if d == nil {
			t.Fatal("premise: EnsureDoc nil")
		}
		blks := snap.BaseBlocks(it.ID, d.Buf.Snapshot())
		if len(blks) != 1 {
			t.Fatalf("%q: premise: %d blocks", oldText, len(blks))
		}
		b := blks[0]
		bk, err := comments.OpenBook(&comments.MemJournal{}, comments.Options{})
		if err != nil {
			t.Fatal(err)
		}
		for r0 := range b.Rows {
			for r1 := r0; r1 < len(b.Rows); r1++ {
				start, end, first, last, ok := b.RowRange(r0, r1)
				if !ok {
					t.Fatalf("%q: RowRange(%d,%d) refused", oldText, r0, r1)
				}
				sel := comments.BaseSelection{Base: "m", Label: "HEAD", Text: string(b.Text), Start: start, End: end}
				v, err := bk.AddBase("gone.txt", sel, "x", comments.Human)
				if err != nil {
					t.Fatalf("%q: AddBase(%d,%d): %v", oldText, start, end, err)
				}
				if v.Anchor.Lines.First != first+1 || v.Anchor.Lines.Last != last+1 {
					t.Errorf("%q rows %d..%d: typed label lines %d..%d, saved %d..%d",
						oldText, r0, r1, first+1, last+1, v.Anchor.Lines.First, v.Anchor.Lines.Last)
				}
			}
		}
		bk.Close()
	}
}
