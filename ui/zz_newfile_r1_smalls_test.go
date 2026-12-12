package ui

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/view/filestore"
)

// SMALL: opening a new file with cmd-N and closing it untouched (never saved
// to disk) leaves it in w.recent so Quick Open (cmd-P) still lists the
// never-created path as a ghost file that fails when selected.
func TestZZNewFileR1ClosedUnsavedNewTabGhostInQuickOpen(t *testing.T) {
	_, w, s := newNF(t)
	s.nf("ghost/never_saved.go")
	s.tap("cmd-W")
	s.chord('p', 0)
	s.settle()
	if w.inp == nil || w.inp.open == nil {
		t.Fatal("quick open did not open")
	}
	if slices.Contains(w.inp.open.rows, "ghost/never_saved.go") {
		t.Fatalf("SMALL: closed unsaved new tab still listed in Quick Open: %v", w.inp.open.rows)
	}
}

type nfR1GateReadStore struct {
	filestore.Local
	gatePath string
	entered  chan struct{}
	release  chan struct{}
}

func (g *nfR1GateReadStore) Read(ctx context.Context, name string) ([]byte, filestore.Identity, error) {
	if strings.HasSuffix(name, g.gatePath) {
		select {
		case g.entered <- struct{}{}:
		default:
		}
		<-g.release
	}
	return g.Local.Read(ctx, name)
}

// SMALL: if cmd-N opens a new file on a slow store and another file opens
// before the new file's Read finishes, land() skips openTabAt (!OnDisk) and
// toBackground() calls w.letGo(t) (ui/workspace.go:1549,2070), silently
// dropping the requested new file with neither a background tab nor a message.
func TestZZNewFileR1SlowNewFileSupersededDropsSilently(t *testing.T) {
	root := nfR1Root(t)
	gs := &nfR1GateReadStore{
		Local:    filestore.Local{Poll: time.Hour},
		gatePath: "slow.go",
		entered:  make(chan struct{}, 1),
		release:  make(chan struct{}),
	}
	w, s := newNFR1Workspace(t, root, gs)
	s.chord('n', 0)
	s.settle()
	s.w.inp.ed.SelectRange(s.h, 0, len(s.w.inp.ed.Text()))
	s.typ("slow.go")
	s.press(port.KeyEnter, 0)
	select {
	case <-gs.entered:
	case <-time.After(3 * time.Second):
		t.Fatal("slow.go Read never entered")
	}
	if err := w.Open(s.h, "pkg/b.go", nil); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for w.cur.path != "pkg/b.go" && time.Now().Before(deadline) {
		s.frame()
		time.Sleep(5 * time.Millisecond)
	}
	if w.cur.path != "pkg/b.go" {
		t.Fatalf("pkg/b.go did not open: cur=%q", w.cur.path)
	}
	close(gs.release)
	s.settle()
	if w.tabs["slow.go"] == nil && !strings.Contains(w.Message(), "slow.go") {
		t.Fatalf("SMALL: superseded slow new file vanished silently: tab=nil msg=%q", w.Message())
	}
}

// SMALL: on a case-insensitive volume (macOS APFS), a second cmd-N for the
// same unsaved new file with different letter case opens a second duplicate
// tab instead of switching to the open one (internal/fileid only folds paths
// that already exist on disk).
func TestZZNewFileR1CaseFoldSecondCmdNDuplicateTab(t *testing.T) {
	root, w, s := newNF(t)
	if _, err := os.Stat(filepath.Join(root, "A.GO")); err != nil {
		return // case-sensitive filesystem
	}
	s.nf("casefile.go")
	s.typ("one")
	first := w.cur
	s.nf("CASEFILE.go")
	if w.cur != first {
		t.Fatalf("SMALL: case-folded second cmd-N opened duplicate tab on case-insensitive volume: cur=%q tabs=%d", w.cur.path, len(w.strip()))
	}
}

// SMALL: typing the exact workspace root directory path (without trailing "/")
// into cmd-N is refused with "Outside the workspace" instead of "Not a file
// name", because w.rel(root) returns ErrOutside before newFileGo checks
// name == "." (ui/newfile.go:65-68).
func TestZZNewFileR1ExactRootSaysOutside(t *testing.T) {
	root, w, s := newNF(t)
	s.nf(root)
	if w.inp == nil || w.inp.kind != inputNewFile {
		t.Fatalf("exact root closed the box")
	}
	if say, _ := w.newFileSay(); say != newFileNotFile {
		t.Fatalf("SMALL: exact workspace root %q refused with %q, want %q", root, say, newFileNotFile)
	}
}
