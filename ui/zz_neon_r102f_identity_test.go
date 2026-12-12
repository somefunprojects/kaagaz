package ui

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
)

// Case-only rename on a case-insensitive volume: a.go is opened (memorized in
// fileid.Names.memo as a.go -> a.go), closed, renamed to A.go, then A.go is
// opened and a.go is opened. fileid.Names.same("a.go", "a.go") only lstats
// "a.go", which succeeds on APFS (finding A.go), so Name("a.go") returns stale
// "a.go" while Name("A.go") returns "A.go": two tabs and two documents exist
// for one file.
func TestZZNeonR102FCaseOnlyRenameCreatesTwoDocuments(t *testing.T) {
	w, s, top := newCrumbs(t, true, "", "zz.txt", "zz.txt", "a.go")
	if !zzR102CaseInsensitive(t, top) {
		t.Skip("case-sensitive volume")
	}
	s.open("a.go")
	s.open("zz.txt")
	if err := w.CloseFile(s.h, "a.go"); err != nil {
		t.Fatal(err)
	}
	s.settle()
	if err := os.Rename(filepath.Join(top, "a.go"), filepath.Join(top, "A.go")); err != nil {
		t.Fatal(err)
	}
	if err := w.Open(s.h, "A.go", nil); err != nil {
		t.Fatal(err)
	}
	s.settle()
	if err := w.Open(s.h, "a.go", nil); err != nil {
		t.Fatal(err)
	}
	s.settle()
	if w.tabs["a.go"] != nil && w.tabs["A.go"] != nil {
		t.Fatalf("case-only rename a.go -> A.go created two tabs and two documents for one file: %q", stripNames(w))
	}
}

