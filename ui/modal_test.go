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

// R95: the close modal over the real close state, save and discard
// (closemodal.go): what it says, that it takes every input, its keys and
// buttons, the held-key rule, staying on a file Save all could not save,
// Cancel leaving everything where it was, and 320 px.

// dirtyTabs opens files (each "one\ntwo\n" on disk), types "x" at the
// start of each of dirty, and shows the last file opened.
func dirtyTabs(t *testing.T, files []string, dirty ...string) (*Workspace, *surface, string) {
	t.Helper()
	w, s, top := newCrumbs(t, true, "", files[0], files...)
	for _, f := range files {
		s.open(f)
	}
	for _, f := range dirty {
		s.open(f)
		s.typeText("x")
		s.settle()
	}
	s.open(files[len(files)-1])
	return w, s, top
}

func (s *surface) release(spec string) {
	s.t.Helper()
	k, ok := ParseKey(spec)
	if !ok {
		s.t.Fatalf("bad key %q", spec)
	}
	s.w.Event(s.h, port.KeyRelease{Key: k.Key, Rune: k.Rune})
}

// tap is a key pressed and let go, and what it started settled.
func (s *surface) tap(spec string) {
	s.t.Helper()
	s.key(spec)
	s.release(spec)
	s.settle()
}

func disk(t *testing.T, top, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(top, name))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func text(t *tab) string { return t.doc.Buf.Snapshot().Text().String() }

func TestR95ModalSays(t *testing.T) {
	w, s, _ := dirtyTabs(t, []string{"a.go", "b.go"}, "b.go")
	s.tap("cmd-W")
	if got := w.ModalText(); got != "Save changes before closing?\nb.go: unsaved" {
		t.Errorf("a tab's close says %q", got)
	}
	s.tap("esc")

	w, s, _ = dirtyTabs(t, []string{"a.go", "b.go"}, "a.go", "b.go")
	if w.MayClose() {
		t.Fatal("closed over unsaved files")
	}
	s.frame()
	if got := w.ModalText(); got != "Save changes before quitting?\na.go: unsaved\nb.go: unsaved" {
		t.Errorf("a quit says %q", got)
	}

	w, s, _ = dirtyTabs(t, []string{"a.go", "b.go", "c.go", "日本語ü.go"}, "a.go", "b.go", "c.go", "日本語ü.go")
	w.MayClose()
	s.frame()
	if got := w.ModalText(); got != "Save changes before quitting?\n4 files: 4 unsaved" {
		t.Errorf("four files: %q", got)
	}
	s.tap("esc")
	w.OpenCloseModal(s.h, CloseTab, []*view.Document{w.tabs["日本語ü.go"].doc}, nil)
	s.frame()
	if got := w.ModalText(); got != "Save changes before closing?\n日本語ü.go: unsaved" {
		t.Errorf("non-ASCII: %q", got)
	}
}

// Clean, or a tab whose document another tab holds: nothing is asked.
// (R98, 2026-11-26: MayClose's true is the quit's decision, after which
// no key reaches the workspace: the tab's close is tried first.)
func TestR95ModalNothingToAsk(t *testing.T) {
	w, s, _ := dirtyTabs(t, []string{"a.go", "b.go"})
	s.tap("cmd-W")
	if w.CloseModalOpen() || w.tabs["b.go"] != nil {
		t.Errorf("a clean tab's close: modal %v, open %v", w.CloseModalOpen(), w.tabs["b.go"] != nil)
	}
	if !w.MayClose() || w.CloseModalOpen() {
		t.Error("a quit over clean files asked")
	}
}

// Nothing reaches a file, a tab, the strip or a command behind it; Cancel
// leaves everything where it was, the keys too.
func TestR95ModalTakesEveryInput(t *testing.T) {
	w, s, top := dirtyTabs(t, []string{"a.go", "b.go"}, "b.go")
	b := w.cur
	before, size, tabs, focus := text(b), w.codeSize, s.tabOrder(), w.keysRole()
	s.tap("cmd-W")
	if !w.CloseModalOpen() {
		t.Fatal("no modal")
	}
	s.typeText("xyz")
	w.Event(s.h, port.PasteEvent{Text: "pasted"})
	for _, k := range []string{"a", "backspace", "delete", "tab", "left", "down", "cmd-Z", "cmd-shift-Z", "cmd-W", "cmd-Q", "cmd-F", "cmd-P", "cmd-K", "cmd-=", "cmd--", "cmd-0", "cmd-1", "cmd-2", "cmd-X", "cmd-V", "cmd-A", "cmd-/", "ctrl-G", "F2", "F12", "shift-enter", "cmd-enter", "alt-enter", "cmd-shift-S", "shift-esc", "cmd-shift-D", "ctrl-D", "alt-D"} {
		if _, ok := ParseKey(k); ok {
			s.key(k)
			s.release(k)
		}
	}
	for _, id := range []string{CmdSave, CmdFind, CmdQuickOpen, CmdComment, CmdTabClose} {
		w.Run(s.h, id)
	}
	for _, p := range []port.Point{{X: 5, Y: 5}, {X: 300, Y: 300}, {X: 1000, Y: 1300}} {
		w.Event(s.h, port.ScrollEvent{Pos: p, Delta: port.Point{Y: 200}})
		s.click(p, 1)
		s.click(p, 2)
	}
	if err := w.CloseFile(s.h, "b.go"); err == nil {
		t.Error("a close by name while the modal is up closed")
	}
	s.settle()
	if !w.CloseModalOpen() {
		t.Fatal("an input answered the modal")
	}
	if text(b) != before || disk(t, top, "b.go") != "one\ntwo\n" {
		t.Errorf("the file changed behind the modal: %q, disk %q", text(b), disk(t, top, "b.go"))
	}
	if w.cur != b || s.tabOrder() != tabs || w.codeSize != size || w.inp != nil || w.comp != nil {
		t.Errorf("something behind changed: shown %s, tabs %q (was %q), size %v (was %v), slot %v, box %v", w.cur.path, s.tabOrder(), tabs, w.codeSize, size, w.inp != nil, w.comp != nil)
	}
	if ed, l := w.imeLeaf(); ed != nil || l != nil || w.imeOther() != nil {
		t.Errorf("the input method targets a text behind the modal")
	}
	s.tap("esc")
	if w.CloseModalOpen() || w.cur != b || w.keysRole() != focus || text(b) != before {
		t.Errorf("Cancel: open %v, shown %s, focus %v (was %v)", w.CloseModalOpen(), w.cur.path, w.keysRole(), focus)
	}
	s.typeText("Z")
	s.settle()
	if !strings.Contains(text(b), "Z") {
		t.Errorf("after Cancel the keys are not in the file: %q", text(b))
	}
}

