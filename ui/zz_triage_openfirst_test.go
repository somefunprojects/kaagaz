package ui

import "testing"

// Product fault shown by TestZZFFOpenFirstStaleListSnapFailsToLandExcerpt:
// when a folded file has no open tab (released by any clean reload while
// folded), unfolding it via CmdItemNext starts an async read ("loading…").
// landPending (ui/foldfile.go:168-176) runs after the next frame's paint
// without checking whether the file's read is still waiting (cv.bufs.waiting);
// it clears cv.landAfter and calls landItem, which finds no live TextWindow
// (ui/callorder.go:281-305) and falls back to landHead, leaving the caret
// stuck on the head even after the file finishes loading.
func TestZZTriageOpenFirstReleasedFoldedTabStrandsCaretOnHead(t *testing.T) {
	l, s := fcSurface(t, 4)
	defer l.Close()
	w := l.W
	fcTabsCaughtUp(t, l, s, 4)

	ffFold(t, w, s, "a/a.go", true)

	// Reload while a/a.go is folded so the full build releases its clean tab.
	w.Run(s.h, CmdReviewReload)
	s.until("reloaded while folded", func() bool {
		return !w.Busy() && !w.rv.loading && !w.codeBuilding()
	})
	s.frame()
	if w.tabs["a/a.go"] != nil {
		t.Fatalf("premise: expected clean folded a/a.go tab to be released on reload")
	}

	w.ReviewList().Unfocus(paneHost{s.h})
	w.dropAim()
	w.Run(s.h, CmdItemNext)
	s.until("unfolded and idle", func() bool {
		return !w.Busy() && !w.codeBuilding() && !w.fileFoldedNow("a/a.go")
	})
	s.frame()

	if it := w.caretItem(); it == nil || it.Header.Title != "a/a.go" {
		t.Fatalf("after CmdItemNext into folded, tab-released a/a.go: caretItem() = %v (want caret inside live excerpt)", it)
	}
}
