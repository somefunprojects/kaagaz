package ui

import (
	"testing"
)

// Sixth review of the close prompt (R85a, be-close f49a9a23): failing
// tests only.

// A d held down (its repeats typing into a.go) when the person clicks the
// window's close button with the mouse: the prompt opens and the held
// key's next repeat, a d typed into the prompt's box, answers it. Every
// unsaved edit is discarded and the program quits, though the person
// never pressed d at the prompt (promise 4: a held key never discards).
// The macOS guest shows the same (the round-6 guest rig, M3; removed, in history).
func TestZZRev6HeldDBeforeTheCloseButtonDiscards(t *testing.T) {
	quit := 0
	w, _, s := newMemWorkspace(t, map[string]string{"a.go": "package a\n"}, "a.go", func(c *Config) { c.Quit = func() { quit++ } })
	s.settle()
	w.cur.ed.ReplaceText(0, 0, "keep ")
	s.settle()
	for range 3 { // d held: the press and two repeats, typed into a.go
		s.typeText("d")
		s.frame()
	}
	if w.MayClose() { // the close button, clicked with d still held
		t.Fatal("closed with unsaved edits")
	}
	s.frame()
	s.typeText("d") // the held d's next repeat
	s.settle()
	if quit != 0 {
		t.Fatalf("a d held from before the close answered its prompt: everything discarded, the program quit (a.go was %q)", w.cur.doc.Buf.Snapshot().Text().String())
	}
}
