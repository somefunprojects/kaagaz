package reviewcomp

import (
	"math/rand/v2"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/comments"
	"github.com/somefunprojects/kaagaz/review/bytetext"
	"github.com/somefunprojects/kaagaz/text/rope"
)

// R81N review 3 (ruling 3, 2026-12-07): every line number the review shows
// or sends counts the diff's way. A comment on removed rows shows RowRange's
// lines while it is typed (ui/basecomments.go); once saved, its lines are
// the anchor's (comments.makeAnchor, as Book.AddBase stamps it), which every
// later label, the comment list and delivery (embed/deliver.go,
// agentport/render.go) show or send. Both are of the same text and range,
// so they must be the same numbers.
func TestZZR81NReview3SavedBaseCommentLinesAreRowRanges(t *testing.T) {
	for _, oldText := range []string{
		"a\rb\rc\nd\n",     // below lone CRs
		"p\r\r\nq\r\nr\n",  // "\r\r\n"
		"x\r\r\ry\nz\n",    // "\r\r\r"
		"m\r\nn\ro\r\np\r", // mixed CRLF and lone CR, lone CR at EOF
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
		n := len(b.Rows)
		for r0 := range n {
			for r1 := r0; r1 < n; r1++ {
				start, end, first, last, ok := b.RowRange(r0, r1)
				if !ok {
					t.Fatalf("%q: RowRange(%d,%d) refused", oldText, r0, r1)
				}
				a, err := comments.MakeAnchor(rope.FromString(string(b.Text)), start, end, 0)
				if err != nil {
					t.Fatalf("%q: MakeAnchor(%d,%d): %v", oldText, start, end, err)
				}
				// ui: c.first, c.last = first+1, last+1 (the box's label)
				if a.Lines.First != first+1 || a.Lines.Last != last+1 {
					t.Errorf("%q rows %d..%d %q: typed label lines %d..%d, saved comment's lines %d..%d",
						oldText, r0, r1, b.Text[start:end], first+1, last+1, a.Lines.First, a.Lines.Last)
				}
			}
		}
	}
}

// Every row alone: its bytes in Text read back as the file's original bytes
// (the row then its own ending), and its line is the diff's line there.
// Random texts of lone CRs, "\r\r\n", "\r\r\r", CRLF and a lone CR at EOF.
func TestZZR81NReview3EveryRowReadsBackOnItsDiffLine(t *testing.T) {
	rng := rand.New(rand.NewPCG(3, 81))
	ends := []string{"\n", "\r\n", "\r", "\r\r\n", "\r\r\r", ""}
	for iter := range 300 {
		var sb strings.Builder
		for k := range 1 + rng.IntN(8) {
			if rng.IntN(3) > 0 {
				sb.WriteString(string(rune('a' + k)))
			}
			sb.WriteString(ends[rng.IntN(len(ends)-1)])
		}
		if rng.IntN(2) == 0 {
			sb.WriteString("t") // no ending at EOF
		}
		oldText := sb.String()
		if oldText == "" {
			continue
		}
		snap, it := r81nDeletedSnap(t, "gone.txt", oldText)
		d := it.Text.EnsureDoc()
		if d == nil {
			t.Fatal("premise: EnsureDoc nil")
		}
		blks := snap.BaseBlocks(it.ID, d.Buf.Snapshot())
		if len(blks) != 1 {
			t.Fatalf("%d %q: premise: %d blocks", iter, oldText, len(blks))
		}
		b := blks[0]
		bt := bytetext.New([]byte(oldText))
		if len(b.Rows) != bt.Lines() {
			t.Fatalf("%d %q: rows %q, the diff's lines %d", iter, oldText, b.Rows, bt.Lines())
		}
		for r := range b.Rows {
			start, end, first, last, ok := b.RowRange(r, r)
			if !ok {
				t.Fatalf("%d %q: RowRange(%d) refused", iter, oldText, r)
			}
			ls, le := bt.LineStart(r), len(oldText)
			if r+1 < bt.Lines() {
				le = bt.LineStart(r + 1)
			}
			if start != ls || end != le || first != r || last != r {
				t.Errorf("%d %q: row %d %q is bytes %d..%d %q line %d..%d, want %d..%d %q line %d",
					iter, oldText, r, b.Rows[r], start, end, b.Text[start:end], first, last, ls, le, oldText[ls:le], r)
			}
			if strings.ContainsAny(b.Rows[r], "\r\n") {
				t.Errorf("%d %q: row %d %q holds a line end", iter, oldText, r, b.Rows[r])
			}
		}
	}
}