// Each answer, by key and by click, for a tab's close.
func TestR95ModalAnswers(t *testing.T) {
	for _, c := range []struct {
		key    string
		button int
		closed bool
		disk   string
	}{
		{"enter", 0, true, "xone\ntwo\n"},
		{"cmd-S", 0, true, "xone\ntwo\n"},
		{"cmd-D", 1, true, "one\ntwo\n"},
		{"esc", 2, false, "one\ntwo\n"},
	} {
		for _, click := range []bool{false, true} {
			w, s, top := dirtyTabs(t, []string{"a.go", "b.go"}, "b.go")
			s.tap("cmd-W")
			if click {
				p, ok := w.ModalButton(c.button)
				if !ok {
					t.Fatalf("button %d not painted", c.button)
				}
				s.click(p, 1)
				s.settle()
			} else {
				s.tap(c.key)
			}
			if w.CloseModalOpen() || (w.tabs["b.go"] == nil) != c.closed || disk(t, top, "b.go") != c.disk {
				t.Errorf("%s (click %v): modal %v, closed %v, disk %q", c.key, click, w.CloseModalOpen(), w.tabs["b.go"] == nil, disk(t, top, "b.go"))
			}
			if c.key == "cmd-D" {
				if b := s.open("b.go"); text(b) != "one\ntwo\n" {
					t.Errorf("discarded, opened again: %q", text(b))
				}
			}
		}
	}
}

// A click that is not a button's (double, secondary, pressed on one and
// let go on another) answers nothing.
func TestR95ModalClicksThatDoNotAnswer(t *testing.T) {
	w, s, _ := dirtyTabs(t, []string{"a.go", "b.go"}, "b.go")
	s.tap("cmd-W")
	p, _ := w.ModalButton(1)
	q, _ := w.ModalButton(2)
	s.click(p, 2)
	w.Event(s.h, port.PointerEvent{Kind: port.PointerPress, Pos: p, Clicks: 1, Button: port.ButtonSecondary})
	w.Event(s.h, port.PointerEvent{Kind: port.PointerRelease, Pos: p})
	w.Event(s.h, port.PointerEvent{Kind: port.PointerPress, Pos: p, Clicks: 1})
	w.Event(s.h, port.PointerEvent{Kind: port.PointerDrag, Pos: q})
	w.Event(s.h, port.PointerEvent{Kind: port.PointerRelease, Pos: q})
	s.settle()
	if !w.CloseModalOpen() || w.tabs["b.go"] == nil {
		t.Errorf("a click that is not a button's answered")
	}
}

// A key down when the modal opened answers it only once let go, or after
// another key, a click, focus loss. Its repeats never do.
func TestR95ModalHeldKeyAtOpen(t *testing.T) {
	for _, k := range []string{"enter", "esc", "cmd-S", "cmd-D"} {
		w, s, top := dirtyTabs(t, []string{"a.go", "b.go"})
		s.key(k)                             // down when the window's close came (it does what it does: cmd-S saves)
		agentEdit(t, w.tabs["b.go"].doc.Buf) // unsaved, no key of the person's
		if w.MayClose() {
			t.Fatal("closed over an unsaved file")
		}
		for range 4 {
			s.key(k) // its repeats
		}
		s.settle()
		if !w.CloseModalOpen() || strings.Contains(disk(t, top, "b.go"), "agent") || !strings.Contains(text(w.tabs["b.go"]), "agent") {
			t.Fatalf("%s held at open answered the modal", k)
		}
		s.release(k)
		s.tap(k)
		if w.CloseModalOpen() {
			t.Errorf("%s let go and pressed again did not answer", k)
		}
	}
	// held cmd-W: its repeats do nothing
	w, s, _ := dirtyTabs(t, []string{"a.go", "b.go"}, "b.go")
	for range 5 {
		s.key("cmd-W")
	}
	s.settle()
	if !w.CloseModalOpen() || w.tabs["b.go"] == nil || w.tabs["a.go"] == nil {
		t.Errorf("held cmd-W: modal %v, b open %v, a open %v", w.CloseModalOpen(), w.tabs["b.go"] != nil, w.tabs["a.go"] != nil)
	}
	for i, end := range []func(){
		func() { w.Event(s.h, port.FocusEvent{}); w.Event(s.h, port.FocusEvent{Focused: true}) },
		func() { s.click(port.Point{X: 2, Y: 2}, 1) },
		func() { s.key("cmd-B") },
	} {
		w, s, _ = dirtyTabs(t, []string{"a.go", "b.go"}, "b.go")
		s.key("esc")
		if w.MayClose() {
			t.Fatal("closed over an unsaved file")
		}
		s.key("esc")
		end()
		s.key("esc")
		s.settle()
		if w.CloseModalOpen() {
			t.Errorf("%d: esc after the hold ended did not cancel", i)
		}
	}
}

