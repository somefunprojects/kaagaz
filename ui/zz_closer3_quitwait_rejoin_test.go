package ui

import (
	"strings"
	"sync"
	"testing"
	"time"
)

// Promise (MayClose, close piece 1): once a quit answered Discard all is
// waiting on another clean file's brief disk read, pressing Quit (MayClose)
// a second time does not ask about the already-dropped file again; when the
// brief read ends, the quit goes through without a second answer.
//
// Bug (ui/closing.go:61; ui/closemodal.go:133-139): while closeStep's waiting
// prompt for clean b.go is open (with a.go in w.quitDrops), a second
// MayClose() calls askQuit(nil) -> OpenCloseModal(..., nil, ...), which adds
// every !f.Clean() file including a.go without checking w.quitDrops, and
// sets m.needsAnswer = true. When b.go's brief read finishes, settleModal
// leaves the prompt open asking about a.go again.
func TestZZCloseR3SecondMayCloseDuringCleanReadWaitReAsksDroppedFile(t *testing.T) {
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

	bd := w.DocumentOf("b.go")
	if bd == nil {
		t.Fatal("premise: b.go not open")
	}

	if w.MayClose() {
		t.Fatal("premise: quit went ahead over unsaved a.go")
	}
	w.TestAnswerCloseModal(ChooseDiscardAll)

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

	// Second cmd-Q while waiting on b.go's brief read must not re-add a.go.
	if w.MayClose() {
		t.Fatal("premise: second MayClose returned true while b.go is still reading")
	}
	open() // b.go's brief read ends

	for end := time.Now().Add(2 * time.Second); quits == 0 && time.Now().Before(end); {
		s.frame()
		time.Sleep(5 * time.Millisecond)
	}
	if quits != 1 {
		t.Fatalf("second MayClose during clean b.go's brief read trapped the quit: quits=%d modalOpen=%v text=%q",
			quits, w.CloseModalOpen(), strings.ReplaceAll(w.ModalText(), "\n", " | "))
	}
}
