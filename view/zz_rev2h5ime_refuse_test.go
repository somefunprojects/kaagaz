package view

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/selection"
	"github.com/somefunprojects/kaagaz/view/filestore"
)

// Review 2 of h5 (view/ime.go f49d2e1e): a refused composition update keeps
// the input method's picture of the text, so the next update, commit or
// cancel touches only the composition.
//
// rv2 is the platform, as Gio on macOS drives the editor (zzr3Gio), and it
// also keeps the text the input method believes the document holds: the
// editor's text at the last frame, changed by each of its own edits. Every
// step checks that the editor's answers (Len, TextForRange) are that text.
// The oracle for the end state is the same script with the refusal never
// switched on: a refusal lifted before the next update must leave no trace.
type rv2 struct {
	t          *testing.T
	x          *harness
	plat       []rune // what the input method believes the text is
	cs, ce     int    // its compose range, -1: none
	selS, selE int
	noPicture  bool // another writer changed the text: the model no longer knows the picture
}

func rv2New(t *testing.T, x *harness) *rv2 {
	p := &rv2{t: t, x: x, cs: -1, ce: -1}
	p.frame()
	return p
}

// frame: the editor reports; outside a composition its text is the platform's.
func (p *rv2) frame() {
	p.selS, p.selE = p.x.ed.Selection()
	if p.cs == -1 {
		p.plat = []rune(p.x.text())
		p.noPicture = false
	}
}

func (p *rv2) rng() (int, int) {
	s, e := p.cs, p.ce
	if s == -1 {
		s, e = p.selS, p.selE
	}
	return min(s, e), max(s, e)
}

func (p *rv2) replace(s, e int, text string) {
	p.t.Helper()
	p.x.ed.ReplaceText(s, e, text)
	s, e = min(s, len(p.plat)), min(e, len(p.plat))
	p.plat = append(append(append([]rune{}, p.plat[:s]...), []rune(text)...), p.plat[e:]...)
	p.check("after ReplaceText(" + fmt.Sprint(s, e) + ", " + fmt.Sprintf("%q", text) + ")")
}

func (p *rv2) check(when string) {
	p.t.Helper()
	if p.noPicture {
		return
	}
	n := p.x.ed.Len()
	got := p.x.ed.TextForRange(0, n)
	if want := string(p.plat); got != want || n != len(p.plat) {
		p.t.Errorf("%s: the editor's picture of the input method's text is %q (%d runes), the input method holds %q (%d); editor text %q",
			when, got, n, want, len(p.plat), p.x.text())
	}
}

// marked is gio_setMarkedText.
func (p *rv2) marked(text string) {
	p.t.Helper()
	s, e := p.rng()
	p.replace(s, e, text)
	n := utf8.RuneCountInString(text)
	p.cs, p.ce = s, s+n
	if n == 0 {
		p.cs, p.ce = -1, -1
		p.x.ed.SetMarkedRange(-1, -1)
	} else {
		p.x.ed.SetMarkedRange(p.cs, p.ce)
	}
	p.selS, p.selE = s+n, s+n
	p.x.ed.SetSelection(p.selS, p.selE)
	p.check("after setMarkedText(" + fmt.Sprintf("%q", text) + ")")
}

// commit is gio_insertText.
func (p *rv2) commit(text string) {
	p.t.Helper()
	s, e := p.rng()
	p.replace(s, e, text)
	p.cs, p.ce = -1, -1
	p.x.ed.SetMarkedRange(-1, -1)
	q := s + utf8.RuneCountInString(text)
	p.selS, p.selE = q, q
	p.x.ed.SetSelection(q, q)
	p.check("after insertText(" + fmt.Sprintf("%q", text) + ")")
}

// cancel: the input method takes its marked text back (Escape in the IME).
func (p *rv2) cancel() { p.t.Helper(); p.marked("") }

// rv2Refusal is one way the editor refuses an edit, switchable.
type rv2Refusal struct {
	name string
	// setup prepares x (comp is the byte offset of the composition) and
	// returns the switch.
	setup func(t *testing.T, x *harness, comp int) (refuse, allow func())
}

var rv2Refusals = []rv2Refusal{
	{"locked", func(t *testing.T, x *harness, _ int) (func(), func()) {
		return func() { x.ed.Locked = "locked" }, func() { x.ed.Locked = "" }
	}},
	{"limit", func(t *testing.T, x *harness, _ int) (func(), func()) {
		return func() { x.ed.MaxLen = x.ed.text.Len() }, func() { x.ed.MaxLen = 0 }
	}},
	{"box", func(t *testing.T, x *harness, _ int) (func(), func()) { // a refused comment's box (List)
		on := false
		x.ed.refused = func() bool { return on }
		return func() { on = true }, func() { on = false }
	}},
	{"window", func(t *testing.T, x *harness, comp int) (func(), func()) {
		hide := false
		line := x.ed.text.OffsetToPoint(comp).Line
		other := 0
		if line == 0 {
			other = 1
		}
		x.ed.Window = func(s *buffer.Snapshot) (Window, bool) {
			n := s.Text().LineCount()
			if hide {
				return Window{First: other, Last: other}, true
			}
			return Window{First: 0, Last: n - 1}, true
		}
		x.ed.syncWindow(false, 0)
		return func() { hide = true; x.ed.syncWindow(false, 0) }, func() { hide = false; x.ed.syncWindow(false, 0) }
	}},
}

