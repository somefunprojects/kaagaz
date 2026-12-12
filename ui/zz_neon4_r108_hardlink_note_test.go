package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// When two hard links h1.go and h2.go are opened concurrently (both enter
// readFile before either lands in w.names), neither sees the other in w.names,
// so even when h1.go lands first and h2.go lands second in the foreground,
// neither shows the R108 note "also open as <name> (same file)".
func TestZZNeon4R108ConcurrentHardLinkOpensMissNote(t *testing.T) {
	t.Skip("front ruling 2026-11-26: outside A/B (R108 known limit)")
	w, g, s := gatedLocalWorkspace(t, map[string]string{
		"a.go":  "package a\n",
		"h1.go": "package h\n",
	})
	p1 := filepath.Join(w.cfg.Root, "h1.go")
	p2 := filepath.Join(w.cfg.Root, "h2.go")
	if err := os.Link(p1, p2); err != nil {
		t.Skip(err)
	}
	g1 := g.gate(p1)
	g2 := g.gate(p2)
	if err := w.Open(s.h, "h1.go", nil); err != nil {
		t.Fatal(err)
	}
	if err := w.Open(s.h, "h2.go", nil); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		r1, _ := g.count(p1)
		r2, _ := g.count(p2)
		if r1 > 0 && r2 > 0 {
			break
		}
		time.Sleep(time.Millisecond)
	}
	r1, _ := g.count(p1)
	r2, _ := g.count(p2)
	if r1 == 0 || r2 == 0 {
		close(g1)
		close(g2)
		t.Fatalf("both reads did not start concurrently: h1=%d h2=%d", r1, r2)
	}

	// Let h1.go land first, then h2.go (the newer request, so h2.go lands in foreground).
	close(g1)
	s.until("h1.go landed", func() bool { return w.tabs["h1.go"] != nil })
	close(g2)
	s.settle()

	if m := w.Message(); !strings.Contains(m, "also open as h1.go (same file)") {
		t.Fatalf("concurrent hard-link opens missed R108 note when h2.go landed after h1.go: msg=%q tabs=%q", m, stripNames(w))
	}
}
