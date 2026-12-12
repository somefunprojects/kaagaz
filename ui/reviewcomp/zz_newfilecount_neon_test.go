package reviewcomp

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/backend/textsurface"
	"github.com/somefunprojects/kaagaz/review/changeset"
	"github.com/somefunprojects/kaagaz/review/claim"
	"github.com/somefunprojects/kaagaz/review/gounits"
	"github.com/somefunprojects/kaagaz/review/ledger"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/view"
)

// SMALL: When a new binary, huge, or symlink file is folded, Snapshot.Item
// (ui/reviewcomp/project.go:1040-1046) clears the folded count cell's text to
// "" while leaving CellSpring and the empty CellDim in Head.Cells. In
// view/list.go:2076 and 2267-2272, rightW is cellGap and x lands at W-pad,
// triggering x >= W-pad -> hl.cut = true, so PaintedItem.Cut is falsely true
// even on a wide pane where nothing is cut.
func TestZZNewFileCountNeonFoldedNoCountNotCut(t *testing.T) {
	r := newRev3Repo(t)
	r.write("a.txt", "a\n", 0o644)
	r.git("init", "-q")
	r.git("add", "-A")
	r.git("commit", "-qm", "base")
	r.write("four.txt", "1\n2\n3\n4\n", 0o644)
	r.write("b.bin", "a\x00b\n", 0o644)
	r.write("huge.txt", strings.Repeat("h\n", 1500), 0o644)
	r.link("a.txt", "lnk")

	cs, err := changeset.Load(context.Background(), r.root, "HEAD", "", changeset.Options{Git: diskGit, HugeBytes: 2000})
	if err != nil {
		t.Fatal(err)
	}
	l, err := ledger.Build(gounits.Split(cs))
	if err != nil {
		t.Fatal(err)
	}
	sess, err := reviewdoc.Open(reviewdoc.NewMemStore(), l, reviewdoc.Options{})
	if err != nil {
		t.Fatal(err)
	}
	doc := sess.Doc()

	for _, more := range []string{claim.More, ""} {
		src := New(&dirBuffers{t: t, root: r.root, docs: map[string]*view.Document{}})
		f := map[reviewdoc.ContentID]bool{}
		for _, it := range doc.Items {
			f[it.Content] = true
		}
		snap := src.Update(doc, Options{
			ClaimMore: more,
			Fold:      f,
			FoldSig:   map[reviewdoc.ContentID][32]byte{},
			FoldNotes: map[reviewdoc.ContentID]string{},
		})
		th := tintTheme()
		lst := view.NewList(src, th.Code)
		lst.SetTheme(th)
		sf := textsurface.New(lst, textsurface.Options{Cols: 120, Rows: 400})
		sf.Frame(time.Unix(1_000_000, 0))

		painted := map[view.ItemID]view.PaintedItem{}
		for _, p := range lst.PaintedItems() {
			painted[p.ID] = p
		}
		checked := 0
		for _, it := range doc.Items {
			if len(it.Excerpts) != 1 || it.Excerpts[0].Kind != changeset.KindAdd {
				continue
			}
			hd, ok := snap.Head(it.Content)
			if !ok {
				t.Fatalf("more %q: %s: no head", more, it.Header.Title)
			}
			p, ok := painted[hd]
			if !ok {
				t.Fatalf("more %q: %s: folded head not painted", more, it.Header.Title)
			}
			checked++
			if it.Header.Title == "four.txt" {
				if p.Cut {
					t.Fatalf("premise: more %q: four.txt folded head cut at 120 cols: %+v", more, p)
				}
				continue
			}
			if p.Cut {
				t.Errorf("more %q: %s folded head at 120 cols reports PaintedItem.Cut=true (nothing is cut): %+v", more, it.Header.Title, p)
			}
		}
		if checked != 4 {
			t.Fatalf("premise: more %q: checked %d KindAdd items, want 4", more, checked)
		}
		lst.Close()
		src.Close()
	}
}
