package ui

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/view"
	"github.com/somefunprojects/kaagaz/view/filestore"
)

// New File (cmd-N): one test or more per promise and per attack case.

var nfFiles = map[string]string{"a.go": "package a\n", "pkg/b.go": "package pkg\n"}

func newNF(t *testing.T) (string, *Workspace, *surface) {
	t.Helper()
	root, w, s := newLocalDefWorkspace(t, nfFiles)
	s.settle()
	return root, w, s
}

// nf is cmd-N, the box's text replaced by typed, and enter.
func (s *surface) nf(typed string) {
	s.t.Helper()
	s.chord('n', 0)
	s.settle()
	if s.w.inp == nil || s.w.inp.kind != inputNewFile {
		s.t.Fatalf("cmd-N: no New File box (focus %q)", s.w.Focus())
	}
	s.w.inp.ed.SelectRange(s.h, 0, len(s.w.inp.ed.Text()))
	if typed != "" {
		s.typ(typed)
	} else {
		s.press(port.KeyBackspace, 0)
	}
	s.press(port.KeyEnter, 0)
	s.settle()
}

func onDisk(root, name string) bool {
	_, err := os.Lstat(filepath.Join(root, filepath.FromSlash(name)))
	return !errors.Is(err, fs.ErrNotExist)
}

func nfDisk(t *testing.T, root, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(name)))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// cleanStatus: a new tab reads as nothing asked, nothing refused.
func cleanStatus(t *testing.T, d *view.Document, when string) {
	t.Helper()
	if st, why := d.Status(); st != view.SaveIdle && st != view.SaveSaved || why != "" || d.CleanRefusal() != "" || d.Modified() && d.Buf.Snapshot().Text().Len() == 0 {
		t.Fatalf("%s: status %v %q, refusal %q, modified %v", when, st, why, d.CleanRefusal(), d.Modified())
	}
}

// The box: the shown file's folder, the caret after it; the key in every
// preset; the palette's name.
func TestNewFileBox(t *testing.T) {
	_, w, s := newNF(t)
	s.chord('n', 0)
	s.settle()
	if w.Focus() != "newfile" || w.inp.ed.Text() != "" {
		t.Fatalf("at a.go: focus %q text %q", w.Focus(), w.inp.ed.Text())
	}
	s.press(port.KeyEscape, 0)
	s.open("pkg/b.go")
	s.chord('n', 0)
	s.settle()
	if r := w.inp.ed.Selections().Main(); w.inp.ed.Text() != "pkg/" || r.From() != 4 || r.To() != 4 {
		t.Fatalf("at pkg/b.go: text %q sel %v", w.inp.ed.Text(), r)
	}
	if say, _ := w.newFileSay(); say != "New file path" {
		t.Fatalf("box says %q", say)
	}
	s.chord('n', 0) // again: its text selected
	if r := w.inp.ed.Selections().Main(); r.From() != 0 || r.To() != 4 {
		t.Fatalf("cmd-N again: %v", r)
	}
	n, _ := ParseKey("cmd-N")
	for _, pr := range []Preset{PresetVSCode, PresetJetBrains} {
		if got := PresetKeymap(pr).Command(n); got != CmdNewFile {
			t.Errorf("%v: cmd-N runs %q", pr, got)
		}
	}
	if !slices.Contains(Commands(), CommandInfo{CmdNewFile, "New File"}) {
		t.Error("no New File in the commands")
	}
}

// Ruling 3 and the promise: an empty tab bound to the path, nothing
// written, no folder made; the status line clean; the first save makes the
// folders and the file. A closed untouched tab leaves nothing, unasked.
func TestNewFileWritesOnlyAtFirstSave(t *testing.T) {
	root, w, s := newNF(t)
	s.nf("x/y/z.go")
	if w.cur.path != "x/y/z.go" || w.Text() != "" || w.cur.doc.OnDisk() || onDisk(root, "x") {
		t.Fatalf("tab %q text %q on disk %v, folder made %v", w.cur.path, w.Text(), w.cur.doc.OnDisk(), onDisk(root, "x"))
	}
	cleanStatus(t, w.cur.doc, "opened")
	w.CheckDisk("x/y/z.go")
	s.settle()
	cleanStatus(t, w.cur.doc, "after a look at the disk")
	if onDisk(root, "x") {
		t.Fatal("a look made the folder")
	}
	s.c.keep = true
	s.frame()
	if all := strings.ToLower(strings.Join(s.c.texts, "|") + "|" + w.Message()); strings.Contains(all, "deleted") || strings.Contains(all, "not saved") || strings.Contains(all, "refused") {
		t.Fatalf("a new tab reads as gone or refused: %q", all)
	}
	s.typ("hi")
	s.tap("cmd-S")
	if got := nfDisk(t, root, "x/y/z.go"); got != "hi" {
		t.Fatalf("first save wrote %q", got)
	}

	s.nf("q/r.go")
	s.tap("cmd-W")
	if w.CloseModalOpen() || w.tabs["q/r.go"] != nil || onDisk(root, "q") {
		t.Fatalf("untouched close: modal %v, open %v, on disk %v", w.CloseModalOpen(), w.tabs["q/r.go"] != nil, onDisk(root, "q"))
	}
}

