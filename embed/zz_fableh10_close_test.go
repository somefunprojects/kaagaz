package embed

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/view/filestore"
)

// h10 review: attacks on Close and Sleep for data loss, timing first. Each
// test states the promise it holds the editor to.

// fableh10RemoveQuiet deletes a file as rm does, with no notification: the
// editor finds out at its next look (a poll, or a save).
func (m *memStore) fableh10RemoveQuiet(name string) {
	m.mu.Lock()
	delete(m.files, name)
	m.n++
	m.mu.Unlock()
}

func (m *memStore) fableh10Has(name string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	_, ok := m.files[name]
	return ok
}

// Promise: a save that did not land is named (Unsaved, Err).
//
// The file is deleted under the editor and the person presses cmd-S on it
// before the editor has noticed: the save is refused ("deleted at that
// moment"), State.Dirty is true and Unsaved names the file (ui.unsaved:
// Modified or a failed save). Close then lists it (ws.Dirty), but startSaves
// saves only if Modified (client.go:390) and finish reports !Modified as
// "saved" (embed.go:1105): the file is still gone, Err is nil, Unsaved is
// empty. Before Close the host was told a.go is unsaved; after it, that all
// is well; nothing was written in between.
func TestFableH10CloseAfterAnAskedSaveThatFailedOnUnchangedText(t *testing.T) {
	const text = "package a\n\nvar A = 1\n"
	st := newMemStore(map[string]string{"/mem/ws/a.go": text, "/mem/ws/b.go": "package a\n"})
	st.noWatch = true // the editor notices only when it looks
	r := newRig(t, Options{Root: "/mem/ws", Store: st})
	r.open("b.go", Lines{From: 1, To: 1})
	r.open("a.go", Lines{From: 1, To: 1})
	r.settle()
	// rm, and cmd-S in the same instant of the UI goroutine
	r.sf.on(func(c port.Client, h port.Host) {
		st.fableh10RemoveQuiet("/mem/ws/a.go")
		c.Event(h, port.KeyEvent{Key: port.KeyRune, Rune: 'S', Mods: port.ModCmd})
	})
	waitFor(t, "the refused save to be said", func() bool { return slices.Contains(r.ed.Unsaved(), "a.go") })
	if !r.ed.State().Dirty {
		t.Fatalf("Unsaved names a.go but State.Dirty is false")
	}
	if err := r.ed.Sleep(); !errors.Is(err, ErrNotAsleep) || !strings.Contains(err.Error(), "a.go") {
		t.Fatalf("Sleep with a save that did not land: %v", err)
	}
	rep := r.saveAllClose() // R95: SaveAll, then Close
	if st.fableh10Has("/mem/ws/a.go") && st.get("/mem/ws/a.go") == text {
		return // SaveAll made the save the person asked for
	}
	if !slices.Contains(rep.unsaved, "a.go") || !errors.Is(rep.err, ErrUnsaved) {
		t.Fatalf("a.go was unsaved before Close (the person's cmd-S did not land) and is not on disk after it (exists %v), yet Unsaved is %v and Err is %v",
			st.fableh10Has("/mem/ws/a.go"), rep.unsaved, rep.err)
	}
}

var _ = filestore.Identity{}
