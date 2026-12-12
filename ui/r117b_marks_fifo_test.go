package ui

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// R117 B: a FIFO where git opens a file of the object store holds git
// on the open; the file tab's marks do not wait on it past gitguard.Stall
// (then the object reader reads the base, as before R117 B).
func TestR117BMarksFifoInObjectStore(t *testing.T) {
	ls := strings.Join(chgLines(30, "\n"), "")
	now := strings.Replace(ls, "line 3\n", "line three\n", 1)
	dir := t.TempDir()
	root := filepath.Join(dir, "ws")
	head, err := NewScratchWorkspace(root, map[string]string{"a.go": ls})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "a.go"), []byte(now), 0o644); err != nil {
		t.Fatal(err)
	}
	info := filepath.Join(root, ".git", "objects", "info")
	if err := os.MkdirAll(info, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Mkfifo(filepath.Join(info, "alternates"), 0o644); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	l, err := OpenLoop(LoopOptions{Root: root, Base: head, StateDir: filepath.Join(dir, "state"), Open: "a.go", Font: testFont(), ManualAgent: true, Strict: true})
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	s := newSurface(t, l.W)
	s.until("marks", func() bool { return chgMarked(l.W) == "L4-L4" })
	if took := time.Since(start); took > 15*time.Second {
		t.Errorf("marks took %v with a FIFO in the object store", took)
	}
}
