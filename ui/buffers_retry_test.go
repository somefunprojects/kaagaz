package ui

import (
	"errors"
	"strings"
	"testing"
)

// A failed read stays failed (no build reads it again) until the
// multibuffer is opened again (R59a); its notice says so.
func TestMultibufferFailedReadRetriedOnlyByReopen(t *testing.T) {
	w, g, s := gatedWorkspace(t, map[string]string{"a.go": "package a\n", "c.go": "c1\nc2\n", "d.go": "d1\nd2\n"})
	s.settle()
	c := w.cfg.Root + "/c.go"
	g.mu.Lock()
	g.fail[c] = errors.New("disk on fire")
	g.mu.Unlock()
	if err := w.OpenMultibuffer(s.h, []string{"c.go:1-2", "d.go:1-2"}); err != nil {
		t.Fatal(err)
	}
	s.settle()
	if r, _ := g.count(c); r != 1 || !strings.Contains(w.MultibufferDump(), "disk on fire · open again to retry") {
		t.Fatalf("c.go read %d times, shows:\n%s", r, w.MultibufferDump())
	}
	w.Multibuffer().Rebuild()
	s.settle()
	if r, _ := g.count(c); r != 1 {
		t.Fatalf("a build read the failed file again: %d reads", r)
	}

	d := w.cfg.Root + "/d.go"
	if err := w.OpenMultibuffer(s.h, []string{"c.go:1-2"}); err != nil {
		t.Fatal(err)
	}
	s.settle()
	g.mu.Lock()
	g.fail[d] = errors.New("disk on fire")
	g.mu.Unlock()
	if err := w.OpenMultibuffer(s.h, []string{"c.go:1-2", "d.go:1-2"}); err != nil {
		t.Fatal(err)
	}
	s.settle()
	g.mu.Lock()
	delete(g.fail, d)
	g.mu.Unlock()
	before, _ := g.count(d)
	w.Multibuffer().Rebuild()
	s.settle()
	if r, _ := g.count(d); r != before || strings.Contains(w.MultibufferDump(), "d1") {
		t.Fatalf("a build read the failed file again: %d reads, was %d", r, before)
	}
	if err := w.OpenMultibuffer(s.h, []string{"c.go:1-2", "d.go:1-2"}); err != nil {
		t.Fatal(err)
	}
	s.until("d.go read again when opened again", func() bool { s.frame(); return strings.Contains(w.MultibufferDump(), "d1") })
}
