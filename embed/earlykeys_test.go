package embed

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/internal/diskguard"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
)

// heldHandover opens a second Editor on the StateDir of a first one that is
// closing with its marks write stuck: the second has no workspace until
// release. The first left a.go in the session's tabs.
func heldHandover(t *testing.T) (r *rig, release func()) {
	t.Helper()
	root, dir := stateRoot(t)
	marksPath := resolvedMarksPath(t, dir)
	r1 := newRig(t, Options{Root: root, StateDir: dir, CloseWait: 50 * time.Millisecond})
	r1.open("a.go", Lines{})

	inWrite, let := make(chan struct{}), make(chan struct{})
	var hooked, once sync.Once
	hook := func(p string) error {
		if filepath.Clean(p) == filepath.Clean(marksPath) {
			hooked.Do(func() { close(inWrite) })
			<-let
		}
		return nil
	}
	revStoreWriteHook.Store(&hook)
	release = func() { once.Do(func() { close(let) }) }
	t.Cleanup(func() {
		release()
		revStoreWriteHook.Store(nil)
		reviewdoc.NewFileStore(marksPath).Flush(10 * time.Second)
	})
	if err := r1.ed.marks.Put(reviewdoc.Mark{Scope: "s", Content: reviewdoc.ContentID{1}}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-inWrite:
	case <-time.After(5 * time.Second):
		t.Fatal("premise: no marks write")
	}
	if err := closeEd(r1.ed); err != nil {
		t.Fatal(err)
	}
	r = newRig(t, Options{Root: root, StateDir: dir})
	r.sf.event(port.FocusEvent{Focused: true})
	return r, release
}

// notKeys sends the input that is dropped before the workspace and is not
// counted.
func notKeys(r *rig) {
	pt := port.Point{X: 200, Y: 300}
	r.sf.event(port.PointerEvent{Kind: port.PointerMove, Pos: pt})
	r.sf.event(port.PointerEvent{Kind: port.PointerPress, Pos: pt, Clicks: 1})
	r.sf.event(port.PointerEvent{Kind: port.PointerRelease, Pos: pt, Clicks: 1})
	r.sf.event(port.ScrollEvent{Delta: port.Point{Y: 40}, Pos: pt})
	r.sf.event(port.Stroke{Key: port.KeyNone, Mods: port.ModCmd}) // a bare modifier
	r.sf.event(port.Stroke{Key: port.KeyNone})
	r.sf.event(port.KeyRelease{Key: port.KeyRune, Rune: 'x'})
	r.sf.event(port.FocusEvent{Focused: false})
	r.sf.event(port.FocusEvent{Focused: true})
	r.sf.typeText("") // no text
}

// installed releases the hold and waits for the workspace, the reopened
// a.go and the view to settle.
func installed(t *testing.T, r *rig, release func()) {
	t.Helper()
	if r.ed.cl.ws.Load() != nil {
		t.Fatal("premise: the workspace was installed while the keys were pressed")
	}
	release()
	select {
	case <-r.ed.ready:
	case <-time.After(20 * time.Second):
		t.Fatal("not ready")
	}
	r.state("a.go reopened", func(s State) bool { return s.Path == "a.go" })
	waitFor(t, "the reopen done", func() bool { return !r.ed.reopening.Load() })
	r.settle()
}

func (r *rig) strip() string {
	var s string
	r.sf.on(func(port.Client, port.Host) { s = r.ed.cl.ws.Load().Message() })
	return s
}

const droppedLine = "keys dropped"

func TestKeysDroppedBeforeTheWorkspaceAreSaidOnce(t *testing.T) {
	// each kind alone is enough
	for _, tc := range []struct {
		name  string
		press func(r *rig)
	}{
		{"key", func(r *rig) { r.sf.spec("cmd-shift-F") }}, // opens search on a live workspace
		{"text", func(r *rig) { r.typeOK("z") }},
		{"paste", func(r *rig) { r.sf.event(port.PasteEvent{Text: "pasted"}) }},
		{"several", func(r *rig) {
			r.sf.spec("cmd-shift-F")
			r.typeOK("zzz")
			r.sf.key(port.KeyEnter, 0)
			r.sf.event(port.PasteEvent{Text: "pasted"})
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r, release := heldHandover(t)
			notKeys(r)
			tc.press(r)
			installed(t, r, release)

			s := r.state(droppedLine, func(s State) bool { return s.Note == droppedLine })
			if got := r.strip(); got != droppedLine {
				t.Fatalf("the strip says %q, want %q", got, droppedLine)
			}
			if s.Pane != "file" || s.Dirty || r.text() != sample {
				t.Fatalf("a dropped key did something: %+v, text %q", s, r.text())
			}
			// once: later input does not bring the line back
			r.sf.on(func(port.Client, port.Host) { r.ed.cl.ws.Load().Say("other") })
			r.sf.event(port.FocusEvent{Focused: false})
			r.sf.event(port.FocusEvent{Focused: true})
			r.sf.key(port.KeyDown, 0)
			r.settle()
			if got := r.ed.State().Note; strings.Contains(got, "dropped") {
				t.Fatalf("said again: %q", got)
			}
		})
	}
}

