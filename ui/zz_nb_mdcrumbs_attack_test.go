package ui

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
)

// Attacks on promise 4 (nb-mdcrumbs): while the crumbs' list is open, a
// press that closes it does nothing else, any button, wherever it lands.

func (s *surface) rclick(p port.Point) {
	s.w.Event(s.h, port.PointerEvent{Kind: port.PointerPress, Button: port.ButtonSecondary, Pos: p, Clicks: 1})
	s.w.Event(s.h, port.PointerEvent{Kind: port.PointerRelease, Button: port.ButtonSecondary, Pos: p})
	s.frame()
}

func (s *surface) outsideDrop() port.Point {
	w := s.w
	return port.Point{X: w.lay.dropR.Max.X + 40, Y: w.fileRect().Min.Y + 13*w.th.RowHeight(w.th.Code) + 2}
}

func TestNbMdcrumbsDropAttack(t *testing.T) {
	type state struct {
		sel   string
		menu  bool
		drop  bool
		find  bool
		box   bool
		focus paneID
		file  string
	}
	look := func(w *Workspace) state {
		return state{sel: fmt.Sprint(w.FileEditor().Selections().Main()), menu: w.dropdown.isMenu(), drop: w.dropdown.open(),
			find: w.inp != nil, box: w.comp != nil, focus: w.keysRole(), file: w.Summary().File}
	}
	for _, c := range []struct {
		name   string
		before func(w *Workspace, s *surface) // with the outline open
		press  func(w *Workspace, s *surface)
	}{
		{"right-click outside", nil, func(w *Workspace, s *surface) { s.rclick(s.outsideDrop()) }},
		{"right-click on a row", nil, func(w *Workspace, s *surface) { s.rclick(s.rowAt("type Box")) }},
		{"right-click on the crumb", nil, func(w *Workspace, s *surface) {
			d, r := w.lay.fileHead.Decl, w.fileTitleRect()
			s.rclick(port.Point{X: r.Min.X + d.X + d.W/2, Y: r.Min.Y + r.Dy()/2})
		}},
		{"right-click outside, find open", func(w *Workspace, s *surface) { w.Run(s.h, CmdFind); s.frame() },
			func(w *Workspace, s *surface) { s.rclick(s.outsideDrop()) }},
		{"click outside, find open", func(w *Workspace, s *surface) { w.Run(s.h, CmdFind); s.frame() },
			func(w *Workspace, s *surface) { s.click(s.outsideDrop(), 1); s.frame() }},
		{"middle button outside", nil, func(w *Workspace, s *surface) {
			p := s.outsideDrop()
			w.Event(s.h, port.PointerEvent{Kind: port.PointerPress, Button: port.ButtonTertiary, Pos: p, Clicks: 1})
			w.Event(s.h, port.PointerEvent{Kind: port.PointerRelease, Button: port.ButtonTertiary, Pos: p})
			s.frame()
		}},
		{"click outside, comment box open", func(w *Workspace, s *surface) { w.Run(s.h, CmdComment); s.frame() }, func(w *Workspace, s *surface) { s.click(s.outsideDrop(), 1); s.frame() }},
		{"right-click outside, comment box open", func(w *Workspace, s *surface) { w.Run(s.h, CmdComment); s.frame() }, func(w *Workspace, s *surface) { s.rclick(s.outsideDrop()) }},
	} {
		t.Run(c.name, func(t *testing.T) {
			w, _, s := newOutline(t, outlineGo)
			s.caretTo(5)
			s.pressDecl()
			if c.before != nil {
				c.before(w, s)
			}
			if !w.dropdown.open() || w.dropdown.isMenu() {
				t.Fatalf("setup: the outline is not open: %+v", w.dropdown)
			}
			was, far := look(w), s.outsideDrop()
			if strings.Contains(c.name, "find open") && !was.find || strings.Contains(c.name, "comment box open") && !was.box {
				t.Fatalf("setup: the box is not open: %+v", was)
			}
			c.press(w, s)
			now := look(w)
			if now.drop || now.menu {
				t.Fatalf("still open or a menu: %+v", now)
			}
			was.drop = false
			if now != was {
				t.Fatalf("the closing press did more:\n was %+v\n now %+v", was, now)
			}
			// the next right-click is an ordinary one: the menu opens
			s.rclick(far)
			if !w.dropdown.isMenu() {
				t.Fatalf("the next right-click opened no menu")
			}
		})
	}
}

// The other side has the keys; the outline of the first is opened by its
// crumb; a right-click in the second side only closes the list.
func TestNbMdcrumbsDropOtherSide(t *testing.T) {
	w, _, s := newOutline(t, outlineGo)
	s.caretTo(5)
	w.Run(s.h, CmdTabSplit)
	s.settle()
	if !w.shows(1, true) {
		t.Skip("no second side in this rig")
	}
	s.pressDecl()
	if !w.dropdown.open() {
		t.Fatal("setup: no outline")
	}
	focus, sel := w.keysRole(), w.FileEditor().Selections().Main()
	b := w.lay.body[1]
	s.rclick(port.Point{X: b.Min.X + b.Dx()/2, Y: b.Min.Y + b.Dy()/2})
	if w.dropdown.open() || w.keysRole() != focus || w.FileEditor().Selections().Main() != sel {
		t.Fatalf("the right-click in the other side did more: drop %+v focus %v→%v", w.dropdown, focus, w.keysRole())
	}
}

