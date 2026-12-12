package ui

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
)

// Opening "A.go" while the file on disk is "a.go" memoizes A.go -> a.go.
// After closing and a case-only rename a.go -> A.go, opening "A.go" hits
// same("A.go", "a.go") which never checks own("a.go") and opens tab "a.go";
// opening "a.GO" then resolves to "A.go" and opens a second tab "A.go" for
// the same file.
func TestZZNeon2R102IDCaseRenameAfterOtherCaseCreatesTwoDocuments(t *testing.T) {
	w, s, top := newCrumbs(t, true, "", "zz.txt", "zz.txt", "a.go")
	if !zzR102CaseInsensitive(t, top) {
		t.Skip("case-sensitive volume")
	}
	if err := w.Open(s.h, "A.go", nil); err != nil {
		t.Fatal(err)
	}
	s.settle()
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
	if err := w.Open(s.h, "a.GO", nil); err != nil {
		t.Fatal(err)
	}
	s.settle()
	if w.tabs["a.go"] != nil && w.tabs["A.go"] != nil {
		t.Fatalf("case-only rename after other-case lookup created two tabs for one file: %q", stripNames(w))
	}
}

// link.go -> dir/a.go is opened once (memoizing link.go -> dir/a.go), closed,
// then dir is replaced by symlink dir -> other. Opening link.go again hits
// same("link.go", "dir/a.go") which sees SameFile (both reach other/a.go) and
// skips own("dir/a.go"), opening the tab under "dir/a.go". Retargeting
// dir -> third and saving then overwrites third/a.go instead of other/a.go.
func TestZZNeon2R102IDLinkToReplacedDirRetargetWritesWrongFile(t *testing.T) {
	w, s, top := newCrumbs(t, true, "", "zz.txt", "zz.txt", "dir/a.go", "other/a.go", "third/a.go")
	const initial = "same content\n"
	for _, p := range []string{"dir/a.go", "other/a.go", "third/a.go"} {
		if err := os.WriteFile(filepath.Join(top, p), []byte(initial), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(filepath.Join("dir", "a.go"), filepath.Join(top, "link.go")); err != nil {
		t.Skip(err)
	}
	if err := w.Open(s.h, "link.go", nil); err != nil {
		t.Fatal(err)
	}
	s.settle()
	s.open("zz.txt")
	if err := w.CloseFile(s.h, "dir/a.go"); err != nil {
		t.Fatal(err)
	}
	s.settle()
	if err := os.RemoveAll(filepath.Join(top, "dir")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("other", filepath.Join(top, "dir")); err != nil {
		t.Fatal(err)
	}
	// Open link.go while dir -> other: the person sees other/a.go.
	if err := w.Open(s.h, "link.go", nil); err != nil {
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
		t.Fatalf("saving link.go (opened while dir -> other) overwrote third/a.go with %q", string(thirdBytes))
	}
}

// When link.go sees real.go already open (f.open = true, closing f.read), then
// real.go's tab closes before link.go lands, land retries readFile(..., true).
// If another open of real.go started a new leader flight in the meantime,
// link.go becomes a follower of that leader; when the leader lands, it calls
// close(g.read) on link.go's already-closed read channel and panics.
func TestZZNeon2R102IDReopenAfterTabClosedJoinsLeaderPanics(t *testing.T) {
	w, g, s := gatedWorkspace(t, map[string]string{"a.go": "package a\n", "real.go": "r1\nr2\n"})
	if err := os.Symlink("real.go", filepath.Join(w.cfg.Root, "link.go")); err != nil {
		t.Skip(err)
	}
	if err := w.Open(s.h, "real.go", nil); err != nil {
		t.Fatal(err)
	}
	s.settle()

	// Start opening link.go; its readFile sees w.names["real.go"] != nil,
	// sets f.open = true, closes f.read, and queues land(f) without reading.
	if err := w.Open(s.h, "link.go", nil); err != nil {
		t.Fatal(err)
	}
	var fLink *flight
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		w.mu.Lock()
		f := w.flights["link.go"]
		open := f != nil && f.open
		w.mu.Unlock()
		if open {
			fLink = f
			break
		}
		time.Sleep(time.Millisecond)
	}
	if fLink == nil {
		t.Fatal("link.go flight did not reach open=true")
	}
	<-fLink.read

	// Before land(fLink) runs on the next frame, close real.go and start a
	// fresh gated open of real.go so w.flights["real.go"] has a new leader.
	if err := w.CloseFile(s.h, "real.go"); err != nil {
		t.Fatal(err)
	}
	gr := g.gate(w.cfg.Root + "/real.go")
	if err := w.Open(s.h, "real.go", nil); err != nil {
		t.Fatal(err)
	}
	g.waitEntered(t, w.cfg.Root+"/real.go")

	// Run a frame so land(fLink) runs, sees real.go closed and fLink.open, and
	// spawns readFile(fLink.ctx, fLink, true), which attaches fLink as a
	// follower of the new real.go leader.
	s.frame()
	s.until("link.go attached as follower of new real.go leader", func() bool {
		w.mu.Lock()
		defer w.mu.Unlock()
		leader := w.flights["real.go"]
		return leader != nil && len(leader.followers) == 1
	})

	// Unblock real.go's read and settle: land(leader) calls close(fLink.read)
	// a second time and panics.
	close(gr)
	s.settle()
	if w.tabs["real.go"] == nil {
		t.Fatalf("real.go did not open after settle")
	}
}
