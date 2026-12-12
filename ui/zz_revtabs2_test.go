package ui

import (
	"fmt"
	"testing"
	"unicode/utf8"

	"github.com/somefunprojects/kaagaz/view"
)

// Review 2 of R82 (rev-r82-fix at 2ef5bc9a), fresh reviewer. Failing tests only.

// narrowToSwitch narrows the pane until the strip has room for one tab.
func (s *surface) narrowToSwitch() {
	s.t.Helper()
	for x := float32(600); x >= 60; x -= 2 {
		s.size.X = x
		s.frame()
		s.frame()
		if s.w.lay.strips[0].tabStrip.Switch {
			return
		}
	}
	s.t.Fatal("no width gave a one-tab strip")
}

// BIG (wrong file, typed into a closed file). The arrow of a one-tab strip
// switches to the tab the last frame laid out beside the current one, with
// no check that it is still a tab (the click on a tab has one). A tab
// closed since that frame (cmd-W, the host's close) comes back as a ghost:
// shown, typed into, its editor no longer the workspace's file of that name.
func TestZZRevTabs2ArrowShowsClosedTab(t *testing.T) {
	w, s := newTabs(t, "a.go", "b.go", "c.go")
	s.open("b.go")
	s.open("c.go")
	s.pressTab("b.go", false)
	s.narrowToSwitch()
	if w.cur.path != "b.go" || !w.lay.strips[0].tabStrip.Next.On {
		t.Fatalf("setup: %s, next %+v", w.cur.path, w.lay.strips[0].tabStrip.Next)
	}
	ghost := w.tabs["c.go"]
	if err := w.CloseFile(s.h, "c.go"); err != nil {
		t.Fatal(err)
	}
	s.click(s.at(w.lay.strips[0].tabStrip.Next.Piece), 1) // before the frame that drops c.go's tab
	s.typeText("typed ")
	s.settle()
	if w.cur == ghost && (w.tabs["c.go"] != ghost) {
		t.Fatalf("the arrow showed c.go, closed since the frame, and took the typing: shown %p, c.go's tab %p", w.cur, w.tabs["c.go"])
	}
	if w.cur.path == "c.go" && w.fileTab(ghost) != nil && w.tabs["c.go"] != ghost {
		t.Fatal("a closed tab is open again, outside the workspace's files")
	}
}

// SMALL (a tab unreachable, only where the ● glyph is wider than the
// check slot; the headless face has them equal). The strip decides "room for two" by the
// current tab's smallest width, but an unsaved tab's sign (●) is wider than
// the close cross (×) in most faces. With the current tab saved and the
// other unsaved, a width between the two leaves the strip in scroll mode
// with the other tab not shown and both arrows off: it cannot be reached
// by the arrows.
func TestZZRevTabs2UnsavedNeighbourWiderSign(t *testing.T) {
	m := func(s string) float32 {
		w := float32(0)
		for _, r := range s {
			w += 8
			if r == '●' {
				w += 10 // a filled circle is wider than a cross in most faces
			}
		}
		_ = utf8.RuneLen
		return w
	}
	for _, size := range []float32{10, 13, 24, 32} {
		th := view.Theme{Code: view.Theme{}.Code}
		th.Code.Size = size
		th = th.Resolve()
		tabs := []view.Tab{{Name: "main_handler.go"}, {Name: "util.go", Unsaved: true}}
		for x := float32(40); x <= 600; x++ {
			l := view.LayoutTabs(&th, x, tabs, 0, 0, true, m)
			shown := false
			for _, p := range l.Tabs {
				shown = shown || p.Of == 1
			}
			if !shown && l.Prev.W > 0 && !l.Next.On && !l.Prev.On {
				t.Fatalf("size %v width %v: util.go (unsaved) not shown, both arrows off: %s", size, x, fmt.Sprintf("%+v", l))
			}
		}
	}
}

// arrowTo presses the one-tab strip's arrow toward name (one step).
func (s *surface) arrowTo(next bool) {
	s.t.Helper()
	l := s.w.lay.strips[0].tabStrip
	a := l.Prev
	if next {
		a = l.Next
	}
	if !l.Switch || !a.On {
		s.t.Fatalf("no one-tab strip with that arrow on: %+v", l)
	}
	s.click(s.at(a.Piece), 1)
}

// SMALL (an arrow press that changes nothing while on). Pressing the right
// arrow of a one-tab strip quickly twice to go two tabs on: the second
// press arrives as a double-click and is dropped (pressTabs ignores every
// press after a click's first, which is meant for the close cross).
func TestZZRevTabs2ArrowQuickSecondPress(t *testing.T) {
	w, s := newTabs(t, "a.go", "b.go", "c.go")
	s.open("b.go")
	s.open("c.go")
	s.pressTab("a.go", false)
	s.narrowToSwitch()
	s.arrowTo(true)
	s.frame()
	if w.cur.path != "b.go" || !w.lay.strips[0].tabStrip.Next.On {
		t.Fatalf("one press: %s, next %+v", w.cur.path, w.lay.strips[0].tabStrip.Next)
	}
	s.click(s.at(w.lay.strips[0].tabStrip.Next.Piece), 2)
	s.frame()
	if w.cur.path != "c.go" {
		t.Fatalf("the second quick press on an arrow that was on did nothing: %s shown", w.cur.path)
	}
}
