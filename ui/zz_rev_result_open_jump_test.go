package ui

import (
	"fmt"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
)

// BIG: a hit in a wrapped Markdown file (Wrap and Prose on by default) that is
// already wholly in view — even 5+ rows inside the bottom edge, where editor's
// SelectRange did not scroll — scrolls the view when opened from a results tab
// (enter or head click/double-click).
//
// Cause: mbEnterAt now calls Editor.Jump -> view/wrap.go jumpTo, which reads
// y := usableView(...) BEFORE jumpSpan calls measureUp(from, H) and never
// refreshes y after measureUp expands unmeasured wrapped paragraphs above the
// scroll anchor. JumpScroll compares the shifted top/bot against stale y,
// treats the in-view hit as off-screen below, and jumps ~25 lines down.
func TestZZRevResultOpenWrappedAlreadyInViewDoesNotScroll(t *testing.T) {
	var b strings.Builder
	b.WriteString("# Guide\n\n")
	for i := 3; i <= 300; i++ {
		if i < 180 {
			fmt.Fprintf(&b, "Paragraph %d: %s end%d.\n", i, strings.Repeat("ordinary prose words ", 45), i)
		} else {
			fmt.Fprintf(&b, "Short line %d in view.\n", i)
		}
	}
	mdSrc := b.String()

	for _, how := range []string{"enter", "double-click on the head"} {
		t.Run(how, func(t *testing.T) {
			fs := resultFiles()
			fs["docs/guide.md"] = mdSrc
			r := newDefRigOf(t, fs)
			if err := r.w.Open(r.h, "docs/guide.md", nil); err != nil {
				t.Fatal(err)
			}
			r.until("guide.md", func() bool { r.frame(); return r.w.cur != nil && r.w.cur.path == "docs/guide.md" })
			for range 3 {
				r.frame()
			}
			ed := r.w.cur.ed
			tx := ed.TextView().Text

			// Scroll down via a plain scrollbar-lane click (pure user gesture;
			// leaves wrapped paragraphs above the viewport unmeasured).
			body := r.w.bodyOf(paneLeft)
			lanePt := port.Point{X: body.Max.X - 10, Y: body.Min.Y + (body.Max.Y-body.Min.Y)*0.76}
			if r.w.onDivider(lanePt) || !ed.InLane(port.Point{X: lanePt.X - body.Min.X, Y: lanePt.Y - body.Min.Y}) {
				t.Fatalf("setup: scrollbar point %v not in lane", lanePt)
			}
			r.w.Event(r.h, port.PointerEvent{Kind: port.PointerPress, Button: port.ButtonPrimary, Clicks: 1, Pos: lanePt})
			r.w.Event(r.h, port.PointerEvent{Kind: port.PointerRelease, Button: port.ButtonPrimary, Pos: lanePt})
			r.frame()
			r.frame()

			_, rows := ed.PaintedRows()
			if len(rows) < 12 || rows[0].Line < 150 {
				t.Fatalf("setup: scrollbar click landed at line %d (%d rows)", rows[0].Line+1, len(rows))
			}
			firstBefore := rows[0].Line
			lastBefore := rows[len(rows)-1].Line
			// Pick a line wholly in view, 6 rows above the bottom edge (clear of
			// both edges and even outside SelectRange's 3-line keyMargin).
			targetLine := rows[len(rows)-7].Line
			targetOff := tx.LineStart(targetLine)
			top, bot, H, ok := ed.RowInView(targetOff)
			if !ok || top < 0 || bot > H {
				t.Fatalf("setup: line %d not wholly in view (%.1f..%.1f of %.1f)", targetLine+1, top, bot, H)
			}
			topBefore := ed.TopLine()

			r.showHits(refLine("a.go", 3), refLine("docs/guide.md", targetLine+1))
			id := mbID(t, r, "file|docs/guide.md")
			if how == "enter" {
				if !r.w.mbEnter(r.h, r.w.listResults(), id) {
					t.Fatal("mbEnter failed")
				}
			} else {
				p := mbHeadPoint(t, r, id)
				for _, n := range []int{1, 2} {
					r.w.Event(r.h, port.PointerEvent{Kind: port.PointerPress, Pos: p, Clicks: n})
					r.w.Event(r.h, port.PointerEvent{Kind: port.PointerRelease, Pos: p})
				}
			}
			r.settle()
			for range 3 {
				r.frame()
			}
			_, rowsAfter := ed.PaintedRows()
			if ed.TopLine() != topBefore || rowsAfter[0].Line != firstBefore {
				t.Fatalf("already-in-view markdown hit on line %d (%.1f..%.1f of %.1f, painted %d..%d) moved the view: topLine %d -> %d (painted %d..%d)",
					targetLine+1, top, bot, H, firstBefore+1, lastBefore+1,
					topBefore+1, ed.TopLine()+1, rowsAfter[0].Line+1, rowsAfter[len(rowsAfter)-1].Line+1)
			}
		})
	}
}
