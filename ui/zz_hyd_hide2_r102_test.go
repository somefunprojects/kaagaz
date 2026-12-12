package ui

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/somefunprojects/kaagaz/agentport/fake"
	"github.com/somefunprojects/kaagaz/comments"
	"github.com/somefunprojects/kaagaz/internal/work"
	"github.com/somefunprojects/kaagaz/review/changeset"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/review/wsfacts"
	"github.com/somefunprojects/kaagaz/ui/reviewcomp"
)

// SMALL (R102): bulkOf walks all doc.Items including hidden sections and calls
// x.Section() -> pathkind.IsGenerated (strings.ToLower) on every hidden item
// when marking a visible section (Code).
func TestHyd2R102MarkCodeSectionCost(t *testing.T) {
	run := func(n int) uint64 {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "main.go"), []byte("package main\n\nfunc main() {}\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		cs := syntheticHiddenGeneratedChangeSet(dir, n)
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
			return !w.Busy() && !w.rv.loading && !w.codeBuilding() && w.rv.shown != nil && w.rv.order != nil && w.rv.code.src.Current().Heads() == 2
		})
		s.frame()
		var m0, m1 runtime.MemStats
		work.Start()
		runtime.ReadMemStats(&m0)
		items, what := w.bulkOf(nil, reviewcomp.ActMarkLane+fmt.Sprint(int(reviewdoc.SectionCode)))
		w.markMany(items, what)
		s.frame()
		runtime.ReadMemStats(&m1)
		_ = work.Stop()
		return m1.Mallocs - m0.Mallocs
	}
	lo, hi := run(20), run(2000)
	t.Logf("mark_code_section allocs: 20 -> %d, 2000 -> %d", lo, hi)
	if hi > lo*3+100 {
		t.Fatalf("mark_code_section grew with hidden files: 20 -> %d allocs, 2000 -> %d allocs", lo, hi)
	}
}
