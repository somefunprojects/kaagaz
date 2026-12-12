package ui

// Fresh review of R103 Stage 0 part 3 (7d29c99e), on the builder's edit of
// TestZZRev2R102FoldKeysHeldStarveTheBuild: since folds build nothing, its
// held keys arrive after the build it measured has ended, and its check
// (the composite changed) is met by the fold alone. A mutant that restarts
// the build on every fold passes it. This keeps its intent: fold keys held
// WHILE a build of the review is under way never starve that build; it
// ends in about the frames it takes alone, and the folds are in.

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

func TestZZRevInplaceFoldKeysHeldDuringBuild(t *testing.T) {
	const nFiles = 2000
	defer func(n int) { codeStep = n }(codeStep)
	codeStep = 128 * 64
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
	if w.reviewCode() == nil {
		t.Fatal("premise: the review's code view")
	}
	rebuild := func() { // as a theme's change does (hooks.go)
		w.rv.code.words = ""
		w.refreshCode()
	}
	// one build alone
	rebuild()
	alone := 0
	for w.codeBuilding() {
		frame()
		alone++
	}
	if alone < 4 {
		t.Fatalf("premise: a build takes several frames (%d)", alone)
	}
	// the same build, fold-all / open-all held through it: a toggle every
	// 2 frames, starting in its first frame
	rebuild()
	if !w.codeBuilding() {
		t.Fatal("premise: a build under way")
	}
	frames, during := 0, 0
	for w.codeBuilding() {
		if frames%2 == 0 {
			w.foldAll(foldToggle)
			if w.codeBuilding() {
				during++
			}
		}
		frame()
		frames++
		if frames > 3*alone+20 {
			t.Fatalf("fold keys held during a build: it has not ended after %d frames (alone it takes %d); each press restarts or holds it back", frames, alone)
		}
	}
	if during < 2 {
		t.Fatalf("premise: the held keys arrived while the build was under way (%d did)", during)
	}
	for i := 0; i < 400 && w.rv.code.foldJob != nil; i++ {
		frame()
	}
	s := w.ReviewComposite()
	t.Logf("alone %d frames; with keys held %d frames (%d presses during it); folded %d of %d", alone, frames, during, s.Folded(), s.Heads())
}
