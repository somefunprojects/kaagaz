package ui

import (
	"strings"
	"testing"
)

// Close piece 1, round 4 (front's addition to BIG1): a results tab answered
// Discard all whose unsaved c.go the prompt did not name (the comment box
// is on it) does not leave c.go with no holder: the close keeps it shown as
// a file tab, the same document with its unsaved text, as before the piece
// (sweep's keepShown). Not named, not dropped, and not hidden either. The
// named b.go is dropped and gone.
func TestCloseDropR4ResultsUnnamedFileKeptAsTab(t *testing.T) {
	w, _, s := newMemWorkspace(t, map[string]string{
		"a.go": "package main\n",
		"b.go": "package b\n\nvar B = 1\n",
		"c.go": "package c\n\nvar C = 1\n",
	}, "a.go", nil)
	s.settle()
	if err := w.OpenMultibuffer(s.h, []string{"b.go:1-3", "c.go:1-3"}); err != nil {
		t.Fatal(err)
	}
	s.until("results tab open", func() bool { s.frame(); return w.Multibuffer() != nil && w.Focus() == "results" })
	s.settle()
	bTab, cTab := w.tabs["b.go"], w.tabs["c.go"]
	if bTab == nil || cTab == nil || w.fileTab(bTab) != nil || w.fileTab(cTab) != nil {
		t.Fatal("premise: b.go and c.go only in the results tab")
	}
	agentEdit(t, bTab.doc.Buf)
	agentEdit(t, cTab.doc.Buf)
	s.settle()
	cText := cTab.doc.Buf.Snapshot().Text().String()
	if err := w.MultibufferGoTo(s.h, "var C = 1"); err != nil {
		t.Fatal(err)
	}
	s.settle()
	w.Run(s.h, CmdComment)
	s.settle()
	if w.comp == nil || w.comp.tab != cTab || w.comp.mb == nil {
		t.Fatalf("premise: comment box not on c.go in the results tab: %+v", w.comp)
	}

	w.CloseMultibuffer(s.h)
	s.frame()
	if txt := w.ModalText(); !w.CloseModalOpen() || !strings.Contains(txt, "b.go") || strings.Contains(txt, "c.go") {
		t.Fatalf("premise: prompt should name b.go only: open=%v %q", w.CloseModalOpen(), txt)
	}
	w.TestAnswerCloseModal(ChooseDiscardAll)
	s.frame()
	s.settle()

	if w.CloseModalOpen() {
		t.Fatalf("Discard all left the prompt up: %q", w.ModalText())
	}
	if w.Multibuffer() != nil {
		t.Fatal("results tab not closed")
	}
	if w.tabs["b.go"] != nil {
		t.Fatalf("named b.go not dropped: %+v", bTab.doc.CloseState())
	}
	if w.tabs["c.go"] != cTab {
		t.Fatal("unnamed c.go's document is gone or replaced")
	}
	if w.fileTab(cTab) == nil {
		t.Fatal("unnamed c.go has no file tab: its unsaved text is held by nothing the person can see")
	}
	if cs := cTab.doc.CloseState(); !cs.Unsaved() {
		t.Fatalf("unnamed c.go no longer unsaved: %+v", cs)
	}
	if got := cTab.doc.Buf.Snapshot().Text().String(); got != cText {
		t.Fatalf("unnamed c.go's text changed: %q, want %q", got, cText)
	}
}
