package ui

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/view"
	"github.com/somefunprojects/kaagaz/view/filestore"
)

// Review 1 of keys-modal (R95, c5c18269): failing tests only.

type zzModalRev1Store struct {
	*memStore
	mu      sync.Mutex
	unknown bool
	readErr error
	gate    chan struct{}
	entered chan struct{}
}

func (g *zzModalRev1Store) Read(ctx context.Context, name string) ([]byte, filestore.Identity, error) {
	g.mu.Lock()
	readErr := g.readErr
	g.mu.Unlock()
	if readErr != nil {
		return nil, filestore.Identity{}, readErr
	}
	return g.memStore.Read(ctx, name)
}

func (g *zzModalRev1Store) Replace(ctx context.Context, name string, expect filestore.Expect, h filestore.Hash, content []byte, opt filestore.Options) (filestore.Result, error) {
	g.mu.Lock()
	unknown, gate, entered := g.unknown, g.gate, g.entered
	g.mu.Unlock()
	if entered != nil {
		select {
		case entered <- struct{}{}:
		default:
		}
	}
	if gate != nil {
		<-gate
	}
	if unknown {
		return filestore.Result{}, filestore.ErrUnknownOutcome
	}
	return g.memStore.Replace(ctx, name, expect, h, content, opt)
}

