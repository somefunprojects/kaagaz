package ui

// The right-click menu's Rename symbol and Open Old Version rows (menu.go,
// menuRows): each is shown exactly where its command acts at the pressed
// place, asking the command's own refusals (renameWhy, oldWhy), and choosing
// it does what the command does. The words each command says are the ones
// it said before the refusals moved out (pasted here literally).

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/index/lookup"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/view"
)

// mrFilePoint is where offset off of side q's file editor is in the window
// (asked with the caret there, which is then put back); past: further right,
// past its line's end.
func mrFilePoint(t *testing.T, s *surface, q paneID, off int, past bool) port.Point {
	t.Helper()
	w := s.w
	ed := w.sides[q].cur.ed
	m := ed.Selections().Main()
	ed.SelectRange(s.h, off, off)
	s.frame()
	g, ok := ed.CaretGeom()
	ed.SelectRange(s.h, m.Anchor, m.Head)
	s.frame()
	if !ok {
		t.Fatalf("premise: no caret at %d", off)
	}
	b := w.bodyOf(q)
	x := b.Min.X + g.X + 1
	if past {
		x = b.Max.X - 30
	}
	return port.Point{X: x, Y: b.Min.Y + g.Baseline - 2}
}

func mrHas(w *Workspace, title, id string) bool {
	return slices.Contains(meMenuOf(w), meRowOf(w, title, id))
}

// mrRenaming is what an open rename box is for: "" for none.
func mrRenaming(w *Workspace) string {
	if w.inp == nil || w.inp.kind != inputRename || w.inp.rename == nil {
		return ""
	}
	rn := w.inp.rename
	return fmt.Sprintf("%s:%s@%d box %s", rn.path, rn.oldName, rn.off, w.inp.ed.Text())
}

const mrSrc = "package p\n\n// Foo comment\nconst s = \"Foo\"\n\nvar x = Foo\n\nfunc Foo() int {\n\treturn Foo() + 1\n}\n"

