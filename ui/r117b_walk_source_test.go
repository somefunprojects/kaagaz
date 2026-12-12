package ui

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/review/changeset"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
)

// R117 B piece 3b, front's ruling 4 (R103 p3): the tick-time look at the
// tree (since 3b a git re-list) runs off the UI goroutine: a tick never
// waits for it and is never refused while it runs.
func TestR117b3bTickNeverWaitsForTheRelist(t *testing.T) {
	dir := t.TempDir()
	root := filepath.Join(dir, "ws")
	commit, err := NewScratchWorkspace(root, map[string]string{"a.go": "package a\n\nconst A = 1\n", "b.go": "package a\n\nconst B = 1\n"})
	if err != nil {
		t.Fatal(err)
	}
	fcWrite(t, root, "a.go", "package a\n\nconst A = 2\n")
	fcWrite(t, root, "b.go", "package a\n\nconst B = 2\n")
	l, err := OpenLoop(LoopOptions{Root: root, StateDir: filepath.Join(dir, "state"), Base: commit, Open: "a.go", Font: testFont(), ManualAgent: true, Strict: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	s := newSurface(t, l.W)
	w := l.W
	w.Run(s.h, CmdReviewPane)
	s.settle()
	if w.rv.shown == nil || len(w.rv.shown.Items) < 2 {
		t.Fatalf("premise: the review did not load two items: %q", w.Message())
	}
	orig := reviewMoved
	started, release := make(chan struct{}), make(chan struct{})
	reviewMoved = func(ctx context.Context, cs *changeset.ChangeSet) (string, error) {
		select {
		case <-started:
		default:
			close(started)
		}
		select {
		case <-release:
		case <-ctx.Done():
		}
		return "", nil
	}
	t.Cleanup(func() { reviewMoved = orig })
	items := w.rv.shown.Items
	t0 := time.Now()
	w.markMany(items[:1], items[0].Header.Title)
	w.markMany(items[1:2], items[1].Header.Title) // a second tick while the first look still runs
	if d := time.Since(t0); d > 500*time.Millisecond {
		t.Errorf("two ticks took %v: they waited for the look", d)
	}
	select {
	case <-started:
	case <-time.After(10 * time.Second):
		t.Fatal("no look at the tree was asked by the tick")
	}
	for _, it := range w.rv.shown.Items[:2] {
		if it.State != reviewdoc.Reviewed {
			t.Errorf("%s not ticked while the look runs (refused?): %q", it.Header.Title, w.Message())
		}
	}
	close(release)
	s.settle()
}
