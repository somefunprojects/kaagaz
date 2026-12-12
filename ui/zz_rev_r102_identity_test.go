package ui

// Review of R102 (c3fec636): identity. Workspace.rel on the UI goroutine
// no longer asks the file system (relNow): a path that was never named
// before is taken by its text. One file reached by two spellings on the UI
// goroutine is then two keys: two tabs, two buffers, each saving over the
// other's edits. Before R102 rel asked fileid.Names.Name there and both
// spellings were one name (fileid's promise: "a symlink and its target are
// one file"; "C.go" and "c.go" are one file on a case-insensitive volume).

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
)

func zzR102CaseInsensitive(t *testing.T, dir string) bool {
	t.Helper()
	p := filepath.Join(dir, "zz-probe-a")
	if err := os.WriteFile(p, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	defer os.Remove(p)
	_, err := os.Stat(filepath.Join(dir, "ZZ-PROBE-A"))
	return err == nil
}

// zzR102OneFileOneTab fails when the workspace holds file under two keys.
func zzR102OneFileOneTab(t *testing.T, w *Workspace, want string, other string) {
	t.Helper()
	var keys []string
	for k := range w.tabs {
		keys = append(keys, k)
	}
	if _, two := w.tabs[other]; two {
		t.Fatalf("one file is two tabs: %q and %q (tabs %q): two buffers on one file, each Save overwrites the other's edits", want, other, keys)
	}
	if f := w.Summary().File; f != want {
		t.Fatalf("shown %q, want the open tab %q (tabs %q)", f, want, keys)
	}
	if !strings.HasPrefix(w.Text(), "typed ") {
		t.Fatalf("the open tab's unsaved edit is not what is shown: %q", w.Text())
	}
}

// A symlink to a file of the workspace, picked in the directory list of the
// file header (crumbs), while its target is open with unsaved edits: the
// target's tab shows, not a second buffer of the same file under the
// link's name.
func TestZZRevR102LinkPickedInDirectoryListIsItsTargetsTab(t *testing.T) {
	w, s, top := newCrumbs(t, true, "", "real.go", "real.go", "zz.txt")
	(*textRouter)(w).ReplaceText(0, 0, "typed ")
	if err := os.Symlink("real.go", filepath.Join(top, "link.go")); err != nil {
		t.Skip(err)
	}
	s.frame()
	s.pressCrumb(filepath.Base(top))
	s.click(s.rowAt("link.go"), 1)
	s.settle()
	zzR102OneFileOneTab(t, w, "real.go", "link.go")
}

// The same file picked in the directory list through a linked directory
// (lib -> pkg): pkg/a.go open with edits, lib/a.go picked.
func TestZZRevR102FileUnderLinkedDirPickedIsTheOpenTab(t *testing.T) {
	w, s, top := newCrumbs(t, true, "", "pkg/a.go", "pkg/a.go", "zz.txt")
	(*textRouter)(w).ReplaceText(0, 0, "typed ")
	if err := os.Symlink("pkg", filepath.Join(top, "lib")); err != nil {
		t.Skip(err)
	}
	s.frame()
	s.pressCrumb(filepath.Base(top))
	s.click(s.rowAt("lib/"), 1)
	s.settle()
	s.click(s.rowAt("a.go"), 1)
	s.settle()
	zzR102OneFileOneTab(t, w, "pkg/a.go", "lib/a.go")
}

// A reference in another case (alt-enter on "B.go:2") on a case-insensitive
// volume, while b.go is open with unsaved edits: one file, one tab.
func TestZZRevR102FollowOtherCaseIsTheOpenTab(t *testing.T) {
	w, s, top := newCrumbs(t, true, "", "b.go", "b.go", "a.md")
	if !zzR102CaseInsensitive(t, top) {
		t.Skip("case-sensitive volume")
	}
	if err := os.WriteFile(filepath.Join(top, "a.md"), []byte("see B.go:2\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	(*textRouter)(w).ReplaceText(0, 0, "typed ")
	s.open("a.md")
	w.FileEditor().SelectRange(s.h, 5, 5) // in B.go:2
	w.Event(s.h, port.Stroke{Key: port.KeyEnter, Mods: port.ModAlt})
	s.settle()
	zzR102OneFileOneTab(t, w, "b.go", "B.go")
}
