package ui

import (
	"fmt"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
)

// The sticky header through the workspace's press path (Aim, the comment
// box's close, cmd-click, cmd-K): a press on it lands nothing in the text
// but the click's jump, and cmd-K then aims at no row it covered.

func stickyFile() string {
	var b strings.Builder
	b.WriteString("package a\n\n// F does things.\nfunc F(a int) int {\n")
	for i := range 150 {
		fmt.Fprintf(&b, "\tprintln(a, %d)\n", i)
	}
	b.WriteString("\treturn a\n}\n")
	return b.String()
}

// stickyScrolled opens a.go scrolled into F's body, the band painted.
func stickyScrolled(t *testing.T) (*Workspace, *surface, port.Point) {
	t.Helper()
	w, _, s := gatedWorkspace(t, map[string]string{"a.go": stickyFile()})
	w.Event(s.h, port.FocusEvent{Focused: true})
	s.settle()
	mid := port.Point{X: w.fileRect().Min.X + 200, Y: w.fileRect().Min.Y + 200}
	for range 40 {
		if _, _, ok := w.cur.ed.StickyBand(); ok && w.cur.ed.TopLine() > 20 {
			break
		}
		w.Event(s.h, port.ScrollEvent{Delta: port.Point{Y: 60}, Pos: mid})
		s.frame()
	}
	line, r, ok := w.cur.ed.StickyBand()
	if !ok || line != 3 {
		t.Fatalf("no band on F's line: %d %v (top %d)", line, ok, w.cur.ed.TopLine())
	}
	return w, s, port.Point{X: w.fileRect().Min.X + r.Max.X/2, Y: w.fileRect().Min.Y + r.Max.Y/2}
}

func TestStickyWorkspacePresses(t *testing.T) {
	jump := strings.Index(stickyFile(), "func F")
	for _, tc := range []struct {
		name   string
		clicks int
		mods   port.Mods
	}{{"click", 1, 0}, {"double", 2, 0}, {"shift", 1, port.ModShift}, {"cmd", 1, port.ModCmd}, {"alt", 1, port.ModAlt}} {
		t.Run(tc.name, func(t *testing.T) {
			w, s, p := stickyScrolled(t)
			w.Event(s.h, port.PointerEvent{Kind: port.PointerPress, Pos: p, Clicks: 1, Mods: tc.mods})
			w.Event(s.h, port.PointerEvent{Kind: port.PointerRelease, Pos: p, Mods: tc.mods})
			if tc.clicks == 2 {
				w.Event(s.h, port.PointerEvent{Kind: port.PointerPress, Pos: p, Clicks: 2, Mods: tc.mods})
				w.Event(s.h, port.PointerEvent{Kind: port.PointerRelease, Pos: p, Mods: tc.mods})
			}
			m := w.cur.ed.Selections().Main()
			if got := w.cur.doc.Buf.Snapshot().Text().String(); got != stickyFile() {
				t.Fatal("the text changed")
			}
			if m.Anchor != jump || m.Head != jump || w.comp != nil {
				t.Fatalf("selection %+v (want a caret at %d), box %v, said %q", m, jump, w.comp != nil, w.Message())
			}
			// cmd-K before the frame that shows the line: refused, no box
			w.Run(s.h, CmdComment)
			if w.comp != nil {
				t.Fatalf("cmd-K opened a box on %d-%d before the line was painted", w.comp.first, w.comp.last)
			}
			s.settle()
			notUnderBand(t, w, "after the jump")
			if top, bot, h, ok := w.cur.ed.RowInView(jump); !ok || top < 0 || bot > h {
				t.Fatalf("after the jump the line is at %v..%v of %v", top, bot, h)
			}
		})
	}
}

