package reviewcomp

import (
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/view"
)

// Open question (a): readerCtx is keyed by the excerpt group's index within
// the item, and the grouping is not stable while the item is unchanged. Here
// func H is one item with two parts (lines 3 and 6) bound as one group. The
// reader grows its bottom side (below line 6) by 4. The reader then types ten
// lines between the two parts (unsaved; H's ContentID is unchanged), so the
// next build splits H into two groups. Group 0 is now the line-3 part alone,
// and it inherits the "after" count the reader grew under line 6: it paints
// seven lines under line 3, deep into the reader's own new lines, while the
// line-6 part (now group 1), whose bottom the reader actually grew, shows
// the default. On editor 90f1fcbbf group 0 shows the default (3 below).
func TestZZGRGroupSplitDoesNotMoveGrownSideToOtherPart(t *testing.T) {
	var b strings.Builder
	b.WriteString("package p\n\nfunc H() {\n\ta := 1\n\tb := 2\n\tc := 3\n\td := 4\n\t_, _, _, _ = a, b, c, d\n}\n")
	for i := range 20 {
		b.WriteString("// filler " + string(rune('a'+i)) + "\n")
	}
	base := b.String()
	v1 := strings.Replace(base, "a := 1", "a := 10", 1)
	v1 = strings.Replace(v1, "d := 4", "d := 40", 1)
	doc, vd, bufs := buildReviewDocSplit(t, "f.go", base, v1, true)
	isH := func(it *reviewdoc.Item) bool { return slicesHasDecl(it, "func H") }
	src := New(bufs)
	t.Cleanup(src.Close)
	o := Options{Context: 3}
	hID, w1 := itemWindowLines(t, doc, src.Update(doc, o), vd, isH)
	if len(w1) != 1 || w1[0] != [2]int{0, 9} {
		t.Fatalf("premise: H shows %v, want one group [0 9]", w1)
	}
	if !src.Grow(hID, 0, 4) {
		t.Fatal("premise: Grow(0, 4) refused")
	}
	if _, w := itemWindowLines(t, doc, src.Update(doc, o), vd, isH); len(w) != 1 || w[0] != [2]int{0, 13} {
		t.Fatalf("premise: grown H after reload shows %v, want [0 13]", w)
	}

	// The reader types ten lines after "b := 2" (line 4): parts now at lines 3 and 16.
	s0 := vd.Buf.Snapshot()
	at := strings.Index(s0.Text().String(), "\tc := 3")
	cs, err := change.New(s0.Text().Len(), change.Replace{Start: at, End: at, Text: strings.Repeat("\t// typed\n", 10)})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := vd.Buf.Apply(buffer.Tx{Actor: view.Human, Base: s0.Rev(), Changes: cs}); err != nil {
		t.Fatal(err)
	}
	_, w2 := itemWindowLines(t, doc, src.Update(doc, o), vd, isH)
	if len(w2) != 2 {
		t.Fatalf("premise: after the reader's insertion H shows %v, want two groups", w2)
	}
	t.Logf("after split: %v (line-3 part default would be [0 6]; line-16 part grown would be [13 23])", w2)
	if w2[0] != [2]int{0, 6} {
		t.Errorf("line-3 part shows %v, want [0 6]: the grown bottom of the line-6 part moved onto it (group key shifted)", w2[0])
	}
}

func slicesHasDecl(it *reviewdoc.Item, d string) bool {
	for _, x := range it.Decls {
		if x == d {
			return true
		}
	}
	return false
}
