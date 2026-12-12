package ui

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/review/reviewdoc"
)

// Opening find while the review's first composite build is still in progress
// (firstBuild() == true: cv.doc != nil, cv.src.Current().Doc == nil, pane
// painting "Loading review: ...") succeeds, searches 0 files, and reports
// plain "no matches" with 0 "files not searched" — a silent miss of every
// file in the review.
func TestZZXfamFindDuringFirstBuildSilentMiss(t *testing.T) {
	dir := t.TempDir()
	root := filepath.Join(dir, "ws")
	files := ScratchFiles("")
	files["a/a.go"] = rfA0
	files["b/b.go"] = rfB0
	files["c/c.go"] = rfC0
	if _, err := NewScratchWorkspace(root, files); err != nil {
		t.Fatal(err)
	}
	l, err := OpenLoop(LoopOptions{Root: root, StateDir: filepath.Join(dir, "state"), Open: Sample, Font: testFont(), ManualAgent: true, Strict: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if b, ok := l.W.cfg.Marks.(reviewdoc.Behind); ok {
			b.Flush(10 * time.Second)
		}
		l.Close()
	})
	s := newSurface(t, l.W)
	s.settle()
	fcWrite(t, root, "a/a.go", rfA1)
	fcWrite(t, root, "b/b.go", rfB1)
	fcWrite(t, root, "c/c.go", rfC1)
	l.W.Run(s.h, CmdReviewReload)
	rfBuilt(t, l.W, s)

	// Simulate the first-build state: a fresh codeView whose Begin has started
	// (cv.doc = w.rv.shown, cv.src.Building() == true, cv.src.Current().Doc == nil).
	// This is the exact state between beginCode() and the first build finishing.
	l.W.rv.code.src.Close()
	l.W.rv.code.list.Close()
	l.W.initCodeView()
	l.W.rv.code.doc = nil
	if !l.W.beginCode() {
		t.Fatal("premise: beginCode did not start first build")
	}
	if !l.W.firstBuild() {
		t.Fatal("premise: expected firstBuild() == true before stepCode")
	}
	l.W.setFocus(s.h, paneRight)

	// Press cmd-F and search for "needle" while firstBuild() is true.
	s.chord('f', 0)
	if l.W.inp == nil {
		// Refusing with findNotHere during firstBuild is acceptable (no silent miss).
		return
	}
	s.typ("needle")
	got := l.W.FindCount()
	if !strings.Contains(got, "not searched") {
		t.Fatalf("during firstBuild() (0 files built yet), FindCount() = %q silently hid all unbuilt files", got)
	}
}
