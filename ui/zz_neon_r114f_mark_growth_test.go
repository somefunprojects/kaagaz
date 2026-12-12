package ui

import (
	"fmt"
	"runtime"
	"testing"

	"github.com/somefunprojects/kaagaz/review/bytetext"
	"github.com/somefunprojects/kaagaz/review/changeset"
	"github.com/somefunprojects/kaagaz/review/diffcore"
	"github.com/somefunprojects/kaagaz/review/gounits"
	"github.com/somefunprojects/kaagaz/review/ledger"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
)

// BIG (R102, R103 Stage 0): every single tick (markItem -> refreshReview ->
// foldNew) scans all items in doc.Items calling Item.StartsFolded() (which
// recounts every byte of every diff excerpt) and, whenever any start-folded
// file has been opened by hand, allocates an O(N) map over all old.Items — even
// though a tick is a local mark on the same ledger and never adds or changes a
// file. One tick's UI-thread allocations must stay flat as changed files grow.
func TestZZNeonR114fMarkDoesNotScanAllItemsInFoldNew(t *testing.T) {
	measure := func(nFiles int) (mallocs, bytes uint64) {
		files := make([]*changeset.FileChange, 0, nFiles+1)
		// One generated file that the person will open by hand.
		genOld := []byte("package gen\n\nvar G = 1\n")
		genNew := []byte("package gen\n\nvar G = 2\n")
		files = append(files, &changeset.FileChange{
			OldPath: "gen/g_gen.go", NewPath: "gen/g_gen.go",
			Status: changeset.Modified, Content: changeset.Text,
			Old: changeset.Entry{Mode: 0o644, Data: genOld, Size: int64(len(genOld))},
			New: changeset.Entry{Mode: 0o644, Data: genNew, Size: int64(len(genNew))},
			Changes: []changeset.Change{{
				Kind: changeset.KindHunk, Path: "gen/g_gen.go",
				Hunks: []diffcore.Hunk{{
					Base: bytetext.LineRange{Start: 2, End: 3}, Target: bytetext.LineRange{Start: 2, End: 3},
					BaseOff: 13, TargetOff: 13,
					Old: []byte("var G = 1\n"), New: []byte("var G = 2\n"),
				}},
			}},
		})
		for i := range nFiles {
			p := fmt.Sprintf("pkg%04d/f%04d.go", i/20, i)
			oldB := []byte("package p\n\nvar X = 1\n")
			newB := []byte("package p\n\nvar X = 2\n")
			files = append(files, &changeset.FileChange{
				OldPath: p, NewPath: p,
				Status: changeset.Modified, Content: changeset.Text,
				Old: changeset.Entry{Mode: 0o644, Data: oldB, Size: int64(len(oldB))},
				New: changeset.Entry{Mode: 0o644, Data: newB, Size: int64(len(newB))},
				Changes: []changeset.Change{{
					Kind: changeset.KindHunk, Path: p,
					Hunks: []diffcore.Hunk{{
						Base: bytetext.LineRange{Start: 2, End: 3}, Target: bytetext.LineRange{Start: 2, End: 3},
						BaseOff: 11, TargetOff: 11,
						Old: []byte("var X = 1\n"), New: []byte("var X = 2\n"),
					}},
				}},
			})
		}
		cs := &changeset.ChangeSet{
			Dir:   t.TempDir(),
			Base:  changeset.Rev{Tree: "base-foldnew-growth"},
			Files: files,
		}
		l, err := ledger.Build(gounits.Split(cs))
		if err != nil {
			t.Fatal(err)
		}
		sess, err := reviewdoc.Open(reviewdoc.NewMemStore(), l, reviewdoc.Options{})
		if err != nil {
			t.Fatal(err)
		}
		w := &Workspace{}
		w.rv.sess = sess
		w.rv.load = l
		w.rv.lastDoc = sess.Doc()
		w.rv.shown = sess.Doc()
		// Start with the generated file opened by hand (not in cv.fold).
		w.rv.code.fold = map[reviewdoc.ContentID]bool{}
		w.rv.code.foldSig = map[reviewdoc.ContentID][32]byte{}

		// Pick one ordinary code item to tick.
		var target *reviewdoc.Item
		for _, it := range sess.Doc().Items {
			if !it.StartsFolded() {
				target = it
				break
			}
		}
		if target == nil {
			t.Fatal("premise: no ordinary code item")
		}

		// Warm up one mark + unmark.
		if err := sess.Mark(target.Content); err != nil {
			t.Fatal(err)
		}
		w.refreshReview()
		if err := sess.Unmark(target.Content); err != nil {
			t.Fatal(err)
		}
		w.refreshReview()

		// Measure refreshReview (which calls foldNew) on a single local mark.
		if err := sess.Mark(target.Content); err != nil {
			t.Fatal(err)
		}
		var m0, m1 runtime.MemStats
		runtime.ReadMemStats(&m0)
		w.refreshReview()
		runtime.ReadMemStats(&m1)
		return m1.Mallocs - m0.Mallocs, m1.TotalAlloc - m0.TotalAlloc
	}

	loM, loB := measure(50)
	hiM, hiB := measure(2000)
	t.Logf("refreshReview on 1 local mark: %d allocs (%d B) at 50 files, %d allocs (%d B) at 2000 files", loM, loB, hiM, hiB)
	if hiM > loM*2+10 || hiB > loB*4+4096 {
		t.Fatalf("refreshReview (foldNew) on 1 local mark grew with changed files: %d allocs (%d B) at 50 files, %d allocs (%d B) at 2000 files (violates R102 / R103 Stage 0)",
			loM, loB, hiM, hiB)
	}
}
