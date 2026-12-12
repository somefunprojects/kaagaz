package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/internal/fileid"
	"github.com/somefunprojects/kaagaz/port"
)

// TestR108HardLinksAreTwoDocuments: two names of one file (a hard link)
// are two documents (front ruling R108: a document is its directory entry,
// never its inode; expectation rewritten from one document), each its own
// tab, and opening the second says it is also open as the first. Each
// document knows its entry (fileid.Entry: the parent's identity and the
// name), resolved as fileid.EntryOf resolves it now.
func TestR108HardLinksAreTwoDocuments(t *testing.T) {
	w, s, top := newCrumbs(t, true, "", "zz.txt", "zz.txt", "a.go")
	if err := os.Link(filepath.Join(top, "a.go"), filepath.Join(top, "b.go")); err != nil {
		t.Skip(err)
	}
	s.open("a.go")
	if err := w.Open(s.h, "b.go", nil); err != nil {
		t.Fatal(err)
	}
	s.settle()
	if w.tabs["a.go"] == nil || w.tabs["b.go"] == nil || w.tabs["a.go"].doc == w.tabs["b.go"].doc {
		t.Fatalf("a hard link's two names are not two documents: %q", stripNames(w))
	}
	if m := w.Message(); !strings.Contains(m, "also open as a.go (same file)") {
		t.Fatalf("the status line does not say b.go is also open as a.go: %q", m)
	}
	for _, name := range []string{"a.go", "b.go"} {
		e, ok := w.tabs[name].doc.Entry()
		if !ok || e.Name != name {
			t.Fatalf("%s's entry %+v (%v)", name, e, ok)
		}
		if want, ok := fileid.EntryOf(filepath.Join(top, name)); !ok || want != e {
			t.Fatalf("%s's entry %+v, resolved now %+v", name, e, want)
		}
	}
}

