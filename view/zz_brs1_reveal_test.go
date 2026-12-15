package view

import (
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/buffer"
)

func longWrappedMarkdown(lines, wordsPerLine int) string {
	long := strings.Repeat("word ", wordsPerLine)
	var b strings.Builder
	for range lines {
		b.WriteString(long + "\n")
	}
	return b.String()
}

// BIG: When wrapped rows between the first scroll and the box take more than
// 4 settle passes (> 4 screens), Frame stops at i==4 with e.boxReveal still
// set and never calls h.Invalidate(). On an event-driven host (and in ui where
// focus moved to the off-screen composer box so neither editor blinks), no next
// frame is ever painted and the box remains off-screen.
func TestZZBRS1_WrappedRevealRequestsNextFrame(t *testing.T) {
	x := newHarness(t, longWrappedMarkdown(400, 120))
	x.ed.Wrap = true
	// Unfocus the editor, as in ui when focus moves into the comment composer.
	x.ed.Event(x.host, port.FocusEvent{Focused: false})
	x.frame()
	H := x.ed.viewH()

	const line = 300
	setBoxes(x, nil, testBox{"c", line, 63})
	x.ed.RevealBox("c")

	// Drive frames the way a real host does: paint one frame for the reveal
	// request, then continue ONLY if the frame requested another via Invalidate.
	for step := range 30 {
		before := x.host.invalidations
		x.frame()
		if x.host.invalidations == before {
			break
		}
		_ = step
	}

	r, ok := x.ed.BoxRect("c")
	if !ok || r.Max.Y > H+0.5 || r.Min.Y < -0.5 {
		t.Fatalf("after host-driven frames came to rest (invalidations=%d, boxReveal=%q), box is at %v (painted=%v) in view height %v",
			x.host.invalidations, x.ed.boxReveal, r, ok, H)
	}
}

// BIG: In a Go file with the sticky header active, revealing a tall box
// (height > viewH - 2*lineH, e.g. 19 rows in a 20-row view, or an 84px comment
// box in a 5-row view) under a line whose (top - rh - lineH) has no sticky band
// (such as the first body line of a func, a func header, or a top-level line)
// never satisfies ny == y in place(false), so e.boxReveal is never cleared.
// Every subsequent scroll by the person is undone on the next frame forever.
func TestZZBRS1_StickyTallBoxNeverClearsAndUndoesScroll(t *testing.T) {
	x := newSticky(t, stickySrc())
	const line = lnF + 1 // first line inside func F: line above is func F header, where bandAt == -1
	setBoxes(x, nil, testBox{"c", line, 19 * 21})
	x.frame()

	x.ed.RevealBox("c")
	x.frame()
	x.frame()

	yRevealed := x.ed.ScrollY()
	// Person scrolls up away from the box.
	x.ed.Event(x.host, port.ScrollEvent{Pos: port.Point{X: 100, Y: 100}, Delta: port.Point{Y: -5 * x.ed.lineH}})
	yAfterWheel := x.ed.ScrollY()
	if yAfterWheel >= yRevealed-float64(x.ed.lineH) {
		t.Fatalf("premise: wheel scroll did not move up (was %v, now %v)", yRevealed, yAfterWheel)
	}
	x.frame()
	if got := x.ed.ScrollY(); got > yAfterWheel+0.5 {
		t.Fatalf("sticky tall box never cleared boxReveal (%q): wheel scroll to %v was undone back to %v",
			x.ed.boxReveal, yAfterWheel, got)
	}
}

// BIG: A wheel scroll after Frame 1 (when Frame 1 already knew the box's place
// and scrolled, but did not finish in 4 settle passes) is undone on Frame 2
// because ScrolledVertically does not clear e.boxReveal. Before this commit
// Frame 1 cleared e.boxReveal so scrolls after Frame 1 were kept.
func TestZZBRS1_WheelScrollAfterFirstFrameNotUndone(t *testing.T) {
	x := newHarness(t, longWrappedMarkdown(400, 120))
	x.ed.Wrap = true
	x.frame()

	const line = 300
	setBoxes(x, nil, testBox{"c", line, 63})
	x.ed.RevealBox("c")
	x.frame() // Frame 1: boxSpan("c") is ok, scrolls 4 times, not yet at line 300

	y1 := x.ed.ScrollY()
	x.ed.Event(x.host, port.ScrollEvent{Pos: port.Point{X: 100, Y: 100}, Delta: port.Point{Y: -10 * x.ed.lineH}})
	yAfterWheel := x.ed.ScrollY()
	if yAfterWheel >= y1-float64(x.ed.lineH) {
		t.Fatalf("premise: wheel scroll did not move up (y1=%v, after=%v)", y1, yAfterWheel)
	}

	x.frame()
	if got := x.ed.ScrollY(); got > yAfterWheel+0.5 {
		t.Fatalf("wheel scroll to %v after Frame 1 was undone to %v (boxReveal=%q)", yAfterWheel, got, x.ed.boxReveal)
	}
}

