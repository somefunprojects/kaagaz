package ui

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/review/reviewdoc"
)

// BIG (untick on folded header in hidden section): when a hidden section
// (Tests) hides some items of a file while a Kept item (//nolint) is shown,
// folding the file shows "1 item" on its folded header. Pressing CmdMarkReviewed
// on that folded head ticks the 1 shown item (markMany skips the hidden item).
// Pressing CmdMarkReviewed again to untick it calls allTicked(items) over ALL
// items of the file (including hidden ones), sees the hidden item is unticked,
// and runs markMany ("0 ticked, 1 hidden skipped") instead of unmarkMany —
// making it impossible to untick the folded header with the mark key.
func TestZZFF2MarkKeyOnTickedFoldedHeadInHiddenSectionCannotUntick(t *testing.T) {
	dir := t.TempDir()
	root := filepath.Join(dir, "ws")
	if _, err := NewScratchWorkspace(root, map[string]string{
		"a/a.go":      "package a\n\nfunc A() int {\n\treturn 1\n}\n",
		"t/t_test.go": "package t\n\nfunc T1() int {\n\treturn 1\n}\n\nfunc T2() int {\n\treturn 1\n}\n",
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
	w := l.W
	s := newSurface(t, w)
	s.settle()

	fcWrite(t, root, "a/a.go", "package a\n\nfunc A() int {\n\treturn 2\n}\n")
	fcWrite(t, root, "t/t_test.go", "package t\n\nfunc T1() int {\n\treturn 11 //nolint\n}\n\nfunc T2() int {\n\treturn 22\n}\n")
	w.Run(s.h, CmdReviewPane)
	w.Run(s.h, CmdReviewReload)
	s.until("loaded", func() bool {
		return !w.Busy() && !w.rv.loading && !w.codeBuilding() && w.rv.shown != nil && len(ffItemsOf(w, "t/t_test.go")) == 2
	})
	w.setFocus(s.h, paneRight)
	s.frame()

	// Hide Tests: T1 (Kept via //nolint) remains shown; T2 is hidden.
	w.Run(s.h, CmdHideTests)
	s.until("tests hidden", func() bool {
		return !w.codeBuilding() && w.rv.code.hide == w.rv.hide && len(ffItemsOf(w, "t/t_test.go")) == 1
	})
	s.frame()

	// Place caret in T1, then fold t/t_test.go (caret lands on folded file head).
	s.until("T1 live", func() bool { return w.CodeGoTo(s.h, "return 11 //nolint") == nil })
	s.frame()
	w.Run(s.h, CmdFoldFile)
	s.frame()
	if !w.fileFoldedNow("t/t_test.go") {
		t.Fatal("premise: t/t_test.go not folded")
	}
	if _, ok := w.aimedFile(); !ok {
		t.Fatal("premise: caret not aimed at folded head of t/t_test.go")
	}

	// Press 1: ticks T1 (skips hidden T2).
	w.Run(s.h, CmdMarkReviewed)
	s.frame()
	var t1 *reviewdoc.Item
	for _, it := range w.rv.shown.Items {
		if it.Header.Title == "t/t_test.go" && strings.Contains(strings.Join(it.Decls, ","), "T1") {
			t1 = it
			break
		}
	}
	if t1 == nil || t1.State != reviewdoc.Reviewed {
		t.Fatalf("premise: press 1 did not tick T1 (t1=%v, msg=%q)", t1, w.Message())
	}

	// Press 2 on the ticked folded header must untick T1.
	w.Run(s.h, CmdMarkReviewed)
	s.frame()
	for _, it := range w.rv.shown.Items {
		if it.Header.Title == "t/t_test.go" && strings.Contains(strings.Join(it.Decls, ","), "T1") {
			t1 = it
			break
		}
	}
	if t1.State == reviewdoc.Reviewed || !strings.Contains(w.Message(), "unticked") {
		t.Fatalf("second CmdMarkReviewed on ticked folded header in hidden Tests failed to untick T1: state=%v, msg=%q", t1.State, w.Message())
	}
}