// With a comment box open, a press on the band closes it and puts no caret
// in the text (the release is off the band: no jump); a drag from the band
// selects nothing.
func TestStickyWorkspaceBoxAndDrag(t *testing.T) {
	w, s, p := stickyScrolled(t)
	top := w.cur.ed.TopLine()
	o := w.cur.doc.Buf.Snapshot().Text().LineStart(top + 5)
	w.cur.ed.SelectRange(paneHost{s.h}, o, o)
	s.settle()
	w.Run(s.h, CmdComment) // a box on the caret's line (painted)
	s.settle()
	if w.comp == nil {
		t.Fatalf("no box: %q", w.Message())
	}
	if _, _, ok := w.cur.ed.StickyBand(); !ok || w.cur.ed.TopLine() != top {
		t.Fatal("the box moved the view")
	}
	was := w.cur.ed.Selections().Main()
	w.Event(s.h, port.PointerEvent{Kind: port.PointerPress, Pos: p, Clicks: 1})
	below := port.Point{X: p.X, Y: p.Y + 300}
	w.Event(s.h, port.PointerEvent{Kind: port.PointerDrag, Pos: below})
	s.frame()
	w.Event(s.h, port.PointerEvent{Kind: port.PointerRelease, Pos: below})
	m := w.cur.ed.Selections().Main()
	text := w.cur.doc.Buf.Snapshot().Text()
	if m != was || text.OffsetToPoint(m.Head).Line == top {
		t.Fatalf("a press on the band put %+v (line %d, the covered top row is %d)", m, text.OffsetToPoint(m.Head).Line, top)
	}
	if text.String() != stickyFile() {
		t.Fatal("the text changed")
	}
}

// notUnderBand fails if the caret's row is under the band the latest frame
// painted.
func notUnderBand(t *testing.T, w *Workspace, what string) {
	t.Helper()
	g, ok := w.cur.ed.CaretGeom()
	_, r, band := w.cur.ed.StickyBand()
	if !ok || band && g.Baseline-g.Ascent < r.Max.Y-0.5 {
		t.Fatalf("%s: the caret's row (baseline %v, visible %v) is under the band (to %v, %v)", what, g.Baseline, ok, r.Max.Y, band)
	}
}

// Find, find next and go to line never land under the band, wherever the
// view was.
func TestStickyWorkspaceLandings(t *testing.T) {
	for _, target := range []int{40, 60, 100} { // lines of F's body (1-based)
		w, s, _ := stickyScrolled(t)
		top := w.cur.ed.TopLine() // 0-based: the covered row's line
		// ctrl-G to the covered row's line itself
		w.Event(s.h, port.KeyEvent{Key: port.KeyRune, Rune: 'G', Mods: port.ModCtrl})
		s.driver().Type(fmt.Sprint(top + 1))
		w.Event(s.h, port.KeyEvent{Key: port.KeyEnter})
		s.settle()
		notUnderBand(t, w, "ctrl-G to the top row")
		w.Event(s.h, port.KeyEvent{Key: port.KeyRune, Rune: 'G', Mods: port.ModCtrl})
		s.driver().Type(fmt.Sprint(target))
		w.Event(s.h, port.KeyEvent{Key: port.KeyEnter})
		s.settle()
		notUnderBand(t, w, fmt.Sprint("ctrl-G ", target))
		// find: a needle on the row the band covers
		top = w.cur.ed.TopLine()
		s.chord('f', 0)
		s.driver().Type(fmt.Sprintf("a, %d)", top-4))
		s.settle()
		w.Event(s.h, port.KeyEvent{Key: port.KeyEnter})
		s.settle()
		notUnderBand(t, w, "find")
	}
}

// After a switch to another file and back, the band is of the file shown.
func TestStickyWorkspaceTabSwitch(t *testing.T) {
	other := strings.Replace(stickyFile(), "func F(", "func Other(", 1)
	w, _, s := gatedWorkspace(t, map[string]string{"a.go": stickyFile(), "b.go": other})
	w.Event(s.h, port.FocusEvent{Focused: true})
	s.settle()
	for _, name := range []string{"b.go", "a.go"} {
		if err := w.Open(s.h, name, nil); err != nil {
			t.Fatal(err)
		}
		s.settle()
		mid := port.Point{X: w.fileRect().Min.X + 200, Y: w.fileRect().Min.Y + 200}
		for range 10 {
			w.Event(s.h, port.ScrollEvent{Delta: port.Point{Y: 60}, Pos: mid})
			s.frame()
		}
	}
	for _, name := range []string{"b.go", "a.go", "b.go"} {
		w.Open(s.h, name, nil)
		s.settle()
		line, _, ok := w.cur.ed.StickyBand()
		text := w.cur.doc.Buf.Snapshot().Text()
		got := text.Slice(text.LineStart(line), text.LineEnd(line)).String()
		want := map[string]string{"a.go": "func F(a int) int {", "b.go": "func Other(a int) int {"}[name]
		if !ok || got != want {
			t.Fatalf("%s shown: band %v reads %q", name, ok, got)
		}
	}
}