// Save all with one file that cannot be written: the modal stays, names
// it and why; the others are saved and no longer listed; nothing closes.
// A held enter does not retry; enter again after letting go does.
func TestR95ModalSaveAllLeavesReadOnly(t *testing.T) {
	w, s, top := dirtyTabs(t, []string{"a.go", "ro/r.go", "c.go"}, "a.go", "ro/r.go", "c.go")
	ro := filepath.Join(top, "ro")
	if err := os.Chmod(filepath.Join(ro, "r.go"), 0o444); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(ro, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(ro, 0o755) })
	w.MayClose()
	s.frame()
	s.key("enter")
	s.settle()
	for range 3 {
		s.key("enter") // held
	}
	s.settle()
	if !w.CloseModalOpen() {
		t.Fatal("the modal went over a file that was not saved")
	}
	if disk(t, top, "a.go") != "xone\ntwo\n" || disk(t, top, "c.go") != "xone\ntwo\n" || disk(t, top, "ro/r.go") != "one\ntwo\n" {
		t.Errorf("disk: a %q, c %q, r %q", disk(t, top, "a.go"), disk(t, top, "c.go"), disk(t, top, "ro/r.go"))
	}
	got := w.ModalText()
	if !strings.HasPrefix(got, "Save changes before quitting?\nr.go: unsaved\nr.go not saved: ") || strings.Contains(got, "a.go") || strings.Contains(got, "c.go") {
		t.Errorf("after the failed Save all the modal says %q", got)
	}
	os.Chmod(ro, 0o755)
	os.Chmod(filepath.Join(ro, "r.go"), 0o644)
	for range 3 {
		s.key("enter") // still held: writable now, but a repeat is no answer
	}
	s.settle()
	if !w.CloseModalOpen() || disk(t, top, "ro/r.go") != "one\ntwo\n" {
		t.Fatalf("a held enter's repeat answered again")
	}
	s.release("enter")
	s.tap("enter")
	if w.CloseModalOpen() || disk(t, top, "ro/r.go") != "xone\ntwo\n" {
		t.Errorf("Save all again: modal %v, disk %q", w.CloseModalOpen(), disk(t, top, "ro/r.go"))
	}
}

// An agent edit while up: the file stays named, nothing is answered.
func TestR95ModalAgentEditDoesNotAnswer(t *testing.T) {
	w, s, top := dirtyTabs(t, []string{"a.go", "b.go"}, "b.go")
	s.tap("cmd-W")
	agentEdit(t, w.tabs["b.go"].doc.Buf)
	agentEdit(t, w.tabs["a.go"].doc.Buf)
	s.settle()
	if !w.CloseModalOpen() || w.ModalText() != "Save changes before closing?\nb.go: unsaved" || disk(t, top, "b.go") != "one\ntwo\n" {
		t.Errorf("after agent edits: %v, %q", w.CloseModalOpen(), w.ModalText())
	}
	s.tap("esc")
	if !strings.HasPrefix(text(w.tabs["b.go"]), "// agent\n") {
		t.Errorf("the agent's edit is not shown after: %q", text(w.tabs["b.go"]))
	}
}

// Two closes in a row: cmd-W, then the window's close while it is up: the
// quit joins, every unsaved file is named, one answer for both.
func TestR95ModalTwoCloses(t *testing.T) {
	w, s, top := dirtyTabs(t, []string{"a.go", "b.go"}, "a.go", "b.go")
	s.tap("cmd-W")
	if w.ModalText() != "Save changes before closing?\nb.go: unsaved" {
		t.Fatalf("cmd-W: %q", w.ModalText())
	}
	if w.MayClose() {
		t.Fatal("the window closed over the modal")
	}
	s.frame()
	if got := w.ModalText(); got != "Save changes before quitting?\nb.go: unsaved\na.go: unsaved" {
		t.Errorf("joined: %q", got)
	}
	s.tap("cmd-S")
	if w.CloseModalOpen() || disk(t, top, "a.go") != "xone\ntwo\n" || disk(t, top, "b.go") != "xone\ntwo\n" || w.tabs["b.go"] != nil {
		t.Errorf("one Save all: modal %v, a %q, b %q, b open %v", w.CloseModalOpen(), disk(t, top, "a.go"), disk(t, top, "b.go"), w.tabs["b.go"] != nil)
	}
}

// 320 px: the buttons stack, each inside the window, none over another;
// a click still answers.
func TestR95ModalNarrow(t *testing.T) {
	w, s, _ := dirtyTabs(t, []string{"a.go", "a-very-long-file-name-that-does-not-fit-in-the-box.go"}, "a-very-long-file-name-that-does-not-fit-in-the-box.go")
	s.size = port.Point{X: 320, Y: 480}
	s.settle()
	s.tap("cmd-W")
	var rs []port.Rect
	for i := range 3 {
		p, ok := w.ModalButton(i)
		if !ok {
			t.Fatalf("button %d not painted at 320 px", i)
		}
		r := w.modal.btn[i]
		if r.Min.X < 0 || r.Max.X > 320 || r.Min.Y < 0 || r.Max.Y > 480 {
			t.Errorf("button %d at %v: outside the window", i, r)
		}
		for _, o := range rs {
			if in(o, p) {
				t.Errorf("button %d overlaps another", i)
			}
		}
		rs = append(rs, r)
	}
	p, _ := w.ModalButton(1)
	s.click(p, 1)
	s.settle()
	if w.CloseModalOpen() {
		t.Errorf("Discard all at 320 px did not answer")
	}
}

