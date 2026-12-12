package view

import (
	"fmt"
	"math"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
)

// Review of tf-reveal (one reveal rule for every jump): attacks past the
// builder's list. Each test names what a person sees when it fails.

// SMALL. A jump to a range taller than the view puts the range's top at
// the view's top (DECISIONS), but Jump leaves the caret at the range's end
// (Head = to), rows below the view: the caret the jump placed is off
// screen, and the first arrow or typed key throws the view down to it.
// Back to a long selection, item-to-file with a long selection and cmd-J to
// a long comment all take this path.
func TestZZRevrevJumpTallRangeLeavesCaretOffScreen(t *testing.T) {
	text, offs := jumpText(1000, plainLine)
	x := newHarness(t, text)
	x.ed.Jump(x.host, offs[300], offs[600])
	x.frame()
	head := x.ed.Selections().Main().Head
	top, bot, H, _ := x.ed.RowInView(head)
	if top < -0.5 || bot > H+0.5 {
		t.Fatalf("jump to lines 301..601: range top at the view's top, but the caret (line %d) is at %.1f..%.1f of a view %.1f high: off screen",
			x.ed.TextView().Text.OffsetToPoint(head).Line+1, top, bot, H)
	}
}

// SMALL. A sideways wheel (shift-wheel, a sideways trackpad swipe) between
// a jump and its frame takes the whole jump back (dropJump on any
// ScrollEvent), though it moved nothing up or down: the caret goes to line
// 601 and the view stays at the top, the target off screen.
func TestZZRevrevSidewaysWheelDropsAJump(t *testing.T) {
	text, offs := jumpText(1000, func(i int) string { return strings.Repeat("x", 300) + plainLine(i) })
	x := newHarness(t, text)
	x.ed.Jump(x.host, offs[600], offs[600])
	x.ed.Event(x.host, port.ScrollEvent{Delta: port.Point{X: 40}})
	x.frame()
	top, bot, H, _ := x.ed.RowInView(offs[600])
	if top < -0.5 || bot > H+0.5 {
		t.Fatalf("jump to line 601, then a sideways wheel of 40 px before the frame: target row at %.1f..%.1f of %.1f, off screen (scroll %.1f)", top, bot, H, x.ed.ScrollY())
	}
}

// Holds: two jumps before one frame, the last wins by the rule.
func TestZZRevrevTwoJumpsOneFrame(t *testing.T) {
	text, offs := jumpText(1000, plainLine)
	x := newHarness(t, text)
	x.ed.Jump(x.host, offs[600], offs[600])
	x.ed.Jump(x.host, offs[5], offs[5])
	x.frame()
	landed(t, x.ed, "far then on screen", offs[5], true, 0)
	x.ed.Jump(x.host, offs[5], offs[5])
	x.ed.Jump(x.host, offs[700], offs[700])
	x.frame()
	landed(t, x.ed, "on screen then far", offs[700], false, 0)
}

// Holds: a window resize between the jump and the frame: centred in the
// view the frame paints.
func TestZZRevrevResizeBetweenJumpAndFrame(t *testing.T) {
	text, offs := jumpText(1000, func(i int) string { return strings.Repeat(fmt.Sprintf("r%d ", i), 4+i%30) })
	x := newWrapHarness(t, text, 500, 400)
	x.ed.Jump(x.host, offs[600]+3, offs[600]+3)
	x.w, x.h = 220, 260
	x.frame()
	landed(t, x.ed, "resize after the jump", offs[600]+3, false, 0)
}

// Holds: no soft wrap, the target far to the right on a long line: after
// the jump the caret's column is in view sideways too.
func TestZZRevrevJumpSidewaysIntoLongLine(t *testing.T) {
	text, offs := jumpText(1000, func(i int) string {
		if i == 600 {
			return strings.Repeat("a", 900) + "TARGET"
		}
		return plainLine(i)
	})
	x := newHarness(t, text)
	off := offs[600] + 900
	x.ed.Jump(x.host, off, off)
	x.frame()
	landed(t, x.ed, "line 601 col 901", off, false, 0)
	_, _, cx := x.ed.caretPos(off)
	if vx := x.ed.viewX(cx); vx < x.ed.textLeft() || vx > testW {
		t.Fatalf("jump to column 901 of line 601: caret at x %.1f, text area %.1f..%d: off screen sideways", vx, x.ed.textLeft(), testW)
	}
}

// Holds (R84): a click right after a jump's frame lands on the row painted
// under the pointer, the target's line.
func TestZZRevrevClickRightAfterJump(t *testing.T) {
	text, offs := jumpText(1000, plainLine)
	x := newHarness(t, text)
	x.ed.Jump(x.host, offs[600], offs[600])
	x.frame()
	top, bot, _, _ := x.ed.RowInView(offs[600])
	p := port.Point{X: x.ed.textX() + 2*testCW, Y: (top + bot) / 2}
	x.ed.Event(x.host, port.PointerEvent{Kind: port.PointerPress, Pos: p, Clicks: 1})
	x.ed.Event(x.host, port.PointerEvent{Kind: port.PointerRelease, Pos: p})
	if l := x.ed.TextView().Text.OffsetToPoint(x.ed.Selections().Main().Head).Line; l != 600 {
		t.Fatalf("click on the target's row right after the jump: caret on line %d, want 601", l+1)
	}
	x.frame()
	if y := x.ed.ScrollY(); math.IsNaN(y) {
		t.Fatal("scroll NaN")
	}
}

