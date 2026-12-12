package ui

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/view"
)

// A file in a hidden section (Tests) can have one item kept visible (Kept(it)
// == true, e.g. a t.Skip suspicion) and another item hidden (normal test edit).
// Because reviewParts tracks searched files by Header.Title rather than per
// item, searching the kept item marks the whole file title as searched, so the
// hidden item is never added to missed — causing a silent miss ("no matches"
// with 0 files not searched) for text that exists only in the hidden item.
func TestZZXfamFind3PartialHiddenFileSilentMiss(t *testing.T) {
	dir := t.TempDir()
	root := filepath.Join(dir, "ws")
	files := ScratchFiles("")
	var base, edited strings.Builder
	base.WriteString("package t\n\nimport \"testing\"\n\nfunc TestKept(t *testing.T) {\n\tx := 1\n\t_ = x\n}\n\n")
	edited.WriteString("package t\n\nimport \"testing\"\n\nfunc TestKept(t *testing.T) {\n\tx := 2 //nolint\n\t_ = x\n}\n\n")
	for i := range 30 {
		fmt.Fprintf(&base, "func pad%d() int { return %d }\n", i, i)
		fmt.Fprintf(&edited, "func pad%d() int { return %d }\n", i, i)
	}
	base.WriteString("\nfunc TestHidden(t *testing.T) {\n\ty := 1\n\t_ = y\n}\n")
	edited.WriteString("\nfunc TestHidden(t *testing.T) {\n\ty := 2 // partial_hidden_only_needle\n\t_ = y\n}\n")
	files["t/t_test.go"] = base.String()
	files["a/a.go"] = rfA0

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
	fcWrite(t, root, "t/t_test.go", edited.String())
	l.W.Run(s.h, CmdReviewReload)
	s.until("t_test.go has 2 items in review", func() bool {
		return !l.W.Busy() && !l.W.rv.loading && !l.W.codeBuilding() && l.W.rv.shown != nil &&
			len(ffItemsOf(l.W, "a/a.go")) >= 1 && len(ffItemsOf(l.W, "t/t_test.go")) >= 2
	})
	l.W.setFocus(s.h, paneRight)
	for range 3 {
		s.frame()
	}

	// Hide Tests: TestKept (with t.Skip) remains shown, while TestHidden is hidden.
	l.W.Run(s.h, CmdHideTests)
	s.until("Tests hidden", func() bool {
		return !l.W.codeBuilding() && l.W.rv.code.hide.Has(reviewdoc.SectionTests)
	})
	s.frame()

	// Verify premise: t/t_test.go has 2 items in doc, 1 shown in composite, 1 hidden.
	snap := l.W.ReviewComposite()
	total := 0
	for _, it := range l.W.rv.shown.Items {
		if it.Header.Title == "t/t_test.go" {
			total++
		}
	}
	shownTestItems := 0
	for i := 0; i < snap.Len(); i++ {
		it := snap.Item(i)
		if it.Kind != view.TextWindow || it.Text == nil {
			continue
		}
		if ri := snap.ItemOf(it.ID); ri != nil && ri.Header.Title == "t/t_test.go" {
			shownTestItems++
		}
	}
	if total < 2 || shownTestItems != 1 {
		t.Fatalf("premise: t/t_test.go doc items=%d, shown TextWindows=%d (want >=2 doc items, 1 shown)", total, shownTestItems)
	}

	rfFind(l.W, s, "partial_hidden_only_needle")
	got := l.W.FindCount()
	if !strings.Contains(got, "not searched") {
		t.Fatalf("hidden item of partially-kept file t/t_test.go was silently missed: FindCount() = %q", got)
	}
}