// Ruling 5: cmd-S on an untouched new tab creates the empty file.
func TestNewFileSaveEmpty(t *testing.T) {
	root, w, s := newNF(t)
	s.nf("m/empty.txt")
	s.tap("cmd-S")
	if !onDisk(root, "m/empty.txt") || nfDisk(t, root, "m/empty.txt") != "" || !w.cur.doc.OnDisk() {
		t.Fatalf("cmd-S on an empty new tab: on disk %v, message %q", onDisk(root, "m/empty.txt"), w.Message())
	}
	cleanStatus(t, w.cur.doc, "saved empty")
}

// Typed then undone back to empty: closes unasked, writes nothing. Typed:
// the close asks; Discard all writes nothing, no folder made.
func TestNewFileCloseAndDiscard(t *testing.T) {
	root, w, s := newNF(t)
	s.nf("u/undone.go")
	s.typ("abc")
	s.tap("cmd-Z")
	if w.Text() != "" {
		t.Fatalf("undo left %q", w.Text())
	}
	s.tap("cmd-W")
	if w.CloseModalOpen() || w.tabs["u/undone.go"] != nil || onDisk(root, "u") {
		t.Fatalf("undone close: modal %v, open %v, on disk %v", w.CloseModalOpen(), w.tabs["u/undone.go"] != nil, onDisk(root, "u"))
	}

	s.nf("d/typed.go")
	s.typ("mine")
	s.tap("cmd-W")
	if !w.CloseModalOpen() {
		t.Fatal("typed new tab closed unasked")
	}
	w.TestAnswerCloseModal(ChooseDiscardAll)
	s.settle()
	if w.tabs["d/typed.go"] != nil || onDisk(root, "d") {
		t.Fatalf("Discard all: open %v, on disk %v", w.tabs["d/typed.go"] != nil, onDisk(root, "d"))
	}

	// a quit over a typed new tab asks; Discard all writes nothing
	s.nf("e/quit.go")
	s.typ("mine")
	if w.MayClose() {
		t.Fatal("quit over a typed new tab did not ask")
	}
	s.frame()
	w.TestAnswerCloseModal(ChooseDiscardAll)
	s.settle()
	if onDisk(root, "e") {
		t.Fatal("quit's Discard all wrote")
	}
}

