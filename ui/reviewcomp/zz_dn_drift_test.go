package reviewcomp

import (
	"fmt"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/view"
)

// Review of t3/deleted-neighbour (08442752a), open question: the live diff
// after the reader's own unsaved edit no longer lines up with the review's
// base spans. The changed item skips a block because the review says
// another item's pure deletion covers it, but the deletion's own window
// (fixed at build, anchored) no longer holds the block's line, so the
// removed row is painted in no item. On editor bb3c38c33 the same rows are
// painted (twice) in every case below.

// zzDNRemovedRows counts, per live text window of vd in snap, the removed
// rows painted that contain needle; it returns the total and a breakdown.
func zzDNRemovedRows(t *testing.T, snap *Snapshot, vd *view.Document, needle string) (int, string) {
	t.Helper()
	bs := vd.Buf.Snapshot()
	total := 0
	var b strings.Builder
	for i := range snap.Len() {
		vi := snap.Item(i)
		if vi.Kind != view.TextWindow || vi.Text == nil || vi.Text.Doc != vd || vi.Text.Window == nil {
			continue
		}
		win, ok := vi.Text.Window(bs)
		if !ok {
			continue
		}
		n := 0
		for _, blk := range win.Blocks {
			n += dnCountNeedle(blk.Lines, needle)
		}
		total += n
		fmt.Fprintf(&b, " item %d window [%d,%d] blocks %d: %d;", vi.ID, win.First, win.Last, len(win.Blocks), n)
	}
	return total, b.String()
}

// zzDNEdit applies one unsaved reader edit to vd: replace old (first
// occurrence in the live text) with repl.
func zzDNEdit(t *testing.T, vd *view.Document, old, repl string) {
	t.Helper()
	s0 := vd.Buf.Snapshot()
	off := strings.Index(s0.Text().String(), old)
	if off < 0 {
		t.Fatalf("premise: %q not in buffer", old)
	}
	cs, err := change.New(s0.Text().Len(), change.Replace{Start: off, End: off + len(old), Text: repl})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := vd.Buf.Apply(buffer.Tx{Actor: view.Human, Base: s0.Rev(), Changes: cs}); err != nil {
		t.Fatal(err)
	}
}

// The reader starts typing a deleted function back by hand (its doc comment
// and header, or just its header) at the gap, reading the removed rows: the
// rows still removed (the body) must stay painted somewhere.
func TestZZDNRetypedHeaderHidesDeletedBody(t *testing.T) {
	compactOld := strings.Join([]string{
		"package p", "", "func keep0() {}", "func keep1() {}", "func keep2() {}",
		"func gone() {", "\tprintln(\"gone body\")", "}",
		"func chg() int {", "\tx := 1", "\treturn x", "}",
		"func tail0() {}", "func tail1() {}", "",
	}, "\n")
	gofmtOld := strings.Join([]string{
		"package p", "", "func keep0() {}", "", "func keep1() {}", "",
		"// gone does a thing.", "func gone() {", "\tprintln(\"gone body\")", "}", "",
		"// chg does a thing.", "func chg() int {", "\tx := 1", "\treturn x", "}", "",
		"func tail0() {}", "",
	}, "\n")
	mergedOld := strings.Join([]string{
		"package p", "", "func keep0() {}",
		"func gone() {", "\tprintln(\"gone body\")", "}",
		"func chg() int {", "\treturn 1", "}",
		"func tail0() {}", "",
	}, "\n")
	cases := []struct {
		name, old, new string
		at, typed      string // the reader types typed in place of at
	}{
		{"Compact", compactOld,
			strings.Replace(strings.Replace(compactOld, "func gone() {\n\tprintln(\"gone body\")\n}\n", "", 1), "x := 1", "x := 2", 1),
			"func chg() int {\n", "func gone() {\nfunc chg() int {\n"},
		{"GofmtCommentAndHeader", gofmtOld,
			strings.Replace(strings.Replace(gofmtOld, "// gone does a thing.\nfunc gone() {\n\tprintln(\"gone body\")\n}\n\n", "", 1), "x := 1", "x := 2", 1),
			"// chg does", "// gone does a thing.\nfunc gone() {\n// chg does"},
		{"MergedWithChangedHeader", mergedOld,
			strings.Replace(strings.Replace(mergedOld, "func gone() {\n\tprintln(\"gone body\")\n}\n", "", 1), "func chg() int {\n\treturn 1\n", "func chg() string {\n\treturn \"1\"\n", 1),
			"func chg() string {\n", "func gone() {\nfunc chg() string {\n"},
	}
	for _, c := range cases {
		for _, ctx := range []int{0, 1, 3} {
			t.Run(fmt.Sprintf("%s/ctx%d", c.name, ctx), func(t *testing.T) {
				doc, vd, bufs := buildReviewDocSplit(t, "a.go", c.old, c.new, true)
				if len(doc.Items) != 2 {
					t.Fatalf("premise: want 2 items, got %d", len(doc.Items))
				}
				src := New(bufs)
				t.Cleanup(src.Close)
				o := tintOpts(tintTheme())
				o.Context = ctx
				src.Update(doc, o)
				if n, where := zzDNRemovedRows(t, src.Current(), vd, "gone body"); n != 1 {
					t.Fatalf("premise: before the edit the deleted body painted %d times, want 1:%s", n, where)
				}
				zzDNEdit(t, vd, c.at, c.typed)
				if n, where := zzDNRemovedRows(t, src.Current(), vd, "gone body"); n == 0 {
					t.Errorf("after the reader types the header back, the still-removed body row is painted in no item:%s", where)
				}
			})
		}
	}
}