// P1, P3: every refusal of openRename that is about the place, walked: the
// row is offered only where the key acts and the pointer is on a glyph of the
// name (keyOnly: the key acts at the caret, the press was on no glyph), and
// the key says the words it said before (literal). Where the row is offered,
// it opens the box the key opens.
func TestMenuRowsRenameIsTheKey(t *testing.T) {
	for _, c := range []struct {
		name, file, text, fixed string
		at                      string // the press is at at's offset plus d
		d                       int
		past                    bool
		keyOnly                 bool   // the key acts, no row: the press was on no glyph of the name
		says                    string // "": it acts
	}{
		{name: "identifier", file: "a.go", text: mrSrc, at: "Foo() int", d: 1},
		{name: "name ends the line, pressed past it", file: "a.go", text: mrSrc, at: "var x = Foo", d: len("var x = Foo"), past: true, keyOnly: true},
		{name: "keyword", file: "a.go", text: mrSrc, at: "func Foo", d: 1, says: `Rename symbol: "func" is a Go keyword`},
		{name: "comment", file: "a.go", text: mrSrc, at: "Foo comment", d: 1, says: "Rename symbol: not in a comment or string"},
		{name: "string", file: "a.go", text: mrSrc, at: `"Foo"`, d: 2, says: "Rename symbol: not in a comment or string"},
		{name: "whitespace", file: "a.go", text: mrSrc, at: "\treturn", says: "No Go identifier at cursor to rename"},
		{name: "blank line", file: "a.go", text: mrSrc, at: "\n\nvar", d: 1, says: "No Go identifier at cursor to rename"},
		{name: "past the end, no name", file: "a.go", text: mrSrc, at: "func Foo() int {", d: len("func Foo() int {"), past: true, says: "No Go identifier at cursor to rename"},
		{name: "empty file", file: "e.go", text: "", says: "No Go identifier at cursor to rename"},
		{name: "markdown", file: "readme.md", text: "hello world\n", at: "hello", d: 1, says: "Rename symbol: Go files only"},
		{name: "read-only", file: "a.go", text: mrSrc, fixed: view.FixedReason, at: "Foo() int", d: 1, says: "Rename symbol: file is read-only"},
		{name: "read-only, its reason", file: "a.go", text: mrSrc, fixed: "locked by the host", at: "Foo() int", d: 1, says: "Rename symbol: file is locked by the host"},
		{name: "not UTF-8", file: "b.go", text: "package p\n\nvar Foo = 1 // \xff\n", at: "Foo", d: 1, says: "Rename symbol: file is read-only: not valid UTF-8 (bad bytes shown as �; the file is left as it is)"},
	} {
		t.Run(c.name, func(t *testing.T) {
			w, _, s := newRenameWorkspace(t, map[string]string{c.file: c.text}, c.file, nil)
			if c.fixed != "" {
				w.cur.doc.SetFixed(c.fixed)
			}
			s.frame()
			off := strings.Index(c.text, c.at) + c.d
			if c.at != "" && strings.Index(c.text, c.at) < 0 {
				t.Fatalf("premise: %q", c.at)
			}
			p := mrFilePoint(t, s, w.fileSide(), off, c.past)
			ed := w.cur.ed
			ed.SelectRange(s.h, 0, 0) // the caret elsewhere: the press moves it
			s.frame()
			meRclick(s, p, 0)
			row := mrHas(w, "Rename symbol", CmdRename)
			if mrHas(w, "Open Old Version", CmdOpenOld) {
				t.Fatalf("Open Old Version on a file tab: %q", meMenuOf(w))
			}
			if meMenuOf(w) != nil {
				if got := ed.Selections().Main().Head; got != off {
					t.Fatalf("premise: the press put the caret at %d, want %d", got, off)
				}
				s.press(port.KeyEscape, 0)
			}
			ed.SelectRange(s.h, off, off)
			s.frame()
			press(t, w, s.h, "F2")
			s.frame()
			byKey := mrRenaming(w)
			if c.keyOnly {
				if row || byKey == "" {
					t.Fatalf("row %v, key %q (%q): want the key alone", row, byKey, w.Message())
				}
				return
			}
			if c.says != "" {
				if row || byKey != "" || w.Message() != c.says {
					t.Fatalf("row %v, key opened %q and said %q, want no row and %q", row, byKey, w.Message(), c.says)
				}
				if w.Run(s.h, CmdRename) || w.Message() != c.says { // its return value as before: false
					t.Fatalf("run: true or said %q", w.Message())
				}
				return
			}
			if !row || byKey == "" {
				t.Fatalf("row %v, key %q (%q): want both", row, byKey, w.Message())
			}
			s.press(port.KeyEscape, 0)
			ed.SelectRange(s.h, 0, 0)
			s.frame()
			meRclick(s, p, 0)
			mePressRow(t, s, "Rename symbol")
			if got := mrRenaming(w); got != byKey {
				t.Fatalf("the row opened %q, the key %q", got, byKey)
			}
			if sel := w.inp.ed.Selections().Main(); sel.From() != 0 || sel.To() != len(w.inp.ed.Text()) {
				t.Fatalf("the name is not all selected: %v", sel)
			}
			// the box already open: the command selects its text again and says true, as before
			w.inp.ed.SelectRange(s.h, 1, 1)
			if !w.Run(s.h, CmdRename) || mrRenaming(w) != byKey {
				t.Fatalf("again: %q", mrRenaming(w))
			}
			if sel := w.inp.ed.Selections().Main(); sel.From() != 0 || sel.To() != len(w.inp.ed.Text()) {
				t.Fatalf("again, not all selected: %v", sel)
			}
		})
	}
}

// P5: inside a selection the row and the key both act at its head.
func TestMenuRowsRenameAtTheSelectionsHead(t *testing.T) {
	w, _, s := newRenameWorkspace(t, map[string]string{"a.go": mrSrc}, "a.go", nil)
	ed := w.cur.ed
	x := strings.Index(mrSrc, "x = Foo")
	p := mrFilePoint(t, s, w.fileSide(), x+1, false) // on x, inside the selection
	sel := func(back bool) {                         // x = Foo selected, its head at its end or (back) at x
		if ed.SelectRange(s.h, x, x+len("x = Foo")); back {
			ed.SelectRange(s.h, x+len("x = Foo"), x+len("x = Foo"))
			for range len("x = Foo") {
				press(t, w, s.h, "shift-left")
			}
		}
		s.frame()
	}
	for _, back := range []bool{false, true} {
		sel(back)
		if m := ed.Selections().Main(); m.Empty() || back != (m.Head == x) {
			t.Fatalf("premise: selection %v", m)
		}
		meRclick(s, p, 0)
		if !mrHas(w, "Rename symbol", CmdRename) {
			t.Fatalf("no row in %q", meMenuOf(w))
		}
		mePressRow(t, s, "Rename symbol")
		byRow := mrRenaming(w)
		s.press(port.KeyEscape, 0)
		sel(back)
		press(t, w, s.h, "F2")
		if byKey, want := mrRenaming(w), map[bool]string{false: "Foo", true: "x"}[back]; byRow == "" || byRow != byKey || !strings.HasSuffix(byRow, "box "+want) {
			t.Fatalf("head at x %v: row %q, key %q, want %s", back, byRow, byKey, want)
		}
		s.press(port.KeyEscape, 0)
	}
}