// The quit's Save all quits once (Config.Quit); a close after that is let
// through. Cancel quits nothing.
func TestR95ModalQuit(t *testing.T) {
	w, s, top := dirtyTabs(t, []string{"a.go", "b.go"}, "a.go")
	quits := 0
	w.cfg.Quit = func() { quits++ }
	w.MayClose()
	s.tap("esc")
	if quits != 0 || w.MayClose() == true {
		t.Fatalf("Cancel quit (%d), or the next close did not ask", quits)
	}
	s.tap("cmd-S")
	if quits != 1 || disk(t, top, "a.go") != "xone\ntwo\n" {
		t.Fatalf("Save all: %d quits, disk %q", quits, disk(t, top, "a.go"))
	}
	agentEdit(t, w.tabs["a.go"].doc.Buf)
	if !w.MayClose() || quits != 1 || w.CloseModalOpen() {
		t.Errorf("after the quit began a close asked again (%d quits)", quits)
	}
}

// gatedReadStore gates or fails Store.Read for specific file basenames.
type gatedReadStore struct {
	*memStore
	mu      sync.Mutex
	failFor map[string]error
	gate    chan struct{}
	entered chan struct{}
}

func (g *gatedReadStore) Read(ctx context.Context, name string) ([]byte, filestore.Identity, error) {
	g.mu.Lock()
	err := g.failFor[filepath.Base(name)]
	gate, entered := g.gate, g.entered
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
	if err != nil {
		return nil, filestore.Identity{}, err
	}
	return g.memStore.Read(ctx, name)
}

type countInvalidHost struct {
	*nopHostPtr
	inval int
}

type nopHostPtr struct{ nopHost }

func (h *countInvalidHost) Invalidate() { h.inval++ }

