package ui

// Adversarial review 3 of the slow-load change (f1dfa09: every request
// takes its place when asked). Each test fails only because of a defect;
// see the comment on each.

import (
	"context"
	"errors"
	"testing"

	"github.com/somefunprojects/kaagaz/wire"
)

// MEDIUM (behaviour for the person). Place says "a request that then shows
// nothing (its checks failed) still supersedes the older ones". Across
// callers that hands any agent a silent cancel of the person's own open:
// the person opens b.go (slow store), an agent runs `dt open missing.go`,
// which answers not-found and shows nothing, and the person's b.go then
// lands and is not shown; its "opening b.go…" note goes too, so nothing
// says why. The agent's request changed nothing on screen yet took away
// what the person asked for. A request that ends showing nothing should
// give its place back (or only supersede once it has a file to show), so
// the newest request that can show something wins.
func TestZZSlowLoadReview3FailedAgentShowCancelsThePersonsOpen(t *testing.T) {
	w, g, s := gatedWorkspace(t, map[string]string{"a.go": "package a\n", "b.go": "bbb\n"})
	ctl := NewControl(w, wire.NewHub(nil))
	gate := g.gate(w.cfg.Root + "/b.go")
	if err := w.Open(s.h, "b.go", nil); err != nil { // the person's open, read slowly
		t.Fatal(err)
	}
	g.waitEntered(t, w.cfg.Root+"/b.go")
	sh := make(chan error, 1)
	go func() {
		_, err := ctl.Show(context.Background(), wire.ShowRequest{Kind: wire.ShowFile, Ref: wire.Ref{Path: "missing.go"}})
		sh <- err
	}()
	if err := s.pumpUntil(sh); !errors.Is(err, wire.ErrNotFound) {
		t.Fatalf("Show of a missing file: %v, want not-found", err)
	}
	close(gate)
	s.landed()
	s.frame()
	if f := w.Summary().File; f != "b.go" {
		t.Fatalf("an agent's failed Show (nothing shown) cancelled the person's pending open of b.go: shown %q, message %q", f, w.Message())
	}
}

// MEDIUM (same cause). A ShowRefs whose text holds no reference ("nothing
// to show") also cancels the person's pending open.
func TestZZSlowLoadReview3EmptyShowRefsCancelsThePersonsOpen(t *testing.T) {
	w, g, s := gatedWorkspace(t, map[string]string{"a.go": "package a\n", "b.go": "bbb\n"})
	ctl := NewControl(w, wire.NewHub(nil))
	gate := g.gate(w.cfg.Root + "/b.go")
	if err := w.Open(s.h, "b.go", nil); err != nil {
		t.Fatal(err)
	}
	g.waitEntered(t, w.cfg.Root+"/b.go")
	sh := make(chan error, 1)
	go func() {
		_, err := ctl.Show(context.Background(), wire.ShowRequest{Kind: wire.ShowRefs, Text: "no references in this text"})
		sh <- err
	}()
	if err := s.pumpUntil(sh); err != nil {
		t.Fatalf("ShowRefs with nothing found: %v", err)
	}
	close(gate)
	s.landed()
	s.frame()
	if f := w.Summary().File; f != "b.go" {
		t.Fatalf("an agent's ShowRefs that found nothing cancelled the person's pending open of b.go: shown %q, message %q", f, w.Message())
	}
}
