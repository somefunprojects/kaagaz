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

// Nonstop agent writes delivering new review loads faster than one sliced
// composite build takes: refreshCode calls Source.Begin on every new doc,
// dropping the in-progress build and restarting from row 0. The review never
// appears (ReviewComposite().Doc stays nil).
func TestZZNeonR102FNonstopAgentWritesStarveFirstReview(t *testing.T) {
	const nFiles = 2000
	defer func(n int) { codeStep = n }(codeStep)
	codeStep = 128 * 64 // ~16 frames per build, as 10000+ files at default codeStep

	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "main.go"), []byte("package main\n\nfunc main() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	baseCS := syntheticMassiveChangeSet(dir, nFiles)
	book, err := comments.OpenBook(&comments.MemJournal{}, comments.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = book.Close() })

	loadReady := make(chan struct{})
	loadWait := make(chan struct{})
	w, err := New(Config{
		Root: dir, Base: "HEAD", Book: book, Marks: reviewdoc.NewMemStore(), Port: fake.New(), Strict: true,
		ReviewLoad: func(ctx context.Context, _ string, _ changeset.Options) (*changeset.ChangeSet, *wsfacts.Facts, error) {
			select {
			case loadReady <- struct{}{}:
			case <-ctx.Done():
				return nil, nil, ctx.Err()
			}
			select {
			case <-loadWait:
			case <-ctx.Done():
				return nil, nil, ctx.Err()
			}
			cs := *baseCS
			return &cs, nil, nil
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

	// Trigger and land loads every 3 frames (simulating nonstop agent writes
	// landing faster than one sliced build takes): each new load calls
	// refreshCode -> Source.Begin and drops the build in progress.
	waitResult := func() {
		for {
			w.mu.Lock()
			ready := w.rvRes != nil
			w.mu.Unlock()
			if ready {
				return
			}
			runtime.Gosched()
			time.Sleep(time.Millisecond)
		}
	}
	for round := 0; round < 10; round++ {
		w.reviewDirty.Store(true)
		frame()
		<-loadReady
		loadWait <- struct{}{}
		waitResult()
		// One frame to take the new load in (restarts the build), plus 2 frames of build progress.
		for k := 0; k < 3; k++ {
			frame()
			if w.ReviewComposite().Doc != nil {
				return // review appeared
			}
		}
	}
	t.Fatalf("after %d loads (each followed by 3 build frames) with nonstop agent writes, the review never appeared (ReviewComposite().Doc == nil; every new load dropped the in-progress build)", w.ReviewLoads())
}

// Holding fold-all while a build is in passIndex: Refold resets
// (bd.phase, bd.i) = (passIndex, 0) on every call. When passIndex spans more
// than one frame, repeated fold-all presses starve the build forever.
func TestZZNeonR102FFoldAllHeldStarvesPassIndex(t *testing.T) {
	const nFiles = 3000
	defer func(n int) { codeStep = n }(codeStep)
	codeStep = 128 * 64 // 8192 ticks: passIndex over ~9000+ items takes >= 2 frames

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

	// Wait for first load to start building.
	for i := 0; w.rv.shown == nil; i++ {
		frame()
		if i > 2000 {
			t.Fatal("first load never landed")
		}
		time.Sleep(time.Millisecond)
	}
	// Hold fold-all every frame while the first build runs.
	for i := 0; i < 120; i++ {
		w.foldAll(foldToggle)
		frame()
		if w.ReviewComposite().Doc != nil && !w.codeBuilding() {
			return
		}
	}
	t.Fatalf("after 120 frames with fold-all held during build, the review never finished building (Doc=%v, building=%v; Refold resets passIndex cursor to 0)", w.ReviewComposite().Doc != nil, w.codeBuilding())
}

// Pressing fold-all in a single UI call does O(N) work (allocating sha256
// digests in LiveSig and cloning cell slices in Refold for every item), so
// single-call UI work grows linearly with the number of changed files.
func TestZZNeonR102FFoldAllWorkGrowsWithFiles(t *testing.T) {
	sizes := []int{125, 500, 2000}
	mallocs := make([]uint64, len(sizes))
	for idx, nFiles := range sizes {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "main.go"), []byte("package main\n\nfunc main() {}\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		cs := syntheticMassiveChangeSet(dir, nFiles)
		book, err := comments.OpenBook(&comments.MemJournal{}, comments.Options{})
		if err != nil {
			t.Fatal(err)
		}
		w, err := New(Config{
			Root: dir, Base: "HEAD", Book: book, Marks: reviewdoc.NewMemStore(), Port: fake.New(), Strict: true,
			ReviewLoad: func(context.Context, string, changeset.Options) (*changeset.ChangeSet, *wsfacts.Facts, error) {
				return cs, nil, nil
			},
		}, "main.go")
		if err != nil {
			_ = book.Close()
			t.Fatal(err)
		}
		w.SetWake(func() {})
		h := &perfHost{}
		c := &testCanvas{keep: true}
		now := time.Date(2026, 11, 26, 12, 0, 0, 0, time.UTC)
		frame := func() {
			now = now.Add(16 * time.Millisecond)
			c.texts = c.texts[:0]
			w.Frame(h, port.FrameInfo{Now: now, Size: port.Point{X: 1200, Y: 900}, Scale: 1}, c, testShaper{W: 8})
		}
		for i := 0; ; i++ {
			frame()
			if w.ReviewComposite().Doc != nil && !w.codeBuilding() {
				break
			}
			if i > 5000 {
				w.Close()
				_ = book.Close()
				t.Fatalf("files=%d: first composite never came in", nFiles)
			}
			time.Sleep(time.Millisecond)
		}
		// Ensure all items are open before measuring a single foldClose call.
		w.foldAll(foldOpen)
		for w.codeBuilding() {
			frame()
		}
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		w.foldAll(foldClose)
		runtime.ReadMemStats(&after)
		mallocs[idx] = after.Mallocs - before.Mallocs
		w.Close()
		_ = book.Close()
	}
	t.Logf("single foldAll(foldClose) mallocs: %d (125 files), %d (500 files), %d (2000 files)", mallocs[0], mallocs[1], mallocs[2])
	if mallocs[2] > mallocs[0]*2+64 {
		t.Fatalf("single UI foldAll call work grows with files: %d mallocs at 125 files, %d at 500 files, %d at 2000 files", mallocs[0], mallocs[1], mallocs[2])
	}
}