// Ruling 1: a path that exists opens it; a second cmd-N on the same path
// is the same tab, its text kept.
func TestNewFileExistingAndTwice(t *testing.T) {
	root, w, s := newNF(t)
	s.nf("pkg/b.go")
	if w.cur.path != "pkg/b.go" || w.Text() != "package pkg\n" {
		t.Fatalf("existing: %q %q", w.cur.path, w.Text())
	}
	s.nf("n.go")
	s.typ("one")
	first := w.cur
	s.nf("n.go")
	if w.cur != first || w.Text() != "one" || onDisk(root, "n.go") {
		t.Fatalf("second cmd-N: same tab %v, text %q, on disk %v", w.cur == first, w.Text(), onDisk(root, "n.go"))
	}
	n := 0
	for _, t := range w.strip() {
		if t.path == "n.go" {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("%d tabs of n.go", n)
	}
}

// Ruling 2 and names that are no file: refused in the box, which stays;
// nothing opens; new text drops the refusal. An absolute path inside the
// root opens.
func TestNewFileRefusals(t *testing.T) {
	root, w, s := newNF(t)
	for _, c := range []struct{ typed, why string }{
		{"../out.go", newFileOutside},
		{"pkg/../../out.go", newFileOutside},
		{filepath.Join(filepath.Dir(root), "out.go"), newFileOutside},
		{"/", newFileNotFile},
		{"pkg/", newFileNotFile},
		{"pkg/..", newFileNotFile},
		{".", newFileNotFile},
		{"", newFileNotFile},
	} {
		s.nf(c.typed)
		if w.inp == nil || w.inp.kind != inputNewFile || w.inp.ed.Text() != c.typed {
			t.Fatalf("%q: the box went", c.typed)
		}
		if say, _ := w.newFileSay(); say != c.why {
			t.Errorf("%q: says %q, want %q", c.typed, say, c.why)
		}
		if w.cur.path != "a.go" {
			t.Fatalf("%q opened %q", c.typed, w.cur.path)
		}
		s.typ("x")
		if say, _ := w.newFileSay(); say != "New file path" {
			t.Errorf("%q then typing: still says %q", c.typed, say)
		}
		s.press(port.KeyEscape, 0)
	}
	if onDisk(filepath.Dir(root), "out.go") {
		t.Fatal("wrote outside the root")
	}
	s.nf(filepath.Join(root, "abs.go"))
	if w.cur.path != "abs.go" || w.inp != nil {
		t.Fatalf("absolute inside the root: %q", w.cur.path)
	}
}

// A path naming a folder: the opener's error, nothing written.
func TestNewFileFolder(t *testing.T) {
	_, w, s := newNF(t)
	s.nf("pkg")
	if w.cur.path != "a.go" || w.tabs["pkg"] != nil || !strings.Contains(w.Message(), "pkg") {
		t.Fatalf("a folder: shown %q, message %q", w.cur.path, w.Message())
	}
}

// Ruling 6: a file that appears at the path before the first save is
// never written over: the empty tab's save and the typed tab's save
// leave it; the typed text stays in the tab.
func TestNewFileAppearsBeforeSave(t *testing.T) {
	root, w, s := newNF(t)
	s.nf("pkg/late.go")
	if err := os.WriteFile(filepath.Join(root, "pkg", "late.go"), []byte("theirs\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	w.CheckDisk("pkg/late.go")
	s.settle()
	s.tap("cmd-S")
	if got := nfDisk(t, root, "pkg/late.go"); got != "theirs\n" {
		t.Fatalf("empty tab's save over a file that appeared: %q", got)
	}

	s.nf("pkg/late2.go")
	s.typ("mine")
	if err := os.WriteFile(filepath.Join(root, "pkg", "late2.go"), []byte("theirs\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	s.tap("cmd-S") // before any look: the exclusive create refuses
	if got := nfDisk(t, root, "pkg/late2.go"); got != "theirs\n" || !strings.Contains(w.Text(), "mine") {
		t.Fatalf("typed tab's save: disk %q, tab %q, message %q", got, w.Text(), w.Message())
	}
	if st, why := w.cur.doc.Status(); st == view.SaveIdle || st == view.SaveSaved {
		t.Fatalf("the clash is not asked: status %v", st)
	} else {
		t.Logf("clash: status %v %q, message %q", st, why, w.Message())
	}
}

// A folder replaced by a link before the first save: the save writes
// nothing through the link, the text stays.
func TestNewFileFolderBecomesLink(t *testing.T) {
	root, w, s := newNF(t)
	other := t.TempDir()
	s.nf("pkg/l.go")
	s.typ("mine")
	if err := os.Rename(filepath.Join(root, "pkg"), filepath.Join(root, "pkg.old")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(other, filepath.Join(root, "pkg")); err != nil {
		t.Fatal(err)
	}
	s.tap("cmd-S")
	if onDisk(other, "l.go") || onDisk(root, "pkg.old/l.go") || w.Text() != "mine" {
		t.Fatalf("through the link %v, old folder %v, text %q, message %q", onDisk(other, "l.go"), onDisk(root, "pkg.old/l.go"), w.Text(), w.Message())
	}
}

// From the empty state (no file open): the box at the root, the new tab.
func TestNewFileFromEmpty(t *testing.T) {
	root, w, s := newNF(t)
	s.tap("cmd-W")
	if w.HasFile() {
		t.Fatalf("a.go still shown: %q", w.cur.path)
	}
	s.nf("fresh.go")
	if !w.HasFile() || w.cur.path != "fresh.go" || onDisk(root, "fresh.go") {
		t.Fatalf("from empty: has file %v, shown %q, message %q", w.HasFile(), w.cur.path, w.Message())
	}
}

// From the review pane: the box is painted, enter opens the new tab in
// the file pane, esc gives the keys back to the review.
func TestNewFileFromReview(t *testing.T) {
	root, w, s := newNF(t)
	s.chord('R', port.ModAlt)
	s.settle()
	s.chord('n', 0)
	s.frame()
	if w.inp == nil || w.inp.kind != inputNewFile || w.lay.inputBox.Dy() <= 0 {
		t.Fatalf("from the review: box %v focus %q", w.lay.inputBox, w.Focus())
	}
	s.press(port.KeyEscape, 0)
	if w.Focus() != "review" {
		t.Fatalf("esc: focus %q", w.Focus())
	}
	s.nf("rv.go")
	if w.cur.path != "rv.go" || w.Focus() != "file" || onDisk(root, "rv.go") {
		t.Fatalf("from the review: shown %q focus %q", w.cur.path, w.Focus())
	}
}

// Known line [rare] (front, after the cut forms): a store that cannot make
// a folder (one confined to a root, as remote/server's) never saves into a
// missing one. cmd-N to it opens the tab; cmd-S, twice, keeps the text
// unsaved and writes no byte and no folder. The wording is not promised.
func TestNewFileConfinedStoreMissingFolderKeepsText(t *testing.T) {
	root := nfR1Root(t)
	w, s := newNFR1Workspace(t, root, filestore.Local{Root: root, Poll: time.Hour})
	s.nf("x/y/z.go")
	if w.cur.path != "x/y/z.go" || w.inp != nil {
		t.Fatalf("missing folder: shown %q, box %v", w.cur.path, w.inp != nil)
	}
	s.typ("hi")
	for i := 1; i <= 2; i++ {
		s.tap("cmd-S")
		if w.Text() != "hi" || !w.cur.doc.Modified() || w.cur.doc.OnDisk() {
			t.Fatalf("save %d: text %q modified %v on disk %v", i, w.Text(), w.cur.doc.Modified(), w.cur.doc.OnDisk())
		}
		if onDisk(root, "x") {
			t.Fatalf("save %d made a folder", i)
		}
	}
}
