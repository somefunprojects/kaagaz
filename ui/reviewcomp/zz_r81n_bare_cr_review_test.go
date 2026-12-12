package reviewcomp

import (
	"context"
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/text/buffer"

	"github.com/somefunprojects/kaagaz/review/bytetext"
	"github.com/somefunprojects/kaagaz/view"
)

// R81N review: rows split where the diff splits (a lone CR ends a row), so
// everything that counts rows must count the same rows.

func r81nDeletedSnap(t *testing.T, path, oldText string) (*Snapshot, view.Item) {
	t.Helper()
	doc := buildReviewDocWithDeletes(t,
		map[string]string{path: oldText},
		map[string]string{path: "\x00gone"},
	)
	src := New(&memBuffers{docs: map[string]*view.Document{}})
	t.Cleanup(src.Close)
	snap := src.Update(doc, Options{MaxFiles: 64})
	items := findFileTextItems(snap, path)
	if len(items) != 1 || items[0].Text.EnsureDoc == nil {
		t.Fatalf("premise: expected 1 deferred deleted copy, got %d", len(items))
	}
	return snap, items[0]
}

// RowRange's base line numbers (a comment's lines on removed rows) are in
// the same unit as its rows: row r of a block is line first+(r-r0)
// whichever range it is asked in, and a lone CR, which ends a row, ends a
// line there too (the diff's lines, bytetext).
func TestZZR81NRowRangeLinesAfterLoneCR(t *testing.T) {
	for _, oldText := range []string{
		"a\rb\rc\n",
		"\rx\ny\n",
		"p\r\r\nq\r\nr\n",
		"a\nb\rc\rd\r",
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
		bt := bytetext.New([]byte(oldText))
		if len(b.Rows) != bt.Lines() {
			t.Fatalf("%q: premise: rows %q, diff lines %d", oldText, b.Rows, bt.Lines())
		}
		n := len(b.Rows)
		_, _, _, wholeLast, ok := b.RowRange(0, n-1)
		if !ok {
			t.Fatalf("%q: RowRange(0,%d) refused", oldText, n-1)
		}
		for r := range n {
			start, _, first, last, ok := b.RowRange(r, r)
			if !ok {
				t.Errorf("%q: RowRange(%d,%d) refused", oldText, r, r)
				continue
			}
			want := 0
			for want+1 < bt.Lines() && bt.LineStart(want+1) <= start {
				want++
			}
			if first != want || last != want {
				t.Errorf("%q: row %d (%q) is base line %d..%d, want the diff's line %d (RowRange(0,%d) ends at line %d)",
					oldText, r, b.Rows[r], first, last, want, n-1, wholeLast)
			}
		}
	}
}

// A deleted file of lines that each hold a lone CR: 150 "\n" lines are 300
// of the diff's lines, so the drawn block is cut (past tintRemovedMax) to
// tintRemovedShown rows. BaseHome says the same before and after EnsureDoc:
// the 10th row is home, the 11th is not.
func TestZZR81NDeletedLoneCRCutAgreesAcrossEnsureDoc(t *testing.T) {
	var sb strings.Builder
	for i := range 150 {
		fmt.Fprintf(&sb, "a%03d\rb%03d\n", i, i)
	}
	oldText := sb.String()
	snap, it := r81nDeletedSnap(t, "gone300.txt", oldText)
	row10 := strings.Index(oldText, "b004") // rows a000 b000 ... a004 b004: the 10th
	row11 := strings.Index(oldText, "a005")
	_, in10 := snap.BaseHome("gone300.txt", row10)
	_, in11 := snap.BaseHome("gone300.txt", row11)
	if it.Text.EnsureDoc() == nil {
		t.Fatal("premise: EnsureDoc nil")
	}
	_, in10a := snap.BaseHome("gone300.txt", row10)
	_, in11a := snap.BaseHome("gone300.txt", row11)
	if !in10 || in11 || !in10a || in11a {
		t.Errorf("BaseHome rows 10/11: before EnsureDoc %v/%v, after %v/%v; want true/false both", in10, in11, in10a, in11a)
	}
	// and the drawn block, after EnsureDoc, is the cut one
	d := it.Text.EnsureDoc()
	blks := snap.BaseBlocks(it.ID, d.Buf.Snapshot())
	if len(blks) != 1 || len(blks[0].Rows) != tintRemovedShown {
		var rows int
		if len(blks) > 0 {
			rows = len(blks[0].Rows)
		}
		t.Errorf("drawn blocks %d, first with %d rows; want 1 cut to %d", len(blks), rows, tintRemovedShown)
	}
}

// Random deleted files of blanks, CRs and LFs: the drawn rows are the
// diff's lines without endings, and on every row exactly its trailing
// blanks are marked visible, none out of the row (rowBlanks and the lone-CR
// loop count the drawn rows).
func TestZZR81NDeletedRowsBlanksRandom(t *testing.T) {
	rng := rand.New(rand.NewPCG(81, 14))
	empty := view.NewDocument("", buffer.Options{})
	t.Cleanup(empty.Close)
	alpha := []byte("a \t\r\n")
	for iter := range 3000 {
		raw := make([]byte, 1+rng.IntN(14))
		for i := range raw {
			raw[i] = alpha[rng.IntN(len(alpha))]
		}
		lf, crs := lfOnly(raw)
		res := diffFile(context.Background(), lf, false, crs, empty.Buf.Snapshot(), 1<<30)
		if res == nil || len(res.blocks) != 1 {
			t.Fatalf("%d %q: premise: res %v", iter, raw, res)
		}
		blk := res.blocks[0]
		bt := bytetext.New(raw)
		var want []string
		for i := range bt.Lines() {
			want = append(want, string(bytetext.TrimEOL(bt.Line(i))))
		}
		if !slices.Equal(blk.Lines, want) {
			t.Errorf("%q: rows %q, want the diff's lines %q", raw, blk.Lines, want)
			continue
		}
		for k, row := range blk.Lines {
			var bl [][2]int
			if k < len(blk.Blanks) {
				bl = blk.Blanks[k]
			}
			ts := len(strings.TrimRight(row, " \t"))
			for j := range len(row) {
				in := slices.ContainsFunc(bl, func(r [2]int) bool { return j >= r[0] && j < r[1] })
				if j >= ts && !in {
					t.Errorf("%q: row %d %q: trailing blank at %d not marked (blanks %v)", raw, k, row, j, bl)
					break
				}
			}
			for _, r := range bl {
				if r[0] < 0 || r[1] > len(row) || r[0] >= r[1] {
					t.Errorf("%q: row %d %q: blank range %v outside the row", raw, k, row, r)
				}
			}
		}
		if len(blk.Blanks) > len(blk.Lines) {
			t.Errorf("%q: %d blank rows for %d rows", raw, len(blk.Blanks), len(blk.Lines))
		}
	}
}

// Rows of a large deleted file with many lone CRs are cut in linear time.
func TestZZR81NCutLinesLFLinear(t *testing.T) {
	big := []byte(strings.Repeat("x\r", 1<<20))
	lf, _ := lfOnly(big)
	st := time.Now()
	rows := cutLinesLF(lf)
	if d := time.Since(st); d > 2*time.Second || len(rows) != 1<<20 {
		t.Errorf("1M lone-CR rows: %d rows in %v", len(rows), d)
	}
	st = time.Now()
	_ = cutBytesEnd(big, 0, len(big), 1<<21, 10)
	if d := time.Since(st); d > 2*time.Second {
		t.Errorf("cutBytesEnd over 1M rows took %v", d)
	}
}