// P4: two sides, the keys on the review: a press on the file side's name
// has the row, and choosing it renames that name (the press gives that side
// the keys and the caret). The review's own code (editable there) never has
// it, as the key there refuses.
func TestMenuRowsRenameOnTheSideWithoutTheKeys(t *testing.T) {
	s, l, body, _ := meMenuReview(t)
	w := s.w
	fs := w.fileSide()
	text := w.sides[fs].cur.ed.TextView().Text.String()
	at := strings.Index(text, "Point struct")
	if at < 0 {
		t.Fatal("premise: no Point struct")
	}
	pf := mrFilePoint(t, s, fs, at+1, false)
	pr, _, _, _ := meCodeAt(t, s, l, body, "Zero()")
	w.focusSide(s.h, w.whereIs(w.reviewTab())) // the keys on the review
	s.frame()
	if w.kside == fs {
		t.Fatal("premise: the keys on the file side")
	}
	meRclick(s, pr, 0)
	if mrHas(w, "Rename symbol", CmdRename) {
		t.Fatalf("Rename on the review: %q", meMenuOf(w))
	}
	s.press(port.KeyEscape, 0)
	w.Run(s.h, CmdRename)
	if w.inp != nil || w.Message() != "Rename symbol: focus a Go file" {
		t.Fatalf("the key on the review: %v %q", w.inp != nil, w.Message())
	}
	w.focusSide(s.h, w.whereIs(w.reviewTab()))
	s.frame()
	if w.kside == fs {
		t.Fatal("premise: the keys on the file side")
	}
	meRclick(s, pf, 0)
	if !mrHas(w, "Rename symbol", CmdRename) {
		t.Fatalf("no row on the other side's file: %q", meMenuOf(w))
	}
	mePressRow(t, s, "Rename symbol")
	if got, want := mrRenaming(w), w.sides[fs].cur.file.path+":Point@"+fmt.Sprint(at)+" box Point"; got != want {
		t.Fatalf("renaming %q, want %q (%q)", got, want, w.Message())
	}
}

// P4: a find box, quick open or a rename box open: the press closes it (as
// any press outside it), so the row is decided at the place alone and
// choosing it opens the rename box for the pressed name.
func TestMenuRowsRenameWhileABoxIsOpen(t *testing.T) {
	for _, open := range []string{CmdFind, CmdQuickOpen, CmdRename} {
		t.Run(open, func(t *testing.T) {
			w, _, s := newRenameWorkspace(t, map[string]string{"a.go": mrSrc}, "a.go", nil)
			at := strings.Index(mrSrc, "Foo() int")
			w.cur.ed.SelectRange(s.h, strings.Index(mrSrc, "x = Foo"), strings.Index(mrSrc, "x = Foo"))
			s.frame()
			w.Run(s.h, open)
			s.frame()
			if w.inp == nil {
				t.Fatalf("premise: %s opened nothing (%q)", open, w.Message())
			}
			p := mrFilePoint(t, s, w.fileSide(), at+1, false) // where it is with the box up
			meRclick(s, p, 0)
			if meMenuOf(w) == nil {
				t.Fatalf("premise: the press is on the open box (%v)", w.inp != nil)
			}
			if !mrHas(w, "Rename symbol", CmdRename) || w.inp != nil {
				t.Fatalf("rows %q, box still open %v", meMenuOf(w), w.inp != nil)
			}
			mePressRow(t, s, "Rename symbol")
			if got, want := mrRenaming(w), "a.go:Foo@"+fmt.Sprint(at)+" box Foo"; got != want {
				t.Fatalf("renaming %q, want %q", got, want)
			}
		})
	}
}

// P1: a file outside the tree (read-only, its own word): no row; the key
// says what it said.
func TestMenuRowsRenameOutsideFile(t *testing.T) {
	r := newOutsideRig(t)
	w, s := r.w, r.s
	a := filepath.Join(r.root, "a.go")
	r.answer("def", a, 6, 7, lookup.Loc{Path: r.client, Line: 3, Col: 6})
	r.at("Get", CmdDefinition)
	r.wantAt(r.client, "Get")
	m := w.cur.ed.Selections().Main()
	p := mrFilePoint(t, s, w.fileSide(), m.From()+1, false)
	w.cur.ed.SelectRange(s.h, m.Anchor, m.Head)
	s.frame()
	meRclick(s, p, 0)
	if meMenuOf(w) == nil || mrHas(w, "Rename symbol", CmdRename) {
		t.Fatalf("rows %q", meMenuOf(w))
	}
	s.press(port.KeyEscape, 0)
	w.Run(s.h, CmdRename)
	if w.inp != nil || w.Message() != "Rename symbol: file is read-only" {
		t.Fatalf("key: %v %q", w.inp != nil, w.Message())
	}
}