func TestNoKeysDroppedSaysNothing(t *testing.T) {
	r, release := heldHandover(t)
	notKeys(r)
	installed(t, r, release)
	r.sf.event(port.FocusEvent{Focused: true})
	r.settle()
	if got := r.strip(); strings.Contains(got, "dropped") {
		t.Fatalf("the strip says %q with nothing typed", got)
	}
	for _, ev := range r.h.seen(EvNote) {
		if strings.Contains(ev.State.Note, "dropped") {
			t.Fatalf("EvNote %q with nothing typed", ev.State.Note)
		}
	}
}

// A load's warning stays, first. Joined by "; ": the key line paints a
// note only up to " · ", which would hide the count.
func TestKeysDroppedFollowTheLoadsWarning(t *testing.T) {
	r, release := heldHandover(t)
	r.typeOK("z")
	if err := os.WriteFile(filepath.Join(r.ed.opts.StateDir, "session.json"), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	release()
	want := "session: tabs file damaged: none reopened; " + droppedLine
	r.state(want, func(s State) bool { return s.Note == want })
	if got := r.strip(); got != want {
		t.Fatalf("the strip says %q, want %q", got, want)
	}
}

// heldReopen is a second Editor whose workspace is in but whose session's
// a.go is still being read: its pane has no file until release.
func heldReopen(t *testing.T) (r *rig, release func()) {
	t.Helper()
	root, dir := stateRoot(t)
	r1 := newRig(t, Options{Root: root, StateDir: dir})
	r1.open("a.go", Lines{})
	if err := closeEd(r1.ed); err != nil {
		t.Fatal(err)
	}
	<-r1.ed.Done()
	held, let := make(chan struct{}), make(chan struct{})
	var first atomic.Bool
	stop := diskguard.Observe(func(op, p string) {
		if (op == "open" || op == "openat") && filepath.Base(p) == "a.go" && first.CompareAndSwap(false, true) {
			close(held)
			<-let
		}
	})
	release = sync.OnceFunc(func() { close(let) })
	t.Cleanup(func() { release(); stop() })
	r = newRig(t, Options{Root: root, StateDir: dir})
	r.sf.event(port.FocusEvent{Focused: true})
	select {
	case <-held:
	case <-time.After(20 * time.Second):
		t.Fatal("premise: no reopen read")
	}
	waitFor(t, "the workspace", func() bool { return r.ed.cl.ws.Load() != nil })
	r.settle()
	return r, release
}

// While the session's file is still being read, the empty pane drops keys,
// pastes and typed text: each says the line, once the reopen ends.
func TestKeysDroppedByThePaneWithNoFileYet(t *testing.T) {
	for _, tc := range []struct {
		name  string
		press func(r *rig)
		said  bool
	}{
		{"key", func(r *rig) { r.sf.spec("cmd-shift-F") }, true},
		{"paste", func(r *rig) { r.sf.event(port.PasteEvent{Text: "p"}) }, true},
		{"not keys", notKeys, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r, release := heldReopen(t)
			tc.press(r)
			r.settle()
			if got := r.ed.State().Note; strings.Contains(got, "dropped") {
				t.Fatalf("said while the reopen was under way: %q", got)
			}
			release()
			waitFor(t, "the reopen done", func() bool { return !r.ed.reopening.Load() })
			r.state("a.go reopened", func(s State) bool { return s.Path == "a.go" })
			r.settle()
			if got := r.strip(); (got == droppedLine) != tc.said || !tc.said && strings.Contains(got, "dropped") {
				t.Fatalf("the strip says %q, want the line: %v", got, tc.said)
			}
			if s := r.ed.State(); s.Pane != "file" {
				t.Fatalf("a dropped key acted: %+v", s)
			}
		})
	}
}

// After the hand-over an empty pane is just an empty pane: nothing counted.
func TestNoKeysCountedOnAnEmptyPaneLater(t *testing.T) {
	r := newRig(t, Options{Root: localRoot(t)})
	<-r.ed.ready
	r.sf.event(port.FocusEvent{Focused: true})
	waitFor(t, "the empty state", func() bool {
		var up bool
		r.sf.on(func(port.Client, port.Host) { up = r.ed.cl.ws.Load().EmptyShown() })
		return up
	})
	r.typeOK("z")
	r.sf.event(port.PasteEvent{Text: "z"})
	r.sf.key(port.KeyEnter, 0)
	r.settle()
	if got, n := r.ed.State().Note, r.ed.cl.lost.Load(); strings.Contains(got, "dropped") || n != 0 {
		t.Fatalf("note %q, lost %d", got, n)
	}
}
