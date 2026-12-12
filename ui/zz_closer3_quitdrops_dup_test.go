package ui

import (
	"strings"
	"sync"
	"testing"
	"time"
)

// Promise (close piece 1, R95/R97): answering Discard all on a quit prompt
// that names every unclean file quits when nothing changes after the answer.
//
// Bug (ui/closing.go:76; ui/closemodal.go:69-76): after a first Discard all
// records {a.go, rev1} in w.quitDrops and closeStep opens the waiting prompt
// for clean b.go's disk read, an edit on a.go moves it to rev2 and
// settleModal adds a.go to the prompt. Answering Discard all on that prompt
// appends {a.go, rev2} onto w.quitDrops behind the stale {a.go, rev1}, but
// Dropped returns on the first matching Doc entry (rev2 != rev1 -> false),
// so closeStep fails the check and reopens the prompt a third time even
// though nothing changed after the answer.
func TestZZCloseR3QuitDiscardAllAfterWaitingModalEditRePrompts(t *testing.T) {
	var g *gatedReadStore
	w, _, s := newMemWorkspace(t, map[string]string{
		"a.go": "package a\n",
		"b.go": "package b\n",
	}, "a.go", func(c *Config) {
		g = &gatedReadStore{memStore: c.Store.(*memStore), failFor: map[string]error{}}
		c.Store = g
	})
	s.settle()

	quits := 0
	w.cfg.Quit = func() { quits++ }
	s.typ("// mine\n")
	s.frame()
	s.open("b.go")
	s.settle()

	ad, bd := w.DocumentOf("a.go"), w.DocumentOf("b.go")
	if ad == nil || bd == nil {
		t.Fatal("premise: a.go and b.go not both open")
	}

	// First quit opens prompt naming a.go; user answers Discard all.
	if w.MayClose() {
		t.Fatal("premise: quit went ahead over unsaved a.go")
	}
	w.TestAnswerCloseModal(ChooseDiscardAll)

	// Clean b.go starts a hung reload before closeStep runs; closeStep opens
	// the waiting prompt for b.go while keeping a.go@rev1 in w.quitDrops.
	gate := make(chan struct{})
	var once sync.Once
	open := func() { once.Do(func() { close(gate) }) }
	t.Cleanup(open)
	g.mu.Lock()
	g.gate = gate
	g.mu.Unlock()
	if !bd.Reload() {
		t.Fatal("premise: b.go reload did not start")
	}
	s.frame()
	if !w.CloseModalOpen() || !strings.Contains(w.ModalText(), "b.go: loading from disk") {
		t.Fatalf("premise: waiting prompt for b.go not open: open=%v text=%q", w.CloseModalOpen(), w.ModalText())
	}

	// While waiting on b.go, an edit lands on a.go (rev1 -> rev2).
	// settleModal adds a.go to the prompt so the person sees both b.go and a.go.
	agentEdit(t, ad.Buf)
	s.frame()
	txt := w.ModalText()
	if !w.CloseModalOpen() || !strings.Contains(txt, "a.go: unsaved") || !strings.Contains(txt, "b.go: loading from disk") {
		t.Fatalf("premise: prompt did not show both a.go and b.go after edit: open=%v text=%q", w.CloseModalOpen(), txt)
	}

	// Person answers Discard all naming both a.go (at rev2) and b.go.
	// Nothing changes after this answer, so the quit must go through.
	w.TestAnswerCloseModal(ChooseDiscardAll)
	for end := time.Now().Add(2 * time.Second); quits == 0 && !w.CloseModalOpen() && time.Now().Before(end); {
		s.frame()
		time.Sleep(5 * time.Millisecond)
	}
	if quits != 1 || w.CloseModalOpen() {
		t.Fatalf("Discard all on prompt naming updated a.go and hung b.go did not quit: quits=%d modalOpen=%v text=%q",
			quits, w.CloseModalOpen(), strings.ReplaceAll(w.ModalText(), "\n", " | "))
	}
}