// BIG: Dragging the scrollbar thumb after Frame 1 (while e.boxReveal is still
// alive across frames) is undone on the next frame — even while the thumb is
// still held — because lanePointer's ScrolledVertically does not clear
// e.boxReveal and showBox ignores e.grip.on.
func TestZZBRS1_ScrollbarDragAfterFirstFrameNotUndone(t *testing.T) {
	x := newHarness(t, longWrappedMarkdown(400, 120))
	x.ed.Wrap = true
	x.frame()

	const line = 300
	setBoxes(x, nil, testBox{"c", line, 63})
	x.ed.RevealBox("c")
	x.frame()

	// Press and drag the scrollbar thumb to the top of the lane.
	laneX := float32(testW) - 2
	x.ed.Event(x.host, port.PointerEvent{Kind: port.PointerPress, Button: port.ButtonPrimary, Pos: port.Point{X: laneX, Y: 4}})
	x.ed.Event(x.host, port.PointerEvent{Kind: port.PointerDrag, Button: port.ButtonPrimary, Pos: port.Point{X: laneX, Y: 2}})
	yAfterDrag := x.ed.ScrollY()
	if yAfterDrag > 5*float64(x.ed.lineH) {
		t.Fatalf("premise: scrollbar drag to top did not reach near 0 (at %v)", yAfterDrag)
	}

	x.frame()
	if got := x.ed.ScrollY(); got > yAfterDrag+float64(x.ed.lineH) {
		t.Fatalf("scrollbar thumb drag to %v was undone to %v while thumb held (boxReveal=%q)", yAfterDrag, got, x.ed.boxReveal)
	}
}

// BIG: When PageUp or Jump runs while e.boxReveal is set (e.g. same frame, or
// after Frame 1 in a wrapped file), Frame's 4-iteration loop ping-pongs 4 times
// between showBox and settle (because e.needReveal is cleared only after the
// loop), leaves e.boxReveal alive, and then Frame 2 yanks the view back to the
// box, undoing the person's PageUp/Jump. Before this commit Frame 1 cleared
// e.boxReveal so Frame 2 stayed where the person jumped.
func TestZZBRS1_PageUpOrJumpUndoneOnSecondFrame(t *testing.T) {
	x := newHarness(t, numbered(200))
	const line = 120
	setBoxes(x, nil, testBox{"c", line, 63})
	x.frame()

	// Reveal box on line 120, then before it settles the person jumps to line 0.
	x.ed.RevealBox("c")
	x.ed.Jump(x.host, 0, 0)
	x.frame() // Frame 1: ping-pongs 4 times, paints line 0, leaves boxReveal=="c"
	yFrame1 := x.ed.ScrollY()
	if yFrame1 != 0 {
		t.Fatalf("premise: Jump(0,0) did not land at 0 on Frame 1 (at %v)", yFrame1)
	}
	x.frame() // Frame 2: needReveal is now false, so stale boxReveal yanks to line 120!
	if got := x.ed.ScrollY(); got != 0 {
		t.Fatalf("Jump(0,0) stayed at %v on Frame 1, then stale boxReveal yanked to %v on Frame 2", yFrame1, got)
	}
}