// TestR108SpellingsLinksAndLoops: R108's resolution at open. An NFD
// spelling of an open NFC file (a volume that folds Unicode) is that
// document; a path through two links is the document of the file they
// reach; a link loop is a plain error, at once.
func TestR108SpellingsLinksAndLoops(t *testing.T) {
	nfc, nfd := "é.go", "é.go"
	w, s, top := newCrumbs(t, true, "", "zz.txt", "zz.txt", nfc, "real/b.go")
	s.open(nfc)
	if _, err := os.Stat(filepath.Join(top, nfd)); err == nil {
		if err := w.Open(s.h, nfd, nil); err != nil {
			t.Fatal(err)
		}
		s.settle()
		if len(w.tabs) != 2 || w.tabs[nfc] == nil { // zz.txt and é.go
			t.Fatalf("an NFD spelling of an open NFC file is another document: %q", stripNames(w))
		}
	}
	if err := os.Symlink("real", filepath.Join(top, "l1")); err != nil {
		t.Skip(err)
	}
	if err := os.Symlink("l1", filepath.Join(top, "l2")); err != nil {
		t.Fatal(err)
	}
	s.open("real/b.go")
	if err := w.Open(s.h, "l2/b.go", nil); err != nil {
		t.Fatal(err)
	}
	s.settle()
	if w.tabs["l2/b.go"] != nil || w.tabs["l1/b.go"] != nil || w.tabs["real/b.go"] == nil {
		t.Fatalf("a path through two links is not the document of the file they reach: %q", stripNames(w))
	}
	if err := os.Symlink("loop2", filepath.Join(top, "loop1")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("loop1", filepath.Join(top, "loop2")); err != nil {
		t.Fatal(err)
	}
	if err := w.Open(s.h, "loop1", nil); err != nil {
		return // refused at once: a plain error
	}
	s.settle()
	if w.tabs["loop1"] != nil || w.tabs["loop2"] != nil {
		t.Fatalf("a link loop opened a document: %q", stripNames(w))
	}
	if m := w.Message(); m == "" {
		t.Fatal("a link loop's open said nothing")
	}
}

// TestR108SaveGoesOnlyToTheEntryOpened: promise A. A save writes only the
// directory entry its document was opened from, as the path resolves at
// the moment of the save: a folder swapped for a link since the open
// refuses the save with the reason, the text stays in the buffer and the
// other file is untouched; a replace by rename of the file itself (a
// formatter, git checkout) keeps the entry, and the save goes ahead.
func TestR108SaveGoesOnlyToTheEntryOpened(t *testing.T) {
	w, s, top := newCrumbs(t, true, "", "zz.txt", "zz.txt", "dir/a.go", "other/a.go")
	for p, text := range map[string]string{"dir/a.go": "from dir\n", "other/a.go": "from other\n"} {
		if err := os.WriteFile(filepath.Join(top, p), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	s.open("dir/a.go")
	tab := w.tabs["dir/a.go"]
	// a replace by rename of the file itself: the same entry
	tmp := filepath.Join(top, "dir", ".a.go.tmp")
	if err := os.WriteFile(tmp, []byte("from dir\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(tmp, filepath.Join(top, "dir", "a.go")); err != nil {
		t.Fatal(err)
	}
	w.Event(s.h, port.PasteEvent{Text: "one\n"})
	tab.doc.Save(false)
	tab.doc.WaitSave()
	s.settle()
	if b, _ := os.ReadFile(filepath.Join(top, "dir", "a.go")); !strings.HasPrefix(string(b), "one\n") {
		t.Fatalf("a save after a replace by rename did not go to the same entry: %q", b)
	}
	// the folder swapped for a link: another entry
	if err := os.RemoveAll(filepath.Join(top, "dir")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("other", filepath.Join(top, "dir")); err != nil {
		t.Skip(err)
	}
	w.Event(s.h, port.PasteEvent{Text: "two\n"})
	tab.doc.Save(false)
	tab.doc.WaitSave()
	s.settle()
	if b, _ := os.ReadFile(filepath.Join(top, "other", "a.go")); string(b) != "from other\n" {
		t.Fatalf("a save went to another file than the entry opened: other/a.go = %q", b)
	}
	if !tab.doc.Modified() || !strings.Contains(tab.doc.Buf.Snapshot().Text().String(), "two\n") {
		t.Fatal("the refused save's text left the buffer")
	}
	if why := tab.doc.SaveFailure(); !strings.Contains(why, "not saved") {
		t.Fatalf("the refused save says %q", why)
	}
}

// TestR108NoChainOfFollowers: promise B, the scenario of
// TestZZNeon4R108FollowerOfFollowerHangs without its wait for a follower
// filed under its spelling (R108 files flights by entry only). While
// real.go reads, l1.go (a link to it) follows that read; l1.go becomes a
// real file and l2.go (a link to it) is opened: it resolves to l1.go's
// entry and reads it. Nothing hangs; l1.go opens.
func TestR108NoChainOfFollowers(t *testing.T) {
	w, g, s := gatedLocalWorkspace(t, map[string]string{"a.go": "package a\n", "real.go": "package real\n"})
	top := w.cfg.Root
	pReal := filepath.Join(top, "real.go")
	if err := os.Symlink("real.go", filepath.Join(top, "l1.go")); err != nil {
		t.Skip(err)
	}
	gr := g.gate(pReal)
	if err := w.Open(s.h, "real.go", nil); err != nil {
		t.Fatal(err)
	}
	g.waitEntered(t, pReal)
	if err := w.Open(s.h, "l1.go", nil); err != nil {
		t.Fatal(err)
	}
	s.until("l1.go follows real.go's read", func() bool {
		w.mu.Lock()
		defer w.mu.Unlock()
		f0 := w.flights["real.go"]
		return f0 != nil && len(f0.followers) == 1
	})
	if err := os.Remove(filepath.Join(top, "l1.go")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(top, "l1.go"), []byte("new l1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("l1.go", filepath.Join(top, "l2.go")); err != nil {
		t.Fatal(err)
	}
	if err := w.Open(s.h, "l2.go", nil); err != nil {
		t.Fatal(err)
	}
	s.until("l1.go open", func() bool { s.frame(); return w.tabs["l1.go"] != nil })
	close(gr)
	s.settle()
	if w.Busy() || w.tabs["real.go"] == nil || w.tabs["l1.go"] == nil {
		t.Fatalf("busy %v, tabs %q", w.Busy(), stripNames(w))
	}
	if got := w.tabs["l1.go"].doc.Buf.Snapshot().Text().String(); got != "new l1\n" {
		t.Fatalf("l1.go holds %q", got)
	}
}
