package reviewcomp

import (
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/view"
)

// SMALL: sectionNow overwrites Cells[1].Text with "%d of %d reviewed" when a
// live reviewed item drifts. On a hidden section row, Cells[1] is view.CellFold
// (the chevron), corrupting the hidden row.
func TestHyd2HiddenSectionNowClobbersFoldCell(t *testing.T) {
	f := newHideFixture(t, 1)
	f.write("g/zz_gen.go", "package g\n\nvar V = 2\n")
	if err := f.sess.ReloadWith(f.load(), nil); err != nil {
		t.Fatal(err)
	}
	it := f.item("g/zz_gen.go")
	if err := f.sess.Mark(it.Content); err != nil {
		t.Fatal(err)
	}
	doc := f.sess.Doc()
	vd, err := f.bufs.Acquire("g/zz_gen.go")
	if err != nil {
		t.Fatal(err)
	}
	defer f.bufs.Release("g/zz_gen.go")

	gen := Hidden(0).With(reviewdoc.SectionGenerated, true)
	s := New(f.bufs)
	defer s.Close()
	s.Update(doc, hideOpts(gen))
	snap := s.Current()

	bs := vd.Buf.Snapshot()
	cs, err := change.New(bs.Text().Len(), change.Replace{Start: len("package g\n\nvar V = "), End: len("package g\n\nvar V = 2"), Text: "9"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := vd.Buf.Apply(buffer.Tx{Actor: view.Human, Base: bs.Rev(), Changes: cs, Group: buffer.GroupNew}); err != nil {
		t.Fatal(err)
	}
	words, h := sectionRow(snap, reviewdoc.SectionGenerated)
	if strings.Contains(words, "reviewed") || h.Cells[1].Text != "" {
		t.Fatalf("sectionNow clobbered hidden Generated fold cell: words=%q cells=%+v", words, h.Cells)
	}
}