// BIG: A box with Above: true on line 0 (used for comments on removed lines at
// the top of a file) has top==0, so top-hs.RowHeight(0) < 0. At scroll 0,
// place(false) returns ny == -rowH != y (0), and setScrollU(-rowH) clamps back
// to 0. Even though the box is already wholly in view, e.boxReveal is never
// cleared and any later scroll down by the person is snapped back to 0 forever.
func TestZZBRS1_AboveBoxOnLine0NeverClearsAndUndoesScroll(t *testing.T) {
	x := newHarness(t, numbered(100))
	x.ed.Boxes = func(snap *buffer.Snapshot, width float32) []Box {
		return []Box{{Key: "c", At: 0, Above: true, Height: 63}}
	}
	x.frame()

	x.ed.RevealBox("c")
	x.frame()
	if r, ok := x.ed.BoxRect("c"); !ok || r.Min.Y < 0 || r.Max.Y > x.ed.viewH() {
		t.Fatalf("premise: Above box on line 0 should be wholly in view at scroll 0, got %v (ok=%v)", r, ok)
	}

	// Person scrolls down away from line 0.
	x.ed.Event(x.host, port.ScrollEvent{Pos: port.Point{X: 100, Y: 100}, Delta: port.Point{Y: 10 * x.ed.lineH}})
	yAfterWheel := x.ed.ScrollY()
	if yAfterWheel < 5*float64(x.ed.lineH) {
		t.Fatalf("premise: wheel scroll did not move down (at %v)", yAfterWheel)
	}

	x.frame()
	if got := x.ed.ScrollY(); got < yAfterWheel-0.5 {
		t.Fatalf("Above box on line 0 never cleared boxReveal (%q): wheel scroll to %v was snapped back to %v",
			x.ed.boxReveal, yAfterWheel, got)
	}
}

// BIG: If a box is removed from Editor.Boxes after Frame 1 did not settle (e.g.
// comment box closed by Escape or its line deleted), showBox sees !ok and never
// clears e.boxReveal. Later, if a box with that key is merely opened without
// RevealBox (R33: opening a box must not scroll), the stale ask jumps to it.
func TestZZBRS1_RemovedBoxStaleAskJumpsWhenReopened(t *testing.T) {
	x := newHarness(t, longWrappedMarkdown(400, 120))
	x.ed.Wrap = true
	x.frame()

	show := true
	const line = 300
	x.ed.Boxes = func(snap *buffer.Snapshot, width float32) []Box {
		if !show {
			return nil
		}
		return []Box{{Key: "c", At: snap.Text().LineStart(line), Height: 63}}
	}
	x.ed.RevealBox("c")
	x.frame() // Frame 1: boxSpan("c") is ok, 4 settles not enough -> boxReveal stays "c"

	// Box is closed/removed, person scrolls back to line 0.
	show = false
	x.frame()
	x.ed.Event(x.host, port.ScrollEvent{Pos: port.Point{X: 100, Y: 100}, Delta: port.Point{Y: -1e6}})
	x.frame()
	if y := x.ed.ScrollY(); y != 0 {
		t.Fatalf("premise: expected scroll at 0, got %v", y)
	}

	// Much later, box "c" is merely opened (no RevealBox call).
	show = true
	x.frame()
	if got := x.ed.ScrollY(); got != 0 {
		t.Fatalf("stale boxReveal jumped from 0 to %v when box was reopened without RevealBox", got)
	}
}

// BIG: Pressing PageUp after Frame 1 (while e.boxReveal is still alive across
// frames) ping-pongs 4 times with showBox during the PageUp frame (because
// e.needReveal is cleared only after the loop) and is then undone on the next
// frame when stale e.boxReveal takes over.
func TestZZBRS1_PageUpAfterFirstFrameNotUndone(t *testing.T) {
	x := newHarness(t, longWrappedMarkdown(400, 120))
	x.ed.Wrap = true
	x.frame()

	const line = 300
	setBoxes(x, nil, testBox{"c", line, 63})
	x.ed.RevealBox("c")
	x.frame() // Frame 1: knows box, scrolls 4 times, not yet at line 300

	// Put caret near the middle of the document and press PageUp.
	off := x.ed.text.LineStart(200)
	x.ed.SelectRange(x.host, off, off)
	x.do("cursor.pageUp")
	x.frame() // Frame after PageUp: settle() wins on this frame, boxReveal stays alive
	yAfterPageUp := x.ed.ScrollY()

	x.frame() // Next frame: stale boxReveal yanks away from PageUp!
	if got := x.ed.ScrollY(); got > yAfterPageUp+float64(x.ed.lineH) {
		t.Fatalf("PageUp landed at %v, then stale boxReveal (%q) yanked to %v on the next frame",
			yAfterPageUp, x.ed.boxReveal, got)
	}
}