// Holds: a wheel before the first frame, then a jump (dt open a.go:600
// arriving after the person scrolled the new tab): the jump is the later
// act and lands centred; the earlier wheel does not leak into a later frame.
func TestZZRevrevPreScrollThenJump(t *testing.T) {
	text, offs := jumpText(1000, plainLine)
	x := newUnframed(t, text, false)
	x.ed.Event(x.host, port.ScrollEvent{Delta: port.Point{Y: 63}})
	x.ed.Jump(x.host, offs[600], offs[600])
	x.frame()
	landed(t, x.ed, "wheel, then jump, before the first frame", offs[600], false, 0)
	y := x.ed.ScrollY()
	x.frame()
	if x.ed.ScrollY() != y {
		t.Fatalf("a second frame moved the view %.1f -> %.1f: the early wheel was applied again", y, x.ed.ScrollY())
	}
}

// List: a jump into the first excerpt, near the list's top, from far down.
// Centring wants the view's top above the list's start: the list must stop
// at its start (no blank band above the first item), target wholly in view.
func TestZZRevrevListJumpNearListTop(t *testing.T) {
	x, docs := longList(t)
	x.l.FocusItem(x.h, 30)
	x.frame()
	x.l.FocusItem(x.h, 1)
	ed := x.l.EditorOf(1)
	if ed == nil {
		t.Fatal("no editor for item 1")
	}
	off := offOfLine(docs[0], 5)
	ed.Jump(listHost{x.h}, off, off)
	x.frame()
	top, bot, ok := listRow(t, x, 1, off)
	if !ok || top < -0.5 || bot > x.H+0.5 {
		t.Fatalf("list: jump to item 1's first line: row %v at %.1f..%.1f of %.1f", ok, top, bot, x.H)
	}
	if v := x.l.vis[0]; v.top > 0.5 {
		t.Fatalf("list: jump near the list's top left a blank band of %.1f px above item %d", v.top, v.id)
	}
}

// List: Editor.Jump into an item above the view (the List's anchor below
// it): centred.
func TestZZRevrevListJumpAbove(t *testing.T) {
	x, docs := longList(t)
	x.l.FocusItem(x.h, 30)
	x.frame()
	x.l.FocusItem(x.h, 10)
	ed := x.l.EditorOf(10)
	if ed == nil {
		t.Fatal("no editor for item 10")
	}
	off := offOfLine(docs[9], 9)
	ed.Jump(listHost{x.h}, off, off)
	x.frame()
	listLanded(t, x, "list: jump into item 10 above the view", 10, off, false, nil)
}

// List: a sideways wheel between a jump and the frame (as in the editor).
func TestZZRevrevListSidewaysWheelDropsAJump(t *testing.T) {
	x, docs := longList(t)
	x.l.FocusItem(x.h, 30)
	x.frame()
	ed := x.l.EditorOf(30)
	off := offOfLine(docs[29], 9)
	x.l.FocusItem(x.h, 3)
	x.frame()
	x.l.FocusItem(x.h, 30)
	ed = x.l.EditorOf(30)
	if ed == nil {
		t.Fatal("no editor for item 30")
	}
	ed.Jump(listHost{x.h}, off, off)
	x.l.Event(x.h, port.ScrollEvent{Delta: port.Point{X: 40}})
	x.frame()
	top, bot, ok := listRow(t, x, 30, off)
	if !ok || top < -0.5 || bot > x.H+0.5 {
		t.Fatalf("list: jump into item 30, then a sideways wheel before the frame: row %v at %.1f..%.1f of %.1f", ok, top, bot, x.H)
	}
}

// A jump while a selection drag is held (a host's dt open, a find-next key
// under a held button): the frame shows the jump's target, and the next
// drag move does not snap the view back from it.
func TestZZRevrevJumpDuringDrag(t *testing.T) {
	text, offs := jumpText(1000, plainLine)
	x := newHarness(t, text)
	x.press(2, 1, 1, 0)
	x.dragTo(5, 3)
	x.ed.Jump(x.host, offs[600], offs[600])
	x.frame()
	landed(t, x.ed, "jump during a drag", offs[600], false, 0)
}

// List: a jump to the last line of the last excerpt, from the top: wholly
// in view (the list's end clamps the middle).
func TestZZRevrevListJumpNearListEnd(t *testing.T) {
	x, docs := longList(t)
	x.l.FocusItem(x.h, 40)
	x.frame()
	ed := x.l.EditorOf(40)
	if ed == nil {
		t.Fatal("no editor for item 40")
	}
	x.l.FocusItem(x.h, 1)
	x.frame()
	x.l.FocusItem(x.h, 40)
	off := offOfLine(docs[39], 14)
	ed.Jump(listHost{x.h}, off, off)
	x.frame()
	top, bot, ok := listRow(t, x, 40, off)
	if !ok || top < -0.5 || bot > x.H+0.5 {
		t.Fatalf("list: jump to the last excerpt's last line: row %v at %.1f..%.1f of %.1f", ok, top, bot, x.H)
	}
}

// An editor whose first frame comes at a provisional small size (a host
// pane laid out before its final size) and then at its real size: the
// jump's target stays in view.
func TestZZRevrevJumpThenGrowingFrames(t *testing.T) {
	text, offs := jumpText(1000, plainLine)
	x := newUnframed(t, text, false)
	x.ed.Jump(x.host, offs[600], offs[600])
	c := &recCanvas{}
	x.ed.Frame(x.host, port.FrameInfo{Size: port.Point{X: 200, Y: statusH + 30}, Scale: 2}, c, fakeShaper{W: testCW})
	x.frame()
	top, bot, H, _ := x.ed.RowInView(offs[600])
	if top < -0.5 || bot > H+0.5 {
		t.Fatalf("jump, a small first frame, then the real size: target at %.1f..%.1f of %.1f", top, bot, H)
	}
}
