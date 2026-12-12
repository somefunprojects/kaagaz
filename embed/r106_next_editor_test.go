package embed

import (
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/ui"
	"github.com/somefunprojects/kaagaz/view/filestore"
)

// r106Notify gives the store's change notification for name, as a watch
// on a disk would after a write (memStore's Replace gives none).
func (m *memStore) r106Notify(name string) {
	m.mu.Lock()
	id := m.id(name, false)
	fns := append([]func(filestore.Identity){}, m.watch[name]...)
	m.mu.Unlock()
	for _, fn := range fns {
		fn(id)
	}
}

// Front ruling R105/R106 (a): release never waits on the host's Store, so
// a next Editor on the same StateDir, in the same process, may open the
// file while the old Editor's retired save (CloseDiscard dropped its text)
// is still in the host's Store. When that save lands, the new Editor does
// not merge it quietly (R39 would: an outside change beside clean text):
// it finds the old Editor's ghost (the book is per host store and file,
// process-wide; each Editor wraps the host's store in its own hostStore)
// and asks; the discarded text never comes into it.
func TestR106NextEditorAsksAboutTheOldEditorsGhost(t *testing.T) {
	for _, typed := range []bool{false, true} {
		name := "the new Editor's a.go clean"
		if typed {
			name = "the new Editor typed in a.go (Fable's run)"
		}
		t.Run(name, func(t *testing.T) { r106NextEditor(t, typed) })
	}
}

func r106NextEditor(t *testing.T, typed bool) {
	deadbWatchdog(t, 90*time.Second, "a next Editor and the old one's ghost")
	const name, orig = "/mem/ws/a.go", "package a\n\nvar A = 1\n"
	st := &gateStore{memStore: newMemStore(map[string]string{name: orig}),
		name: "a.go", entered: make(chan struct{}), release: make(chan struct{})}
	released := false
	release := func() {
		if !released {
			released = true
			close(st.release)
		}
	}
	t.Cleanup(release)
	dir := t.TempDir()
	old := newRig(t, Options{Root: "/mem/ws", Store: st, StateDir: dir, CloseWait: 300 * time.Millisecond})
	old.open("a.go", Lines{From: 1, To: 1})
	old.sf.key(port.KeyUp, port.ModCmd)
	old.typeOK("// discarded\n")
	old.state("dirty", func(s State) bool { return s.Dirty })
	old.sf.chord('S', 0)
	<-st.entered // the save is in the host's Store, held
	old.ed.CloseDiscard()
	<-old.ed.Done()

	nu := newRig(t, Options{Root: "/mem/ws", Store: st, StateDir: dir})
	nu.open("a.go", Lines{From: 3, To: 3})
	look := func() (text string, asked, open bool) {
		nu.onWS(func(ws *ui.Workspace, _ port.Host) {
			if d := ws.DocumentOf("a.go"); d != nil {
				text, asked, open = d.Buf.Snapshot().Text().String(), d.DiskConflict(), true
			}
		})
		return
	}
	if text, _, open := look(); !open || text != orig {
		t.Fatalf("premise: the new Editor's a.go: open %v, %q", open, text)
	}
	want := orig
	if typed {
		nu.typeOK("x") // on line 3, away from the old Editor's line 1: R39 would merge beside it
		nu.state("typed", func(s State) bool { return s.Dirty })
		want, _, _ = look()
	}

	release() // the old Editor's retired save lands
	waitFor(t, "the old save on disk", func() bool { return strings.HasPrefix(st.get(name), "// discarded\n") })
	st.r106Notify(name)
	waitFor(t, "the new Editor asks about the old Editor's save", func() bool { _, asked, _ := look(); return asked })
	if text, _, _ := look(); text != want {
		t.Fatalf("the old Editor's discarded text came into the new one: %q, want %q", text, want)
	}
	if n := nu.ed.State().Note; strings.Contains(n, "kept your edits") {
		t.Fatalf("merged as an agent's change: %q", n)
	}
}
