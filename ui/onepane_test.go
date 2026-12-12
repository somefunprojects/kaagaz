package ui

import (
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
)

// R113: in one pane, one strip lists every tab of both sides.

func onePaneTabs(t *testing.T, files ...string) (*Workspace, *surface) {
	t.Helper()
	w, s := newTabs(t, files...)
	w.cfg.Layout = LayoutFile // embed's default: one side at a time
	s.settle()
	return w, s
}

// stripNames is the shown side's strip as the last frame laid it out.
func (s *surface) stripNames() string {
	sl := &s.w.lay.strips[s.w.kside]
	var out []string
	for i := range sl.tabsOf {
		out = append(out, sl.tabSpecs[i].Name)
	}
	return strings.Join(out, " ")
}

func (s *surface) pressStrip(name string, close bool) {
	s.t.Helper()
	sl := &s.w.lay.strips[s.w.kside]
	for _, p := range sl.tabStrip.Tabs {
		if sl.tabSpecs[p.Of].Name == name {
			at := p.Name
			if close {
				at = p.Close
			}
			s.click(port.Point{X: sl.tabs.Min.X + at.X + at.W/2, Y: sl.tabs.Min.Y + sl.tabs.Dy()/2}, 1)
			s.settle()
			return
		}
	}
	s.t.Fatalf("no tab %s in %q", name, s.stripNames())
}

func TestOnePaneStripListsBothSides(t *testing.T) {
	w, s := onePaneTabs(t, "a.go", "b.go")
	if got := s.stripNames(); got != "a.go Review" {
		t.Fatalf("one file with Review open: strip %q", got)
	}
	w.Run(s.h, CmdReviewPane)
	s.settle()
	if got := s.stripNames(); got != "a.go Review" {
		t.Fatalf("one pane on the review: strip %q", got)
	}
	s.pressStrip("a.go", false)
	if w.sides[w.kside].cur.kind != kindFile || w.cur.path != "a.go" {
		t.Fatal("a press on a.go did not show it")
	}
	s.open("b.go")
	if got := s.stripNames(); got != "a.go b.go Review" {
		t.Fatalf("files then Review: %q", got)
	}
	s.pressStrip("Review", false)
	if !w.reviewShown() {
		t.Fatal("a press on Review did not show it")
	}
	// the step keys walk the strip's order, across sides
	w.Run(s.h, CmdTabNext)
	s.settle()
	if w.sides[w.kside].cur.kind != kindFile || w.cur.path != "a.go" {
		t.Fatalf("next from Review: %v", w.Focus())
	}
	w.Run(s.h, CmdTabPrevious)
	s.settle()
	if !w.reviewShown() {
		t.Fatal("previous from a.go is not Review")
	}
	// an unsaved file's close from the strip is refused, as in its own side
	s.pressStrip("a.go", false)
	s.typeText("x")
	s.pressStrip("Review", false)
	s.pressStrip("a.go", true)
	if w.tabs["a.go"] == nil {
		t.Fatal("the unsaved a.go closed from the one-pane strip")
	}
}

// Two sides on screen: each keeps its own strip (unchanged).
func TestOnePaneTwoSidesUnchanged(t *testing.T) {
	w, s := newTabs(t, "a.go", "b.go")
	s.open("b.go")
	w.Run(s.h, CmdReviewPane)
	s.settle()
	if w.lay.onePane {
		t.Skip("the test window is one pane")
	}
	if got := len(w.lay.strips[w.whereIs(w.reviewTab())].tabsOf); got > 1 {
		t.Fatalf("the review's side has a strip of %d", got)
	}
}

// The empty state's placeholder is never a tab of the strip.
func TestOnePaneNoPlaceholder(t *testing.T) {
	w, s := emptySurface(t, onePane)
	w.Run(s.h, CmdReviewPane)
	s.settle()
	if got := s.stripNames(); got != "" || len(w.paneTabs()) != 1 {
		t.Fatalf("strip over the review with no file: %q, tabs %d", got, len(w.paneTabs()))
	}
}

// One file, the review closed, one pane: the Review cap is the one way to
// the review, so a narrow header drops the counters before it (the name
// and the crumbs still come first).
func TestOnePaneCapLastToGo(t *testing.T) {
	w, s := onePaneTabs(t, "a.go")
	w.Run(s.h, CmdReviewPane)
	s.settle()
	w.Run(s.h, CmdTabClose)
	s.settle()
	for _, x := range []float32{600, 300} {
		s.size.X = x
		s.settle()
		if l := w.lay.fileHeads[w.kside]; l.Button.W == 0 && l.Help.W > 0 {
			t.Fatalf("at %v the Review cap gave way: counters %d", x, len(l.Counters))
		}
	}
}
