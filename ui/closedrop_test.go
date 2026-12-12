package ui

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/somefunprojects/kaagaz/view"
)

// The close model's piece 1 (notes/design/2026-12-10-close-model.md), in
// the standalone window: the close prompt's Discard all ends the prompt in
// its own delivery and reads no file; the quit goes on over every named
// file whose revision has not moved, whatever runs on it; otherwise the
// prompt asks again and every file holds its text. A tab answered Discard
// all closes in the answer's delivery.

func closeDropGated(t *testing.T, files map[string]string) (*Workspace, *surface, *gatedReadStore, func()) {
	t.Helper()
	var g *gatedReadStore
	w, _, s := newMemWorkspace(t, files, "a.go", func(c *Config) {
		g = &gatedReadStore{memStore: c.Store.(*memStore), failFor: map[string]error{}}
		c.Store = g
	})
	s.settle()
	gate := make(chan struct{})
	var once sync.Once
	open := func() { once.Do(func() { close(gate) }) }
	t.Cleanup(open)
	arm := func() {
		g.mu.Lock()
		g.gate = gate // every read hangs from now
		g.mu.Unlock()
	}
	return w, s, g, arm
}

// Attacks 3 and 7: the quit answered Discard all over a file whose reload
// hangs quits at once; no reload starts, the text is dropped after the
// shut.
func TestCloseDropQuitOverHungReloadQuits(t *testing.T) {
	w, s, _, arm := closeDropGated(t, map[string]string{"a.go": "package a\n"})
	quits := 0
	w.cfg.Quit = func() { quits++ }
	s.typ("// mine\n")
	s.frame()
	d := w.DocumentOf("a.go")
	arm()
	if !d.Reload() {
		t.Fatal("premise: the reload did not start")
	}
	reloads := d.ReloadCount()
	if w.MayClose() {
		t.Fatal("premise: the quit went ahead over unsaved text")
	}
	w.TestAnswerCloseModal(ChooseDiscardAll)
	if w.CloseModalOpen() {
		t.Fatalf("Discard all left the prompt open: %q", w.ModalText())
	}
	s.until("the quit", func() bool { return quits == 1 })
	if d.ReloadCount() != reloads {
		t.Error("a reload started after the shut")
	}
	if cs := d.CloseState(); cs.Kept != view.KeptDiscarded {
		t.Errorf("the quit did not drop a.go's text: %+v", cs)
	}
}

// Attack 5: an agent's edit lands on the named file between the answer
// and the quit's check: the prompt asks again, the text is all there and
// unsaved, nothing reloaded.
func TestCloseDropQuitAgentEditAfterAnswerAsksAgain(t *testing.T) {
	w, _, s := newMemWorkspace(t, map[string]string{"a.go": "package a\n"}, "a.go", nil)
	quits := 0
	w.cfg.Quit = func() { quits++ }
	s.settle()
	s.typ("// mine\n")
	s.frame()
	d := w.DocumentOf("a.go")
	reloads := d.ReloadCount()
	if w.MayClose() {
		t.Fatal("premise: the quit went ahead over unsaved text")
	}
	w.TestAnswerCloseModal(ChooseDiscardAll)
	agentEdit(t, d.Buf)
	s.until("the prompt asking again", w.CloseModalOpen)
	if quits != 0 {
		t.Fatal("the quit went ahead over an edit made after the answer")
	}
	text := d.Buf.Snapshot().Text().String()
	if !strings.Contains(text, "// mine\n") || !strings.Contains(text, "// agent\n") {
		t.Errorf("text lost: %q", text)
	}
	if cs := d.CloseState(); cs.Kept != view.KeptUnsaved || d.ReloadCount() != reloads {
		t.Errorf("a.go after the failed check: %+v, reloads %d (was %d)", cs, d.ReloadCount(), reloads)
	}
	w.TestAnswerCloseModal(ChooseCancel)
}

// Attack 8: a results tab alone shows two unsaved documents, one with a
// hung reload: Discard all closes it in the answer's delivery and lets go
// of both, reading nothing.
func TestCloseDropResultsTabTwoDocuments(t *testing.T) {
	w, s, g, arm := closeDropGated(t, map[string]string{"a.go": "package a\n", "b.go": "package b\n", "c.go": "package c\n"})
	if err := w.OpenMultibuffer(s.h, []string{"b.go:1-1", "c.go:1-1"}); err != nil {
		t.Fatal(err)
	}
	s.settle()
	bt, ct := w.tabs["b.go"], w.tabs["c.go"]
	if bt == nil || ct == nil {
		t.Fatal("premise: the results tab does not hold b.go and c.go")
	}
	agentEdit(t, bt.doc.Buf)
	agentEdit(t, ct.doc.Buf)
	s.settle()
	entered := make(chan struct{}, 4)
	g.mu.Lock()
	g.entered = entered
	g.mu.Unlock()
	arm()
	if !bt.doc.Reload() {
		t.Fatal("premise: b.go's reload did not start")
	}
	s.until("b.go's reload reading", func() bool { return len(entered) > 0 })
	<-entered
	w.CloseMultibuffer(s.h)
	s.frame()
	if txt := w.ModalText(); !w.CloseModalOpen() || !strings.Contains(txt, "b.go") || !strings.Contains(txt, "c.go") {
		t.Fatalf("premise: the prompt does not name both: %q", txt)
	}
	w.TestAnswerCloseModal(ChooseDiscardAll)
	if w.CloseModalOpen() || w.listResults() != nil {
		t.Fatalf("Discard all: prompt open %v, results tab open %v", w.CloseModalOpen(), w.listResults() != nil)
	}
	if w.tabs["b.go"] != nil || w.tabs["c.go"] != nil {
		t.Errorf("a document was kept: b.go %v, c.go %v", w.tabs["b.go"] != nil, w.tabs["c.go"] != nil)
	}
	select {
	case <-entered:
		t.Error("Discard all read the disk")
	default:
	}
}

