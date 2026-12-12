package ui

import (
	"github.com/somefunprojects/kaagaz/view"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

// Close piece 1, round 4 review (rv/closedrop-r4). Promise under attack:
// Discard all drops exactly the documents the prompt named and nothing
// else; a tab it closed stays closed; a dirty document not named is never
// left with nothing holding it (named, or kept reachable, e.g. a file tab).

// r4ReviewRig is a workspace on disk whose review holds b.go and c.go
// (both changed on disk since the base), with a.go open.
func r4ReviewRig(t *testing.T) (*Workspace, *surface, string, string) {
	t.Helper()
	w, s, _ := newSearch(t)
	p := filepath.Join(w.cfg.Root, "b.go")
	data, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	bDisk := string(data) + "\n// changed b\n"
	if err := os.WriteFile(p, []byte(bDisk), 0o644); err != nil {
		t.Fatal(err)
	}
	cDisk := "package c\n// changed c\n"
	if err := os.WriteFile(filepath.Join(w.cfg.Root, "c.go"), []byte(cDisk), 0o644); err != nil {
		t.Fatal(err)
	}
	w.Run(s.h, CmdReviewReload)
	s.settle()
	if w.tabs["b.go"] == nil || w.tabs["c.go"] == nil || w.reviewTab() == nil {
		t.Fatalf("premise: the review does not hold b.go and c.go")
	}
	return w, s, bDisk, cDisk
}

// Q1: BIG1's shape with c.go also held by a closed review (a hidden
// holder). The prompt names b.go only (the comment box is on c.go);
// Discard all must leave c.go reachable with its unsaved text: shown as a
// file tab, not only in the closed review.
func TestZZCloseR4ResultsUnnamedAlsoHeldByClosedReview(t *testing.T) {
	w, s, _, _ := r4ReviewRig(t)
	rv := w.reviewTab()
	w.closeReview(s.h, w.whereIs(rv), rv)
	s.frame()
	if w.CloseModalOpen() || w.reviewTab() != nil {
		t.Fatalf("premise: closing the clean review asked: %q", w.ModalText())
	}
	if err := w.OpenMultibuffer(s.h, []string{"b.go:1-2", "c.go:1-2"}); err != nil {
		t.Fatal(err)
	}
	s.until("results tab open", func() bool { s.frame(); return w.Multibuffer() != nil && w.Focus() == "results" })
	s.settle()
	bt, ct := w.tabs["b.go"], w.tabs["c.go"]
	agentEdit(t, bt.doc.Buf)
	agentEdit(t, ct.doc.Buf)
	s.settle()
	cText := ct.doc.Buf.Snapshot().Text().String()
	if err := w.MultibufferGoTo(s.h, "package c"); err != nil {
		t.Fatal(err)
	}
	s.settle()
	w.Run(s.h, CmdComment)
	s.settle()
	if w.comp == nil || w.comp.tab != ct || w.comp.mb == nil {
		t.Fatalf("premise: comment box not on c.go in the results tab: %+v", w.comp)
	}
	w.CloseMultibuffer(s.h)
	s.frame()
	if txt := w.ModalText(); !w.CloseModalOpen() || !strings.Contains(txt, "b.go") || strings.Contains(txt, "c.go") {
		t.Fatalf("premise: prompt should name b.go only: %q", txt)
	}
	w.TestAnswerCloseModal(ChooseDiscardAll)
	s.frame()
	s.settle()
	if w.CloseModalOpen() || w.Multibuffer() != nil {
		t.Fatalf("Discard all: prompt %v results %v", w.CloseModalOpen(), w.Multibuffer() != nil)
	}
	if w.tabs["c.go"] != ct || w.fileTab(ct) == nil {
		t.Fatalf("unnamed c.go not kept as a file tab (in tabs %v, file tab %v): its text is held only by the closed review",
			w.tabs["c.go"] == ct, w.fileTab(ct) != nil)
	}
	if got := ct.doc.Buf.Snapshot().Text().String(); got != cText || !ct.doc.CloseState().Unsaved() {
		t.Fatalf("unnamed c.go lost its text: %q (want %q) %+v", got, cText, ct.doc.CloseState())
	}
	if w.fileTab(bt) != nil {
		t.Fatal("named b.go was shown again")
	}
}

// r4OpenResults opens specs as a results tab titled title (two titles: two tabs).
func r4OpenResults(w *Workspace, s *surface, title string, specs ...string) error {
	xs := make([]mbExcerpt, 0, len(specs))
	for _, sp := range specs {
		p, ranges, err := parseSpec(sp)
		if err != nil {
			return err
		}
		xs = append(xs, mbExcerpt{spec: sp, path: p, ranges: ranges})
	}
	return w.openResults(s.h, byOpen, title, xs, false)
}

// Q1: two results tabs hold c.go; the comment box is on c.go in the one
// closed. The prompt names b.go only; Discard all keeps c.go's text in the
// other results tab, unsaved.
func TestZZCloseR4TwoResultsTabsUnnamedKeptInOther(t *testing.T) {
	w, _, s := newMemWorkspace(t, map[string]string{
		"a.go": "package main\n",
		"b.go": "package b\n\nvar B = 1\n",
		"c.go": "package c\n\nvar C = 1\n",
	}, "a.go", nil)
	s.settle()
	if err := r4OpenResults(w, s, "first", "c.go:1-2"); err != nil {
		t.Fatal(err)
	}
	s.settle()
	other := w.listResults()
	if err := r4OpenResults(w, s, "second", "b.go:1-3", "c.go:1-3"); err != nil {
		t.Fatal(err)
	}
	s.until("second results tab", func() bool { s.frame(); return w.listResults() != nil && w.listResults() != other })
	s.settle()
	if w.resultsTab(other) == nil {
		t.Fatal("premise: the first results tab was replaced")
	}
	bt, ct := w.tabs["b.go"], w.tabs["c.go"]
	agentEdit(t, bt.doc.Buf)
	agentEdit(t, ct.doc.Buf)
	s.settle()
	cText := ct.doc.Buf.Snapshot().Text().String()
	if err := w.MultibufferGoTo(s.h, "var C = 1"); err != nil {
		t.Fatal(err)
	}
	s.settle()
	w.Run(s.h, CmdComment)
	s.settle()
	if w.comp == nil || w.comp.tab != ct || w.comp.mb == nil {
		t.Fatalf("premise: comment box not on c.go: %+v", w.comp)
	}
	w.CloseMultibuffer(s.h)
	s.frame()
	if txt := w.ModalText(); !w.CloseModalOpen() || !strings.Contains(txt, "b.go") || strings.Contains(txt, "c.go") {
		t.Fatalf("premise: prompt should name b.go only: %q", txt)
	}
	w.TestAnswerCloseModal(ChooseDiscardAll)
	s.frame()
	s.settle()
	if w.CloseModalOpen() {
		t.Fatalf("prompt up: %q", w.ModalText())
	}
	if w.tabs["c.go"] != ct || !w.shownBy(ct, true, nil) {
		t.Fatalf("unnamed c.go not shown anywhere: in tabs %v", w.tabs["c.go"] == ct)
	}
	if got := ct.doc.Buf.Snapshot().Text().String(); got != cText || !ct.doc.CloseState().Unsaved() {
		t.Fatalf("unnamed c.go lost its text: %q %+v", got, ct.doc.CloseState())
	}
	if w.tabs["b.go"] != nil {
		t.Fatal("named b.go not dropped")
	}
}

// Q1: the review's code pane, comment box on c.go; b.go and c.go unsaved,
// only the review shows them. The prompt names b.go only; Discard all
// closes the review tab and c.go stays reachable as a file tab with its
// text (the closed review is no tab).
func TestZZCloseR4ReviewCodePaneUnnamedKept(t *testing.T) {
	w, s, bDisk, _ := r4ReviewRig(t)
	bt, ct := w.tabs["b.go"], w.tabs["c.go"]
	if w.fileTab(bt) != nil || w.fileTab(ct) != nil {
		t.Fatal("premise: b.go and c.go only in the review")
	}
	agentEdit(t, bt.doc.Buf)
	agentEdit(t, ct.doc.Buf)
	s.settle()
	cText := ct.doc.Buf.Snapshot().Text().String()
	if err := w.CodeGoTo(s.h, "changed c"); err != nil {
		t.Fatal(err)
	}
	s.settle()
	w.Run(s.h, CmdComment)
	s.settle()
	if w.comp == nil || w.comp.tab != ct {
		t.Fatalf("premise: comment box not on c.go in the review: %+v", w.comp)
	}
	rv := w.reviewTab()
	w.closeReview(s.h, w.whereIs(rv), rv)
	s.frame()
	if txt := w.ModalText(); !w.CloseModalOpen() || !strings.Contains(txt, "b.go") || strings.Contains(txt, "c.go") {
		t.Fatalf("premise: prompt should name b.go only: open=%v %q", w.CloseModalOpen(), txt)
	}
	w.TestAnswerCloseModal(ChooseDiscardAll)
	for range 5 {
		s.frame()
	}
	s.settle()
	if w.CloseModalOpen() || w.reviewTab() != nil {
		t.Fatalf("Discard all: prompt %v review tab %v", w.CloseModalOpen(), w.reviewTab() != nil)
	}
	if w.tabs["c.go"] != ct || w.fileTab(ct) == nil {
		t.Fatalf("unnamed c.go not kept as a file tab: in tabs %v, file tab %v, comp %+v", w.tabs["c.go"] == ct, w.fileTab(ct) != nil, w.comp)
	}
	if got := ct.doc.Buf.Snapshot().Text().String(); got != cText || !ct.doc.CloseState().Unsaved() {
		t.Fatalf("unnamed c.go lost its text: %q %+v", got, ct.doc.CloseState())
	}
	s.until("b.go back to the file's text", func() bool { return bt.doc.Buf.Snapshot().Text().String() == bDisk })
	if w.fileTab(bt) != nil {
		t.Fatal("named b.go shown again")
	}
}

// Q2 (BIG2's shape, two views): b.go shown in both sides, a comment box
// with a draft on it, the last unsaved file. Close (CloseFile) asks;
// Discard all closes every view and they stay closed.
func TestZZCloseR4TwoViewsCommentBoxStaysClosed(t *testing.T) {
	w, s, _ := dirtyTabs(t, []string{"a.go", "b.go"}, "b.go")
	bt := w.tabs["b.go"]
	s.tap("cmd-\\")
	s.settle()
	if w.viewIn(bt, paneLeft) == nil || w.viewIn(bt, paneRight) == nil {
		t.Fatal("premise: b.go not in both sides")
	}
	s.tap("cmd-K")
	s.typeText("keep this draft")
	s.settle()
	if w.comp == nil || w.comp.tab != bt {
		t.Fatalf("premise: comment box not on b.go: %+v", w.comp)
	}
	if err := w.CloseFile(s.h, "b.go"); err != errAsking {
		t.Fatalf("premise: CloseFile = %v, want errAsking", err)
	}
	s.frame()
	if !w.CloseModalOpen() || !strings.Contains(w.ModalText(), "b.go") {
		t.Fatalf("premise: no prompt about b.go: %q", w.ModalText())
	}
	w.TestAnswerCloseModal(ChooseDiscardAll)
	for range 5 {
		s.frame()
	}
	s.settle()
	if w.CloseModalOpen() {
		t.Fatalf("prompt up: %q", w.ModalText())
	}
	if w.fileTab(bt) != nil || w.tabs["b.go"] != nil {
		t.Fatalf("Discard all with two views and a comment box: b.go tab %v, in tabs %v, msg %q",
			w.fileTab(bt) != nil, w.tabs["b.go"] != nil, w.Message())
	}
}

// Q2 (BIG2's shape, hidden holder): the last unsaved tab b.go, a closed
// review still holds it, a comment box with a draft is on it. Discard all
// closes the tab, it stays closed, and b.go goes back to the file's text
// in the background (no "stays open").
func TestZZCloseR4CommentBoxClosedReviewHolderStaysClosed(t *testing.T) {
	w, s, bDisk, _ := r4ReviewRig(t)
	rv := w.reviewTab()
	w.closeReview(s.h, w.whereIs(rv), rv)
	s.frame()
	bt := w.tabs["b.go"]
	s.open("b.go")
	s.settle()
	s.typeText("x")
	s.settle()
	s.tap("cmd-K")
	s.typeText("keep this draft")
	s.settle()
	if w.comp == nil || w.comp.tab != bt || !bt.doc.CloseState().Unsaved() {
		t.Fatalf("premise: comment box not on unsaved b.go: %+v", w.comp)
	}
	if err := w.CloseFile(s.h, "b.go"); err != errAsking {
		t.Fatalf("premise: CloseFile = %v, want errAsking", err)
	}
	s.frame()
	w.TestAnswerCloseModal(ChooseDiscardAll)
	for range 5 {
		s.frame()
	}
	if w.CloseModalOpen() || w.fileTab(bt) != nil {
		t.Fatalf("Discard all: prompt %v, tab shown again %v, msg %q", w.CloseModalOpen(), w.fileTab(bt) != nil, w.Message())
	}
	s.until("b.go back to the file's text", func() bool { return bt.doc.Buf.Snapshot().Text().String() == bDisk })
	if w.fileTab(bt) != nil {
		t.Fatal("dropped b.go shown again")
	}
}

// Q2: the comment box (a draft typed) is on unsaved c.go's tab; the
// person closes b.go's tab (behind) and answers Discard all: b.go goes,
// c.go keeps its tab, its text, and the box.
func TestZZCloseR4CloseOtherTabKeepsBoxFile(t *testing.T) {
	w, s, _ := dirtyTabs(t, []string{"a.go", "b.go", "c.go"}, "b.go", "c.go")
	bt, ct := w.tabs["b.go"], w.tabs["c.go"]
	cText := ct.doc.Buf.Snapshot().Text().String()
	s.tap("cmd-K")
	s.typeText("draft on c")
	s.settle()
	if w.comp == nil || w.comp.tab != ct {
		t.Fatalf("premise: box not on c.go: %+v", w.comp)
	}
	if err := w.CloseFile(s.h, "b.go"); err != errAsking {
		t.Fatalf("premise: CloseFile(b.go) = %v", err)
	}
	s.frame()
	if txt := w.ModalText(); !strings.Contains(txt, "b.go") || strings.Contains(txt, "c.go") {
		t.Fatalf("premise: prompt %q", txt)
	}
	w.TestAnswerCloseModal(ChooseDiscardAll)
	for range 3 {
		s.frame()
	}
	if w.fileTab(bt) != nil || w.tabs["b.go"] != nil {
		t.Fatal("b.go not closed")
	}
	if w.fileTab(ct) == nil || ct.doc.Buf.Snapshot().Text().String() != cText || !ct.doc.CloseState().Unsaved() {
		t.Fatalf("c.go lost: tab %v text %q %+v", w.fileTab(ct) != nil, ct.doc.Buf.Snapshot().Text().String(), ct.doc.CloseState())
	}
}

// Q2: Quit with a comment box open on unsaved c.go in a results tab and
// unsaved b.go there too: the prompt names both, Discard all quits once.
func TestZZCloseR4QuitWithResultsCommentBoxQuits(t *testing.T) {
	w, _, s := newMemWorkspace(t, map[string]string{
		"a.go": "package main\n",
		"b.go": "package b\n\nvar B = 1\n",
		"c.go": "package c\n\nvar C = 1\n",
	}, "a.go", nil)
	quits := 0
	w.cfg.Quit = func() { quits++ }
	s.settle()
	if err := w.OpenMultibuffer(s.h, []string{"b.go:1-3", "c.go:1-3"}); err != nil {
		t.Fatal(err)
	}
	s.until("results tab open", func() bool { s.frame(); return w.Multibuffer() != nil && w.Focus() == "results" })
	s.settle()
	bt, ct := w.tabs["b.go"], w.tabs["c.go"]
	agentEdit(t, bt.doc.Buf)
	agentEdit(t, ct.doc.Buf)
	s.settle()
	if err := w.MultibufferGoTo(s.h, "var C = 1"); err != nil {
		t.Fatal(err)
	}
	s.settle()
	w.Run(s.h, CmdComment)
	s.settle()
	if w.comp == nil || w.comp.tab != ct {
		t.Fatalf("premise: box not on c.go: %+v", w.comp)
	}
	if w.MayClose() {
		t.Fatal("premise: quit went ahead over unsaved text")
	}
	if txt := w.ModalText(); !strings.Contains(txt, "b.go") || !strings.Contains(txt, "c.go") {
		t.Fatalf("premise: quit prompt %q", txt)
	}
	w.TestAnswerCloseModal(ChooseDiscardAll)
	s.until("quit", func() bool { s.frame(); return quits > 0 || w.CloseModalOpen() })
	if quits != 1 || w.CloseModalOpen() {
		t.Fatalf("Discard all: quits %d, prompt %v %q", quits, w.CloseModalOpen(), w.ModalText())
	}
}

// Q2: a comment box with a draft on a.go's file tab (unsaved) while a
// results tab alone shows unsaved b.go: closing the results tab names
// b.go only; Discard all drops b.go and leaves a.go's tab, text and box.
func TestZZCloseR4ResultsCloseBoxOnFileTab(t *testing.T) {
	w, _, s := newMemWorkspace(t, map[string]string{
		"a.go": "package main\n",
		"b.go": "package b\n\nvar B = 1\n",
	}, "a.go", nil)
	s.settle()
	at := w.tabs["a.go"]
	if err := w.OpenMultibuffer(s.h, []string{"b.go:1-3"}); err != nil {
		t.Fatal(err)
	}
	s.until("results tab open", func() bool { s.frame(); return w.Multibuffer() != nil })
	s.settle()
	bt := w.tabs["b.go"]
	agentEdit(t, bt.doc.Buf)
	s.settle()
	res := w.listResults()
	s.open("a.go")
	s.settle()
	s.typeText("x")
	s.settle()
	aText := at.doc.Buf.Snapshot().Text().String()
	s.tap("cmd-K")
	s.typeText("draft on a")
	s.settle()
	if w.comp == nil || w.comp.tab != at {
		t.Fatalf("premise: box not on a.go: %+v focus %q msg %q", w.comp, w.Focus(), w.Message())
	}
	v := w.resultsTab(res)
	if v == nil {
		t.Fatal("premise: no results tab")
	}
	w.closeResults(s.h, v, false)
	s.frame()
	if txt := w.ModalText(); !w.CloseModalOpen() || !strings.Contains(txt, "b.go") || strings.Contains(txt, "a.go") {
		t.Fatalf("premise: prompt %q", txt)
	}
	w.TestAnswerCloseModal(ChooseDiscardAll)
	for range 3 {
		s.frame()
	}
	if w.tabs["b.go"] != nil || w.listResults() != nil {
		t.Fatalf("b.go kept %v, results open %v", w.tabs["b.go"] != nil, w.listResults() != nil)
	}
	if w.fileTab(at) == nil || at.doc.Buf.Snapshot().Text().String() != aText || !at.doc.CloseState().Unsaved() {
		t.Fatalf("a.go lost: %q %+v", at.doc.Buf.Snapshot().Text().String(), at.doc.CloseState())
	}
}

// r4HungSave is a workspace in memory with a.go open and b.go, whose
// writes wait on the returned gate once armed.
func r4HungSave(t *testing.T) (*Workspace, *surface, *zzGateStore, func()) {
	t.Helper()
	var g *zzGateStore
	w, _, s := newMemWorkspace(t, map[string]string{
		"a.go": "package a\n",
		"b.go": "package b\n\nvar B = 1\n",
	}, "a.go", func(c *Config) {
		g = &zzGateStore{memStore: c.Store.(*memStore)}
		c.Store = g
	})
	s.settle()
	gate := make(chan struct{})
	var once sync.Once
	open := func() { once.Do(func() { close(gate) }) }
	t.Cleanup(open)
	g.mu.Lock()
	g.gate = gate
	g.mu.Unlock()
	return w, s, g, open
}

// Q3 (folding release into sweep): the person typed into a.go and pressed
// cmd-S; the save hangs. Closing a.go's tab asks (a save under way);
// Discard all closes the tab in the answer's delivery, and it stays
// closed: the dropped document owes nothing, though its retired save is
// still in flight (NEXT: "a quit, tab or host close over a hung save ...
// closes at once"). Round 3's release(t, true) skipped the Owed check;
// sweep asks CloseState().Owed(), which counts Flight == FlightSave even
// for a discarded document, so keepShown opens the tab again ("a.go stays
// open: its save is not done").
func TestZZCloseR4TabDiscardAllOverHungSaveStaysClosed(t *testing.T) {
	w, s, _, _ := r4HungSave(t)
	at := w.tabs["a.go"]
	s.typ("// mine\n")
	s.frame()
	if !at.doc.Save(false) {
		t.Fatal("premise: the save did not start")
	}
	s.frame()
	if cs := at.doc.CloseState(); cs.Flight != view.FlightSave {
		t.Fatalf("premise: no save in flight: %+v", cs)
	}
	err := w.CloseFile(s.h, "a.go")
	s.frame()
	if err != errAsking || !w.CloseModalOpen() || !strings.Contains(w.ModalText(), "a.go") {
		t.Fatalf("premise: CloseFile = %v, prompt %v %q", err, w.CloseModalOpen(), w.ModalText())
	}
	w.TestAnswerCloseModal(ChooseDiscardAll)
	for range 5 {
		s.frame()
	}
	if w.CloseModalOpen() {
		t.Fatalf("prompt up: %q", w.ModalText())
	}
	if w.fileTab(at) != nil {
		t.Fatalf("Discard all over a hung save: a.go's tab is open again (msg %q, %+v)", w.Message(), at.doc.CloseState())
	}
}

// Q3, the results tab: b.go typed into in a results tab and saved; the
// save hangs. Closing the results tab names b.go (saving); Discard all
// closes it and b.go is not shown again as a file tab.
func TestZZCloseR4ResultsDiscardAllOverHungSaveNotReopened(t *testing.T) {
	w, s, _, _ := r4HungSave(t)
	if err := w.OpenMultibuffer(s.h, []string{"b.go:1-3"}); err != nil {
		t.Fatal(err)
	}
	s.until("results tab open", func() bool { s.frame(); return w.Multibuffer() != nil && w.Focus() == "results" })
	s.settle()
	bt := w.tabs["b.go"]
	if err := w.MultibufferGoTo(s.h, "var B = 1"); err != nil {
		t.Fatal(err)
	}
	s.settle()
	s.typeText("x")
	s.settle()
	if !bt.doc.CloseState().Unsaved() {
		t.Fatalf("premise: b.go not unsaved: %+v msg %q", bt.doc.CloseState(), w.Message())
	}
	if !bt.doc.Save(false) {
		t.Fatal("premise: the save did not start")
	}
	s.frame()
	if cs := bt.doc.CloseState(); cs.Flight != view.FlightSave {
		t.Fatalf("premise: no save in flight: %+v", cs)
	}
	w.CloseMultibuffer(s.h)
	s.frame()
	if !w.CloseModalOpen() || !strings.Contains(w.ModalText(), "b.go") {
		t.Fatalf("premise: prompt %v %q", w.CloseModalOpen(), w.ModalText())
	}
	w.TestAnswerCloseModal(ChooseDiscardAll)
	for range 5 {
		s.frame()
	}
	if w.CloseModalOpen() || w.Multibuffer() != nil {
		t.Fatalf("Discard all: prompt %v results %v", w.CloseModalOpen(), w.Multibuffer() != nil)
	}
	if w.fileTab(bt) != nil {
		t.Fatalf("Discard all over a hung save: b.go, dropped, is shown as a file tab (msg %q, %+v)", w.Message(), bt.doc.CloseState())
	}
}
