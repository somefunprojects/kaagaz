package ui

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/agentport/fake"
	"github.com/somefunprojects/kaagaz/comments"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/review/changeset"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/review/wsfacts"
)

// TestR102BuildShowsItsProgress: while the review's composite is built a
// slice a frame (R102), the person sees that it is loading and how far it
// is, files laid out of all of them, and the count goes up frame by frame:
// in the pane's note on the first load (nothing to show yet), in its title
// line on a reload (the last composite shown below meanwhile).
func TestR102BuildShowsItsProgress(t *testing.T) {
	const nFiles = 2000
	defer func(n int) { codeStep = n }(codeStep)
	codeStep = 128 * 64 // small slices: many frames, whatever the machine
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
	now := time.Date(2026, 11, 26, 12, 0, 0, 0, time.UTC)
	frame := func() {
		now = now.Add(16 * time.Millisecond)
		c.texts = c.texts[:0]
		w.Frame(h, port.FrameInfo{Now: now, Size: port.Point{X: 1200, Y: 900}, Scale: 1}, c, testShaper{W: 8})
	}
	painted := func(want string) string {
		for _, s := range c.texts {
			if strings.Contains(s, want) {
				return s
			}
		}
		return ""
	}
	// watch follows one build to its end: the counts it showed, in order
	watch := func(what string, shown func() string) []int {
		t.Helper()
		var seen []int
		for i := 0; i < 2000; i++ {
			frame()
			done, total, building := w.ReviewProgress()
			if !building {
				if len(seen) == 0 {
					time.Sleep(time.Millisecond)
					continue // not begun yet (the load is read off the UI goroutine)
				}
				return seen
			}
			if total == 0 {
				continue
			}
			if total != nFiles {
				t.Fatalf("%s: %d files counted, want %d", what, total, nFiles)
			}
			want := fmt.Sprintf("laying out %d of %d files", done, total)
			if s := shown(); !strings.Contains(s, want) {
				t.Fatalf("%s: frame %d shows %q, want %q", what, i, s, want)
			}
			if n := len(seen); n == 0 || seen[n-1] != done {
				seen = append(seen, done)
			}
			if !w.Busy() {
				t.Fatalf("%s: not Busy while the composite is built", what)
			}
			time.Sleep(time.Millisecond) // the load's goroutine, if any
		}
		t.Fatalf("%s: the build did not end in 2000 frames (seen %v)", what, seen)
		return nil
	}
	advanced := func(what string, seen []int) {
		t.Helper()
		if len(seen) < 3 {
			t.Fatalf("%s: progress shown %v: want it to go up over several frames", what, seen)
		}
		for i := 1; i < len(seen); i++ {
			if seen[i] <= seen[i-1] {
				t.Fatalf("%s: progress went %v", what, seen)
			}
		}
	}

	// the first load: the pane's note, with nothing else to show
	first := watch("first load", func() string { return painted("Loading review: laying out") })
	advanced("first load", first)
	if snap := w.ReviewComposite(); snap.Doc == nil || len(w.rv.shown.Items) != nFiles {
		t.Fatalf("after the build: composite of %v, %d items", snap.Doc != nil, len(w.rv.shown.Items))
	}
	if s := painted("laying out"); s != "" {
		t.Fatalf("after the build the pane still says %q", s)
	}

	// a reload: the title line, over the last composite
	last := w.ReviewComposite()
	w.reviewDirty.Store(true)
	again := watch("reload", func() string {
		if w.ReviewComposite() != last {
			t.Fatal("reload: the composite shown changed before its build was done")
		}
		s, _ := w.Coverage()
		return s
	})
	advanced("reload", again)
	if w.ReviewComposite() == last {
		t.Fatal("reload: the new composite never came in")
	}
	if s, _ := w.Coverage(); strings.Contains(s, "laying out") {
		t.Fatalf("after the reload the title says %q", s)
	}
}