// BIG 1 (Promise 4: "Discard closes without saving any named file"):
// When a dirty file cannot be read from disk when the person chooses Discard
// all, chooseClose calls DiscardDocs(context.Background(), docs). d.Discard()
// tries reloadAs up to discardTries times, fails on Read without clearing
// d.discard, leaving CloseState{Kept: KeptDiscarded, Flight: FlightNone}
// forever. DiscardDocs then loops forever with no timeout, permanently wedging
// the close modal (m.busy stays true forever; even esc is ignored).
func TestZZModalRev1DiscardUnreadableFileHangs(t *testing.T) {
	var g *zzModalRev1Store
	w, _, s := newMemWorkspace(t, map[string]string{"a.go": "one\ntwo\n", "b.go": "one\ntwo\n"}, "a.go", func(c *Config) {
		g = &zzModalRev1Store{memStore: c.Store.(*memStore)}
		c.Store = g
	})
	s.settle()
	s.open("b.go")
	s.typeText("x")
	s.settle()

	g.mu.Lock()
	g.readErr = errors.New("permission denied")
	g.mu.Unlock()

	s.tap("cmd-W")
	if !w.CloseModalOpen() {
		t.Fatal("modal did not open for dirty b.go")
	}
	s.key("cmd-D")
	s.release("cmd-D")

	deadline := time.Now().Add(1 * time.Second)
	for time.Now().Before(deadline) {
		s.frame()
		if !w.CloseModalOpen() {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if w.CloseModalOpen() {
		t.Fatalf("Discard all on an unreadable dirty file hung the close modal permanently (Busy=%v, modal=%q)", w.Busy(), w.ModalText())
	}
	if w.tabs["b.go"] != nil {
		t.Fatalf("b.go did not close after Discard all")
	}
}

// BIG 2 (Promise 4: "Nothing closes until every named file is clean or the
// person chose Discard or Cancel"):
// While Save all is in flight for b.go (m.busy == true), MayClose() joins the
// open modal, adding dirty a.go to m.docs and its quit callback to m.dones.
// When SaveDocs([b.go]) finishes with len(left)==0, chooseClose calls
// end(OutcomeSaved) and quits WITHOUT saving or asking about a.go (data loss).
func TestZZModalRev1MayCloseJoiningBusySaveAllQuitsWithUnsavedFile(t *testing.T) {
	var g *zzModalRev1Store
	w, _, s := newMemWorkspace(t, map[string]string{"a.go": "one\ntwo\n", "b.go": "one\ntwo\n"}, "a.go", func(c *Config) {
		g = &zzModalRev1Store{memStore: c.Store.(*memStore)}
		c.Store = g
	})
	quits := 0
	w.cfg.Quit = func() { quits++ }
	s.settle()
	s.typeText("A")
	b := s.open("b.go")
	s.typeText("B")
	s.settle()

	// cmd-W on b.go opens modal naming only b.go.
	s.tap("cmd-W")
	if !w.CloseModalOpen() {
		t.Fatal("modal did not open for b.go")
	}

	// Block b.go's save so Save all stays in flight while MayClose joins.
	gate := make(chan struct{})
	entered := make(chan struct{}, 1)
	g.mu.Lock()
	g.gate, g.entered = gate, entered
	g.mu.Unlock()

	s.key("enter")
	s.release("enter")
	select {
	case <-entered:
	case <-time.After(2 * time.Second):
		close(gate)
		t.Fatal("Save all never started saving b.go")
	}

	// While b.go is saving, the user hits cmd-Q / red button (MayClose).
	if w.MayClose() {
		close(gate)
		t.Fatal("MayClose returned true while modal was busy")
	}

	// Let b.go's save finish.
	close(gate)
	s.settle()
	_ = b

	if quits > 0 && w.tabs["a.go"].doc.CloseState().Unsaved() {
		t.Fatalf("MayClose joining a busy Save all quit (%d) while a.go is still unsaved (modal open=%v)", quits, w.CloseModalOpen())
	}
	if w.tabs["a.go"].doc.CloseState().Unsaved() && !w.CloseModalOpen() {
		t.Fatalf("modal closed while joined dirty a.go is still unsaved")
	}
}

// BIG 3 (Promise 2: "Agent edits and disk events still arrive and are shown
// when it closes, and they never answer it"):
// modalPoll automatically ends the modal with OutcomeSaved when all named
// documents become clean, so a disk event (e.g. an agent writing the same
// content to disk) that makes the only dirty file clean answers the modal and
// closes the tab / quits the program without the person ever answering.
func TestZZModalRev1DiskEventMakingCleanNeverAnswersModal(t *testing.T) {
	t.Run("tab close", func(t *testing.T) {
		w, s, top := dirtyTabs(t, []string{"a.go", "b.go"}, "b.go")
		s.tap("cmd-W")
		if !w.CloseModalOpen() {
			t.Fatal("modal did not open")
		}
		// An external writer/agent writes the buffer's text to disk and a disk
		// event reloads/checks b.go, making it clean while the modal is open.
		if err := os.WriteFile(filepath.Join(top, "b.go"), []byte("xone\ntwo\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		b := w.tabs["b.go"].doc
		b.CheckDisk()
		b.WaitSave()
		s.settle()
		if !w.CloseModalOpen() || w.tabs["b.go"] == nil {
			t.Fatalf("a disk event making b.go clean answered the close modal (modal open=%v, b open=%v)", w.CloseModalOpen(), w.tabs["b.go"] != nil)
		}
	})

	t.Run("quit", func(t *testing.T) {
		w, s, top := dirtyTabs(t, []string{"a.go", "b.go"}, "b.go")
		quits := 0
		w.cfg.Quit = func() { quits++ }
		if w.MayClose() {
			t.Fatal("MayClose returned true with dirty b.go")
		}
		s.frame()
		if err := os.WriteFile(filepath.Join(top, "b.go"), []byte("xone\ntwo\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		b := w.tabs["b.go"].doc
		b.CheckDisk()
		b.WaitSave()
		s.settle()
		if quits != 0 || !w.CloseModalOpen() {
			t.Fatalf("a disk event making b.go clean answered the quit modal and quit (%d quits, modal open=%v)", quits, w.CloseModalOpen())
		}
	})
}

// BIG 4 (Promise 1: "any close (a tab's x, cmd-W, cmd-Q, Dock quit, the red
// button) that meets a document that is not clean opens a modal over the
// window. It names the files ... each with its state."):
// closeRefusal refuses cmd-W / tab x in the strip instead of opening the modal
// when the document's state is KeptInDoubt ("save in doubt") or when the
// comment box is open on the dirty tab.
func TestZZModalRev1TabCloseInDoubtOpensModal(t *testing.T) {
	var g *zzModalRev1Store
	w, _, s := newMemWorkspace(t, map[string]string{"a.go": "one\ntwo\n", "b.go": "one\ntwo\n"}, "a.go", func(c *Config) {
		g = &zzModalRev1Store{memStore: c.Store.(*memStore)}
		c.Store = g
	})
	s.settle()
	b := s.open("b.go")
	s.typeText("x")
	s.settle()

	g.mu.Lock()
	g.unknown = true
	g.mu.Unlock()
	b.doc.Save(false)
	b.doc.WaitSave()
	s.settle()
	if cs := b.doc.CloseState(); cs.Kept != view.KeptInDoubt {
		t.Fatalf("setup: expected KeptInDoubt, got %+v", cs)
	}

	s.tap("cmd-W")
	if !w.CloseModalOpen() {
		t.Fatalf("cmd-W on a save-in-doubt tab did not open the close modal (message=%q)", w.Message())
	}
	if !strings.Contains(w.ModalText(), "save unconfirmed") {
		t.Fatalf("modal text did not state 'save unconfirmed': %q", w.ModalText())
	}
}

func TestZZModalRev1TabCloseWithCommentBoxOpensModal(t *testing.T) {
	w, s, _ := dirtyTabs(t, []string{"a.go", "b.go"}, "b.go")
	// Open comment box with a draft on dirty b.go.
	s.tap("cmd-K")
	s.typeText("keep this draft")
	s.settle()
	if w.comp == nil {
		t.Fatal("setup: comment box did not open")
	}

	// Close b.go via CloseFile (as clicking b.go's tab x does).
	_ = w.CloseFile(s.h, "b.go")
	s.frame()
	if !w.CloseModalOpen() {
		t.Fatalf("closing dirty tab with comment box open did not open the close modal (message=%q)", w.Message())
	}
}

// BIG 5 (Promise 3 / Held-key rule & R84: Cancel keeps comment box focus and
// draft; a held key answering the modal must not leak repeats to a box behind):
// When a comment box or find box is open behind the close modal and the person
// holds esc to Cancel, once w.modal becomes nil, heldKeyEvent sees
// w.keySurface()==true (because w.comp or w.inp is open) and lets esc's repeats
// pass straight through to close/park the box behind.
func TestZZModalRev1HeldEscCancelLeaksToBoxBehind(t *testing.T) {
	t.Run("comment box", func(t *testing.T) {
		w, s, _ := dirtyTabs(t, []string{"a.go", "b.go"}, "b.go")
		s.tap("cmd-K")
		s.typeText("my draft")
		s.settle()
		if w.comp == nil {
			t.Fatal("setup: comment box did not open")
		}
		if w.MayClose() {
			t.Fatal("MayClose returned true with dirty b.go")
		}
		s.frame()
		// Hold esc (press + repeats, no key-up).
		for range 4 {
			s.key("esc")
		}
		s.settle()
		if w.CloseModalOpen() {
			t.Fatal("esc did not cancel the modal")
		}
		if w.comp == nil {
			t.Fatalf("held esc answering Cancel leaked into the comment box behind and closed/parked it")
		}
		if got, ok := w.ComposerText(); !ok || got != "my draft" {
			t.Fatalf("comment box draft lost: ok=%v got=%q", ok, got)
		}
	})

	t.Run("find box", func(t *testing.T) {
		w, s, _ := dirtyTabs(t, []string{"a.go", "b.go"}, "b.go")
		s.tap("cmd-F")
		s.typeText("one")
		s.settle()
		if w.inp == nil {
			t.Fatal("setup: find box did not open")
		}
		if w.MayClose() {
			t.Fatal("MayClose returned true with dirty b.go")
		}
		s.frame()
		for range 4 {
			s.key("esc")
		}
		s.settle()
		if w.CloseModalOpen() {
			t.Fatal("esc did not cancel the modal")
		}
		if w.inp == nil {
			t.Fatalf("held esc answering Cancel leaked into the find box behind and closed it")
		}
	})
}

// BIG 6 (Promise 2: no pointer-press / drag state leaked across the modal):
// If a split-divider drag is in progress when the modal opens (e.g. via
// MayClose) and the mouse button is released while the modal is up,
// modalPointer swallows PointerRelease without clearing w.dragSplit.
// After Cancel, moving the pointer still drags the divider.
func TestZZModalRev1DragStateLeaksAcrossModal(t *testing.T) {
	w, s, _ := dirtyTabs(t, []string{"a.go", "b.go"}, "b.go")
	s.tap("cmd-\\") // open second side so the divider exists
	s.settle()
	if w.lay.divider.Dx() <= 0 && w.lay.divider.Dy() <= 0 {
		t.Fatal("setup: no split divider painted")
	}
	div := port.Point{
		X: (w.lay.divider.Min.X + w.lay.divider.Max.X) / 2,
		Y: (w.lay.divider.Min.Y + w.lay.divider.Max.Y) / 2,
	}
	w.Event(s.h, port.PointerEvent{Kind: port.PointerPress, Pos: div, Clicks: 1, Button: port.ButtonPrimary})
	if !w.dragSplit {
		t.Fatal("setup: divider drag did not start")
	}
	if w.MayClose() {
		t.Fatal("MayClose returned true with dirty b.go")
	}
	s.frame()
	// Release mouse while modal is open, then Cancel.
	w.Event(s.h, port.PointerEvent{Kind: port.PointerRelease, Pos: div, Button: port.ButtonPrimary})
	s.tap("esc")
	if w.CloseModalOpen() {
		t.Fatal("esc did not cancel the modal")
	}
	splitBefore := w.split
	w.Event(s.h, port.PointerEvent{Kind: port.PointerMove, Pos: port.Point{X: div.X + 120, Y: div.Y}})
	if w.dragSplit || w.split != splitBefore {
		t.Fatalf("split drag state leaked across close modal: dragSplit=%v split %v -> %v", w.dragSplit, splitBefore, w.split)
	}
}
