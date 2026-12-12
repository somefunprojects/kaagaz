package ui

import (
	"context"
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

// BIG (R102): pressing CmdCallNext (alt-F6) runs callHeads() on the host/UI
// thread, allocating O(N) slices/maps/OrderKeys strings and sorting O(N log N)
// item heads plus scanning snap.Len() on every key press. Work and allocations
// per keypress must stay flat as the number of changed files grows.
func TestZZHydCallOrderStepDoesNotGrowWithChangedFiles(t *testing.T) {
	measure := func(nFiles int) (mallocs, bytes uint64) {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "main.go"), []byte("package main\n\nfunc main() {}\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		cs := syntheticMassiveChangeSet(dir, nFiles)
		book, err := comments.OpenBook(&comments.MemJournal{}, comments.Options{})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = book.Close() })
		w, err := New(Config{
			Root: dir, Base: "HEAD", Book: book, Marks: reviewdoc.NewMemStore(), Port: fake.New(), Strict: true,
			ReviewLoad: func(context.Context, string, changeset.Options) (*changeset.ChangeSet, *wsfacts.Facts, error) {
				return cs, nil, nil
			},
		}, "main.go")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(w.Close)
		w.SetWake(func() {})
		h := &perfHost{}
		c := &testCanvas{keep: true}
		now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
		frame := func() {
			now = now.Add(16 * time.Millisecond)
			c.texts = c.texts[:0]
			w.Frame(h, port.FrameInfo{Now: now, Size: port.Point{X: 1200, Y: 900}, Scale: 1}, c, testShaper{W: 8})
		}
		w.Run(h, CmdReviewPane)
		waitIdle := func() {
			deadline := time.Now().Add(10 * time.Second)
			for time.Now().Before(deadline) {
				frame()
				if !w.Busy() && !w.rv.loading && !w.codeBuilding() && w.rv.shown != nil && w.rv.order != nil && w.rv.code.doc == w.rv.shown && w.rv.code.src.Current().Heads() == nFiles {
					w.loaders.Wait()
					for _, tb := range w.tabs {
						w.syntax.Wait(tb.doc.Buf)
					}
					if snap := w.rv.code.src.Current(); snap != nil {
						for i := range snap.Len() {
							if it := snap.Item(i); it.Text != nil && it.Text.Doc != nil && w.syntax.Has(it.Text.Doc.Buf) {
								w.syntax.Wait(it.Text.Doc.Buf)
							}
						}
					}
					if !w.Busy() && !w.rv.loading && !w.codeBuilding() {
						return
					}
				}
				time.Sleep(time.Millisecond)
			}
			if w.rv.code.src.Current().Heads() != nFiles {
				t.Fatalf("review did not finish building %d heads (got %d)", nFiles, w.rv.code.src.Current().Heads())
			}
			t.Fatalf("workspace did not become idle (busy=%v loading=%v building=%v)", w.Busy(), w.rv.loading, w.codeBuilding())
		}
		waitIdle()
		w.setFocus(h, paneRight)
		frame()

		// Warm up one call-order step so snap.ItemHeads() cache is populated.
		if !w.Run(h, CmdCallNext) {
			t.Fatal("warmup CmdCallNext not taken")
		}
		frame()
		waitIdle()
		runtime.GC()

		// Measure K=5 consecutive fresh steps onto unpainted items (2/N..6/N, never
		// wrapping since nFiles >= 50) and take the minimum so background goroutine
		// allocations from the test process do not pollute the count.
		const samples = 5
		var minM, minB uint64
		for i := range samples {
			var m0, m1 runtime.MemStats
			runtime.ReadMemStats(&m0)
			if !w.Run(h, CmdCallNext) {
				t.Fatalf("CmdCallNext[%d] not taken", i)
			}
			runtime.ReadMemStats(&m1)
			m := m1.Mallocs - m0.Mallocs
			b := m1.TotalAlloc - m0.TotalAlloc
			if i == 0 || m < minM {
				minM = m
			}
			if i == 0 || b < minB {
				minB = b
			}
		}
		return minM, minB
	}

	loM, loB := measure(50)
	hiM, hiB := measure(2000)
	t.Logf("CmdCallNext on UI thread: %d allocs (%d B) at 50 files, %d allocs (%d B) at 2000 files", loM, loB, hiM, hiB)
	if hiM > loM*2+20 || hiB > loB*4+4096 {
		t.Fatalf("CmdCallNext grew with changed files: %d allocs (%d B) at 50 files, %d allocs (%d B) at 2000 files (violates R102)",
			loM, loB, hiM, hiB)
	}
}
