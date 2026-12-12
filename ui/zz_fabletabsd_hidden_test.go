package ui

import (
	"os"
	"path/filepath"
	"testing"
)

// rev-tabs-d: can any close, move, split, turn, restart or sleep leave
// unsaved edits in no tab without asking (R85b per document)?
//
// The class these tests are about: the safety net ("a document whose last
// holder goes while it is unsaved becomes a file tab", buffers.go release)
// still counts holders (tab.holds > 0), not what is SHOWN (shownBy). The
// review's buffers hold a file while the review's tab is closed, so every
// path that lets go of the last shown view WITHOUT going through a close
// prompt leaves the unsaved text held by the closed review only: in no tab,
// nothing asked, nothing said.

// fableReviewHolds makes b.go a live item of the review (changed on disk),
// held by the review's buffers and not a file tab.
func fableReviewHolds(t *testing.T, w *Workspace, s *surface) *tab {
	t.Helper()
	p := filepath.Join(w.cfg.Root, "b.go")
	data, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, append(data, []byte("\n// changed\n")...), 0o644); err != nil {
		t.Fatal(err)
	}
	w.Run(s.h, CmdReviewReload)
	s.settle()
	b := w.tabs["b.go"]
	if b == nil || b.holds == 0 || w.fileTab(b) != nil {
		t.Fatalf("setup: b.go is not held by the review alone (open %v)", b != nil)
	}
	return b
}

// fableCloseReview closes the review's tab; nothing may ask (the caller made
// sure another tab shows what is unsaved).
func fableCloseReview(t *testing.T, w *Workspace, s *surface) {
	t.Helper()
	s.key("cmd-alt-R")
	s.key("cmd-W")
	s.settle()
	if w.reviewTab() != nil || w.ModalText() != "" {
		t.Fatalf("setup: the review's tab did not just close (prompt %q, %q)", w.ModalText(), w.Message())
	}
}

// fableHidden fails the test if b's unsaved text is shown in no open tab and
// nothing asks about it.
func fableHidden(t *testing.T, w *Workspace, b *tab, how string) {
	t.Helper()
	if !b.doc.Modified() {
		t.Fatalf("%s: the unsaved text itself is gone, nothing asked (prompt %q, %q)", how, w.ModalText(), w.Message())
	}
	if !w.shownBy(b, true, nil) && w.ModalText() == "" {
		t.Fatalf("%s: b.go has unsaved edits and is shown in no tab; nothing asked (left %q | right %q, holds %d, said %q)",
			how, sideTitles(w, paneLeft), sideTitles(w, paneRight), b.holds, w.Message())
	}
}

// BIG. The review's tab is closed (cmd-W on it: silent, a search's results
// show the file). The person edits b.go in the results, then searches the
// same words again: the edit took the match away, the results refresh and
// b.go's excerpt goes. With the review's tab open, or no review of b.go,
// the file "stays open" as a tab. With the review's tab closed its unsaved
// text is in no tab, and nothing asked.
func TestFableTabsDSearchAgainHidesUnsaved(t *testing.T) {
	w, s, f := newSearch(t)
	b := fableReviewHolds(t, w, s)
	f.res["beta"] = hits(false, false, "a.go:1", "b.go:1")
	s.searchFor("beta")
	if w.listResults() == nil || !w.listResults().bufs.held["b.go"] {
		t.Fatalf("setup: the results do not show b.go (%q)", w.Message())
	}
	b.ed.ReplaceText(0, 0, "// unsaved\n")
	s.frame()
	fableCloseReview(t, w, s)
	f.res["beta"] = hits(false, false, "a.go:1", "a.go:3") // b.go no longer matches
	s.searchFor("beta")
	if w.listResults() == nil || w.listResults().bufs.held["b.go"] {
		t.Fatalf("setup: the results were not refreshed without b.go (%q)", w.Message())
	}
	fableHidden(t, w, b, "the same search again, b.go's excerpt gone")
}

// The same class by an agent's hand: `dt show` (OpenMultibuffer, Control.Show
// with no title) replaces the excerpts of the "Excerpts" tab the person was
// editing in.
func TestFableTabsDShowReplacingExcerptsHidesUnsaved(t *testing.T) {
	w, s, _ := newSearch(t)
	b := fableReviewHolds(t, w, s)
	if err := w.OpenMultibuffer(s.h, []string{"b.go:1-2"}); err != nil {
		t.Fatal(err)
	}
	s.settle()
	b.ed.ReplaceText(0, 0, "// unsaved\n")
	s.frame()
	fableCloseReview(t, w, s)
	if err := w.OpenMultibuffer(s.h, []string{"a.go:1-2"}); err != nil {
		t.Fatal(err)
	}
	s.settle()
	fableHidden(t, w, b, "the Excerpts tab's entries replaced")
}

// Control: the same steps with the review's tab left open keep b.go shown
// (the review's tab), so the failures above are the closed review's hold
// and not the refresh itself. Passes today.
func TestFableTabsDSearchAgainWithReviewOpenKeepsShown(t *testing.T) {
	w, s, f := newSearch(t)
	b := fableReviewHolds(t, w, s)
	f.res["beta"] = hits(false, false, "a.go:1", "b.go:1")
	s.searchFor("beta")
	b.ed.ReplaceText(0, 0, "// unsaved\n")
	s.frame()
	f.res["beta"] = hits(false, false, "a.go:1", "a.go:3")
	s.searchFor("beta")
	if w.listResults() == nil || w.listResults().bufs.held["b.go"] {
		t.Fatalf("setup: the results were not refreshed without b.go (%q)", w.Message())
	}
	fableHidden(t, w, b, "review open")
}
