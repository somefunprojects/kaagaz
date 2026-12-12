package ui

// rev-calib, promise 3: a landing ends the press held, whichever box it is
// held in (DECISIONS, "A jump ends the click that asked").

import (
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/comments"
	"github.com/somefunprojects/kaagaz/port"
)

// BIG, new (passes on editor b641004): endPress clears w.capture for the
// comment box too, but cancels only the file's and the list's gesture, so
// the release never reaches the box (ui/workspace.go, endPress).
func TestZZRevcalibLandingLeavesNoGestureInTheCommentBox(t *testing.T) {
	for _, land := range []bool{false, true} {
		name := map[bool]string{false: "control, no landing", true: "landing in the same file"}[land]
		t.Run(name, func(t *testing.T) {
			r := newDefRig(t)
			w := r.w
			body := strings.Repeat("a line of the draft\n", 40) + "end"
			text := w.cur.doc.Buf.Snapshot().Text()
			z := text.LineEnd(0)
			v, err := w.cfg.Book.Add("a.go", comments.Selection{Rev: uint64(w.cur.doc.Buf.Snapshot().Rev()), Start: 0, End: z, Quote: text.Slice(0, z).String()}, body, comments.Human)
			if err != nil {
				t.Fatal(err)
			}
			w.bookChanged()
			r.frame()
			a := r.click("Helper")
			w.openDraft(r.h, v.ID, 0, -1) // a press on the draft's box: no key (R72)
			r.frame()
			r.frame()
			if w.comp == nil || !visible(w.lay.compBox) {
				t.Fatal("setup: no comment box")
			}
			b := w.lay.comp
			p := port.Point{X: b.Min.X + 60, Y: b.Max.Y - 12}
			w.Event(r.h, port.PointerEvent{Kind: port.PointerPress, Pos: p, Clicks: 1})
			if w.capture != paneComposer {
				t.Fatalf("setup: the press went to %v", w.capture)
			}
			p.Y = b.Min.Y - 4 // held at the box's top edge
			w.Event(r.h, port.PointerEvent{Kind: port.PointerDrag, Pos: p})
			if land {
				a.answer <- defAt("a.go")
				r.settle()
				if w.Message() != "definition of Helper: a.go:3" {
					t.Fatalf("setup: not landed: %q", w.Message())
				}
				if w.comp == nil {
					return // the landing parked the box: no gesture is left in it
				}
			}
			w.Event(r.h, port.PointerEvent{Kind: port.PointerRelease, Pos: p})
			before := w.comp.ed.Selections().Main()
			now := time.Now()
			for i := range 8 {
				w.Frame(r.h, port.FrameInfo{Now: now.Add(time.Duration(i+1) * 100 * time.Millisecond), Size: r.size, Scale: 2}, r.c, testShaper{W: 8})
			}
			if got := w.comp.ed.Selections().Main(); got != before {
				t.Fatalf("after the release, frames alone went on selecting in the box: %v, was %v", got, before)
			}
		})
	}
}