// Fix round 1 attacks:
//   - Discard all with 2 dirty files (one readable, one unreadable) settles cleanly.
//   - (restated, close model 2026-12-10) Discard all of a tab closes it at once
//     and reads nothing; the quit then asks about the other file and quits.
//   - Held enter/cmd-S/cmd-D/esc with comment box or find box behind never leaks repeats.
//   - Selection drag interrupted by modal open is cancelled cleanly.
//   - PointerMove over the modal does not invalidate.
func TestR95ModalFixRound1Attacks(t *testing.T) {
	t.Run("discard two files one unreadable", func(t *testing.T) {
		var g *gatedReadStore
		w, _, s := newMemWorkspace(t, map[string]string{"a.go": "one\ntwo\n", "b.go": "one\ntwo\n"}, "a.go", func(c *Config) {
			g = &gatedReadStore{memStore: c.Store.(*memStore), failFor: map[string]error{}}
			c.Store = g
		})
		quits := 0
		w.cfg.Quit = func() { quits++ }
		s.settle()
		s.typeText("A")
		s.open("b.go")
		s.typeText("B")
		s.settle()

		g.mu.Lock()
		g.failFor["b.go"] = errors.New("permission denied")
		g.mu.Unlock()

		if w.MayClose() {
			t.Fatal("MayClose returned true with dirty files")
		}
		s.frame()
		s.key("cmd-D")
		s.release("cmd-D")
		deadline := time.Now().Add(2 * time.Second)
		for time.Now().Before(deadline) {
			s.frame()
			if !w.CloseModalOpen() {
				break
			}
			time.Sleep(10 * time.Millisecond)
		}
		if w.CloseModalOpen() || quits != 1 {
			t.Fatalf("Discard all with one unreadable file: open=%v quits=%d", w.CloseModalOpen(), quits)
		}
		// the close model (2026-12-10): the quit drops the text once its
		// check passed; nothing is reloaded (the gate is shut)
		if cs := w.tabs["a.go"].doc.CloseState(); cs.Kept != view.KeptDiscarded {
			t.Errorf("a.go not dropped by the quit: %+v", cs)
		}
	})

	t.Run("MayClose joins busy Discard all and shows Discarding", func(t *testing.T) {
		// Restated for the close model (2026-12-10): Discard all is never
		// busy; it ends the prompt at once and reads nothing, the tab closes
		// in the same delivery, and the quit then asks about a.go alone.
		var g *gatedReadStore
		w, _, s := newMemWorkspace(t, map[string]string{"a.go": "one\ntwo\n", "b.go": "one\ntwo\n"}, "a.go", func(c *Config) {
			g = &gatedReadStore{memStore: c.Store.(*memStore), failFor: map[string]error{}}
			c.Store = g
		})
		quits := 0
		w.cfg.Quit = func() { quits++ }
		s.settle()
		s.typeText("A")
		s.open("b.go")
		s.typeText("B")
		s.settle()

		s.tap("cmd-W")
		gate := make(chan struct{})
		entered := make(chan struct{}, 1)
		g.mu.Lock()
		g.gate, g.entered = gate, entered
		g.mu.Unlock()

		s.key("cmd-D")
		s.release("cmd-D")
		if w.CloseModalOpen() || w.tabs["b.go"] != nil {
			close(gate)
			t.Fatalf("Discard all of b.go's tab: open=%v tab=%v %q", w.CloseModalOpen(), w.tabs["b.go"] != nil, w.ModalText())
		}
		select {
		case <-entered:
			close(gate)
			t.Fatal("Discard all read the disk")
		case <-time.After(50 * time.Millisecond):
		}
		close(gate)
		g.mu.Lock()
		g.gate, g.entered = nil, nil
		g.mu.Unlock()
		if w.MayClose() {
			t.Fatal("MayClose returned true with a.go unsaved")
		}
		s.settle()
		if quits != 0 || !w.CloseModalOpen() || !strings.Contains(w.ModalText(), "a.go: unsaved") {
			t.Fatalf("the quit's modal: quits=%d open=%v text=%q", quits, w.CloseModalOpen(), w.ModalText())
		}
		s.tap("cmd-D")
		s.frame()
		if w.CloseModalOpen() || quits != 1 {
			t.Fatalf("answering a.go: open=%v quits=%d", w.CloseModalOpen(), quits)
		}
	})

	t.Run("held enter/cmd-S/cmd-D/esc with comment box behind", func(t *testing.T) {
		for _, k := range []string{"enter", "cmd-S", "cmd-D", "esc"} {
			w, s, _ := dirtyTabs(t, []string{"a.go", "b.go"}, "a.go")
			// Comment box on clean b.go; dirty a.go triggers MayClose.
			s.tap("cmd-K")
			s.typeText("draft text")
			s.settle()
			if w.comp == nil {
				t.Fatalf("%s: comment box did not open", k)
			}
			if w.MayClose() {
				t.Fatalf("%s: MayClose returned true", k)
			}
			s.frame()
			for range 4 {
				s.key(k)
			}
			s.settle()
			if w.CloseModalOpen() {
				t.Fatalf("%s: modal still open", k)
			}
			if w.comp == nil {
				t.Errorf("%s: held key leaked and closed comment box behind", k)
			}
			if got, ok := w.ComposerText(); !ok || got != "draft text" {
				t.Errorf("%s: comment box text changed: ok=%v got=%q", k, ok, got)
			}
			s.release(k)
		}
	})

	t.Run("selection drag interrupted by modal open", func(t *testing.T) {
		w, s, _ := dirtyTabs(t, []string{"a.go", "b.go"}, "b.go")
		p := port.Point{X: w.fileRect().Min.X + 80, Y: w.fileRect().Min.Y + 10}
		w.Event(s.h, port.PointerEvent{Kind: port.PointerPress, Pos: p, Clicks: 1, Button: port.ButtonPrimary})
		w.Event(s.h, port.PointerEvent{Kind: port.PointerDrag, Pos: port.Point{X: p.X + 20, Y: p.Y}, Button: port.ButtonPrimary})
		if _, drag := w.cur.ed.Dragging(); w.capture != paneLeft || !drag {
			t.Fatalf("setup: selection drag did not start (capture=%v dragging=%v)", w.capture, drag)
		}
		if w.MayClose() {
			t.Fatal("MayClose returned true")
		}
		s.frame()
		if _, drag := w.cur.ed.Dragging(); w.capture != paneNone || drag {
			t.Fatalf("modal open did not cancel selection drag (capture=%v dragging=%v)", w.capture, drag)
		}
		w.Event(s.h, port.PointerEvent{Kind: port.PointerRelease, Pos: p, Button: port.ButtonPrimary})
		s.tap("esc")
		if _, drag := w.cur.ed.Dragging(); w.capture != paneNone || drag {
			t.Fatalf("after Cancel selection drag still active (capture=%v dragging=%v)", w.capture, drag)
		}
	})

	t.Run("PointerMove over modal does not invalidate", func(t *testing.T) {
		w, s, _ := dirtyTabs(t, []string{"a.go", "b.go"}, "b.go")
		s.tap("cmd-W")
		ch := &countInvalidHost{nopHostPtr: &nopHostPtr{}}
		w.Event(ch, port.PointerEvent{Kind: port.PointerMove, Pos: port.Point{X: 100, Y: 100}})
		w.Event(ch, port.PointerEvent{Kind: port.PointerMove, Pos: port.Point{X: 120, Y: 120}})
		if ch.inval != 0 {
			t.Errorf("PointerMove over modal called Invalidate %d times (want 0)", ch.inval)
		}
	})
}

