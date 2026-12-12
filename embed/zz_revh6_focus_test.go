package embed

import (
	"path/filepath"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
)

// Reviewer (h6): host focus calls made while a saved session's reopen has
// not yet made the workspace. The active tab's read (c.go) is held, so the
// workspace is not there; focus events are delivered in a fixed order on
// the UI goroutine (the fake surface's Focus/Blur post from goroutines of
// their own, so their order is not the host's).

func revh6Rig(t *testing.T, focus int) (*rig, *h6Gate) {
	t.Helper()
	root, dir := stateRoot(t)
	root, _ = filepath.EvalSymlinks(root)
	writeFile(t, root, "b.go", "package b\n")
	h6Session(t, dir, focus)
	g := &h6Gate{}
	g.hold("c.go")
	r := newRig(t, Options{Root: root, StateDir: dir, Store: g})
	return r, g
}

// focusTo sets the fake's keyboard and delivers the FocusEvent now, in order.
func (r *rig) revh6Focus(on bool) {
	r.sf.mu.Lock()
	r.sf.focused = on
	r.sf.mu.Unlock()
	r.sf.event(port.FocusEvent{Focused: on})
}

func (r *rig) revh6NoWorkspace() {
	r.t.Helper()
	r.settle()
	if r.ed.cl.ws.Load() != nil {
		r.t.Skip("the workspace was made with c.go held: this order cannot be set up")
	}
}

func TestZZRevH6FocusThenBlurBeforeTheWorkspace(t *testing.T) {
	r, g := revh6Rig(t, 0)
	r.revh6NoWorkspace()
	r.revh6Focus(true)
	r.revh6Focus(false)
	r.settle()
	g.release("c.go")
	r.reopened()
	if r.h6FileKeys() {
		t.Fatal("a Blur before the workspace turned into focus: the file editor has the keys")
	}
	if r.ed.State().Focused {
		t.Fatal("State.Focused true after Focus then Blur")
	}
	r.revh6Focus(true)
	waitFor(t, "the file editor's keys after a later Focus", r.h6FileKeys)
}

func TestZZRevH6BlurThenFocusBeforeTheWorkspace(t *testing.T) {
	r, g := revh6Rig(t, 0)
	r.revh6NoWorkspace()
	r.revh6Focus(true)
	r.revh6Focus(false)
	r.revh6Focus(true)
	r.settle()
	g.release("c.go")
	r.reopened()
	waitFor(t, "the file editor's keys", r.h6FileKeys)
	if !r.ed.State().Focused {
		t.Fatal("State.Focused false")
	}
}

// The view never had the keyboard: the reopened file editor has no keys
// (no caret drawn in a view without the keyboard).
func TestZZRevH6NeverFocusedNoKeys(t *testing.T) {
	r, g := revh6Rig(t, 0)
	r.revh6NoWorkspace()
	g.release("c.go")
	r.reopened()
	if r.h6FileKeys() {
		t.Fatal("the file editor has the keys in a view that never had the keyboard")
	}
}

// An agent's Open over the API during the reopen, the view focused before
// the workspace: the opened file is shown with the keys on the file side.
func TestZZRevH6OpenDuringTheReopen(t *testing.T) {
	r, g := revh6Rig(t, 1) // the keys kept on the review side
	r.revh6NoWorkspace()
	r.revh6Focus(true)
	if err := r.ed.Open("b.go", Lines{}); err != nil {
		t.Fatal(err)
	}
	r.settle()
	g.release("c.go")
	r.reopened()
	waitFor(t, "b.go shown", func() bool { return r.shown() == "b.go" })
	waitFor(t, "the keys on the file side after an Open", func() bool { return r.keysSide() == 0 })
	waitFor(t, "the file editor's keys", r.h6FileKeys)
}

// Two editors in one process: each one's workspace learns its own view's
// keyboard, not the other's.
func TestZZRevH6TwoEditors(t *testing.T) {
	r1, g1 := revh6Rig(t, 0)
	r2, g2 := revh6Rig(t, 0)
	r1.revh6NoWorkspace()
	r2.revh6NoWorkspace()
	r2.revh6Focus(true)
	r2.settle()
	g1.release("c.go")
	g2.release("c.go")
	r1.reopened()
	r2.reopened()
	waitFor(t, "the second's file editor's keys", r2.h6FileKeys)
	if r1.h6FileKeys() {
		t.Fatal("the first editor's file editor has the keys; only the second's view was focused")
	}
}

// Focus with the review side kept: the keys go to the review side, and
// the file editor has none.
func TestZZRevH6FocusEarlyReviewSide(t *testing.T) {
	r, g := revh6Rig(t, 1)
	r.revh6NoWorkspace()
	r.revh6Focus(true)
	r.settle()
	g.release("c.go")
	r.reopened()
	waitFor(t, "the keys on the review side", func() bool { return r.keysSide() == 1 })
	if r.h6FileKeys() {
		t.Fatal("the file editor has the keys while the review side has them")
	}
}
