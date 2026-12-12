package ui

import (
	"strings"
	"sync"
	"testing"
	"time"
)

// Round 2 of close piece 1 (closedrop): the quit answered Discard all
// over a.go while another file, clean b.go, briefly reads from disk (a
// reload of its own, the person's or a disk event's). Nothing changed in
// a.go and no apply holds the gate, so the check after the answer has no
// cause to fail: once b.go's read ends, the quit goes through without a
// second answer (the promise: the prompt comes back only for an edit
// since or an apply holding the gate; round 1's BIG 1, embed's side, was
// fixed by waiting for clean reads; the quit's closeStep was not).
func TestZZCloseDrop2QuitDiscardAllOverOtherCleanFileBriefReadAsksAgain(t *testing.T) {
	var g *gatedReadStore
	w, _, s := newMemWorkspace(t, map[string]string{"a.go": "package a\n", "b.go": "package b\n"}, "a.go", func(c *Config) {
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
	if w.MayClose() {
		t.Fatal("premise: the quit went ahead over unsaved text")
	}
	gate := make(chan struct{})
	var once sync.Once
	open := func() { once.Do(func() { close(gate) }) }
	t.Cleanup(open)
	w.TestAnswerCloseModal(ChooseDiscardAll)
	g.mu.Lock()
	g.gate = gate
	g.mu.Unlock()
	if !bd.Reload() {
		t.Fatal("premise: b.go's reload did not start")
	}
	for range 5 { // a few frames while b.go reads: the quit's close step runs
		s.frame()
		time.Sleep(5 * time.Millisecond)
	}
	open() // b.go's read ends
	for end := time.Now().Add(3 * time.Second); quits == 0 && time.Now().Before(end); {
		s.frame()
		time.Sleep(5 * time.Millisecond)
	}
	if quits != 1 {
		t.Fatalf("the quit, answered Discard all, did not go through once b.go's brief read ended (quits %d); prompt open %v: %q",
			quits, w.CloseModalOpen(), strings.ReplaceAll(w.ModalText(), "\n", " | "))
	}
}