// Fix round 2 attacks:
//   - Agent edit arriving during Save all on 1-file tab close keeps modal open
//     until a second Save all saves the new edit.
//   - Agent edit arriving during Save all on 2-file quit drops the clean file
//     from the modal and keeps only the newly edited file.
//   - Tab close (cmd-W and CloseFile/tab x) on saving+unsaved, saving+clean,
//     in-doubt, and discarding.
func TestR95ModalFixRound2Attacks(t *testing.T) {
	t.Run("agent edit during Save all on 1-file tab close", func(t *testing.T) {
		var g *gatedStore
		w, m, s := newMemWorkspace(t, map[string]string{"a.go": "one\ntwo\n", "b.go": "one\ntwo\n"}, "a.go", func(c *Config) {
			g = &gatedStore{memStore: c.Store.(*memStore), name: "b.go", gate: make(chan struct{}), entered: make(chan struct{})}
			c.Store = g
		})
		s.settle()
		b := s.open("b.go")
		s.typeText("x")
		s.settle()
		s.tap("cmd-W")
		s.key("enter")
		s.release("enter")
		select {
		case <-g.entered:
		case <-time.After(2 * time.Second):
			close(g.gate)
			t.Fatal("save never started")
		}
		agentEdit(t, b.doc.Buf)
		close(g.gate)
		s.settle()
		if !w.CloseModalOpen() || w.tabs["b.go"] == nil || !strings.Contains(w.ModalText(), "b.go: unsaved") {
			t.Fatalf("after mid-save agent edit: open=%v tab=%v text=%q", w.CloseModalOpen(), w.tabs["b.go"] != nil, w.ModalText())
		}
		s.tap("enter")
		if w.CloseModalOpen() || w.tabs["b.go"] != nil || !strings.Contains(m.get(memRoot+"/b.go"), "// agent\n") {
			t.Fatalf("second Save all: open=%v tab=%v disk=%q", w.CloseModalOpen(), w.tabs["b.go"] != nil, m.get(memRoot+"/b.go"))
		}
	})

	t.Run("agent edit during Save all on 2-file quit drops clean file", func(t *testing.T) {
		var g *gatedStore
		w, m, s := newMemWorkspace(t, map[string]string{"a.go": "one\ntwo\n", "b.go": "one\ntwo\n"}, "a.go", func(c *Config) {
			g = &gatedStore{memStore: c.Store.(*memStore), name: "b.go", gate: make(chan struct{}), entered: make(chan struct{})}
			c.Store = g
		})
		quits := 0
		w.cfg.Quit = func() { quits++ }
		s.settle()
		s.typeText("A")
		b := s.open("b.go")
		s.typeText("B")
		s.settle()
		if w.MayClose() {
			t.Fatal("MayClose returned true with dirty files")
		}
		s.frame()
		s.key("enter")
		s.release("enter")
		select {
		case <-g.entered:
		case <-time.After(2 * time.Second):
			close(g.gate)
			t.Fatal("save never started")
		}
		agentEdit(t, b.doc.Buf)
		close(g.gate)
		s.settle()
		got := w.ModalText()
		if quits != 0 || !w.CloseModalOpen() || strings.Contains(got, "a.go") || !strings.Contains(got, "b.go: unsaved") {
			t.Fatalf("after 2-file Save all with mid-save edit on b.go: quits=%d open=%v text=%q", quits, w.CloseModalOpen(), got)
		}
		if m.get(memRoot+"/a.go") != "Aone\ntwo\n" {
			t.Errorf("a.go not saved: %q", m.get(memRoot+"/a.go"))
		}
		s.tap("enter")
		if quits != 1 || w.CloseModalOpen() || !strings.Contains(m.get(memRoot+"/b.go"), "// agent\n") {
			t.Fatalf("second Save all: quits=%d open=%v disk=%q", quits, w.CloseModalOpen(), m.get(memRoot+"/b.go"))
		}
	})

	t.Run("tab close states via CloseFile", func(t *testing.T) {
		// saving (current rev in flight) waits in the modal (R97, 2026-11-26:
		// was a refusal "while saving"); discarding closes.
		var g *gatedStore
		w, _, s := newMemWorkspace(t, map[string]string{"a.go": "one\ntwo\n", "b.go": "one\ntwo\n"}, "a.go", func(c *Config) {
			g = &gatedStore{memStore: c.Store.(*memStore), name: "b.go", gate: make(chan struct{}), entered: make(chan struct{})}
			c.Store = g
		})
		var gateOnce sync.Once
		openGate := func() { gateOnce.Do(func() { close(g.gate) }) }
		defer openGate()
		s.settle()
		b := s.open("b.go")
		s.typeText("x")
		s.settle()
		b.doc.Save(false)
		select {
		case <-g.entered:
		case <-time.After(2 * time.Second):
			t.Fatal("save never started")
		}
		if err := w.CloseFile(s.h, "b.go"); err != errAsking || !w.CloseModalOpen() || !strings.HasPrefix(w.ModalText(), "Saving b.go…") || w.tabs["b.go"] == nil {
			t.Fatalf("saving current rev: err=%v modal=%q", err, w.ModalText())
		}
		if err := w.CloseFile(s.h, "b.go"); err != errAsking || !w.CloseModalOpen() {
			t.Fatalf("again while saving: err=%v modal=%v", err, w.CloseModalOpen())
		}
		s.key("esc") // Cancel: the save goes on, the tab stays
		s.release("esc")
		s.frame()
		openGate()
		b.doc.WaitSave()
		s.settle()

		// discarding closes cleanly without opening modal.
		b.doc.Discard()
		if err := w.CloseFile(s.h, "b.go"); err != nil || w.CloseModalOpen() || w.tabs["b.go"] != nil {
			t.Fatalf("discarding tab close: err=%v modal=%v open=%v", err, w.CloseModalOpen(), w.tabs["b.go"] != nil)
		}
	})
}