// A directory list: a right-click on a directory row neither opens it nor
// leaves the list open; a primary press on a row still takes it.
func TestNbMdcrumbsDirListRightClick(t *testing.T) {
	w, s, top := newCrumbs(t, true, "", "pkg/a.go", "pkg/a.go", "pkg/sub/b.go", "zz.txt")
	s.frame()
	s.pressCrumb(filepath.Base(top))
	at := s.rowAt("pkg/")
	s.rclick(at)
	s.settle()
	if w.dropdown.open() || w.Summary().File != "pkg/a.go" {
		t.Fatalf("right-click on a directory row: drop %+v file %q", w.dropdown, w.Summary().File)
	}
	s.pressCrumb(filepath.Base(top))
	s.click(s.rowAt("zz.txt"), 1)
	s.settle()
	if w.Summary().File != "zz.txt" {
		t.Fatalf("a primary press on a row opened %q", w.Summary().File)
	}
}

// Round 1: every pointer gesture that is aimed (both callers of Aim:
// pointer's press and the right-click menu's), after an agent edit on
// another line rewraps the clicked rows before the frame, lands as the same
// gesture on the painted frame. A Go file proves code clicks unchanged.
func TestNbMdcrumbsAimEveryGesture(t *testing.T) {
	type gesture struct {
		name string
		do   func(w *Workspace, s *surface, p port.Point)
	}
	ev := func(w *Workspace, s *surface, e port.PointerEvent) { w.Event(s.h, e) }
	gestures := []gesture{
		{"click", func(w *Workspace, s *surface, p port.Point) { s.click(p, 1) }},
		{"shift-click", func(w *Workspace, s *surface, p port.Point) {
			ev(w, s, port.PointerEvent{Kind: port.PointerPress, Pos: p, Clicks: 1, Mods: port.ModShift})
			ev(w, s, port.PointerEvent{Kind: port.PointerRelease, Pos: p})
		}},
		{"double-click", func(w *Workspace, s *surface, p port.Point) { s.click(p, 1); s.click(p, 2) }},
		{"drag start", func(w *Workspace, s *surface, p port.Point) {
			ev(w, s, port.PointerEvent{Kind: port.PointerPress, Pos: p, Clicks: 1})
			ev(w, s, port.PointerEvent{Kind: port.PointerDrag, Pos: port.Point{X: p.X, Y: p.Y + 2}})
			ev(w, s, port.PointerEvent{Kind: port.PointerRelease, Pos: port.Point{X: p.X, Y: p.Y + 2}})
		}},
		{"right-click", func(w *Workspace, s *surface, p port.Point) {
			ev(w, s, port.PointerEvent{Kind: port.PointerPress, Button: port.ButtonSecondary, Pos: p, Clicks: 1})
			ev(w, s, port.PointerEvent{Kind: port.PointerRelease, Button: port.ButtonSecondary, Pos: p})
		}},
	}
	for _, k := range []struct {
		name, file, line, edit string
	}{
		{"md", "note.md", "> > > - [x] " + strings.Repeat("ab ", 60), "```\n"},
		{"md rtl", "note.md", "- " + strings.Repeat("שלום ab ", 30), "```\n"},
		{"go", "a.go", "var s = \"" + strings.Repeat("ab ", 70) + "\"", "// c\n"},
	} {
		src := "intro\n\n" + k.line + "\n"
		if k.file == "a.go" {
			src = "package a\n\n" + k.line + "\n"
		}
		rig := func() (*Workspace, *surface) {
			w, _, s := newMemWorkspace(t, map[string]string{k.file: src}, k.file, nil)
			s.settle()
			w.FileEditor().Wrap = true
			s.size = port.Point{X: 500, Y: 400}
			s.frame()
			end := len(src) - 1 // the caret after the line: a shift-click's anchor, moved by the edit as the line is
			w.FileEditor().SelectRange(paneHost{s.h}, end, end)
			s.frame()
			return w, s
		}
		for _, g := range gestures {
			resolved := 0
			for _, row := range []float32{2, 3, 4, 5} {
				for _, dx := range []float32{70, 110, 150, 200} {
					w0, s0 := rig()
					rh := w0.th.RowHeight(w0.th.Code)
					p := port.Point{X: w0.fileRect().Min.X + dx, Y: w0.fileRect().Min.Y + row*rh + rh/2}
					g.do(w0, s0, p)
					s0.frame()
					want := w0.FileEditor().Selections().Main()
					w1, s1 := rig()
					if _, err := w1.FileEditor().AgentReplace(0, 0, k.edit); err != nil {
						t.Fatal(err)
					}
					g.do(w1, s1, p)
					s1.frame()
					got := w1.FileEditor().Selections().Main()
					if w1.Message() != "" && strings.Contains(w1.Message(), "press again") {
						continue
					}
					resolved++
					n := len(k.edit)
					if g.name == "drag start" { // the press is aimed; the drag is on whatever frame shows by then
						got.Head, want.Head = got.Anchor, want.Anchor
					}
					if got.Anchor-n != want.Anchor || got.Head-n != want.Head {
						t.Errorf("%s %s at %v: selection %d..%d, on the painted frame %d..%d", k.name, g.name, p,
							got.Anchor-n, got.Head-n, want.Anchor, want.Head)
					}
				}
			}
			if resolved == 0 {
				t.Errorf("%s %s: no press resolved", k.name, g.name)
			}
		}
	}
}
