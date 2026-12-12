// Review round 2 of t3/rename-one-snapshot: false refusals (BOM all along,
// CRLF, a second clean open tab, a no-op save), an unreported FedRev, a
// multi-file result with one file changed on disk, and a tab closed and
// reopened while gopls answers.

package ui

import (
	"context"
	"crypto/sha256"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/view"
)

func rev2Settle(s *surface, w *Workspace) {
	s.until("rename settled", func() bool { s.frame(); return !w.Busy() })
}

// A file with a BOM from the start, the symbol on line 1: the rename is
// safe and must land on Foo, not two bytes over.
func TestZZRenameR2BOMAllAlongLine1(t *testing.T) {
	src := "\xef\xbb\xbf" + renameRevLine1
	w, dir, s := newRenameWorkspace(t, map[string]string{"a.go": src}, "a.go", nil)
	var asked string
	w.SetRename(renameRevGopls(filepath.Join(dir, "a.go"), &asked, nil))
	caretOn(t, w, s, "Foo = 1")
	press(t, w, s.h, "F2")
	s.typ("Baz")
	s.press(port.KeyEnter, 0)
	rev2Settle(s, w)
	want := strings.Replace(renameRevLine1, "Foo = 1", "Baz = 1", 1)
	if asked != "Foo" || w.cur.ed.Text() != want {
		t.Fatalf("BOM file, line 1: gopls saw %q; buffer %q; message %q", asked, w.cur.ed.Text(), w.Message())
	}
}

// CRLF file: the text keeps \r\n raw, so disk offsets are buffer offsets.
func TestZZRenameR2CRLF(t *testing.T) {
	src := strings.ReplaceAll(renameSampleA, "\n", "\r\n")
	w, dir, s := newRenameWorkspace(t, map[string]string{"a.go": src}, "a.go", nil)
	var asked string
	w.SetRename(renameRevGopls(filepath.Join(dir, "a.go"), &asked, nil))
	caretOn(t, w, s, "Foo() int")
	press(t, w, s.h, "F2")
	s.typ("Bar")
	s.press(port.KeyEnter, 0)
	rev2Settle(s, w)
	want := strings.Replace(src, "Foo() int", "Bar() int", 1)
	if asked != "Foo" || w.cur.ed.Text() != want {
		t.Fatalf("CRLF: gopls saw %q; buffer %q; message %q", asked, w.cur.ed.Text(), w.Message())
	}
}

// Two clean open tabs, both in the result, nobody touches either: the
// rename lands in both.
func TestZZRenameR2SecondCleanOpenTab(t *testing.T) {
	w, dir, s := newRenameWorkspace(t, map[string]string{"a.go": renameSampleA, "b.go": renameSampleB}, "a.go", nil)
	if err := w.Open(s.h, filepath.Join(dir, "b.go"), nil); err != nil {
		t.Fatal(err)
	}
	s.until("b open", func() bool { s.frame(); return w.tabs["b.go"] != nil && !w.Busy() })
	if err := w.Open(s.h, filepath.Join(dir, "a.go"), nil); err != nil {
		t.Fatal(err)
	}
	s.until("a current", func() bool { s.frame(); return w.cur != nil && w.cur.path == "a.go" })
	a1 := strings.Index(renameSampleA, "Foo() int")
	b1 := strings.Index(renameSampleB, "Foo()")
	w.SetRename(func(_ context.Context, r RenameRequest) (RenameResult, error) {
		return RenameResult{Files: []RenameFileEdit{
			{Path: "a.go", DiskHash: sha256.Sum256([]byte(renameSampleA)), Edits: []RenameTextEdit{{Start: a1, End: a1 + 3, NewText: r.NewName}}},
			{Path: "b.go", DiskHash: sha256.Sum256([]byte(renameSampleB)), Edits: []RenameTextEdit{{Start: b1, End: b1 + 3, NewText: r.NewName}}},
		}}, nil
	})
	caretOn(t, w, s, "Foo() int")
	press(t, w, s.h, "F2")
	s.typ("Bar")
	s.press(port.KeyEnter, 0)
	rev2Settle(s, w)
	if got := w.tabs["b.go"].ed.Text(); got != strings.Replace(renameSampleB, "Foo()", "Bar()", 1) {
		t.Fatalf("second clean tab not renamed: %q; message %q", got, w.Message())
	}
}