// DiskConflict (h13 + R95): deleted on disk, changed on disk, and mixed Save all.
func TestR95ModalDiskConflict(t *testing.T) {
	t.Run("clean deleted on disk", func(t *testing.T) {
		w, s, top := dirtyTabs(t, []string{"a.go", "b.go"})
		b := w.tabs["b.go"].doc
		if err := os.Remove(filepath.Join(top, "b.go")); err != nil {
			t.Fatal(err)
		}
		b.CheckDisk()
		b.WaitSave()
		s.settle()
		if cs := b.CloseState(); !cs.DiskConflict || !cs.Asks() {
			t.Fatalf("setup: expected DiskConflict && Asks(), got %+v", cs)
		}
		s.tap("cmd-W")
		if !w.CloseModalOpen() {
			t.Fatal("cmd-W on clean deleted-on-disk file did not open modal")
		}
		if got := w.ModalText(); !strings.Contains(got, "b.go: deleted on disk") {
			t.Fatalf("modal text want 'b.go: deleted on disk', got %q", got)
		}
		s.tap("enter") // Save all refuses without recreating
		if !w.CloseModalOpen() || w.tabs["b.go"] == nil {
			t.Fatalf("Save all closed over deleted-on-disk file: open=%v tab=%v", w.CloseModalOpen(), w.tabs["b.go"] != nil)
		}
		if _, err := os.Stat(filepath.Join(top, "b.go")); !os.IsNotExist(err) {
			t.Fatalf("Save all recreated deleted file: stat err=%v", err)
		}
		if got := w.ModalText(); !strings.Contains(got, "b.go not saved:") {
			t.Errorf("Save all refusal missing reason: %q", got)
		}
		s.tap("cmd-D") // Discard closes cleanly
		if w.CloseModalOpen() || w.tabs["b.go"] != nil {
			t.Fatalf("Discard all did not close deleted-on-disk tab: open=%v tab=%v", w.CloseModalOpen(), w.tabs["b.go"] != nil)
		}
	})

	t.Run("dirty deleted on disk", func(t *testing.T) {
		w, s, top := dirtyTabs(t, []string{"a.go", "b.go"}, "b.go")
		b := w.tabs["b.go"].doc
		if err := os.Remove(filepath.Join(top, "b.go")); err != nil {
			t.Fatal(err)
		}
		b.CheckDisk()
		b.WaitSave()
		s.settle()
		if cs := b.CloseState(); !cs.DiskConflict || !cs.Asks() {
			t.Fatalf("setup: expected DiskConflict && Asks(), got %+v", cs)
		}
		s.tap("cmd-W")
		if got := w.ModalText(); !strings.Contains(got, "b.go: deleted on disk") {
			t.Fatalf("modal text want 'b.go: deleted on disk', got %q", got)
		}
		s.tap("enter") // Save all refuses without recreating
		if !w.CloseModalOpen() || w.tabs["b.go"] == nil {
			t.Fatalf("Save all closed over dirty deleted-on-disk file: open=%v tab=%v", w.CloseModalOpen(), w.tabs["b.go"] != nil)
		}
		if _, err := os.Stat(filepath.Join(top, "b.go")); !os.IsNotExist(err) {
			t.Fatalf("Save all recreated deleted file: stat err=%v", err)
		}
		s.tap("cmd-D") // Discard closes cleanly even with DiskConflict
		if w.CloseModalOpen() || w.tabs["b.go"] != nil {
			t.Fatalf("Discard all did not close dirty deleted-on-disk tab: open=%v tab=%v", w.CloseModalOpen(), w.tabs["b.go"] != nil)
		}
	})

	t.Run("changed on disk", func(t *testing.T) {
		w, s, top := dirtyTabs(t, []string{"a.go", "b.go"}, "b.go")
		b := w.tabs["b.go"].doc
		// Write non-text bytes so external merge cannot bring it in and raises DiskConflict (R39).
		bin := []byte("\x7fELF\x00\x01\x02\xff\xfe\x00rest\n")
		if err := os.WriteFile(filepath.Join(top, "b.go"), bin, 0o644); err != nil {
			t.Fatal(err)
		}
		b.CheckDisk()
		s.until("a conflict", b.DiskConflict)
		s.settle()
		if cs := b.CloseState(); !cs.DiskConflict || !cs.Asks() {
			t.Fatalf("setup: expected DiskConflict && Asks(), got %+v", cs)
		}
		s.tap("cmd-W")
		if !w.CloseModalOpen() {
			t.Fatal("cmd-W on changed-on-disk file did not open modal")
		}
		if got := w.ModalText(); !strings.Contains(got, "b.go: changed on disk") {
			t.Fatalf("modal text want 'b.go: changed on disk', got %q", got)
		}
		s.tap("enter") // Save all refuses without overwriting
		if !w.CloseModalOpen() || w.tabs["b.go"] == nil {
			t.Fatalf("Save all closed over changed-on-disk file: open=%v tab=%v", w.CloseModalOpen(), w.tabs["b.go"] != nil)
		}
		if got, _ := os.ReadFile(filepath.Join(top, "b.go")); string(got) != string(bin) {
			t.Fatalf("Save all overwrote changed-on-disk file: %x", got)
		}
		s.tap("cmd-D") // Discard closes cleanly
		if w.CloseModalOpen() || w.tabs["b.go"] != nil {
			t.Fatalf("Discard all did not close changed-on-disk tab: open=%v tab=%v", w.CloseModalOpen(), w.tabs["b.go"] != nil)
		}
	})

	t.Run("mixed Save all saves normal file and keeps conflicted file", func(t *testing.T) {
		w, s, top := dirtyTabs(t, []string{"a.go", "b.go"}, "a.go")
		quits := 0
		w.cfg.Quit = func() { quits++ }
		b := w.tabs["b.go"].doc
		if err := os.Remove(filepath.Join(top, "b.go")); err != nil {
			t.Fatal(err)
		}
		b.CheckDisk()
		b.WaitSave()
		s.settle()
		if w.MayClose() {
			t.Fatal("MayClose returned true with dirty a.go and deleted b.go")
		}
		s.frame()
		got := w.ModalText()
		if !strings.Contains(got, "a.go: unsaved") || !strings.Contains(got, "b.go: deleted on disk") {
			t.Fatalf("mixed modal text: %q", got)
		}
		s.tap("enter")
		if quits != 0 || !w.CloseModalOpen() {
			t.Fatalf("mixed Save all quit (%d) or closed modal (%v)", quits, w.CloseModalOpen())
		}
		if disk(t, top, "a.go") != "xone\ntwo\n" {
			t.Errorf("a.go not saved: %q", disk(t, top, "a.go"))
		}
		if _, err := os.Stat(filepath.Join(top, "b.go")); !os.IsNotExist(err) {
			t.Errorf("b.go was recreated: %v", err)
		}
		got = w.ModalText()
		if strings.Contains(got, "a.go") || !strings.Contains(got, "b.go: deleted on disk") || !strings.Contains(got, "b.go not saved:") {
			t.Fatalf("after mixed Save all modal text: %q", got)
		}
		s.tap("cmd-D")
		if quits != 1 || w.CloseModalOpen() {
			t.Fatalf("Discard remaining conflicted file: quits=%d open=%v", quits, w.CloseModalOpen())
		}
	})
}

