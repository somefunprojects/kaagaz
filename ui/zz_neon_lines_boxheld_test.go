package ui

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/wire"
)

// Promise 4: a key that closed a box does nothing outside it until another
// key, a click or its key-up. Under JetBrains, shift-enter submits Search
// (inputSearch) and closes the box when results land, and in code shift-enter
// is edit.insertLineBelow. Holding shift-enter must not insert blank lines
// into the opened file.
func TestZZNeonLinesSearchShiftEnterHeldLeaksToCode(t *testing.T) {
	dir := t.TempDir()
	root := filepath.Join(dir, "ws")
	if _, err := NewScratchWorkspace(root, map[string]string{"a.go": searchA, "b.go": "beta one\nbeta two\n"}); err != nil {
		t.Fatal(err)
	}
	km := PresetKeymap(PresetJetBrains)
	l, err := OpenLoop(LoopOptions{Root: root, StateDir: filepath.Join(dir, "state"), Open: "a.go", Font: testFont(), Strict: true, Keys: &km})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	w := l.W
	s := newSurface(t, w)
	s.settle()
	fs := &fakeSearch{res: map[string]wire.LookupResult{"alpha": hits(false, false, "a.go:1")}, gate: map[string]chan struct{}{}}
	NewControl(w, wire.NewHub(nil)).SetSearch(fs.search)

	press(t, w, s.h, "cmd-shift-F")
	s.settle()
	s.driver().Type("alpha")
	s.settle()

	before := w.Document().Buf.Snapshot().Text().String()
	// Submit search with shift-enter (inputKey accepts shift-enter for inputSearch).
	w.Event(s.h, port.Stroke{Key: port.KeyEnter, Mods: port.ModShift})
	// Wait for search results to land and close w.inp.
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		s.frame()
		if w.inp == nil {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if w.inp != nil {
		t.Fatal("premise: search did not close box")
	}

	// Key repeat of the still-held shift-enter (no KeyRelease yet): must do nothing.
	w.Event(s.h, port.Stroke{Key: port.KeyEnter, Mods: port.ModShift, Repeat: true})
	s.settle()

	if got := w.Document().Buf.Snapshot().Text().String(); got != before {
		t.Errorf("held shift-enter after closing search box edited the file:\n got %q\nwant %q", got, before)
	}
}
