package ui

import (
	"os"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
)

// BIG (Replace across files + R39 DiskConflict): ui/DECISIONS.md promises that
// Replace across files refuses read-only and conflicted open tabs.
//
// Root cause: replaceFilesPreview and replaceFilesApply (ui/replace_files.go)
// check t.doc.ReadOnlyReason() but never check t.doc.DiskConflict(), and
// view.Editor.Replace does not refuse DiskConflict, so Replace across files
// edits a conflicted tab in memory.
func TestZZHuntA2ReplaceFilesEditsConflictedTab(t *testing.T) {
	w, s, f := newSearch(t)
	if w.cur == nil || w.cur.path != "a.go" {
		t.Fatalf("setup: cur = %v", w.cur)
	}
	doc := w.cur.doc
	before := w.Text()
	if !strings.Contains(before, "alpha") {
		t.Fatalf("setup: a.go %q missing alpha", before)
	}

	// Edit line 1 in memory so it is unsaved.
	w.FileEditor().ReplaceText(0, 0, "// mine\n")
	s.frame()
	if !doc.Modified() {
		t.Fatal("setup: a.go should be modified")
	}

	// Delete a.go on disk to trigger an unmerged R39 DiskConflict.
	if err := os.Remove(doc.Path); err != nil {
		t.Fatal(err)
	}
	doc.CheckDisk()
	s.settle()
	if !doc.DiskConflict() {
		t.Fatal("setup: expected DiskConflict on a.go")
	}
	textAtConflict := w.Text()

	f.res["alpha"] = hits(false, false, "a.go:2")
	s.replFiles()
	s.typ("alpha")
	s.press(port.KeyTab, 0)
	s.typ("ALPHA")
	s.press(port.KeyEnter, 0) // preview
	s.settle()

	// Apply replace all.
	s.press(port.KeyEnter, port.ModCmd|port.ModAlt)
	s.settle()

	if w.Text() != textAtConflict {
		t.Fatalf("Replace across files modified conflicted tab a.go:\ngot:  %q\nwant: %q\nmsg:  %q", w.Text(), textAtConflict, w.Message())
	}
}
