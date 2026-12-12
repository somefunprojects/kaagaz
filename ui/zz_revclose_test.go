package ui

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/view/filestore"
)

// Review of be-close (R85) at 2232f8e6: closing with unsaved edits.

// zzGateStore is the store in memory whose writes can be made to fail, or
// to wait (a save in flight).
type zzGateStore struct {
	*memStore
	mu   sync.Mutex
	fail bool
	gate chan struct{}
}

func (g *zzGateStore) Replace(ctx context.Context, name string, expect filestore.Expect, h filestore.Hash, content []byte, opt filestore.Options) (filestore.Result, error) {
	g.mu.Lock()
	fail, gate := g.fail, g.gate
	g.mu.Unlock()
	if fail {
		return filestore.Result{}, errors.New("no space left on device")
	}
	if gate != nil {
		<-gate
	}
	return g.memStore.Replace(ctx, name, expect, h, content, opt)
}

// BIG (promise 4, by the letter; nothing is lost): a save failed, the
// person pressed cmd-S again and that save is in flight. Promise 4: "a
// file whose save is owed stays refused as today (its save is not done
// yet)". closeRefusal tests SaveOwed only when the save has not failed,
// and SaveFailure stays set until the new save ends: the tab's close says
// "b.go has unsaved edits: cmd-S saves; close again to discard" (cmd-S was
// pressed; it is the save under way) and the second close closes the tab
// in the middle of the save.
func TestZZRevCloseRetryInFlightAfterAFailedSaveStaysRefused(t *testing.T) {
	var g *zzGateStore
	w, m, s := newMemWorkspace(t, map[string]string{"a.go": "package a\n", "b.go": "package b\n"}, "a.go", func(c *Config) {
		g = &zzGateStore{memStore: c.Store.(*memStore)}
		c.Store = g
	})
	s.settle()
	b := s.open("b.go")
	b.ed.ReplaceText(0, 0, "typed ")
	g.mu.Lock()
	g.fail = true
	g.mu.Unlock()
	b.doc.Save(false)
	b.doc.WaitSave()
	s.settle()
	if b.doc.SaveFailure() == "" {
		t.Fatal("the rig's save did not fail")
	}
	gate := make(chan struct{})
	var once sync.Once
	open := func() { once.Do(func() { close(gate) }) }
	t.Cleanup(open)
	g.mu.Lock()
	g.fail, g.gate = false, gate
	g.mu.Unlock()
	b.doc.Save(false) // cmd-S again: in flight
	if !b.doc.SaveOwed() {
		open()
		t.Fatal("the rig's second save is not in flight")
	}
	for i := range 2 {
		// R97 (2026-11-26; was the refusal "while saving"): the close waits
		// for the save's outcome in the modal and never closes before it.
		err := w.CloseFile(s.h, "b.go")
		if err != errAsking || !strings.HasPrefix(w.ModalText(), "Saving b.go…") || w.tabs["b.go"] == nil || w.fileTab(w.tabs["b.go"]) == nil {
			open()
			t.Fatalf("close %d while the save asked again is in flight: %v (tab open %v, modal %q)", i+1, err, w.tabs["b.go"] != nil && w.fileTab(w.tabs["b.go"]) != nil, w.ModalText())
		}
	}
	open()
	b.doc.WaitSave()
	s.settle()
	if got := m.get(memRoot + "/b.go"); got != "typed package b\n" {
		t.Fatalf("on disk %q", got)
	}
}

// Held: a very long name in a narrow window. The key line's rule (frame.go
// refusal: the to-do first where the whole does not fit) keeps "cmd-S
// saves; close again to discard" whole; the name and "has unsaved edits"
// are what is cut.
func TestZZRevCloseLongNameNarrow(t *testing.T) {
	long := strings.Repeat("very_long_name_", 10) + "ü.go"
	w, s := newTabs(t, long, "b.go")
	s.size = port.Point{X: 320, Y: 600}
	w.cur.ed.ReplaceText(0, 0, "x")
	if w.MayClose() {
		t.Fatal("closed with unsaved edits")
	}
	s.frame()
	if on := strings.Join(s.c.texts, " "); !strings.Contains(on, "discard") { // R85b: the prompt's answers (converted by the builder)
		t.Errorf("what to do is not on screen: %q", s.c.texts)
	}
}

// BIG (data loss from one press; the "repeat press" axis): cmd-W held a
// moment past the key-repeat delay is one gesture, yet its auto-repeat is
// "close again": the first press says the line, the repeat discards the
// tab's unsaved text. The port marks a repeat (Stroke.Repeat; the X11 keys
// set it) and the close does not look. On macOS Gio passes no repeat flag
// at all, so there a held cmd-W (and a held cmd-Q: AppKit repeats key
// equivalents, -[NSEvent isARepeat]) cannot be told from two presses: not
// testable here.
func TestZZRevCloseHeldKeyIsOneGesture(t *testing.T) {
	w, s := newTabs(t, "a.go", "b.go")
	b := s.open("b.go")
	b.ed.ReplaceText(0, 0, "typed ")
	s.settle()
	w.Event(s.h, port.Stroke{Key: port.KeyRune, Rune: 'W', Mods: port.ModCmd})
	if w.fileTab(b) == nil {
		t.Fatal("the first cmd-W closed the unsaved tab")
	}
	w.Event(s.h, port.Stroke{Key: port.KeyRune, Rune: 'W', Mods: port.ModCmd, Repeat: true})
	if w.tabs["b.go"] == nil || !strings.HasPrefix(b.doc.Buf.Snapshot().Text().String(), "typed ") {
		t.Fatal("cmd-W held: its auto-repeat discarded the unsaved text")
	}
}
