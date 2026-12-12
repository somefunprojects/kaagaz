package reviewcomp

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/review/changeset"
	"github.com/somefunprojects/kaagaz/review/ledger"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/view"
)

// icr7Files is a review of nFiles files with per items each (one changed
// line every 10), every item reviewed.
func icr7Files(t *testing.T, nFiles, per int) (*reviewdoc.Doc, *lazyMemBuffers) {
	t.Helper()
	root := t.TempDir()
	var a, b strings.Builder
	for i := 0; i < 10*per; i++ {
		fmt.Fprintf(&a, "line %d\n", i)
		if i%10 == 5 {
			fmt.Fprintf(&b, "changed %d\n", i)
		} else {
			fmt.Fprintf(&b, "line %d\n", i)
		}
	}
	name := func(i int) string { return fmt.Sprintf("f%04d.txt", i) }
	for i := range nFiles {
		if err := os.WriteFile(filepath.Join(root, name(i)), []byte(a.String()), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	baseID := gitCommitBase(t, root)
	texts := map[string]string{}
	for i := range nFiles {
		if err := os.WriteFile(filepath.Join(root, name(i)), []byte(b.String()), 0o644); err != nil {
			t.Fatal(err)
		}
		texts[name(i)] = b.String()
	}
	cs, err := changeset.Load(context.Background(), root, baseID, "", changeset.Options{Git: diskGit})
	if err != nil {
		t.Fatal(err)
	}
	l, err := ledger.Build(cs)
	if err != nil {
		t.Fatal(err)
	}
	doc, err := reviewdoc.Build(l, nil, reviewdoc.Options{})
	if err != nil {
		t.Fatal(err)
	}
	for _, it := range doc.Items {
		it.State = reviewdoc.Reviewed
	}
	lb := &lazyMemBuffers{t: t, texts: texts, docs: map[string]*view.Document{}}
	t.Cleanup(func() {
		for _, vd := range lb.docs {
			vd.Close()
		}
	})
	return doc, lb
}

// Open question (a), R102: typing in a reviewed item's context, through
// the item's own OwnEdit as the view calls it, with a frame's asks after
// each keystroke (ReviewedDrifted and 40 rows). The cost of a keystroke
// must not grow with the number of files: 20 files of 10 items against
// 200 files of 10 items (2 000 items). A measure; it passes on this piece
// (see the log), and the zoom case is zz_icr7_r102_test.go.
func TestZZICR7TypingCostFlatInFiles(t *testing.T) {
	measure := func(nFiles int) time.Duration {
		doc, bufs := icr7Files(t, nFiles, 10)
		src := New(bufs)
		t.Cleanup(src.Close)
		o := Options{MaxFiles: 1024}
		src.Update(doc, o)
		settle(t, src, doc, o)
		s := src.Current()
		if got := s.ReviewedDrifted(); got != 0 {
			t.Fatalf("premise: %d drifted", got)
		}
		vd := bufs.docs["f0000.txt"]
		if vd == nil {
			t.Fatal("premise: f0000.txt not opened")
		}
		// the window of the item at "changed 45" (the 5th of file 0)
		var ti *view.TextItem
		for i := range s.Len() {
			vi := s.Item(i)
			if vi.Kind != view.TextWindow || vi.Text == nil || vi.Text.OwnEdit == nil {
				continue
			}
			if it := s.ItemOf(vi.ID); it != nil && it.NewPath == "f0000.txt" && strings.Contains(string(it.Excerpts[0].Parts[0].New), "changed 45\n") {
				ti = vi.Text
				break
			}
		}
		if ti == nil {
			t.Fatal("premise: no live window for changed 45")
		}
		const reps = 200
		t0 := time.Now()
		for k := range reps {
			bs := vd.Buf.Snapshot()
			at := strings.Index(bs.Text().String(), "line 43\n")
			txt := "x"
			if k%10 == 9 {
				txt = "\n" // now and then a new line in the context: the count changes
			}
			icr7Apply(t, vd, change.Replace{Start: at + 4, End: at + 4, Text: txt})
			snap := vd.Buf.Snapshot()
			if win, ok := ti.Window(snap); ok {
				ti.OwnEdit(snap, win.First, win.Last)
			}
			_ = s.ReviewedDrifted()
			for i := range min(40, s.Len()) {
				_ = s.Item(i)
			}
		}
		return time.Since(t0) / reps
	}
	small := measure(20)
	big := measure(200)
	t.Logf("a keystroke and a frame: 20 files (200 items) %v, 200 files (2000 items) %v (%.1fx)", small, big, float64(big)/float64(max(small, 1)))
	if big > 4*small+200*time.Microsecond {
		t.Errorf("a keystroke in one item costs %v in 200 files, %v in 20: R102, per-keystroke work grows with files", big, small)
	}
}
