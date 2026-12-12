package ui

import (
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/view"
)

// Promise (close piece 1, R95): Discard all on a results tab never drops
// unsaved text of a file the person did not see named in the prompt.
//
// Regression vs editor (ui/mbview.go:397,411; ui/sides.go:336;
// ui/buffers.go:175,397): when a results tab alone shows two unsaved files
// b.go and c.go, and a comment box is open on c.go inside that results tab,
// onlyIn skips w.comp.tab so the close prompt names ONLY b.go. Answering
// Discard all computes allDropped(onlyHere(p), drops) == true and sets the
// single boolean p.bufs.discard = true for the whole multibuffer, parks the
// comment box (clearing w.comp), and closes p — releasing c.go with
// discard=true and calling c.go.Drop(), silently losing c.go's unnamed
// unsaved text.
func TestZZCloseR3ResultsDiscardAllDropsUnnamedCommentBoxFile(t *testing.T) {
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
	if bTab == nil || cTab == nil {
		t.Fatalf("premise: results tab did not hold b.go and c.go (b=%v c=%v)", bTab != nil, cTab != nil)
	}
	if w.fileTab(bTab) != nil || w.fileTab(cTab) != nil {
		t.Fatal("premise: b.go and c.go should only be in the results tab")
	}

	// Both b.go and c.go have unsaved edits.
	agentEdit(t, bTab.doc.Buf)
	agentEdit(t, cTab.doc.Buf)
	s.settle()

	// Open a comment box on c.go's item inside the results tab.
	if err := w.MultibufferGoTo(s.h, "var C = 1"); err != nil {
		t.Fatal(err)
	}
	s.settle()
	w.Run(s.h, CmdComment)
	s.settle()
	if w.comp == nil || w.comp.tab != cTab || w.comp.mb == nil || w.comp.mbItem == 0 {
		t.Fatalf("premise: comment box not open on c.go in results tab: comp=%+v", w.comp)
	}

	// Close the results tab: prompt names only b.go (not c.go).
	w.CloseMultibuffer(s.h)
	s.frame()
	txt := w.ModalText()
	if !w.CloseModalOpen() || !strings.Contains(txt, "b.go") || strings.Contains(txt, "c.go") {
		t.Fatalf("premise: expected prompt naming only b.go (not c.go), got open=%v text=%q", w.CloseModalOpen(), txt)
	}

	// Answer Discard all for b.go.
	w.TestAnswerCloseModal(ChooseDiscardAll)
	s.frame()

	// c.go was never named in the prompt: its unsaved text must not be dropped.
	if w.tabs["c.go"] == nil {
		t.Fatalf("Discard all on results tab silently dropped unnamed c.go (removed from workspace tabs; CloseState=%+v)", cTab.doc.CloseState())
	}
	if cs := cTab.doc.CloseState(); cs.Kept == view.KeptDiscarded {
		t.Fatalf("Discard all on results tab silently marked unnamed c.go as KeptDiscarded: %+v", cs)
	}
	if got := cTab.doc.Buf.Snapshot().Text().String(); !strings.Contains(got, "// agent\n") {
		t.Fatalf("unnamed c.go lost its unsaved text: %q", got)
	}
}
