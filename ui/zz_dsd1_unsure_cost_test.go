package ui

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/review/reviewdoc"
)

// SMALL (added by t3/done-same-doc): when any open tab is unsure (e.g. a disk
// conflict waiting, StampSure sure == false -> computeChangedFolded does not
// cache), one progressNow() call during a build computes changedFolded TWICE:
// once inside cur.ReviewedDrifted() and a second time in progressNow()'s new
// w.changedFoldedList() loop (doubling the snapshot lookups per call).
func TestZZDsd1UnsureTabDoubleComputePerProgressNow(t *testing.T) {
	dir := t.TempDir()
	root := filepath.Join(dir, "ws")
	baseFiles := map[string]string{
		"open.txt": "open\n",
		"gen/g.go": hstGen + "func g0() int {\n\treturn 1\n}\n\nfunc g1() int {\n\treturn 1\n}\n",
	}
	for i := range 20 {
		var b strings.Builder
		b.WriteString("package p\n\n")
		for j := range 5 {
			fmt.Fprintf(&b, "func F%02d_%d() int {\n\treturn 1\n}\n\n", i, j)
		}
		baseFiles[fmt.Sprintf("p%02d.go", i)] = b.String()
	}
	if _, err := NewScratchWorkspace(root, baseFiles); err != nil {
		t.Fatal(err)
	}
	fcWrite(t, root, "gen/g.go", hstGen+"func g0() int {\n\treturn 2\n}\n\nfunc g1() int {\n\treturn 2\n}\n")
	for i := range 20 {
		var b strings.Builder
		b.WriteString("package p\n\n")
		for j := range 5 {
			fmt.Fprintf(&b, "func F%02d_%d() int {\n\treturn 2\n}\n\n", i, j)
		}
		fcWrite(t, root, fmt.Sprintf("p%02d.go", i), b.String())
	}

	l, err := OpenLoop(LoopOptions{Root: root, Base: "HEAD", StateDir: filepath.Join(dir, "state"), Open: "p00.go",
		Font: testFont(), ManualAgent: true, Strict: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	w := l.W
	s := newSurface(t, w)
	s.until("loaded", func() bool {
		return !w.Busy() && !w.rv.loading && !w.codeBuilding() && w.rv.shown != nil && w.rv.code.doc == w.rv.shown && w.tabs["p00.go"] != nil
	})
	dsd1OpenG(t, w, s)

	prev := codeStep
	codeStep = 50
	defer func() { codeStep = prev }()
	w.hideSection(reviewdoc.SectionGenerated, false)
	if !w.codeBuilding() {
		t.Fatal("premise: show build finished in one slice")
	}
	dsd1PressGenerated(t, w, s)
	dsd1MidBuild(t, w)

	// Make p00.go unsure via an unsaved edit + disk write (disk conflict).
	dsd1EditTab(t, w, "p00.go", "return 2", "return 777")
	fcWrite(t, root, "p00.go", "package p\n\nfunc F00_0() int {\n\treturn 999\n}\n")
	p00 := w.tabs["p00.go"]
	p00.doc.CheckDisk()
	s.until("p00 unsure", func() bool {
		_, _, _, _, sure := p00.doc.StampSure()
		return !sure
	})
	dsd1MidBuild(t, w)

	looks := 0
	wasLook := changedFoldedLook
	changedFoldedLook = func() { looks++ }
	t.Cleanup(func() { changedFoldedLook = wasLook })

	computes := 0
	wasDecided := changedFoldedDecided
	changedFoldedDecided = func() { computes++ }
	t.Cleanup(func() { changedFoldedDecided = wasDecided })

	w.progressNow()
	t.Logf("one progressNow() call with unsure tab mid-build: computes=%d looks=%d", computes, looks)
	if computes > 1 {
		t.Errorf("one progressNow() call computed changedFolded %d times (looks=%d), want at most 1", computes, looks)
	}
}
