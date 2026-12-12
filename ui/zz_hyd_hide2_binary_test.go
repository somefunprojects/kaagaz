package ui

import (
	"bytes"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/review/reviewdoc"
)

// SMALL: Binary defaults to hidden (defaultHidden), yet Kept keeps any
// Decisions item not in shapeSignals, including SignalBinaryAdded which
// reviewdoc emits on every added or modified binary file (and project.go
// suppresses on binRow). Added/modified binary files are therefore never hidden.
func TestHyd2BinaryAddedIsHiddenByDefault(t *testing.T) {
	dir := t.TempDir()
	root := filepath.Join(dir, "ws")
	png := append([]byte("\x89PNG\r\n\x1a\n"), bytes.Repeat([]byte{0, 1, 2, 0xff}, 100)...)
	if _, err := NewScratchWorkspace(root, map[string]string{
		"a/a.go": "package a\n\nfunc A() int { return 1 }\n",
	}); err != nil {
		t.Fatal(err)
	}
	l, err := OpenLoop(LoopOptions{Root: root, StateDir: filepath.Join(dir, "state"), Open: "a/a.go", Font: testFont(), ManualAgent: true, Strict: true})
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	t.Cleanup(func() {
		if b, ok := l.W.cfg.Marks.(reviewdoc.Behind); ok {
			b.Flush(10 * time.Second)
		}
	})
	s := newSurface(t, l.W)
	s.settle()

	fcWrite(t, root, "a/a.go", "package a\n\nfunc A() int { return 2 }\n")
	fcWrite(t, root, "img/logo.png", string(png))
	l.W.Run(s.h, CmdReviewReload)
	s.until("loaded binary", func() bool {
		return !l.W.Busy() && !l.W.rv.loading && !l.W.codeBuilding() && l.W.rv.shown != nil && len(l.W.rv.shown.Items) == 2 && l.W.rv.code.doc == l.W.rv.shown
	})
	s.frame()

	if shown := strings.Join(hsShown(l.W), " "); strings.Contains(shown, "img/logo.png") {
		t.Fatalf("added binary img/logo.png was NOT hidden when Binary section defaults to hidden (shown=%q)", shown)
	}
}
