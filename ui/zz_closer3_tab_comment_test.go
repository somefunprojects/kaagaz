package ui

import (
	"strings"
	"testing"
)

// Promise (close piece 1, R95): closing a dirty file tab (even while a comment
// box is open on it) and answering Discard all closes the tab, keeps the
// comment draft, and drops the tab's unsaved text.
//
// Regression vs editor (ui/buffers.go:544-555,571; ui/comments.go:334,548):
// when a comment box is open on the last dirty file tab (w.comp.tab == t,
// !others), CloseFile opens the close prompt naming that file. Answering
// Discard all runs closeTabNow(h, t, true), which drops the file tab (line
// 548) and calls syncFocus(h) (line 552) BEFORE release(t, true) (line 571)
// calls t.doc.Drop(). syncFocus runs hostComposer -> parkComposer ->
// closeComposer -> sweep(t), which sees t.doc.CloseState().Owed() == true and
// calls keepShown(t) — immediately reopening the closed tab with its discarded
// text so release(t, true) then sees fileTab(t) != nil and returns. (The same
// happens when the tab's neighbour is not a file tab: release returns early on
// w.comp.tab == t, then endModal's syncFocus reopens the tab via keepShown.)
func TestZZCloseR3TabDiscardAllWithCommentBoxReopensTab(t *testing.T) {
	w, s, _ := dirtyTabs(t, []string{"b.go"}, "b.go")
	// Open a comment box with a draft on dirty b.go.
	s.tap("cmd-K")
	s.typeText("keep this draft")
	s.settle()
	bt := w.tabs["b.go"]
	if w.comp == nil || w.comp.tab != bt {
		t.Fatalf("premise: comment box not open on b.go: comp=%+v", w.comp)
	}

	// Close b.go via CloseFile (as clicking b.go's tab x does).
	if err := w.CloseFile(s.h, "b.go"); err != errAsking {
		t.Fatalf("premise: CloseFile(b.go) = %v, want errAsking", err)
	}
	s.frame()
	if !w.CloseModalOpen() || !strings.Contains(w.ModalText(), "b.go") {
		t.Fatalf("premise: close modal did not ask about b.go: open=%v text=%q", w.CloseModalOpen(), w.ModalText())
	}

	// Answer Discard all for b.go: the tab must close and stay closed.
	w.TestAnswerCloseModal(ChooseDiscardAll)
	s.frame()
	if w.CloseModalOpen() {
		t.Fatalf("Discard all left modal open: %q", w.ModalText())
	}
	if w.fileTab(bt) != nil || w.tabs["b.go"] != nil {
		t.Fatalf("Discard all on dirty tab with open comment box did not close/drop b.go: fileTab=%v inTabs=%v msg=%q cs=%+v",
			w.fileTab(bt) != nil, w.tabs["b.go"] != nil, w.Message(), bt.doc.CloseState())
	}
}