// An unsaved buffer, a provider that reports no FedRev, and offsets gopls
// computed on text it was fed before the last edit (the disk text): the
// edit lands on the wrong bytes unless refused.
func TestZZRenameR2FedRevZeroStaleOverlay(t *testing.T) {
	w, _, s := newRenameWorkspace(t, map[string]string{"a.go": renameSampleA}, "a.go", nil)
	a1 := strings.Index(renameSampleA, "Foo() int")
	w.SetRename(func(_ context.Context, r RenameRequest) (RenameResult, error) {
		return RenameResult{Files: []RenameFileEdit{{
			Path: "a.go", FromOpen: true, FedRev: 0,
			Edits: []RenameTextEdit{{Start: a1, End: a1 + 3, NewText: r.NewName}},
		}}}, nil
	})
	w.cur.ed.Replace(s.h, w.cur.doc.Buf.Snapshot().Rev(), []change.Replace{{Start: 0, End: 0, Text: "// x\n"}}, view.ReplaceOpts{})
	s.frame()
	if !w.cur.doc.Modified() {
		t.Fatal("setup: buffer not unsaved")
	}
	before := w.cur.ed.Text()
	caretOn(t, w, s, "Foo() int")
	press(t, w, s.h, "F2")
	s.typ("Bar")
	s.press(port.KeyEnter, 0)
	rev2Settle(s, w)
	got := w.cur.ed.Text()
	if got != before && got != strings.Replace(before, "Foo() int", "Bar() int", 1) {
		t.Fatalf("FedRev 0: an answer for other text was applied:\n%s\nmessage %q", got, w.Message())
	}
}

// a.go open (clean), b.go not open; b.go changes on disk after gopls read
// it. The rename must not land in a.go and miss b.go.
func TestZZRenameR2MultiFileOneChangedOnDisk(t *testing.T) {
	w, dir, s := newRenameWorkspace(t, map[string]string{"a.go": renameSampleA, "b.go": renameSampleB}, "a.go", nil)
	a1 := strings.Index(renameSampleA, "Foo() int")
	b1 := strings.Index(renameSampleB, "Foo()")
	bPath := filepath.Join(dir, "b.go")
	w.SetRename(func(_ context.Context, r RenameRequest) (RenameResult, error) {
		res := RenameResult{Files: []RenameFileEdit{
			{Path: "a.go", DiskHash: sha256.Sum256([]byte(renameSampleA)), Edits: []RenameTextEdit{{Start: a1, End: a1 + 3, NewText: r.NewName}}},
			{Path: "b.go", DiskHash: sha256.Sum256([]byte(renameSampleB)), Edits: []RenameTextEdit{{Start: b1, End: b1 + 3, NewText: r.NewName}}},
		}}
		// an agent writes b.go after gopls read it
		if err := os.WriteFile(bPath, []byte("package p\n// agent\nfunc Caller() int {\n\treturn Foo()\n}\n"), 0o644); err != nil {
			t.Error(err)
		}
		return res, nil
	})
	caretOn(t, w, s, "Foo() int")
	press(t, w, s.h, "F2")
	s.typ("Bar")
	s.press(port.KeyEnter, 0)
	s.until("rename settled", func() bool {
		s.frame()
		return !w.Busy() && w.inp == nil || (!w.Busy() && w.inp != nil && w.inp.rename != nil && !w.inp.rename.running)
	})
	bNow, _ := os.ReadFile(bPath)
	aRenamed := w.cur.ed.Text() != renameSampleA
	bRenamed := strings.Contains(string(bNow), "Bar()")
	if aRenamed != bRenamed {
		t.Fatalf("partial multi-file rename: a.go renamed=%v, b.go renamed=%v; message %q", aRenamed, bRenamed, w.Message())
	}
}

// The tab is closed and reopened while gopls answers: the answer was for
// the old document and must not land in the new one.
func TestZZRenameR2CloseReopenMidFlight(t *testing.T) {
	w, dir, s := newRenameWorkspace(t, map[string]string{"a.go": renameSampleA}, "a.go", nil)
	a1 := strings.Index(renameSampleA, "Foo() int")
	started, release := make(chan struct{}), make(chan struct{})
	w.SetRename(func(_ context.Context, r RenameRequest) (RenameResult, error) {
		close(started)
		<-release
		return RenameResult{Files: []RenameFileEdit{{
			Path: "a.go", DiskHash: sha256.Sum256([]byte(renameSampleA)),
			Edits: []RenameTextEdit{{Start: a1, End: a1 + 3, NewText: r.NewName}},
		}}}, nil
	})
	caretOn(t, w, s, "Foo() int")
	press(t, w, s.h, "F2")
	s.typ("Bar")
	s.press(port.KeyEnter, 0)
	<-started
	old := w.tabs["a.go"]
	w.closeTab(s.h, "a.go")
	s.frame()
	if err := w.Open(s.h, filepath.Join(dir, "a.go"), nil); err != nil {
		t.Fatal(err)
	}
	s.until("reopened", func() bool { s.frame(); return w.tabs["a.go"] != nil && w.tabs["a.go"] != old })
	close(release)
	rev2Settle(s, w)
	if got := w.tabs["a.go"].ed.Text(); got != renameSampleA {
		t.Fatalf("answer for the closed tab landed in the reopened one:\n%s", got)
	}
}