// Attack 8: a file tab whose document a closed review still holds:
// Discard all closes the tab at once; the hidden holder's copy goes back
// to the file's text in the background, and is never shown again.
func TestCloseDropTabHeldByClosedReview(t *testing.T) {
	w, s, _ := newSearch(t)
	p := filepath.Join(w.cfg.Root, "b.go")
	data, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	disk := string(data) + "\n// changed b\n"
	if err := os.WriteFile(p, []byte(disk), 0o644); err != nil {
		t.Fatal(err)
	}
	w.Run(s.h, CmdReviewReload)
	s.settle()
	bt, rv := w.tabs["b.go"], w.reviewTab()
	if bt == nil || rv == nil {
		t.Fatal("premise: the review does not hold b.go")
	}
	s.open("b.go")
	s.settle()
	agentEdit(t, bt.doc.Buf)
	s.settle()
	w.closeReview(s.h, w.whereIs(rv), rv)
	s.frame()
	if w.CloseModalOpen() || w.reviewTab() != nil {
		t.Fatalf("premise: closing the review asked or failed: %q", w.ModalText())
	}
	if err := w.CloseFile(s.h, "b.go"); err != errAsking {
		t.Fatalf("premise: CloseFile = %v, want errAsking", err)
	}
	s.frame()
	if !w.CloseModalOpen() {
		t.Fatal("premise: no prompt")
	}
	w.TestAnswerCloseModal(ChooseDiscardAll)
	if w.CloseModalOpen() || w.fileTab(bt) != nil {
		t.Fatalf("Discard all: prompt open %v, tab open %v", w.CloseModalOpen(), w.fileTab(bt) != nil)
	}
	s.until("b.go back to the file's text", func() bool { return bt.doc.CloseState() == (view.CloseState{}) })
	if got := bt.doc.Buf.Snapshot().Text().String(); got != disk {
		t.Errorf("b.go holds %q, the file %q", got, disk)
	}
	if w.fileTab(bt) != nil {
		t.Error("the dropped document was shown again")
	}
}

// The Quit variant of TestR97CancelAfterATimedOutDiscardAllKeepsTheText
// (front: Cancel means nothing more is discarded from that moment): the
// quit answered Discard all while every read hangs; an edit lands after
// the answer, so the check fails and the prompt asks again; the person
// cancels. Nothing was dropped: when the reads answer, the text typed and
// the edit are both there, unsaved, and no quit happened.
func TestCloseDropQuitCheckFailsCancelKeepsText(t *testing.T) {
	w, s, g, arm := closeDropGated(t, map[string]string{"a.go": "package a\n"})
	quits := 0
	w.cfg.Quit = func() { quits++ }
	s.typ("// mine\n")
	s.frame()
	d := w.DocumentOf("a.go")
	arm()
	if w.MayClose() {
		t.Fatal("premise: the quit went ahead over unsaved text")
	}
	w.TestAnswerCloseModal(ChooseDiscardAll)
	agentEdit(t, d.Buf)
	s.until("the prompt asking again", w.CloseModalOpen)
	w.TestAnswerCloseModal(ChooseCancel)
	if w.CloseModalOpen() {
		t.Fatal("Cancel did not close the prompt")
	}
	g.mu.Lock()
	g.gate = nil
	g.mu.Unlock()
	for range 5 {
		s.frame()
	}
	text := d.Buf.Snapshot().Text().String()
	if !strings.Contains(text, "// mine\n") || !strings.Contains(text, "// agent\n") {
		t.Errorf("text lost after Cancel: %q", text)
	}
	if cs := d.CloseState(); cs.Kept != view.KeptUnsaved || quits != 0 {
		t.Errorf("after Cancel: %+v, quits %d", cs, quits)
	}
}

// A quit joining a tab's prompt: b.go's tab asks; cmd-Q joins (the prompt
// names a.go too); Discard all closes the tab in the answer's delivery and
// the quit goes through.
func TestCloseDropQuitJoinsTabPrompt(t *testing.T) {
	w, _, s := newMemWorkspace(t, map[string]string{"a.go": "package a\n", "b.go": "package b\n"}, "a.go", nil)
	quits := 0
	w.cfg.Quit = func() { quits++ }
	s.settle()
	s.typeText("A")
	s.open("b.go")
	s.typeText("B")
	s.settle()
	s.tap("cmd-W")
	if !w.CloseModalOpen() || !strings.Contains(w.ModalText(), "b.go") {
		t.Fatalf("premise: b.go's tab did not ask: %q", w.ModalText())
	}
	if w.MayClose() {
		t.Fatal("the quit went ahead over a tab's prompt")
	}
	if txt := w.ModalText(); !strings.Contains(txt, "a.go") || !strings.Contains(txt, "b.go") {
		t.Fatalf("the joined prompt does not name both: %q", txt)
	}
	s.tap("cmd-D")
	if w.CloseModalOpen() || w.tabs["b.go"] != nil {
		t.Fatalf("Discard all: prompt open %v, b.go tab %v", w.CloseModalOpen(), w.tabs["b.go"] != nil)
	}
	s.until("the quit", func() bool { return quits == 1 })
}
