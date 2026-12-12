package embed

import (
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/internal/diskguard"
	"github.com/somefunprojects/kaagaz/port"
)

// blankDrops reports, on the UI goroutine, whether the workspace's pane
// drops every key now: no file, no modal, and the empty state not up (ui
// Workspace.Event: emptyTakes is false for any event then).
func (r *rig) blankDrops() bool {
	var b bool
	r.sf.on(func(port.Client, port.Host) {
		ws := r.ed.cl.ws.Load()
		b = ws != nil && !ws.HasFile() && !ws.EmptyShown() && ws.DropsText()
	})
	return b
}

// Q (silent when something was dropped). A fresh start with no StateDir:
// the workspace is installed at once, before the root's git top is known
// (install no longer waits on it: TestZZPt5SlowWaitTopDelaysFirstWorkspaceFrame).
// Until the top is known the empty state is not up, so the pane drops every
// key, paste and typed text (emptyTakes). e.reopening is never set without
// a StateDir, so nothing is counted: the person typed on the blank pane and
// is told nothing. The window lasts as long as the git-top lookup (a stalled
// ancestor, a network disk).
func TestZZEK3FreshStartBlankPaneBeforeGitTopIsSaid(t *testing.T) {
	root := "/mem/ws-ek3-top"
	want := filepath.Join(filepath.Clean(root), ".git")
	held, let := make(chan struct{}), make(chan struct{})
	var once sync.Once
	stop := diskguard.Observe(func(op, p string) {
		if op == "stat" && p == want {
			once.Do(func() {
				close(held)
				select {
				case <-let:
				case <-time.After(20 * time.Second):
				}
			})
		}
	})
	defer stop()
	release := sync.OnceFunc(func() { close(let) })
	defer release()

	r := newRig(t, Options{Root: root, Store: newMemStore(map[string]string{root + "/a.go": sample}), Layout: LayoutFile})
	r.sf.event(port.FocusEvent{Focused: true})
	select {
	case <-held:
	case <-time.After(20 * time.Second):
		t.Skip("premise: the git top lookup was not seen")
	}
	waitFor(t, "the workspace", func() bool { return r.ed.cl.ws.Load() != nil })
	r.settle() // frames with the workspace: anything typed before is said by now
	if !r.blankDrops() {
		t.Skip("premise: the pane takes keys before the git top is known")
	}
	r.sf.spec("cmd-shift-F") // opens search on an empty pane that is up
	r.typeOK("z")
	r.sf.event(port.PasteEvent{Text: "p"})
	release()
	waitFor(t, "the empty state", func() bool {
		var up bool
		r.sf.on(func(port.Client, port.Host) { up = r.ed.cl.ws.Load().EmptyShown() })
		return up
	})
	r.settle()
	if s := r.ed.State(); s.Pane == "search" {
		t.Skip("premise: the key was not dropped (search opened)")
	}
	if got := r.ed.State().Note; !strings.Contains(got, droppedLine) {
		t.Fatalf("cmd-shift-F, \"z\" and a paste on the blank pane before the git top was known were dropped (search not open), and the note says %q (lost %d)",
			got, r.ed.cl.lost.Load())
	}
}

// The builder's named limit, measured: no StateDir, the host's Open of a.go
// is still reading (it gives the view the keyboard: the person types into
// what the host just opened), the pane drops every key, and nothing is said.
func TestZZEK3HostOpenStillReadingDropsAreSaid(t *testing.T) {
	st := &gatedReadStore{
		memStore: newMemStore(map[string]string{"/mem/ws-ek3-open/a.go": sample}),
		slow:     "/mem/ws-ek3-open/a.go", release: make(chan struct{}),
	}
	release := sync.OnceFunc(func() { close(st.release) })
	defer release()
	r := newRig(t, Options{Root: "/mem/ws-ek3-open", Store: st, Layout: LayoutFile})
	if err := r.ed.Open("a.go", Lines{}); err != nil {
		t.Fatal(err)
	}
	r.sf.event(port.FocusEvent{Focused: true})
	waitFor(t, "the workspace", func() bool { return r.ed.cl.ws.Load() != nil })
	r.settle()
	if !r.blankDrops() {
		t.Skip("premise: the pane takes keys while the Open reads")
	}
	r.typeOK("z")
	r.sf.key(port.KeyEnter, 0)
	release()
	r.saw(EvOpened)
	r.state("a.go shown", func(s State) bool { return s.Path == "a.go" })
	r.settle()
	if got := r.text(); got != sample {
		t.Skip("premise: a key reached the file")
	}
	if got := r.ed.State().Note; !strings.Contains(got, droppedLine) {
		t.Fatalf("\"z\" and Enter typed while the host's Open read a.go were dropped (text as read), and the note says %q", got)
	}
}

// Typing straight into a box during the reopen: no box can open then. The
// host's palette (Cmd-K is the host's) runs Search while the session's
// a.go is still read; ws.Run refuses every command while the empty state is
// not up (it only touches), so Search never opens and nothing says why.
// Judgement for the front: a palette pick is the person's input, though
// not a key the editor saw.
func TestZZEK3PaletteCommandDuringTheReopenIsSaid(t *testing.T) {
	r, release := heldReopen(t)
	if !r.blankDrops() {
		t.Skip("premise: the pane takes keys during the reopen")
	}
	if err := r.ed.Run(CmdSearch); err != nil {
		t.Fatal(err)
	}
	r.settle()
	release()
	waitFor(t, "the reopen done", func() bool { return !r.ed.reopening.Load() })
	r.state("a.go reopened", func(s State) bool { return s.Path == "a.go" })
	r.settle()
	if s := r.ed.State(); s.Pane == "search" {
		return // run after all
	}
	if got := r.ed.State().Note; !strings.Contains(got, droppedLine) {
		t.Fatalf("the palette's Search during the reopen was dropped (search never opened), and the note says %q", got)
	}
}

// A close before the first frame, with keys typed in the hand-over: no
// line, no panic, and the Close finishes.
func TestZZEK3CloseBeforeTheFirstFrameSaysNothing(t *testing.T) {
	r, release := heldHandover(t)
	r.typeOK("z")
	r.sf.spec("cmd-shift-F")
	r.sf.event(port.PasteEvent{Text: "p"})
	done := make(chan error, 1)
	go func() { done <- r.ed.Close() }()
	time.Sleep(20 * time.Millisecond)
	release()
	select {
	case <-r.ed.Done():
	case <-time.After(20 * time.Second):
		t.Fatal("Close did not finish")
	}
	if err := r.ed.Err(); err != nil {
		t.Fatalf("stopped: %v", err)
	}
	for _, ev := range r.h.seen(EvNote) {
		if strings.Contains(ev.State.Note, "dropped") {
			t.Fatalf("said after Close: %q", ev.State.Note)
		}
	}
}
