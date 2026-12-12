package ui

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/agentport/fake"
	"github.com/somefunprojects/kaagaz/comments"
	"github.com/somefunprojects/kaagaz/internal/work"
	"github.com/somefunprojects/kaagaz/review/changeset"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/review/wsfacts"
	"github.com/somefunprojects/kaagaz/ui/reviewcomp"
	"github.com/somefunprojects/kaagaz/view"
)

// BIG (R102): Clicking a section tick box (markLane:) runs bulkOf, markManyOf,
// Patch (or a refused Patch before Begin), and synchronous autoFold/RefoldItems
// over all N items on the UI thread in one call, including for hidden sections.
func TestZZStTickSection2500ItemsCost(t *testing.T) {
	run := func(n int, hidden bool) (uint64, time.Duration) {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "main.go"), []byte("package main\n\nfunc main() {}\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		var cs *changeset.ChangeSet
		if hidden {
			cs = syntheticHiddenGeneratedChangeSet(dir, n)
		} else {
			cs = syntheticHiddenGeneratedChangeSet(dir, 0)
			files := cs.Files[:0]
			for i := range n {
				rel := fmt.Sprintf("pkg/file%04d.go", i)
				f := *cs.Files[0]
				f.OldPath, f.NewPath = rel, rel
				ch := f.Changes[0]
				ch.Path = rel
				f.Changes = []changeset.Change{ch}
				files = append(files, &f)
			}
			cs.Files = files
		}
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
		s := newSurface(t, w)
		w.Run(s.h, CmdReviewPane)
		s.until("review ready", func() bool {
			return !w.Busy() && !w.rv.loading && !w.codeBuilding() && w.rv.shown != nil && w.rv.order != nil && w.rv.code.doc == w.rv.shown
		})
		s.frame()
		sec := reviewdoc.SectionCode
		if hidden {
			sec = reviewdoc.SectionGenerated
		}
		snap := w.ReviewComposite()
		var id view.ItemID
		for _, i := range snap.LaneHeads() {
			if it := snap.Item(i); it.Head != nil && it.Head.Cells[0].Text == sec.String() {
				id = it.ID
				break
			}
		}
		if id == 0 {
			t.Fatalf("no %v lane head", sec)
		}
		act := reviewcomp.ActMarkLane + strconv.Itoa(int(sec))
		var m0, m1 runtime.MemStats
		work.Start()
		runtime.ReadMemStats(&m0)
		t0 := time.Now()
		w.codeAction(s.h, id, act)
		dt := time.Since(t0)
		runtime.ReadMemStats(&m1)
		_ = work.Stop()
		return m1.Mallocs - m0.Mallocs, dt
	}

	t.Run("shown_code_25_vs_2500", func(t *testing.T) {
		loA, loT := run(25, false)
		hiA, hiT := run(2500, false)
		t.Logf("tick shown Code: 25 -> %d allocs (%v), 2500 -> %d allocs (%v)", loA, loT, hiA, hiT)
		if hiA > loA*10+500 {
			t.Fatalf("ticking Code section grew linearly with 2500 items on UI thread (R102): 25 -> %d allocs (%v), 2500 -> %d allocs (%v)", loA, loT, hiA, hiT)
		}
	})
	t.Run("hidden_generated_25_vs_2500", func(t *testing.T) {
		loA, loT := run(25, true)
		hiA, hiT := run(2500, true)
		t.Logf("tick hidden Generated: 25 -> %d allocs (%v), 2500 -> %d allocs (%v)", loA, loT, hiA, hiT)
		if hiA > loA*10+500 {
			t.Fatalf("ticking hidden Generated section grew linearly with 2500 items on UI thread (R102): 25 -> %d allocs (%v), 2500 -> %d allocs (%v)", loA, loT, hiA, hiT)
		}
	})
}
