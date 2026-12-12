package ui

// A request to show a file that shows nothing ends without touching the
// others (workspace.go, "the order of opens").

import (
	"context"
	"testing"

	"github.com/somefunprojects/kaagaz/wire"
)

// A newer request that shows a file is shown over the older one that
// landed first.
func TestWithdrawNewerThatShowsSupersedes(t *testing.T) {
	w, g, s := gatedWorkspace(t, map[string]string{"a.go": "package a\n", "b.go": "bbb\n", "c.go": "ccc\n"})
	gate := g.gate(w.cfg.Root + "/b.go")
	if err := w.Open(s.h, "b.go", nil); err != nil {
		t.Fatal(err)
	}
	g.waitEntered(t, w.cfg.Root+"/b.go")
	o, err := w.Want("c.go")
	if err != nil {
		t.Fatal(err)
	}
	close(gate)
	s.landed()
	done := make(chan error, 1)
	go func() { done <- o.Load(context.Background()) }()
	if err := s.pumpUntil(done); err != nil {
		t.Fatal(err)
	}
	if err := o.Show(s.h, nil); err != nil {
		t.Fatal(err)
	}
	s.frame()
	s.frame()
	if f := w.Summary().File; f != "c.go" {
		t.Fatalf("shown %q, want c.go", f)
	}
}

// A follow that finds no file ends, and the person's open goes on.
func TestWithdrawFailedFollowKeepsThePersonsOpen(t *testing.T) {
	w, g, s := gatedWorkspace(t, map[string]string{"a.go": "see nowhere.go:3\n", "b.go": "bbb\n"})
	gate := g.gate(w.cfg.Root + "/b.go")
	if err := w.Open(s.h, "b.go", nil); err != nil {
		t.Fatal(err)
	}
	g.waitEntered(t, w.cfg.Root+"/b.go")
	w.mu.Lock()
	n := len(w.pending)
	w.mu.Unlock()
	p := w.takePlace() // as follow does at the key
	w.followed(s.h, wire.Ref{Path: "nowhere.go", Lines: &wire.LineRange{From: 3, To: 3}}, false, false, p)
	close(gate)
	s.landed()
	s.frame()
	s.frame()
	if f := w.Summary().File; f != "b.go" {
		t.Fatalf("a follow of a missing file cancelled the person's open: shown %q", f)
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if len(w.pending) != 0 || n != 1 {
		t.Fatalf("requests left pending: %d (before the follow: %d)", len(w.pending), n)
	}
}
