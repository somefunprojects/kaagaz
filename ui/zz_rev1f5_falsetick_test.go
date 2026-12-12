package ui

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/somefunprojects/kaagaz/review/reviewdoc"
)

// TestZZRev1F5FalseTickOnRecreatedUnreadable proves that when a deleted file's
// review item is loaded (loadAbsent=true, tab Gone=true), then the file is
// re-created on disk as unreadable (chmod 0000) and CheckDisk runs (before the
// review reloads), Document.Gone stays true and markItem gives a FALSE TICK on
// the deletion item over a file that now exists on disk.
func TestZZRev1F5FalseTickOnRecreatedUnreadable(t *testing.T) {
	r := delRig(t)
	defer r.close()
	w := r.l.W
	r.rm("d.txt")

	tb := w.tabs["d.txt"]
	if tb == nil || !tb.doc.Gone(tb.doc.Buf.Snapshot().Rev()) {
		t.Fatal("premise: d.txt tab is not Gone after delete")
	}

	// Hold review reloads so the painted load still holds the deletion item
	// while the file is re-created unreadable and CheckDisk runs on the tab.
	_, release := p10finHoldReloads(t)
	defer release()

	p := filepath.Join(r.root, "d.txt")
	if err := os.WriteFile(p, []byte("secret recreated content\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(p, 0); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(p, 0o644)
	if f, err := os.Open(p); err == nil {
		f.Close()
		t.Skip("file is still readable (running as root?)")
	}

	tb.doc.CheckDisk()
	r.s.frame()

	st, msg := r.press("d.txt", "")
	if st == reviewdoc.Reviewed {
		t.Errorf("FALSE TICK: deletion item for d.txt ticked after d.txt was re-created unreadable (chmod 0000) and CheckDisk ran (strip=%q)", msg)
	}
}

// TestZZRev1F5FalseTickOnDanglingSymlink proves that when a deleted file's
// review item is loaded (loadAbsent=true) and a dangling symlink is created at
// that path before the review reloads, CheckDisk follows the symlink to ENOENT
// and leaves Gone=true, so markItem gives a FALSE TICK over a path that exists
// on disk as a symlink.
func TestZZRev1F5FalseTickOnDanglingSymlink(t *testing.T) {
	r := delRig(t)
	defer r.close()
	w := r.l.W
	r.rm("d.txt")

	tb := w.tabs["d.txt"]
	if tb == nil || !tb.doc.Gone(tb.doc.Buf.Snapshot().Rev()) {
		t.Fatal("premise: d.txt tab is not Gone after delete")
	}

	_, release := p10finHoldReloads(t)
	defer release()

	p := filepath.Join(r.root, "d.txt")
	if err := os.Symlink("nowhere_target.txt", p); err != nil {
		t.Fatal(err)
	}

	tb.doc.CheckDisk()
	r.s.frame()

	st, msg := r.press("d.txt", "")
	if st == reviewdoc.Reviewed {
		t.Errorf("FALSE TICK: deletion item for d.txt ticked after dangling symlink d.txt -> nowhere_target.txt was created and CheckDisk ran (strip=%q)", msg)
	}
}

// TestZZRev1F5FalseTickAfterFolderReplacedReadOnly proves that for a deleted
// read-only file (invalid UTF-8) whose parent directory is then moved aside
// and replaced by a new directory containing a new file at the same path,
// CheckDisk raises the away question ("now leads to another file") without
// clearing d.diskRead, so Gone stays true and markItem gives a FALSE TICK.
func TestZZRev1F5FalseTickAfterFolderReplacedReadOnly(t *testing.T) {
	r := fabNew(t, "feat", map[string]string{
		"n.txt":     "one\n",
		"sub/d.txt": "bad \xff old\n",
		"k.txt":     "k1\nk2\n",
	})
	r.write("sub/d.txt", "bad \xff new\n")
	r.write("k.txt", "k1\nK2\n")
	r.open("n.txt")
	defer r.close()
	w := r.l.W

	if err := w.Open(r.s.h, "sub/d.txt", nil); err != nil {
		t.Fatal(err)
	}
	r.s.settle()
	tb := w.tabs["sub/d.txt"]
	if tb == nil || !tb.doc.Buf.Snapshot().ReadOnly() {
		t.Fatal("premise: sub/d.txt tab is not open read-only")
	}

	r.rm("sub/d.txt")
	if !tb.doc.Gone(tb.doc.Buf.Snapshot().Rev()) {
		t.Fatal("premise: sub/d.txt tab is not Gone after delete")
	}

	_, release := p10finHoldReloads(t)
	defer release()

	sub := filepath.Join(r.root, "sub")
	if err := os.Rename(sub, filepath.Join(r.root, "sub_old")); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sub, "d.txt"), []byte("replacement content\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	tb.doc.CheckDisk()
	r.s.frame()

	st, msg := r.press("sub/d.txt", "")
	if st == reviewdoc.Reviewed {
		t.Errorf("FALSE TICK: deletion item for sub/d.txt ticked after parent folder was replaced with a new file and CheckDisk ran (strip=%q)", msg)
	}
}
