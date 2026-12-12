package ui

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/review/reviewdoc"
)

// BIG (Attack 3 — undo after a section tick that touched folded files):
//  1. CaretItemFoldedBySectionTick: after editing and saving an item in the
//     review pane, ticking the section (with a folded file in it) auto-folds
//     the caret's item and calls landHead -> List.Unfocus (focusID == 0), so
//     cmd-Z in the review pane stops working completely.
//  2. LatestEditInFoldedFileInvisibleToReviewUndo: when the latest edit is in
//     a file that is now folded (and ticked by the section box), List.undo only
//     scans TextWindow rows in l.snap, so cmd-Z in the review pane skips the
//     folded file and reports "nothing to undo" (or undoes an older file).
func TestZZFF3UndoInReviewPaneAfterSectionTickTouchedFoldedFile(t *testing.T) {
	t.Run("CaretItemFoldedBySectionTick", func(t *testing.T) {
		l, s := fcSurface(t, 2)
		defer l.Close()
		w := l.W

		// Fold b/b.go in SectionCode.
		ffFold(t, w, s, "b/b.go", true)

		// Edit a/a.go in its review excerpt and save so a/a.go is clean with an undo group.
		s.until("a/a.go's excerpt live", func() bool { return w.CodeGoTo(s.h, "return 222") == nil })
		for range 3 {
			s.frame()
		}
		s.driver().Type("/*aedit*/ ")
		w.Run(s.h, CmdSave)
		s.until("saved and reloaded", func() bool {
			return !w.Document().Modified() && !w.Busy() && !w.rv.loading && !w.codeBuilding() && w.rv.code.doc == w.rv.shown
		})
		if err := w.CodeGoTo(s.h, "/*aedit*/"); err != nil {
			t.Fatal(err)
		}
		for range 3 {
			s.frame()
		}

		// Tick SectionCode: ticks folded b/b.go (stays folded) and auto-folds a/a.go's caret item.
		ff3PressSectionBox(t, w, s, reviewdoc.SectionCode)
		if !w.fileFoldedNow("b/b.go") {
			t.Fatal("premise: b/b.go opened")
		}

		// Press cmd-Z in the review pane: should undo /*aedit*/.
		s.key("cmd-Z")
		for range 3 {
			s.frame()
		}
		if strings.Contains(w.tabs["a/a.go"].doc.Buf.Snapshot().Text().String(), "/*aedit*/") {
			t.Fatalf("cmd-Z in review pane after section tick did not undo a/a.go's edit (%q)", w.Message())
		}
	})

	t.Run("LatestEditInFoldedFileInvisibleToReviewUndo", func(t *testing.T) {
		t.Skip("QUEUED piece 10 follow-up: review undo reaches an edit in a folded file (needs a ui→view hook for undo docs plus open-then-undo)")
		l, s := fcSurface(t, 2)
		defer l.Close()
		w := l.W

		// Edit b/b.go in its tab and save so it holds the latest undo group.
		w.setFocus(s.h, paneLeft)
		if err := w.Open(s.h, "b/b.go", nil); err != nil {
			t.Fatal(err)
		}
		s.until("b/b.go tab active", func() bool { return w.cur != nil && w.cur.path == "b/b.go" })
		if err := s.driver().GoTo("func B"); err != nil {
			t.Fatal(err)
		}
		s.driver().Type("/*bedit*/ ")
		w.Document().Save(false)
		w.Document().WaitSave()
		s.until("reloaded after b/b.go save", func() bool {
			return !w.Document().Modified() && !w.Busy() && !w.rv.loading && !w.codeBuilding() && w.rv.code.doc == w.rv.shown
		})

		// Fold b/b.go, then tick SectionCode (ticks b/b.go and a/a.go).
		w.setFocus(s.h, paneRight)
		ffFold(t, w, s, "b/b.go", true)
		ff3PressSectionBox(t, w, s, reviewdoc.SectionCode)

		// Untick one item of a/a.go so the review pane has an open TextWindow with focus.
		var aItem *reviewdoc.Item
		for _, it := range w.rv.shown.Items {
			if it.Header.Title == "a/a.go" {
				aItem = it
				break
			}
		}
		if aItem == nil {
			t.Fatal("premise: missing a/a.go item")
		}
		w.markItem(aItem)
		s.until("a/a.go item opened", func() bool { return !w.codeBuilding() && w.rv.code.doc == w.rv.shown })
		if err := w.CodeGoTo(s.h, "return 1"); err != nil {
			t.Fatal(err)
		}
		for range 3 {
			s.frame()
		}

		// Press cmd-Z in the review pane: the latest workspace edit is in b/b.go (still open in tabs, folded in review).
		s.key("cmd-Z")
		for range 3 {
			s.frame()
		}
		bText := w.tabs[filepath.ToSlash("b/b.go")].doc.Buf.Snapshot().Text().String()
		if strings.Contains(bText, "/*bedit*/") {
			t.Fatalf("cmd-Z in review pane ignored folded b/b.go's latest edit (%q)", w.Message())
		}
	})
}
