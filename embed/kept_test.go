package embed

import (
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
)

// keptRig is a rig whose a.go has been shown by Reveal (no keys taken),
// and whose next Stat of a.go waits on the returned gate: an Open of a.go
// asked now lands only when the test lets it, after the person's use.
func keptRig(t *testing.T) (*rig, chan struct{}) {
	t.Helper()
	st := &revStatGateStore{memStore: newMemStore(map[string]string{
		"/mem/ws/a.go": sample,
		"/mem/ws/b.go": "b1\nb2\nb3\nb4\n",
	})}
	r := newRig(t, Options{Root: "/mem/ws", Store: st})
	if err := r.ed.Reveal("a.go", Lines{}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "a.go revealed", func() bool { return len(r.h.seen(EvOpened)) == 1 && r.shown() == "a.go" })
	if r.sf.Focused() || r.ed.Focused() {
		t.Fatal("precondition: Reveal took focus")
	}
	g := make(chan struct{})
	st.mu.Lock()
	st.statGates = map[string]chan struct{}{"/mem/ws/a.go": g}
	st.statOnce = map[string]bool{"/mem/ws/a.go": true}
	st.statCount = map[string]int{}
	st.mu.Unlock()
	return r, g
}

// lateOpenA asks Open("a.go", 3), uses the screen (do) while its Stat
// waits, lets it land, and returns its EvOpened.
func lateOpenA(t *testing.T, r *rig, g chan struct{}, do func(c port.Client, h port.Host)) Event {
	t.Helper()
	ev, _ := lateOpenSel(t, r, g, do)
	return ev
}

// lateOpenSel is lateOpenA, also returning the State's selection just
// before the Open landed.
func lateOpenSel(t *testing.T, r *rig, g chan struct{}, do func(c port.Client, h port.Host)) (Event, Lines) {
	t.Helper()
	st := r.ed.opts.Store.(*revStatGateStore)
	n := len(r.h.seen(EvOpened))
	if err := r.ed.Open("a.go", Lines{From: 3, To: 3}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the Open's Stat", func() bool { return st.stats("/mem/ws/a.go") == 1 })
	r.sf.on(do)
	r.settle()
	before := r.ed.State().Selection
	close(g)
	waitFor(t, "the Open's EvOpened", func() bool { return len(r.h.seen(EvOpened)) > n })
	r.settle()
	return r.h.seen(EvOpened)[n], before
}

func (r *rig) wsFocus() string {
	var s string
	r.sf.on(func(port.Client, port.Host) { s = r.ed.cl.ws.Load().Focus() })
	return s
}

// A late Open of the file in front (one pane, the embed default): it is
// not in the background (Background false, nothing ready, no key to
// press), and it does not take the keyboard.
func TestKeptLateOpenInFrontNotBackground(t *testing.T) {
	r, g := keptRig(t)
	ev, before := lateOpenSel(t, r, g, func(c port.Client, h port.Host) { c.Event(h, port.Stroke{Key: port.KeyRight}) })
	if ev.Path != "a.go" || ev.Background {
		t.Fatalf("EvOpened %+v: want a.go, Background false (the file is in front)", ev)
	}
	if after := r.ed.State().Selection; after != before || after.From == 3 {
		t.Fatalf("selection %+v, before the landing %+v: a kept Open moved the view", after, before)
	}
	if r.sf.Focused() || r.ed.Focused() {
		t.Fatal("a late Open took the keyboard")
	}
	if m := r.message(); strings.Contains(m, "ready") || strings.Contains(m, "shown") {
		t.Fatalf("strip %q: a kept Open says nothing", m)
	}
	if f := r.wsFocus(); f != "file" || r.shown() != "a.go" {
		t.Fatalf("focus %q shown %q: want a.go in front", f, r.shown())
	}
}

// One pane with the review in front of a.go: a late Open of a.go is in
// the background (Background true, the ready word), and ctrl-alt-shift-O
// shows it.
func TestKeptLateOpenBehindReviewIsBackground(t *testing.T) {
	r, g := keptRig(t)
	if err := r.ed.Run(CmdReviewPane); err != nil {
		t.Fatal(err)
	}
	r.settle()
	if f := r.wsFocus(); f != "review" || r.shown() != "a.go" {
		t.Fatalf("precondition: focus %q, file %q: want the review in front of a.go", f, r.shown())
	}
	ev := lateOpenA(t, r, g, func(c port.Client, h port.Host) { c.Event(h, port.Stroke{Key: port.KeyDown}) })
	if ev.Path != "a.go" || !ev.Background {
		t.Fatalf("EvOpened %+v: want a.go, Background true (the review is in front)", ev)
	}
	if r.sf.Focused() || r.ed.Focused() {
		t.Fatal("a late Open took the keyboard")
	}
	if m := r.message(); !strings.Contains(m, "a.go ready") || !strings.Contains(m, "ctrl-alt-shift-O") {
		t.Fatalf("strip %q: want the ready word", m)
	}
	r.sf.on(func(c port.Client, h port.Host) {
		c.Event(h, port.Stroke{Key: port.KeyRune, Rune: 'O', Mods: port.ModCtrl | port.ModAlt | port.ModShift})
	})
	r.settle()
	if f := r.wsFocus(); f != "file" || r.shown() != "a.go" {
		t.Fatalf("after ctrl-alt-shift-O: focus %q, file %q: want a.go in front", f, r.shown())
	}
	r.state("ctrl-alt-shift-O lands on the asked line 3", func(s State) bool { return s.Path == "a.go" && s.Selection.From == 3 })
}
