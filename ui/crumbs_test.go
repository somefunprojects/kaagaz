package ui

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/agentport"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/view"
	"github.com/somefunprojects/kaagaz/view/filestore"
)

// newCrumbs is a workspace at root under a temporary tree, which is a
// repository when repo, showing open.
func newCrumbs(t *testing.T, repo bool, root, open string, files ...string) (*Workspace, *surface, string) {
	t.Helper()
	top := t.TempDir()
	if repo {
		if err := os.Mkdir(filepath.Join(top, ".git"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for _, f := range files {
		p := filepath.Join(top, filepath.FromSlash(f))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("one\ntwo\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	w, _, s := newMemWorkspace(t, nil, open, func(c *Config) {
		c.Root, c.Store = filepath.Join(top, root), filestore.Local{Poll: 20 * time.Millisecond}
	})
	s.c.keep = true
	s.settle()
	return w, s, top
}

func (s *surface) click(p port.Point, clicks int) {
	s.w.Event(s.h, port.PointerEvent{Kind: port.PointerPress, Pos: p, Clicks: clicks})
	s.w.Event(s.h, port.PointerEvent{Kind: port.PointerRelease, Pos: p})
}

func (s *surface) pressPiece(p view.Piece) {
	r := s.w.fileTitleRect()
	s.click(port.Point{X: r.Min.X + p.X + p.W/2, Y: r.Min.Y + r.Dy()/2}, 1)
	s.settle()
}

func (s *surface) pressCrumb(name string) {
	s.t.Helper()
	for _, c := range s.w.lay.fileHead.Crumbs {
		if c.Text == name {
			s.pressPiece(c.Piece)
			return
		}
	}
	s.t.Fatalf("no crumb %q in %+v", name, s.w.lay.fileHead.Crumbs)
}

// rowAt is the middle of the dropdown's row that shows text.
func (s *surface) rowAt(text string) port.Point {
	s.t.Helper()
	r, h := s.w.lay.dropRows, s.w.th.Space.NoticeRow
	if d := s.w.dropdown; d != nil {
		for i, row := range d.rows {
			if row.text == text {
				return port.Point{X: r.Min.X + s.w.th.Space.Pad, Y: r.Min.Y + (float32(i)+0.5)*h - d.scroll}
			}
		}
	}
	s.t.Fatalf("no row %q in the dropdown", text)
	return port.Point{}
}

func (s *surface) shows(text string) bool { return slices.Contains(s.c.texts, text) }

// R71 1 and 2: the header paints the file and two directories; left walks
// up to the git root, dropping the file once the width is full; right
// undoes a step until the file shows; another file resets.
func TestCrumbsStepToTheRootAndBack(t *testing.T) {
	const file = "alpha/bravo/charlie/delta/echo_file.go"
	w, s, top := newCrumbs(t, true, "", file, file, "other.go")
	s.size.X = 1500
	s.settle()
	if !s.shows("charlie") || !s.shows("delta") || !s.shows("echo_file.go") || s.shows("bravo") {
		t.Fatalf("the default header painted %q", s.c.texts)
	}
	if w.lay.fileHead.Next.On {
		t.Fatal("right is active while the file shows")
	}
	s.size.X = 760 // a pane with room for little more
	s.settle()
	header := func() string {
		l := w.lay.fileHead
		out := l.Name.Text
		for _, c := range l.Crumbs {
			out += " " + c.Text
		}
		return out
	}
	steps := []string{header()}
	for i := 0; w.lay.fileHead.Prev.On; i++ {
		if i > 8 {
			t.Fatalf("left never reached the root: %q", steps)
		}
		s.pressPiece(w.lay.fileHead.Prev.Piece)
		steps = append(steps, header())
	}
	l := w.lay.fileHead
	if len(l.Crumbs) == 0 || l.Crumbs[0].Of != 0 || w.lay.dirs[0] != top {
		t.Fatalf("left stopped short of the root %s: %q", top, steps)
	}
	if l.Name.W != 0 || !l.Next.On || s.shows("echo_file.go") {
		t.Fatalf("full, the file should have gone and right be active: %q", steps)
	}
	for i := len(steps) - 2; w.lay.fileHead.Next.On; i-- {
		s.pressPiece(w.lay.fileHead.Next.Piece)
		if i < 0 || header() != steps[i] {
			t.Fatalf("right gave %q, want the step before of %q", header(), steps)
		}
	}
	if !s.shows("echo_file.go") {
		t.Fatalf("right stopped without the file: %q", s.c.texts)
	}

	s.pressPiece(w.lay.fileHead.Prev.Piece)
	s.load("other.go")
	if err := w.Open(s.h, "other.go", nil); err != nil {
		t.Fatal(err)
	}
	s.settle()
	if w.sides[w.fileSide()].crumbBack != 0 || !s.shows("other.go") {
		t.Fatalf("another file did not reset the crumbs: back %d, %q", w.sides[w.fileSide()].crumbBack, s.c.texts)
	}
}

// R71 1: outside a repository the crumbs start at /.
func TestCrumbsStartAtSlashOutsideARepository(t *testing.T) {
	w, s, _ := newCrumbs(t, false, "", "a/b.go", "a/b.go")
	s.size.X = 4000
	s.settle()
	for i := 0; i < 40 && w.lay.fileHead.Prev.On; i++ {
		s.pressPiece(w.lay.fileHead.Prev.Piece)
	}
	if w.lay.fileHead.Prev.On || !s.shows("/") {
		t.Fatalf("left did not end at /: %q", s.c.texts)
	}
}

// R71 3: a crumb lists the directory as it is at the press, directories
// first, without .git; a directory in it shows its list, a file opens in
// the pane with the edits of the one left kept, and back returns.
func TestCrumbListOpensAFileAndBack(t *testing.T) {
	w, s, top := newCrumbs(t, true, "", "pkg/a.go", "pkg/a.go", "pkg/sub/inner.go", "zz.txt")
	(*textRouter)(w).ReplaceText(0, 0, "typed ")
	// made after the workspace opened: the list is read at the press
	if err := os.WriteFile(filepath.Join(top, "Added.md"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	s.frame()
	s.pressCrumb(filepath.Base(top))
	var got []string
	for _, r := range w.dropdown.rows {
		got = append(got, r.text)
		if !s.shows(r.text) {
			t.Errorf("row %q is not painted", r.text)
		}
	}
	if fmt.Sprint(got) != "[pkg/ Added.md zz.txt]" {
		t.Fatalf("the list is %q", got)
	}

	at := s.rowAt("pkg/")
	s.click(at, 1)
	s.settle()
	s.click(at, 2) // the rest of a double click: not a press on sub/
	s.settle()
	s.click(s.rowAt("sub/"), 1)
	s.settle()
	s.click(s.rowAt("inner.go"), 1)
	s.settle()
	if f := w.Summary().File; f != "pkg/sub/inner.go" || w.Focus() != "file" || w.dropdown.open() {
		t.Fatalf("shown %q, focus %q, list %v", f, w.Focus(), w.dropdown)
	}
	w.Event(s.h, port.Stroke{Key: port.KeyRune, Rune: '-', Mods: port.ModCtrl}) // back (ctrl-minus)
	s.settle()
	if f, a := w.Summary().File, w.FileEditor().Selections().Main().Head; f != "pkg/a.go" || a != len("typed ") || !strings.HasPrefix(w.Text(), "typed ") {
		t.Fatalf("back gave %q at %d: %q", f, a, w.Text())
	}
}

// R71 3: esc and a press elsewhere close the list and do nothing more; the
// wheel scrolls a long one; an answer for a closed list is dropped.
func TestCrumbListClosesAndScrolls(t *testing.T) {
	files := []string{"dir/a.go"}
	for i := range 120 {
		files = append(files, fmt.Sprintf("dir/f%03d.txt", i))
	}
	w, s, _ := newCrumbs(t, true, "", "dir/a.go", files...)
	s.pressCrumb("dir")
	if !s.shows("f000.txt") || s.shows("f119.txt") {
		t.Fatal("the long list should show its head only")
	}
	top := w.FileEditor().Selections().Main()
	w.Event(s.h, port.ScrollEvent{Pos: s.rowAt("f000.txt"), Delta: port.Point{Y: 1e6}})
	s.frame()
	if !s.shows("f119.txt") || s.shows("f000.txt") {
		t.Fatalf("the wheel did not reach the list's end: %q", s.c.texts)
	}

	out := w.lay.dropR
	s.click(port.Point{X: out.Max.X + 10, Y: w.fileRect().Min.Y + 30}, 1)
	s.frame()
	if w.dropdown.open() || w.FileEditor().Selections().Main() != top || s.shows("f119.txt") {
		t.Fatal("a press elsewhere should close the list and only that")
	}

	s.pressCrumb("dir")
	w.Event(s.h, port.Stroke{Key: port.KeyRune, Rune: 'R', Mods: port.ModCmd | port.ModAlt})
	s.frame()
	w.Event(s.h, port.Stroke{Key: port.KeyEscape})
	s.frame()
	if w.dropdown.open() || w.Focus() != "review" {
		t.Fatalf("esc should close the list and only that: focus %q", w.Focus())
	}

	c := w.lay.fileHead.Crumbs[len(w.lay.fileHead.Crumbs)-1]
	r := w.fileTitleRect()
	s.click(port.Point{X: r.Min.X + c.X + c.W/2, Y: r.Min.Y + r.Dy()/2}, 1)
	w.Event(s.h, port.Stroke{Key: port.KeyEscape}) // before the read lands
	w.bg.Wait()
	s.frame()
	if w.dropdown.open() || s.shows("f000.txt") {
		t.Fatal("a late answer opened the list again")
	}
}

// The front's ruling on R71 3: with a list open a press on another crumb
// drops that one's list; on the same crumb, or an arrow, it only closes.
func TestCrumbPressWithAListOpen(t *testing.T) {
	w, s, top := newCrumbs(t, true, "", "pkg/a.go", "pkg/a.go", "pkg/sub/x.go", "zz.txt")
	root := filepath.Base(top)
	s.pressCrumb("pkg")
	s.pressCrumb(root)
	if !w.dropdown.open() || w.dropdown.dir != top || !s.shows("zz.txt") {
		t.Fatalf("another crumb did not drop its list: %+v, %q", w.dropdown, s.c.texts)
	}
	s.pressCrumb(root)
	if w.dropdown.open() || s.shows("zz.txt") {
		t.Fatal("the same crumb did not close the list")
	}
	s.pressCrumb("pkg")
	if !w.dropdown.open() || !s.shows("sub/") {
		t.Fatal("a closed list kept the next click")
	}
	s.pressPiece(w.lay.fileHead.Prev.Piece)
	if w.dropdown.open() || w.sides[w.fileSide()].crumbBack != 0 {
		t.Fatalf("an arrow should only close the list: back %d", w.sides[w.fileSide()].crumbBack)
	}
}

// A closed list takes only the rest of its own click: the next double
// click is the editor's.
func TestCrumbListLeavesTheNextDoubleClick(t *testing.T) {
	w, s, _ := newCrumbs(t, true, "", "a.go", "a.go")
	s.pressCrumb(w.lay.fileHead.Crumbs[0].Text)
	w.Event(s.h, port.Stroke{Key: port.KeyEscape})
	s.frame()
	p := port.Point{X: w.fileRect().Min.X + 80, Y: w.fileRect().Min.Y + 10}
	s.click(p, 1)
	s.click(p, 2)
	if w.FileEditor().Selections().Main().Empty() {
		t.Fatal("the next double click selected nothing")
	}
}

// R71a at an 800 px split: "saved" and "N files open" fold for the nearest
// crumb, which drops its list; a conflict and the agent's question do not.
func TestCrumbOutranksSavedAndFilesOpen(t *testing.T) {
	const file = "backend/a.go"
	for _, c := range []struct {
		name                         string
		saved, two, conflict, asking bool
		gone                         []string
	}{
		{name: "saved", saved: true, gone: []string{"saved"}},
		// "N files open" is gone (R82: the tab strip says it)
		{name: "saved, two tabs", saved: true, two: true, gone: []string{"saved"}},
		{name: "conflict", conflict: true, two: true},
		{name: "question", asking: true, two: true},
	} {
		t.Run(c.name, func(t *testing.T) {
			w, s, top := newCrumbs(t, true, "", file, file, "b.go")
			if c.two {
				s.load("b.go")
				for _, f := range []string{"b.go", file} {
					if err := w.Open(s.h, f, nil); err != nil {
						t.Fatal(err)
					}
				}
			}
			if c.saved || c.conflict {
				(*textRouter)(w).ReplaceText(0, 3, "mine")
				if c.conflict {
					// not text: nothing to merge, so the person is asked (R39)
					if err := os.WriteFile(filepath.Join(top, file), []byte("\x7fELF\x00\x01\x02\xff\xfe\x00rest\n"), 0o644); err != nil {
						t.Fatal(err)
					}
					s.until("a conflict", w.cur.doc.DiskConflict)
				}
			}
			if c.saved {
				w.Event(s.h, port.Stroke{Key: port.KeyRune, Rune: 'S', Mods: port.ModCmd})
			}
			if c.asking {
				w.ag.sid = "s1"
				w.agentEvent(agentport.Event{Kind: agentport.EvSession, Session: agentport.SessionInfo{ID: "s1", Active: true, State: agentport.StateRequiresAction}})
				w.agentEvent(agentport.Event{Kind: agentport.EvQuestion, Question: &agentport.Question{ID: "q1", Title: "Edit a.go", Options: []agentport.Option{{ID: "once", Name: "Allow once", Kind: "allow_once"}}}})
			}
			s.settle()
			w.msg = "" // a passing message keeps its priority
			s.size.X = 800
			s.settle()

			agent, _ := w.AgentLine()
			if c.conflict || c.asking {
				words := []string{agent}
				if c.conflict {
					words = w.cur.ed.NotesAlts()
				}
				if s.shows("backend") || !slices.ContainsFunc(words, s.shows) {
					t.Fatalf("a crumb outranked %q: painted %q", words, s.c.texts)
				}
				return
			}

			if !s.shows("backend") || !s.shows("a.go") || !s.shows(agent) {
				t.Fatalf("crumb, name and agent not all painted: %q", s.c.texts)
			}
			for _, g := range c.gone {
				if s.shows(g) {
					t.Errorf("%q still outranks the crumb", g)
				}
			}
			if plus := fmt.Sprintf("+%d", len(c.gone)); !s.shows(plus) {
				t.Errorf("no %q for what folded: %q", plus, s.c.texts)
			}
			s.pressCrumb("backend")
			if !w.dropdown.open() || !s.shows("a.go") || w.dropdown.dir != filepath.Join(top, "backend") {
				t.Fatalf("the crumb did not drop its list: %+v", w.dropdown)
			}
		})
	}
}

// R71 4: a directory that cannot be read is one line saying so.
func TestCrumbListSaysItCannotRead(t *testing.T) {
	w, s, top := newCrumbs(t, true, "", "a.go", "a.go", "gone/x.go")
	s.pressCrumb(filepath.Base(top))
	at := s.rowAt("gone/")
	if err := os.RemoveAll(filepath.Join(top, "gone")); err != nil {
		t.Fatal(err)
	}
	s.click(at, 1)
	s.settle()
	if len(w.dropdown.rows) != 1 || !s.shows("Directory unreadable") {
		t.Fatalf("painted %q", s.c.texts)
	}
}

// R71's open question: the crumbs climb above the workspace, and a file
// there says so and does not open.
func TestCrumbListOutsideTheWorkspace(t *testing.T) {
	w, s, top := newCrumbs(t, true, "sub", "a.go", "sub/a.go", "up.go")
	s.pressCrumb(filepath.Base(top))
	s.click(s.rowAt("up.go"), 1)
	s.settle()
	if f := w.Summary().File; f != "a.go" || !s.shows("up.go is not inside the workspace") {
		t.Fatalf("shown %q, painted %q", f, s.c.texts)
	}
}
