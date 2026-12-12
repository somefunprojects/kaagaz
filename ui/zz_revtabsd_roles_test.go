package ui

import (
	"testing"

	"github.com/somefunprojects/kaagaz/port"
)

// rev-tabs-d: the roles over the sides, attacked. A role is "the file" or
// "the list"; a side is a place on the screen. Where code passes one for
// the other, a prompt, a box or a key lands in the wrong side.

// One comment box, in the view the key came from (promise 6): a box open
// in the second view of a.go; cmd-alt-\ gives the keys to the first view
// of the same file. The box must not be painted in the first view (it is
// parked, or stays where it was opened); never two views claim it.
func TestRevTabsDBoxStaysInItsView(t *testing.T) {
	w, s, _ := newSearch(t)
	s.size = port.Point{X: 1800, Y: 1000}
	s.frame()
	s.key("cmd-\\") // a.go in both sides, keys in the second
	vs := views(w, "a.go")
	if vs[0] == nil || vs[1] == nil || w.kside != paneRight {
		t.Fatal("setup: two views")
	}
	vs[1].SelectRange(s.h, 2, 2)
	s.frame()
	w.Run(s.h, CmdComment)
	if w.comp == nil {
		t.Fatalf("no box: %q", w.Message())
	}
	s.typeText("words")
	s.frame()
	right := w.lay.body[paneRight]
	if w.lay.compBox.Dy() <= 0 || w.lay.compBox.Min.X < right.Min.X {
		t.Fatalf("setup: the box is not in the second view: %v (second side %v)", w.lay.compBox, right)
	}
	s.key("cmd-alt-\\") // the keys to the first side: the other view of a.go
	s.frame()
	if w.comp != nil && w.lay.compBox.Dy() > 0 && w.lay.compBox.Max.X <= right.Min.X {
		t.Fatalf("the box moved into the other view (first side) without a key there: box %v, first side %v", w.lay.compBox, w.lay.body[paneLeft])
	}
	if w.comp == nil && w.Summary().Drafts != 1 {
		t.Fatalf("the box's words were lost: %+v", w.Summary())
	}
}

// R84 cause 11 per view: an agent's edit lands in lines both views show;
// a press on the side without the keys (no frame since) then cmd-K there
// refuses: that view has not painted the lines as they are.
func TestRevTabsDAgentEditThenPressOnPassiveView(t *testing.T) {
	w, s, _ := newSearch(t)
	s.size = port.Point{X: 1800, Y: 1000}
	s.frame()
	s.key("cmd-\\")
	vs := views(w, "a.go")
	s.frame()
	agentTypes(t, w.tabs["a.go"].doc, "agent ")
	s.click(port.Point{X: w.lay.body[paneLeft].Min.X + 300, Y: w.lay.body[paneLeft].Min.Y + 5}, 1)
	if w.kside != paneLeft || w.cur.ed != vs[0] {
		t.Fatalf("setup: the press did not give the first view the keys")
	}
	w.Run(s.h, CmdComment)
	if w.comp != nil {
		t.Fatalf("cmd-K on lines the agent changed, not painted in this view: a box on %q", w.comp.sel.Quote)
	}
}

// Moving the tab whose comment box is open (ctrl-cmd-right from the box):
// the box is in a.go's view wherever it goes, or kept as a draft; never
// painted over a side that does not show a.go, never its words lost.
func TestRevTabsDMoveWithBoxOpen(t *testing.T) {
	w, s, _ := newSearch(t)
	s.size = port.Point{X: 1800, Y: 1000}
	s.frame()
	s.open("b.go")
	s.key("cmd-shift-[") // a.go
	w.cur.ed.SelectRange(s.h, 2, 2)
	s.frame()
	w.Run(s.h, CmdComment)
	if w.comp == nil {
		t.Fatalf("no box: %q", w.Message())
	}
	s.typeText("moving words")
	s.key("ctrl-cmd-right")
	s.frame()
	if w.comp != nil {
		box := w.lay.compBox
		at := w.whereIs(w.fileTab(w.comp.tab))
		if box.Dy() > 0 && (w.sides[at].cur.file != w.comp.tab || box.Min.X < w.lay.body[at].Min.X || box.Max.X > w.lay.body[at].Max.X) {
			t.Fatalf("the box is over a side that does not show its file: box %v; %q | %q", box, sideTitles(w, paneLeft), sideTitles(w, paneRight))
		}
	} else if w.Summary().Drafts != 1 {
		t.Fatalf("the box's words lost: %+v", w.Summary())
	}
}

// Focus and CaretIn with a file in both sides: one caret, in the view with
// the keys; after a press on the other view, there.
func TestRevTabsDOneCaretTwoViews(t *testing.T) {
	w, s, _ := newSearch(t)
	s.size = port.Point{X: 1800, Y: 1000}
	s.frame()
	s.key("cmd-\\")
	vs := views(w, "a.go")
	s.frame()
	if w.Focus() != "file" || w.CaretIn() != "file" || !vs[1].Focused() || vs[0].Focused() {
		t.Fatalf("split: focus %q caret %q, focused %v %v", w.Focus(), w.CaretIn(), vs[0].Focused(), vs[1].Focused())
	}
	s.click(port.Point{X: w.lay.body[paneLeft].Min.X + 300, Y: w.lay.body[paneLeft].Min.Y + 5}, 1)
	s.frame()
	if w.Focus() != "file" || w.CaretIn() != "file" || !vs[0].Focused() || vs[1].Focused() {
		t.Fatalf("pressed the first: focus %q caret %q, focused %v %v", w.Focus(), w.CaretIn(), vs[0].Focused(), vs[1].Focused())
	}
}

// Promise 4: the review closed as the only tab of the first side; that side
// goes and the second takes its place. cmd-alt-R must not reopen it in the
// files' side as if that were its side: its side is gone, so the second side.
func TestRevTabsDReviewReopensSecondWhenItsFirstSideWent(t *testing.T) {
	w, s, _ := newSearch(t)
	s.size = port.Point{X: 1800, Y: 1000}
	s.frame()
	s.open("b.go")
	s.key("cmd-alt-R")
	s.key("ctrl-cmd-left") // one side: a.go b.go Review
	s.key("cmd-shift-[")   // b.go
	s.key("ctrl-cmd-right")
	s.key("cmd-alt-\\")
	s.key("cmd-shift-[") // a.go
	if w.cur.path != "a.go" {
		t.Fatalf("setup: shown %s (%q | %q)", w.cur.path, sideTitles(w, paneLeft), sideTitles(w, paneRight))
	}
	s.key("ctrl-cmd-right")
	if got := sideTitles(w, paneLeft); got != "Review" {
		t.Fatalf("setup: %q | %q", got, sideTitles(w, paneRight))
	}
	s.key("cmd-alt-R")
	s.key("cmd-W") // the review closes; its side goes
	if w.twoSides() || sideTitles(w, paneLeft) != "b.go a.go" {
		t.Fatalf("after close: %q | %q", sideTitles(w, paneLeft), sideTitles(w, paneRight))
	}
	s.key("cmd-alt-R")
	if v := w.reviewTab(); v == nil || w.whereIs(v) != paneRight || !w.twoSides() {
		t.Fatalf("cmd-alt-R with its side gone: %q | %q", sideTitles(w, paneLeft), sideTitles(w, paneRight))
	}
}
