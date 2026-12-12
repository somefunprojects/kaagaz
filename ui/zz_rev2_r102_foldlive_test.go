package ui

// Second review of R102 round 1 (8c2ebcb7): liveness of the composite's
// build in slices. Every fold (setFolds -> refreshCode -> Source.Begin)
// drops the build under way and starts over from the first row. A review
// whose build spans frames (10000 files: several frames at codeStep) never
// takes in what the person asks while they keep asking faster than one
// build: held fold keys (key repeat about every 2 frames) leave the pane on
// the composite of before the first press for as long as they are held.

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/agentport/fake"
	"github.com/somefunprojects/kaagaz/comments"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/review/changeset"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/review/wsfacts"
)

func TestZZRev2R102FoldKeysHeldStarveTheBuild(t *testing.T) {
	const nFiles = 2000
	defer func(n int) { codeStep = n }(codeStep)
	codeStep = 128 * 64 // a build of several frames, as one of 10000+ files is at codeStep, whatever the machine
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
	// the first composite in
	for i := 0; ; i++ {
		frame()
		if w.ReviewComposite().Doc != nil && !w.codeBuilding() {
			break
		}
		if i > 5000 {
			t.Fatal("the first composite never came in")
		}
		time.Sleep(time.Millisecond)
	}
	frames := 0
	for w.reviewCode() != nil && frames == 0 {
		// how many frames one build takes, alone (begun as a theme's
		// change begins one: a fold builds nothing since R103 Stage 0
		// part 3, the builder change, said in its report)
		w.foldAll(foldClose)
		w.rv.code.words = ""
		w.refreshCode()
		for w.codeBuilding() {
			frame()
			frames++
		}
	}
	if w.reviewCode() == nil {
		t.Skip("no review code view in this harness")
	}
	t.Logf("one fold's build alone: %d frames", frames)
	// fold all / open all held: a toggle every 2 frames, for 10 builds' time,
	// from the first frame of a build under way (begun as a theme's change
	// begins one: since R103 Stage 0 part 3 a fold begins none), which
	// must end however the keys are held
	w.rv.code.words = ""
	w.refreshCode()
	if !w.codeBuilding() {
		t.Fatal("premise: a build under way")
	}
	before := w.ReviewComposite()
	commits, during, ended := 0, 0, false
	for i := 0; i < 10*frames+20; i++ {
		if i%2 == 0 {
			w.foldAll(foldToggle)
			if w.codeBuilding() {
				during++
			}
		}
		frame()
		if s := w.ReviewComposite(); s != before {
			commits++
			before = s
		}
		if !w.codeBuilding() {
			ended = true
		}
	}
	if during < 2 {
		t.Fatalf("premise: fold keys pressed while the build was under way (%d were)", during)
	}
	if !ended {
		t.Fatalf("fold keys held for %d frames (one build takes %d): the build under way never ended; each press restarted it from its first row", 10*frames+20, frames)
	}
	if commits == 0 {
		t.Fatalf("fold keys held for %d frames (one build takes %d): the pane never took in a fold; each press restarted the build from its first row", 10*frames+20, frames)
	}
}
