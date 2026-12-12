// The seam: renameBeforeAsked in renameRun (ui/rename.go), nil in
// production, called after the rev check on `snap` and before askedNow.

package ui

import (
	"context"
	"crypto/sha256"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/view"
)

// The disk change an agent makes while the rename is being asked: a new
// function above Foo, so a.go:6:6 (Foo at the question) now names Bad.
const renameSnapDisk = "package p\n\n// Foo comment\nconst s = \"Foo\"\n\nfunc Bad() int { return 7 }\n\nfunc Foo() int {\n\treturn Foo() + 1\n}\n"

func renameSnapIdentAt(text string, line, col int) (string, int) {
	lines := strings.SplitAfter(text, "\n")
	if line < 1 || line > len(lines) {
		return "", -1
	}
	off := 0
	for _, l := range lines[:line-1] {
		off += len(l)
	}
	l := lines[line-1]
	i := col - 1
	isw := func(c byte) bool {
		return c == '_' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9'
	}
	if i < 0 || i >= len(l) || !isw(l[i]) {
		return "", -1
	}
	s, e := i, i
	for s > 0 && isw(l[s-1]) {
		s--
	}
	for e < len(l) && isw(l[e]) {
		e++
	}
	return l[s:e], off + s
}

// TestZZRenameSnapshotMergeBetweenDecideAndAsk: the rename's position is
// decided on one snapshot, then askedNow takes another. A merge of a disk
// change into the clean tab in between sends gopls the old position in the
// new text: the request must name the symbol the person asked to rename,
// or be refused.
func TestZZRenameSnapshotMergeBetweenDecideAndAsk(t *testing.T) {
	w, dir, s := newRenameWorkspace(t, map[string]string{"a.go": renameSampleA}, "a.go", nil)
	path := filepath.Join(dir, "a.go")

	var asked string // the name gopls found at the request's position
	w.SetRename(func(_ context.Context, r RenameRequest) (RenameResult, error) {
		// a fake gopls: a clean tab is read from disk
		data, err := os.ReadFile(path)
		if err != nil {
			return RenameResult{}, err
		}
		name, off := renameSnapIdentAt(string(data), r.Line, r.Col)
		asked = name
		if off < 0 {
			return RenameResult{}, nil
		}
		return RenameResult{Files: []RenameFileEdit{{
			Path:     "a.go",
			DiskHash: sha256.Sum256(data),
			Edits:    []RenameTextEdit{{Start: off, End: off + len(name), NewText: r.NewName}},
		}}}, nil
	})

	caretOn(t, w, s, "Foo() int")
	press(t, w, s.h, "F2")
	s.typ("Bar")

	merged := false
	renameBeforeAsked = func(tb *tab) {
		renameBeforeAsked = nil
		if err := os.WriteFile(path, []byte(renameSnapDisk), 0o644); err != nil {
			t.Error(err)
			return
		}
		// the merge runs as the store's notification would: off the UI
		// goroutine, which waits here, inside the window
		d, done := tb.doc, make(chan bool)
		go func() {
			end := time.Now().Add(10 * time.Second)
			for time.Now().Before(end) {
				d.CheckDisk()
				d.MergeDisk(view.Agent)
				if d.Buf.Snapshot().Text().String() == renameSnapDisk && !d.Busy() && !d.Modified() {
					done <- true
					return
				}
				runtime.Gosched()
			}
			done <- false
		}()
		merged = <-done
	}
	t.Cleanup(func() { renameBeforeAsked = nil })

	s.press(port.KeyEnter, 0)
	s.until("rename settled", func() bool { s.frame(); return !w.Busy() })
	if !merged {
		t.Fatalf("setup: the disk change was not merged into the clean tab inside the window; buffer:\n%s", w.cur.ed.Text())
	}
	if asked != "" && asked != "Foo" {
		t.Fatalf("rename of Foo sent gopls a position that names %q in the merged text (no refusal); buffer now:\n%s\nmessage: %q",
			asked, w.cur.ed.Text(), w.Message())
	}
}
