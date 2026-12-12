package embed

// Adversarial review 2 of the slow-load change (5a54dfe: one order of
// opens). Each test fails only because of a defect; see the comment on each.

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
)

func (r *rig) message() string {
	var m string
	r.sf.on(func(port.Client, port.Host) { m = r.ed.cl.ws.Load().Message() })
	return m
}

// settle lets a few frames run.
func (r *rig) settle() {
	for i := 0; i < 20; i++ {
		r.sf.on(func(port.Client, port.Host) {})
		time.Sleep(3 * time.Millisecond)
	}
}

// MEDIUM. Editor.Open takes its place (ws.Want) before it asks the store
// whether the file exists; Want puts "opening PATH…" in the strip at the
// next frame. When Stat says the file is missing (or fails), open() reports
// EvOpenFailed and returns without taking the note away (only
// Opening.Load's error path and Opening.Show call unsay). The strip says
// "opening gone.go…" for good while nothing is opening it.
func TestZZSlowLoadReview2OpenOfMissingFileLeavesOpeningNote(t *testing.T) {
	r := newRig(t, Options{Root: "/mem/ws", Store: newMemStore(map[string]string{"/mem/ws/a.go": sample})})
	r.open("a.go", Lines{})
	if err := r.ed.Open("gone.go", Lines{}); err != nil {
		t.Fatal(err)
	}
	r.saw(EvOpenFailed)
	r.settle()
	if m := r.message(); strings.Contains(m, "opening gone.go") {
		t.Fatalf("after the open of a missing file failed, the strip still says %q", m)
	}
}

// LOW-MEDIUM (contract). Open's doc promises "the outcome arrives as
// EvOpened or EvOpenFailed"; a superseded Open now reports nothing at all.
// When the person (not another Open) supersedes it, no event follows for
// that Open ever, so a host that waits for each Open's outcome (a spinner,
// a pending-open table, a test rig) waits forever and cannot tell "still
// reading a slow store" from "never going to happen". Events carry no Open
// id, so "the newer open's outcome stands for it" cannot be correlated. An
// honest contract reports EvOpenFailed with errors.Is(Err, ui.ErrSuperseded).
// R96 changes the expected outcome: nothing is superseded; the Open of
// b.go ends with EvOpened in the background (its tab open, c.go kept).
func TestZZSlowLoadReview2SupersededOpenReportsItsOutcome(t *testing.T) {
	st := &gatedReadStore{
		memStore: newMemStore(map[string]string{"/mem/ws/a.go": sample, "/mem/ws/b.go": "package b\n", "/mem/ws/c.go": "package c\n"}),
		slow:     "/mem/ws/b.go", release: make(chan struct{}),
	}
	r := newRig(t, Options{Root: "/mem/ws", Store: st})
	r.open("c.go", Lines{})
	r.open("a.go", Lines{})
	if err := r.ed.Open("b.go", Lines{}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the opening note", func() bool { return strings.Contains(r.message(), "opening b.go") })
	// the person shows c.go in the view (its tab is open: no read)
	r.sf.on(func(c port.Client, h port.Host) {
		if err := r.ed.cl.ws.Load().Open(h, "c.go", nil); err != nil {
			t.Error(err)
		}
	})
	waitFor(t, "c.go shown", func() bool { return r.shown() == "c.go" })
	close(st.release)
	waitFor(t, "the Open of b.go's outcome", func() bool {
		return len(r.h.seen(EvOpenFailed)) > 0 || slices.ContainsFunc(r.h.seen(EvOpened), func(ev Event) bool { return ev.Path == "b.go" })
	})
	r.settle()
	if r.shown() != "c.go" {
		t.Fatalf("shown %q", r.shown())
	}
	if f := r.h.seen(EvOpenFailed); len(f) > 0 {
		t.Fatalf("an Open failed: %+v", f[0])
	}
	for _, ev := range r.h.seen(EvOpened) {
		if ev.Path == "b.go" && !ev.Background {
			t.Fatal("b.go reported shown though c.go is shown")
		}
	}
}
