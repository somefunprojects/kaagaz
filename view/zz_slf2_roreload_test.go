package view

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/view/filestore"
)

// slf2ROAway opens bad bytes read-only in dir/a.go, replaces the folder
// with one whose a.go holds other, and looks: the away question is shown.
func slf2ROAway(t *testing.T, other string) (*harness, string) {
	t.Helper()
	top, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(top, "dir")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(dir, "a.go")
	writeAside(t, p, "bad \xc3\x28 bytes\n")
	x := openFile(t, filestore.Local{Poll: time.Hour}, p)
	if x.doc.ReadOnlyReason() == "" {
		t.Fatal("premise: opened read-only")
	}
	if err := os.Rename(dir, filepath.Join(top, "dir2")); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	writeAside(t, p, other)
	x.doc.CheckDisk()
	x.doc.WaitSave()
	if !x.doc.DiskConflict() {
		sv, why := x.doc.Status()
		t.Fatalf("premise: no away question: (%v, %q)", sv, why)
	}
	return x, p
}

// Q1: a read-only tab that a reload made valid text is an ordinary tab:
// typing, the person's undo and redo, and a save of what they see. No undo
// brings back the replacement-character text (actor 0's entry is on no
// one's stack), and the save writes the typed text at the path.
func TestZZSLF2ReadOnlyReloadedToTextEditsUndoesAndSaves(t *testing.T) {
	x, p := slf2ROAway(t, "OTHER\n")
	if res := x.doArgs("file.reload", Args{}); res != Done {
		t.Fatalf("file.reload = %v", res)
	}
	x.doc.WaitSave()
	x.frame()
	if x.text() != "OTHER\n" || x.doc.ReadOnlyReason() != "" || x.doc.Modified() || x.doc.DiskConflict() {
		t.Fatalf("after reload: text=%q ro=%q modified=%v conflict=%v", x.text(), x.doc.ReadOnlyReason(), x.doc.Modified(), x.doc.DiskConflict())
	}
	x.typ("Z")
	typed := x.text()
	if !strings.Contains(typed, "Z") || !x.doc.Modified() {
		t.Fatalf("typing into the reloaded tab: text=%q modified=%v", typed, x.doc.Modified())
	}
	x.do("edit.undo")
	if x.text() != "OTHER\n" {
		t.Fatalf("undo of the typing: %q", x.text())
	}
	x.do("edit.undo")
	if x.text() != "OTHER\n" || x.doc.Modified() {
		t.Fatalf("a second undo reached past the reload: text=%q modified=%v", x.text(), x.doc.Modified())
	}
	x.do("edit.redo")
	if x.text() != typed {
		t.Fatalf("redo: %q, want %q", x.text(), typed)
	}
	x.do("file.save")
	x.doc.WaitSave()
	if sv, why := x.doc.Status(); x.doc.Modified() || sv == SaveFailed || sv == SaveDiskChanged {
		t.Fatalf("save after reload: modified=%v status=(%v, %q)", x.doc.Modified(), sv, why)
	}
	if got := readFile(t, p); got != typed {
		t.Fatalf("file after save = %q, want %q", got, typed)
	}
}

// Q3: Close's question on a read-only tab, answered discard (embed's
// DiscardAll, the close modal): the discard now reloads (reloadAsLocked
// no longer refuses read-only), and ends with the path's text and no
// question left, the tab closable without asking.
func TestZZSLF2ReadOnlyAwayDiscardEndsTheQuestion(t *testing.T) {
	x, _ := slf2ROAway(t, "OTHER\n")
	if !x.doc.CloseState().Asks() {
		t.Fatalf("premise: Close asks with the away question shown: %+v", x.doc.CloseState())
	}
	x.doc.Discard()
	x.doc.WaitSave()
	if x.doc.Buf.Snapshot().Text().String() != "OTHER\n" || x.doc.DiskConflict() || x.doc.CloseState().Asks() {
		sv, why := x.doc.Status()
		t.Fatalf("after discard: text=%q conflict=%v asks=%v status=(%v, %q)", x.doc.Buf.Snapshot().Text().String(), x.doc.DiskConflict(), x.doc.CloseState().Asks(), sv, why)
	}
}

// Q1 edge: the replaced folder holds the very same bad bytes. The reload's
// entry changes nothing; the tab stays read-only, unmodified, unasked.
func TestZZSLF2ReadOnlyReloadOfSameBytes(t *testing.T) {
	x, p := slf2ROAway(t, "bad \xc3\x28 bytes\n")
	rev := x.doc.Buf.Snapshot().Rev()
	if err := x.doc.TryReload(); err != nil {
		t.Fatalf("TryReload: %v", err)
	}
	x.doc.WaitSave()
	x.frame()
	s := x.doc.Buf.Snapshot()
	if x.doc.ReadOnlyReason() == "" || x.doc.Modified() || x.doc.DiskConflict() {
		t.Fatalf("same bytes reload: ro=%q modified=%v conflict=%v", x.doc.ReadOnlyReason(), x.doc.Modified(), x.doc.DiskConflict())
	}
	x.do("edit.undo")
	if x.doc.Buf.Snapshot().Text().String() != s.Text().String() || x.doc.Modified() {
		t.Fatalf("undo after same bytes reload changed the tab (rev %d -> %d)", rev, x.doc.Buf.Snapshot().Rev())
	}
	_ = p
}
