package ui

import (
	"sync"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/wire"
)

// Attack 4 (BIG): closing an unsaved or saving tab via the close modal (cmd-W
// + Discard all / Save all, host CloseFile + Discard all, or closing a tab
// while a save is in flight) defers closeTabNow to askTabClose's callback.
// By then closeFile has returned and decremented hostShows back to 0, so
// closeTabNow's showIn(next.file, p) fires SetOpened for the revealed .go tab.
func TestZZRev3OwnOpenCloseUnsavedTabViaModalTellsNothing(t *testing.T) {
	t.Run("cmd_w_discard_non_go_reveals_go", func(t *testing.T) {
		w, s, _, got := openedRig(t)
		s.open("n.md")
		s.typeText("unsaved note")
		wantTold(t, w, got, "setup")

		s.tap("cmd-W")
		if !w.CloseModalOpen() {
			t.Fatal("expected close modal for unsaved n.md")
		}
		p, ok := w.ModalButton(1) // Discard all
		if !ok {
			t.Fatal("Discard all button not painted")
		}
		s.click(p, 1)
		s.settle()
		if w.cur.path != "a.go" {
			t.Fatalf("after closing n.md: %s shown, want a.go", w.cur.path)
		}
		wantTold(t, w, got, "closing unsaved n.md via Discard all revealing a.go")
		// Later own open must still tell.
		s.openedQuick("b.go")
		wantTold(t, w, got, "later own open b.go", "b.go")
	})

	t.Run("cmd_w_discard_go_reveals_go", func(t *testing.T) {
		w, s, _, got := openedRig(t)
		s.open("b.go")
		s.typeText("// edit\n")
		wantTold(t, w, got, "setup")

		s.tap("cmd-W")
		if !w.CloseModalOpen() {
			t.Fatal("expected close modal for unsaved b.go")
		}
		p, ok := w.ModalButton(1) // Discard all
		if !ok {
			t.Fatal("Discard all button not painted")
		}
		s.click(p, 1)
		s.settle()
		if w.cur.path != "a.go" {
			t.Fatalf("after closing b.go: %s shown, want a.go", w.cur.path)
		}
		wantTold(t, w, got, "closing unsaved b.go via Discard all revealing a.go")
	})

	t.Run("cmd_w_save_all_reveals_go", func(t *testing.T) {
		w, s, _, got := openedRig(t)
		s.open("b.go")
		s.typeText("// saved edit\n")
		wantTold(t, w, got, "setup")

		s.tap("cmd-W")
		if !w.CloseModalOpen() {
			t.Fatal("expected close modal for unsaved b.go")
		}
		p, ok := w.ModalButton(0) // Save all
		if !ok {
			t.Fatal("Save all button not painted")
		}
		s.click(p, 1)
		s.until("b.go closed after Save all", func() bool { s.frame(); return w.tabs["b.go"] == nil && w.cur.path == "a.go" })
		s.settle()
		wantTold(t, w, got, "closing unsaved b.go via Save all revealing a.go")
	})

	t.Run("host_closefile_unsaved_discard_reveals_go", func(t *testing.T) {
		w, s, _, got := openedRig(t)
		s.open("n.md")
		s.typeText("unsaved")
		wantTold(t, w, got, "setup")

		if err := w.CloseFile(s.h, "n.md"); err != errAsking {
			t.Fatalf("CloseFile = %v, want errAsking", err)
		}
		s.settle()
		p, ok := w.ModalButton(1) // Discard all
		if !ok {
			t.Fatal("Discard all button not painted")
		}
		s.click(p, 1)
		s.settle()
		if w.cur.path != "a.go" {
			t.Fatalf("after host CloseFile Discard all: %s shown, want a.go", w.cur.path)
		}
		wantTold(t, w, got, "host CloseFile on unsaved n.md via Discard all revealing a.go")
	})

	t.Run("saving_in_flight_close_reveals_go", func(t *testing.T) {
		var g *gatedStore
		w, _, s := newMemWorkspace(t, openedFiles(), "a.go", func(c *Config) {
			g = &gatedStore{memStore: c.Store.(*memStore), name: "b.go", gate: make(chan struct{}), entered: make(chan struct{})}
			c.Store = g
		})
		var gateOnce sync.Once
		openGate := func() { gateOnce.Do(func() { close(g.gate) }) }
		defer openGate()
		ctl := NewControl(w, wire.NewHub(nil))
		var got []string
		ctl.SetOpened(func(p string) { got = append(got, p) })
		s.settle()

		b := s.open("b.go")
		s.typeText("// in flight\n")
		s.settle()
		b.doc.Save(false)
		select {
		case <-g.entered:
		case <-time.After(2 * time.Second):
			t.Fatal("save never started")
		}
		wantTold(t, w, &got, "setup")

		if err := w.CloseFile(s.h, "b.go"); err != errAsking {
			t.Fatalf("CloseFile while saving = %v, want errAsking", err)
		}
		s.frame()
		openGate()
		s.until("b.go closed after save landed", func() bool { s.frame(); return w.tabs["b.go"] == nil && w.cur.path == "a.go" })
		s.settle()
		wantTold(t, w, &got, "closing b.go while save in flight revealing a.go")
	})
}
