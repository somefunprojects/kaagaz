package ui

import (
	"os"
	"path/filepath"
	"testing"
)

// TestR102OneReadPerFileWhateverTheSpelling: R96's one read per path, by
// the file's identity once resolved (R102 follow-up). The file is being
// read by its name (the read held); an open of a link to it names the
// same file and takes that read in, reading nothing itself: one read, one
// tab, the file's.
func TestR102OneReadPerFileWhateverTheSpelling(t *testing.T) {
	w, g, s := gatedWorkspace(t, map[string]string{"a.go": "package a\n", "real.go": "r1\nr2\n"})
	if err := os.Symlink("real.go", filepath.Join(w.cfg.Root, "link.go")); err != nil {
		t.Skip(err)
	}
	gr := g.gate(w.cfg.Root + "/real.go")
	if err := w.Open(s.h, "real.go", nil); err != nil {
		t.Fatal(err)
	}
	g.waitEntered(t, w.cfg.Root+"/real.go")
	if err := w.Open(s.h, "link.go", nil); err != nil {
		t.Fatal(err)
	}
	s.until("the link's read joined the file's", func() bool {
		s.frame()
		w.mu.Lock()
		defer w.mu.Unlock()
		f := w.flights["real.go"]
		return f != nil && len(f.followers) == 1
	})
	close(gr)
	s.settle()
	if r, _ := g.count(w.cfg.Root + "/real.go"); r != 1 {
		t.Fatalf("real.go read %d times for an open by its name and one by a link", r)
	}
	if _, two := w.tabs["link.go"]; two {
		t.Fatal("one file is two tabs")
	}
	if got := stripNames(w); got != "a.go real.go" {
		t.Fatalf("strip %q", got)
	}
}
