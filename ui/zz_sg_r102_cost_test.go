package ui

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/agentport/fake"
	"github.com/somefunprojects/kaagaz/comments"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/review/changeset"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/review/wsfacts"
)

// TestZZSGR102CopyChangedPerFrameAndAutoFoldCost checks R102 with 2000 files,
// 3 open tabs, and 1 dirty past-cap copy tab:
//  1. Snapshot.Item on any clean copy HeadItem calls copyChanged -> FoldedChanged
//     -> changedFolded -> maps.Keys -> slices.Collect, allocating on every read.
//  2. reviewedNow calls changedFolded() per item inside autoFold's loop, so
//     scanning 2000 reviewed items invokes changedFolded() 2000 times.
func TestZZSGR102CopyChangedPerFrameAndAutoFoldCost(t *testing.T) {
	makeRig := func(t *testing.T, nFiles int, reviewedAll bool) (*Workspace, int) {
		t.Helper()
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "main.go"), []byte("package main\n\nfunc main() {}\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		for _, i := range []int{0, 1, nFiles - 1} {
			rel := fmt.Sprintf("pkg/file%04d.go", i)
			p := filepath.Join(dir, rel)
			if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
				t.Fatal(err)
			}
			body := fmt.Sprintf("package pkg\n\nfunc F%04d() int {\n\treturn %d\n}\n", i, i+1)
			if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		baseCS := syntheticHiddenGeneratedChangeSet(dir, 0)
		files := make([]*changeset.FileChange, 0, nFiles)
		for i := range nFiles {
			rel := fmt.Sprintf("pkg/file%04d.go", i)
			body := fmt.Sprintf("package pkg\n\nfunc F%04d() int {\n\treturn %d\n}\n", i, i+1)
			oldBody := fmt.Sprintf("package pkg\n\nfunc F%04d() int {\n\treturn 0\n}\n", i)
			f := *baseCS.Files[0]
			f.OldPath, f.NewPath = rel, rel
			f.Old = changeset.Entry{Data: []byte(oldBody), Size: int64(len(oldBody))}
			f.New = changeset.Entry{Data: []byte(body), Size: int64(len(body))}
			ch := f.Changes[0]
			ch.Path = rel
			ch.Old = []byte("\treturn 0\n")
			ch.New = []byte(fmt.Sprintf("\treturn %d\n", i+1))
			f.Changes = []changeset.Change{ch}
			files = append(files, &f)
		}
		baseCS.Files = files
		book, err := comments.OpenBook(&comments.MemJournal{}, comments.Options{})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = book.Close() })
		w, err := New(Config{
			Root: dir, Base: "HEAD", Book: book, Marks: reviewdoc.NewMemStore(), Port: fake.New(), Strict: true,
			ReviewLoad: func(context.Context, string, changeset.Options) (*changeset.ChangeSet, *wsfacts.Facts, error) {
				return baseCS, nil, nil
			},
		}, "main.go")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(w.Close)
		w.SetWake(func() {})
		s := newSurface(t, w)
		s.size = port.Point{X: 1100, Y: 400}
		w.Run(s.h, CmdReviewPane)
		s.until("review ready", func() bool {
			return !w.Busy() && !w.rv.loading && !w.codeBuilding() && w.rv.shown != nil && w.rv.code.doc == w.rv.shown
		})
		s.frame()

		if reviewedAll {
			cs := make([]reviewdoc.ContentID, len(w.rv.shown.Items))
			for i, it := range w.rv.shown.Items {
				cs[i] = it.Content
			}
			if _, err := w.rv.sess.MarkAll(cs); err != nil {
				t.Fatal(err)
			}
			w.refreshReview()
			s.until("marked built", func() bool { return !w.codeBuilding() && w.rv.code.doc == w.rv.shown })
			s.frame()
		}

		// Open 3 tabs: two live files and one past-cap copy file; dirty the copy tab.
		for _, i := range []int{0, 1, nFiles - 1} {
			rel := fmt.Sprintf("pkg/file%04d.go", i)
			w.setFocus(s.h, paneLeft)
			if err := w.Open(s.h, rel, nil); err != nil {
				t.Fatal(err)
			}
			s.until("open "+rel, func() bool { return w.cur != nil && w.cur.path == rel })
		}
		dirtyRel := fmt.Sprintf("pkg/file%04d.go", nFiles-1)
		s.driver().Type("/*dirty*/ ")
		s.frame()

		snap := w.ReviewComposite()
		copyHeadIdx := -1
		for _, it := range w.rv.shown.Items {
			if snap.IsCopy(it.Content) && it.NewPath != dirtyRel {
				if hd, ok := snap.Head(it.Content); ok {
					if idx, ok := snap.Index(hd); ok {
						copyHeadIdx = idx
						break
					}
				}
			}
		}
		if copyHeadIdx < 0 {
			t.Fatal("premise: no clean copy head found")
		}
		return w, copyHeadIdx
	}

	t.Run("SnapshotItemAllocsOnCleanCopyWith1DirtyCopyTab", func(t *testing.T) {
		w, copyHeadIdx := makeRig(t, 2000, false)
		snap := w.ReviewComposite()
		_ = snap.Item(copyHeadIdx) // warm tab.sum memo on the dirty tab
		allocs := testing.AllocsPerRun(50, func() {
			_ = snap.Item(copyHeadIdx)
		})
		if allocs > 0 {
			t.Errorf("snap.Item(clean copy HeadItem) allocates %.1f times/op with 1 dirty copy tab (calls changedFolded + maps.Keys + slices.Collect per HeadItem)", allocs)
		}
	})

	t.Run("ReviewedNowScansChangedFoldedPerItem", func(t *testing.T) {
		measure := func(n int) (uint64, time.Duration) {
			w, _ := makeRig(t, n, true)
			var m0, m1 runtime.MemStats
			runtime.ReadMemStats(&m0)
			t0 := time.Now()
			for _, x := range w.rv.shown.Items {
				_ = w.reviewedNow(x)
			}
			dt := time.Since(t0)
			runtime.ReadMemStats(&m1)
			return m1.Mallocs - m0.Mallocs, dt
		}
		a100, t100 := measure(100)
		a2000, t2000 := measure(2000)
		if a2000 > 500 {
			t.Errorf("reviewedNow re-runs changedFolded() per item: 100 items -> %d allocs (%v), 2000 items -> %d allocs (%v)", a100, t100, a2000, t2000)
		}
	})
}