type rv2Place struct {
	name, text string
	caret      int // byte offset
}

var rv2Places = []rv2Place{
	{"middle", "AAAA\nBBBB\n", 2},
	{"start", "AAAA\nBBBB\n", 0},
	{"end", "AAAA\nBBBB", 9},
	{"afterWide", "é😀AA\nBBBB\n", len("é😀")},
}

type rv2Script struct {
	name string
	run  func(p *rv2, refuse, allow func())
}

var rv2Scripts = []rv2Script{
	{"midLongThenCommit", func(p *rv2, refuse, allow func()) {
		p.marked("k")
		p.marked("か")
		refuse()
		p.marked("かな")
		p.marked("かなn")
		allow()
		p.marked("かなに")
		p.commit("仮名に")
	}},
	{"refusedFromStartUnlockThenCommit", func(p *rv2, refuse, allow func()) {
		refuse()
		p.marked("k")
		p.marked("か")
		allow()
		p.marked("かな")
		p.commit("仮名")
	}},
	{"refusedThenCancel", func(p *rv2, refuse, allow func()) {
		p.marked("k")
		refuse()
		p.marked("かな")
		allow()
		p.cancel()
	}},
	{"refusedCommitThenCancelOfNext", func(p *rv2, refuse, allow func()) {
		p.marked("k")
		refuse()
		p.marked("かな")
		allow()
		p.cancel()
		p.frame()
		p.marked("k")
		p.marked("か")
		p.commit("漢")
	}},
	{"refusedThenCommitThenCancel", func(p *rv2, refuse, allow func()) {
		p.marked("k")
		refuse()
		p.marked("かな")
		p.marked("か")
		allow()
		p.marked("かに")
		p.cancel()
	}},
}

// The text and selection a script leaves, its picture checked throughout.
func rv2Run(t *testing.T, pl rv2Place, rf rv2Refusal, sc rv2Script, refusing bool, after func(x *harness)) (string, string) {
	x := newHarness(t, pl.text)
	refuse, allow := rf.setup(t, x, pl.caret)
	if !refusing {
		refuse, allow = func() {}, func() {}
	}
	x.setSel(0, selection.Caret(pl.caret))
	p := rv2New(t, x)
	sc.run(p, refuse, allow)
	allow()
	p.frame()
	if after != nil {
		after(x)
	}
	return x.text(), x.sel()
}

// A composition refused from its first keystroke to its commit changes
// nothing, and the caret is where it was.
func TestRev2H5IMEWhollyRefused(t *testing.T) {
	for _, rf := range rv2Refusals {
		for _, pl := range rv2Places {
			t.Run(rf.name+"/"+pl.name, func(t *testing.T) {
				if rf.name == "window" {
					t.Skip("TestRev2H5IMEWindowMovedBeforeFirstKey")
				}
				x := newHarness(t, pl.text)
				refuse, allow := rf.setup(t, x, pl.caret)
				x.setSel(0, selection.Caret(pl.caret))
				p := rv2New(t, x)
				refuse()
				p.marked("k")
				p.marked("かな")
				p.marked("かなn")
				p.commit("仮名")
				allow()
				p.frame()
				x.wantText(pl.text)
				x.wantSel(fmt.Sprint(pl.caret))
				// and the next composition lands at the caret
				p.marked("x")
				p.commit("漢")
				p.frame()
				x.wantText(pl.text[:pl.caret] + "漢" + pl.text[pl.caret:])
			})
		}
	}
}

// A read-only file: every edit refused, the picture right throughout, the
// text untouched.
func TestRev2H5IMEReadOnly(t *testing.T) {
	for _, sc := range rv2Scripts {
		t.Run(sc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "f.txt")
			writeFile(t, path, "AA\xffA\nBBBB\n", 0o644)
			x := openFile(t, filestore.Local{}, path)
			want := x.text()
			x.setSel(0, selection.Caret(2))
			p := rv2New(t, x)
			sc.run(p, func() {}, func() {})
			p.frame()
			x.wantText(want)
			x.wantSel("2")
		})
	}
}

// What an accepted composition leaves is unchanged by the fix: a plain
// composition with a refusal switch that is never thrown, against the text
// a composition has always left.
func TestRev2H5IMEAcceptedUnchanged(t *testing.T) {
	x := newHarness(t, "AAAA\nBBBB\n")
	x.setSel(0, selection.Caret(2))
	p := rv2New(t, x)
	p.marked("k")
	p.marked("か")
	p.marked("かん")
	p.commit("漢")
	p.frame()
	x.wantText("AA漢AA\nBBBB\n")
	x.wantSel("5")
	// a dead key: ´ marked, then é
	p.marked("´")
	p.commit("é")
	p.frame()
	x.wantText("AA漢éAA\nBBBB\n")
	// an emoji picker inserts at the selection
	p.commit("😀")
	p.frame()
	x.wantText("AA漢é😀AA\nBBBB\n")
	if s := strings.Count(x.text(), "😀"); s != 1 {
		t.Errorf("emoji typed %d times", s)
	}
}