// Fix round 3 attacks:
//   - Results tab close: second file becomes dirty while modal is open -> Discard all
//     discards only the named file and re-opens the modal naming the newly dirty file.
//   - Review tab close: second file becomes dirty while modal is open -> Discard all
//     re-opens the modal naming the newly dirty file without dropping its edit.
//   - Deleted-on-disk file in a results tab: Discard all closes cleanly without re-opening.
func TestR95ModalFixRound3Attacks(t *testing.T) {
	t.Run("results Discard re-opens modal for newly dirty file", func(t *testing.T) {
		w, _, s := newMemWorkspace(t, map[string]string{
			"a.go": "package main\n",
			"b.go": "package b\n",
			"c.go": "package c\n",
		}, "a.go", nil)
		s.settle()
		if err := w.OpenMultibuffer(s.h, []string{"b.go:1-1", "c.go:1-1"}); err != nil {
			t.Fatal(err)
		}
		s.settle()
		agentEdit(t, w.tabs["b.go"].doc.Buf)
		s.settle()
		w.CloseMultibuffer(s.h)
		s.frame()
		if !w.CloseModalOpen() || !strings.Contains(w.ModalText(), "b.go: unsaved") {
			t.Fatalf("setup: modal %q", w.ModalText())
		}
		agentEdit(t, w.tabs["c.go"].doc.Buf)
		s.settle()
		s.tap("cmd-D")
		if !w.CloseModalOpen() || !strings.Contains(w.ModalText(), "c.go: unsaved") || w.tabs["c.go"] == nil {
			t.Fatalf("after Discard of b.go: open=%v text=%q cTab=%v", w.CloseModalOpen(), w.ModalText(), w.tabs["c.go"] != nil)
		}
		s.tap("cmd-D")
		if w.CloseModalOpen() || w.listResults() != nil {
			t.Fatalf("after second Discard of c.go: open=%v mb=%v", w.CloseModalOpen(), w.listResults() != nil)
		}
	})

	t.Run("review Discard re-opens modal for newly dirty file", func(t *testing.T) {
		w, s, _ := newSearch(t)
		p := filepath.Join(w.cfg.Root, "b.go")
		data, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, append(data, []byte("\n// changed b\n")...), 0o644); err != nil {
			t.Fatal(err)
		}
		p2 := filepath.Join(w.cfg.Root, "c.go")
		if err := os.WriteFile(p2, []byte("package c\n// changed c\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		w.Run(s.h, CmdReviewReload)
		s.settle()
		bTab, cTab := w.tabs["b.go"], w.tabs["c.go"]
		if bTab == nil || cTab == nil || w.reviewTab() == nil {
			t.Fatalf("setup: review did not hold b.go and c.go (b=%v c=%v rev=%v)", bTab != nil, cTab != nil, w.reviewTab() != nil)
		}
		agentEdit(t, bTab.doc.Buf)
		s.settle()
		w.closeReview(s.h, w.whereIs(w.reviewTab()), w.reviewTab())
		s.frame()
		if !w.CloseModalOpen() || !strings.Contains(w.ModalText(), "b.go: unsaved") {
			t.Fatalf("setup: review close modal %q", w.ModalText())
		}
		agentEdit(t, cTab.doc.Buf)
		s.settle()
		s.tap("cmd-D")
		if !w.CloseModalOpen() || !strings.Contains(w.ModalText(), "c.go: unsaved") || w.reviewTab() == nil {
			t.Fatalf("after Discard of b.go in review: open=%v text=%q rev=%v", w.CloseModalOpen(), w.ModalText(), w.reviewTab() != nil)
		}
		s.tap("cmd-D")
		if w.CloseModalOpen() || w.reviewTab() != nil {
			t.Fatalf("after second Discard of c.go in review: open=%v rev=%v", w.CloseModalOpen(), w.reviewTab() != nil)
		}
	})

	t.Run("deleted on disk in results closes cleanly on Discard", func(t *testing.T) {
		w, s, top := dirtyTabs(t, []string{"a.go", "b.go"})
		s.tap("cmd-W") // close b.go tab so only results holds it
		if err := w.OpenMultibuffer(s.h, []string{"b.go:1-1"}); err != nil {
			t.Fatal(err)
		}
		s.settle()
		b := w.tabs["b.go"].doc
		if err := os.Remove(filepath.Join(top, "b.go")); err != nil {
			t.Fatal(err)
		}
		b.CheckDisk()
		b.WaitSave()
		s.settle()
		w.CloseMultibuffer(s.h)
		s.frame()
		if !w.CloseModalOpen() || !strings.Contains(w.ModalText(), "b.go: deleted on disk") {
			t.Fatalf("setup: modal %q", w.ModalText())
		}
		s.tap("cmd-D")
		if w.CloseModalOpen() || w.listResults() != nil {
			t.Fatalf("Discard deleted-on-disk in results: open=%v mb=%v", w.CloseModalOpen(), w.listResults() != nil)
		}
	})

}
