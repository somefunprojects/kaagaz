package ui

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// Opening a hard link's second name in a multibuffer while the first name is
// open loops forever: wsBuffers.Name("b.go") returns "b.go", Acquire("b.go")
// misses w.tabs["b.go"] and fetches "b.go", readFile resolves openAs -> "a.go",
// land settles with w.tabs["a.go"], and rebuild calls Acquire("b.go") again.
func TestZZNeon3R102IDMultibufferHardLinkNeverLoads(t *testing.T) {
	w, s, top := newCrumbs(t, true, "", "zz.txt", "zz.txt", "a.go")
	if err := os.WriteFile(filepath.Join(top, "a.go"), []byte("line1\nline2\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(filepath.Join(top, "a.go"), filepath.Join(top, "b.go")); err != nil {
		t.Skip(err)
	}

	s.open("a.go")
	if err := w.OpenMultibuffer(s.h, []string{"b.go:1-1"}); err != nil {
		t.Fatal(err)
	}

	settled := false
	for i := 0; i < 40; i++ {
		s.frame()
		if !w.Busy() {
			settled = true
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if !settled {
		t.Fatalf("multibuffer on hard link b.go never settled (infinite fetch loop); msg=%q", w.Message())
	}
}
