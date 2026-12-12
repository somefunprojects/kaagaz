package embed

// An Open that shows nothing (a missing file) ends without touching the
// older Opens (ui's "the order of opens").

import (
	"testing"
)

func TestWithdrawFailedOpenKeepsTheOlderOne(t *testing.T) {
	st := &gatedReadStore{
		memStore: newMemStore(map[string]string{"/mem/ws/a.go": sample, "/mem/ws/b.go": "package b\n"}),
		slow:     "/mem/ws/b.go", release: make(chan struct{}),
	}
	r := newRig(t, Options{Root: "/mem/ws", Store: st})
	r.open("a.go", Lines{})
	if err := r.ed.Open("b.go", Lines{}); err != nil {
		t.Fatal(err)
	}
	if err := r.ed.Open("missing.go", Lines{}); err != nil {
		t.Fatal(err)
	}
	r.saw(EvOpenFailed)
	close(st.release)
	waitFor(t, "b.go opened", func() bool {
		for _, ev := range r.h.seen(EvOpened) {
			if ev.Path == "b.go" {
				return true
			}
		}
		return false
	})
	if f := r.shown(); f != "b.go" {
		t.Fatalf("shown %q, want b.go", f)
	}
	for _, ev := range r.h.seen(EvOpenFailed) {
		if ev.Path == "b.go" {
			t.Fatalf("an Open failed because one that showed nothing failed: %+v", ev)
		}
	}
}

// The same before there is a workspace: the first Open (which makes it) is
// still reading when a later Open of a missing file fails.
func TestWithdrawFailedOpenBeforeTheWorkspace(t *testing.T) {
	st := &gatedReadStore{
		memStore: newMemStore(map[string]string{"/mem/ws/b.go": "package b\n"}),
		slow:     "/mem/ws/b.go", release: make(chan struct{}),
	}
	r := newRig(t, Options{Root: "/mem/ws", Store: st})
	if err := r.ed.Open("b.go", Lines{From: 1, To: 1}); err != nil {
		t.Fatal(err)
	}
	if err := r.ed.Open("missing.go", Lines{}); err != nil {
		t.Fatal(err)
	}
	r.saw(EvOpenFailed)
	close(st.release)
	r.saw(EvOpened)
	if f := r.shown(); f != "b.go" {
		t.Fatalf("shown %q, want b.go", f)
	}
	if n := len(r.h.seen(EvOpenFailed)); n != 1 {
		t.Fatalf("%d EvOpenFailed, want 1 (missing.go)", n)
	}
}