// P2, P3: Open Old Version on the review's code, decided from the pressed
// item with the keys on another item first: the row is there exactly where
// the command, run for that item, acts, and says the same words where not.
// Choosing it opens what the command opens. No Rename on the review, and
// neither row on the old version's own tab.
func TestMenuRowsOpenOldIsTheCommand(t *testing.T) {
	dir := t.TempDir()
	root := filepath.Join(dir, "ws")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	for name, text := range map[string]string{
		"a.go": "package a\n", "chg.txt": "chg one\nchg two\n", "u16.txt": "\xff\xfeutf one\nutf two\n",
		"gone.txt": "gone one\n", "bin.dat": "bin\x00base\n", "ren_old.txt": "ren one\nren two\nren three\nren four\nren five\nren six\n",
	} {
		if err := os.WriteFile(filepath.Join(root, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink("a.go", filepath.Join(root, "lnk.txt")); err != nil {
		t.Fatal(err)
	}
	runGit(t, root, "init", "-q")
	runGit(t, root, "add", "-A")
	runGit(t, root, "-c", "user.name=t", "-c", "user.email=t@t", "commit", "-qm", "base")
	base := strings.TrimSpace(runGitUI(t, root, "rev-parse", "HEAD"))
	work := map[string]string{
		"chg.txt": "chg one\nchg TWO\n", "u16.txt": "utf one\nutf TWO\n", "new.txt": "new one\n", "bin.dat": "bin\x00head\n",
		"ren_new.txt": "ren one\nren two\nren three\nren four\nren five\nren SIX\n",
	}
	for _, name := range []string{"gone.txt", "ren_old.txt", "lnk.txt"} {
		if err := os.Remove(filepath.Join(root, name)); err != nil {
			t.Fatal(err)
		}
	}
	work["lnk.txt"] = "lnk now\n"
	for name, text := range work {
		if err := os.WriteFile(filepath.Join(root, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	l, err := OpenLoop(LoopOptions{Root: root, StateDir: filepath.Join(dir, "state"), Base: base, Open: "a.go", Font: testFont(), ManualAgent: true, Strict: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	w := l.W
	s := newSurface(t, w)
	w.Event(s.h, port.FocusEvent{Focused: true})
	s.settle()
	s.until("the review", func() bool { return w.CodeView() && w.rv.shown != nil && len(w.rv.shown.Items) >= 5 && !w.Busy() })
	w.toReview(s.h)
	s.frame()
	list := w.ReviewList()
	body := w.bodyOf(w.whereIs(w.reviewTab()))
	olds := func() (n int, title string) {
		for _, p := range w.results() {
			if p.by == byOld {
				n, title = n+1, p.title
			}
		}
		return
	}
	for _, c := range []struct {
		path, code, says, title string
		nomenu                  bool // the menu does not open on this item's code (textTargetAt: no file tab's text there)
	}{
		{path: "chg.txt", code: "chg TWO", title: "old: chg.txt"},
		{path: "ren_new.txt", code: "ren SIX", title: "old: ren_old.txt"},
		{path: "new.txt", code: "new one", says: "No old version: added file"},
		{path: "u16.txt", code: "utf TWO", says: "Old version is UTF-16", nomenu: true}, // shown as a copy: its bytes are hidden characters
		{path: "lnk.txt", code: "lnk now", says: "No old version: not a regular file", nomenu: true},
		{path: "gone.txt", code: "", title: "old: gone.txt", nomenu: true}, // its removed rows are boxes, not the tab's text
		{path: "bin.dat", code: "", says: "Old version is binary", nomenu: true},
	} {
		t.Run(c.code, func(t *testing.T) {
			for _, p := range w.results() {
				if p.by == byOld {
					w.closeResults(s.h, w.resultsTab(p), false)
				}
			}
			w.toReview(s.h)
			s.frame()
			var item view.ItemID // the item's text in the list
			snap := w.rv.code.src.Current()
			for i := range snap.Len() {
				if x := snap.Item(i); x.Text != nil && item == 0 {
					if it := snap.ItemOf(x.ID); it != nil && (it.NewPath == c.path || it.NewPath == "" && it.OldPath == c.path) {
						item = x.ID
					}
				}
			}
			if item == 0 && c.code == "" { // no text in the list at all (a binary's one row): no menu; the command for its item
				for _, it := range w.rv.shown.Items {
					if it.OldPath == c.path {
						w.openOldOf(s.h, it)
					}
				}
				s.frame()
				if n, _ := olds(); n != 0 || w.Message() != c.says {
					t.Fatalf("the command: %d old tabs, said %q", n, w.Message())
				}
				return
			}
			if item == 0 {
				t.Fatalf("premise: no text of %s in the review", c.path)
			}
			pressed := snap.ItemOf(item)
			if c.code == "" { // nothing of the file's text to press on: the command, with the keys on it
				if tx := list.EditorOf(item); tx != nil && strings.TrimSpace(tx.Text()) != "" && w.tabs[c.path] != nil && tx.Doc == w.tabs[c.path].doc {
					t.Fatalf("premise: %s shows the file's text %q", c.path, tx.Text())
				}
				list.FocusItem(s.h, item)
				w.Run(s.h, CmdOpenOld)
				s.frame()
				if n, title := olds(); c.says != "" && (n != 0 || w.Message() != c.says) || c.says == "" && (n != 1 || title != c.title) {
					t.Fatalf("the command: %d old tabs %q, said %q", n, title, w.Message())
				}
				return
			}
			list.ScrollToItem(item)
			s.frame()
			p, in, _, _ := meCodeAt(t, s, list, body, c.code)
			if in != item {
				t.Fatalf("premise: %q is in item %d, not %d", c.code, in, item)
			}
			for i := range snap.Len() { // the keys on another item
				if x := snap.Item(i); x.Text != nil && snap.ItemOf(x.ID) != pressed && snap.ItemOf(x.ID) != nil {
					list.FocusItem(s.h, x.ID)
					break
				}
			}
			s.frame()
			if tg, ok := w.textTargetAt(p); w.targetItem() == pressed || ok && tg.item != item {
				t.Fatalf("premise: the keys on the pressed item (%v), or the press is not on it (%v %d)", w.targetItem() == pressed, ok, tg.item)
			}
			meRclick(s, p, 0)
			if (meMenuOf(w) == nil) != c.nomenu {
				t.Fatalf("menu %q on the review's code, want none: %v", meMenuOf(w), c.nomenu)
			}
			if c.nomenu { // no row; the command, with the keys on the item, says or does what it did
				list.FocusItem(s.h, item)
				w.Run(s.h, CmdOpenOld)
				s.frame()
				if n, title := olds(); c.says != "" && (n != 0 || w.Message() != c.says) || c.says == "" && (n != 1 || title != c.title) {
					t.Fatalf("the command: %d old tabs %q, said %q", n, title, w.Message())
				}
				return
			}
			if mrHas(w, "Rename symbol", CmdRename) {
				t.Fatalf("Rename on the review: %q", meMenuOf(w))
			}
			row := mrHas(w, "Open Old Version", CmdOpenOld)
			if row {
				mePressRow(t, s, "Open Old Version")
			} else {
				s.press(port.KeyEscape, 0) // the keys stay on the pressed item: the command runs for it
				w.Run(s.h, CmdOpenOld)
			}
			s.frame()
			n, title := olds()
			if c.says != "" {
				if row || n != 0 || w.Message() != c.says {
					t.Fatalf("row %v, %d old tabs, said %q, want no row and %q", row, n, w.Message(), c.says)
				}
				return
			}
			if !row || n != 1 || title != c.title {
				t.Fatalf("row %v, %d old tabs %q (%q), want the row and %q", row, n, title, w.Message(), c.title)
			}
			// the command for the same item opens the same, and the old tab's own code has neither row
			var op *mbPane
			for _, q := range w.results() {
				if q.by == byOld {
					op = q
				}
			}
			at := op.old.at
			w.openOldOf(s.h, pressed)
			s.frame()
			if n2, _ := olds(); n2 != 1 || op.old.at != at {
				t.Fatalf("the command: %d tabs, at %d, the row's at %d", n2, op.old.at, at)
			}
			for range 3 {
				s.frame()
			}
			needle := strings.Fields(c.code)[0]
			po, _, _, _ := meCodeAt(t, s, op.list, w.bodyOf(w.whereIs(w.resultsTab(op))), needle)
			meRclick(s, po, 0)
			if mrHas(w, "Open Old Version", CmdOpenOld) || mrHas(w, "Rename symbol", CmdRename) {
				t.Fatalf("the old version's tab: %q", meMenuOf(w))
			}
			s.press(port.KeyEscape, 0)
		})
	}
}