// Intermediate directory replaced by a symlink: dir/a.go is opened (memorized
// as dir/a.go -> dir/a.go), closed, then dir is replaced by symlink dir -> other.
// fileid.Names.same("dir/a.go", "dir/a.go") calls lstat on the leaf only,
// following dir -> other and seeing a regular file, so Name("dir/a.go") stays
// "dir/a.go" instead of "other/a.go": two tabs and two documents exist for one
// file.
func TestZZNeonR102FDirReplacedBySymlinkCreatesTwoDocuments(t *testing.T) {
	w, s, top := newCrumbs(t, true, "", "zz.txt", "zz.txt", "dir/a.go", "other/a.go")
	s.open("dir/a.go")
	s.open("zz.txt")
	if err := w.CloseFile(s.h, "dir/a.go"); err != nil {
		t.Fatal(err)
	}
	s.settle()
	if err := os.RemoveAll(filepath.Join(top, "dir")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("other", filepath.Join(top, "dir")); err != nil {
		t.Skip(err)
	}
	if err := w.Open(s.h, "other/a.go", nil); err != nil {
		t.Fatal(err)
	}
	s.settle()
	if err := w.Open(s.h, "dir/a.go", nil); err != nil {
		t.Fatal(err)
	}
	s.settle()
	if w.tabs["dir/a.go"] != nil && w.tabs["other/a.go"] != nil {
		t.Fatalf("dir replaced by symlink dir -> other created two tabs and two documents for one file: %q", stripNames(w))
	}
}

// Chained consequence of stale intermediate-dir identity: dir/a.go was once a
// real dir, then dir -> other, then dir/a.go is opened (kept as "dir/a.go"
// instead of resolving to "other/a.go"). When dir is then retargeted to third
// (which has the same initial content), saving the tab overwrites third/a.go
// instead of other/a.go.
func TestZZNeonR102FSymlinkDirRetargetWritesWrongFile(t *testing.T) {
	w, s, top := newCrumbs(t, true, "", "zz.txt", "zz.txt", "dir/a.go", "other/a.go", "third/a.go")
	const initial = "same content\n"
	for _, p := range []string{"dir/a.go", "other/a.go", "third/a.go"} {
		if err := os.WriteFile(filepath.Join(top, p), []byte(initial), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	s.open("dir/a.go")
	s.open("zz.txt")
	if err := w.CloseFile(s.h, "dir/a.go"); err != nil {
		t.Fatal(err)
	}
	s.settle()
	if err := os.RemoveAll(filepath.Join(top, "dir")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("other", filepath.Join(top, "dir")); err != nil {
		t.Skip(err)
	}
	// Open dir/a.go while dir -> other: the person sees other/a.go.
	if err := w.Open(s.h, "dir/a.go", nil); err != nil {
		t.Fatal(err)
	}
	s.settle()
	// Retarget dir -> third before saving.
	if err := os.Remove(filepath.Join(top, "dir")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("third", filepath.Join(top, "dir")); err != nil {
		t.Fatal(err)
	}
	// Edit and save the open tab.
	tab := w.cur
	w.Event(s.h, port.PasteEvent{Text: "edited\n"})
	if !tab.doc.Modified() {
		t.Fatal("test setup: paste did not modify open tab")
	}
	tab.doc.Save(false)
	tab.doc.WaitSave()
	s.settle()
	thirdBytes, err := os.ReadFile(filepath.Join(top, "third/a.go"))
	if err != nil {
		t.Fatal(err)
	}
	if string(thirdBytes) != initial {
		t.Fatalf("saving dir/a.go (opened while dir -> other) overwrote third/a.go with %q", string(thirdBytes))
	}
}

// Opening an already-open file by another spelling (symlink) reads it from disk
// a second time because readFile checks w.flights[r] but never w.names[r].
func TestZZNeonR102FOpenAlreadyOpenByOtherSpellingReadsOnce(t *testing.T) {
	w, g, s := gatedWorkspace(t, map[string]string{"a.go": "package a\n", "real.go": "r1\nr2\n"})
	if err := os.Symlink("real.go", filepath.Join(w.cfg.Root, "link.go")); err != nil {
		t.Skip(err)
	}
	if err := w.Open(s.h, "real.go", nil); err != nil {
		t.Fatal(err)
	}
	s.settle()
	if r, _ := g.count(w.cfg.Root + "/real.go"); r != 1 {
		t.Fatalf("initial open read real.go %d times, want 1", r)
	}
	if err := w.Open(s.h, "link.go", nil); err != nil {
		t.Fatal(err)
	}
	s.settle()
	if r, _ := g.count(w.cfg.Root + "/real.go"); r != 1 {
		t.Fatalf("opening already-open real.go via link.go read real.go %d times total, want 1", r)
	}
}

// Two spellings opened concurrently: link.go joins real.go's flight as a
// follower. Cancelling real.go's request drops real.go's want to 0 and cancels
// the flight even though link.go still wants it, failing link.go's open.
func TestZZNeonR102FCancelPrimaryCancelsFollowerOpen(t *testing.T) {
	w, g, s := gatedWorkspace(t, map[string]string{"a.go": "package a\n", "real.go": "r1\nr2\n"})
	if err := os.Symlink("real.go", filepath.Join(w.cfg.Root, "link.go")); err != nil {
		t.Skip(err)
	}
	gr := g.gate(w.cfg.Root + "/real.go")
	ctx, cancel := context.WithCancel(context.Background())
	loadDone := make(chan error, 1)
	go func() {
		loadDone <- w.Load(ctx, "real.go")
	}()
	g.waitEntered(t, w.cfg.Root+"/real.go")

	if err := w.Open(s.h, "link.go", nil); err != nil {
		t.Fatal(err)
	}
	s.until("link.go joined real.go's flight", func() bool {
		s.frame()
		w.mu.Lock()
		defer w.mu.Unlock()
		f := w.flights["real.go"]
		return f != nil && len(f.followers) == 1
	})

	// Cancel only real.go's Load; link.go's Open is still wanted.
	cancel()
	select {
	case <-loadDone:
	case <-time.After(5 * time.Second):
		t.Fatal("cancelled Load did not return")
	}
	close(gr)
	s.settle()

	if w.tabs["real.go"] == nil {
		t.Fatalf("cancelling real.go's Load also cancelled follower link.go's Open (tabs: %q, msg: %q)", stripNames(w), w.msg)
	}
}
