package ui

import (
	"testing"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/view"
)

// On the right side of LayoutSplit (review pane and results lists), onDivider
// claims the first w.th.Space.Unit pixels of the pane body. That overlaps the
// left ~40% of ▲/▼'s half-cell (and the left wing of the ▲/▼ chevron itself).
// Hovering there lights ▲ hot and puts its expand hint in the strip, yet the
// cursor stays an arrow and clicking drags the split instead of expanding.
func TestZZXC2DividerGripStealsExpandControl(t *testing.T) {
	check := func(t *testing.T, name string, open func() (*Loop, *surface, *view.List, port.Rect)) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			l, s, lst, body := open()
			w := l.W
			it := xcItemOf(t, lst, body)
			if _, ok := xcAt(lst, body, it.id, true); !ok {
				t.Fatal("premise: no ▲")
			}
			shown := func() (int, int) {
				t.Helper()
				ed := lst.EditorOf(it.id)
				if ed == nil {
					t.Fatal("premise: no editor")
				}
				f, last, ok := ed.Shown()
				if !ok {
					t.Fatal("premise: no window")
				}
				return f + 1, last + 1
			}
			before, _ := shown()

			// Inside the left half-cell [0, expandHalf) and inside the painted
			// ▲ glyph's left wing, yet within the divider's first Unit on paneRight.
			pt := port.Point{X: body.Min.X + 2, Y: it.y0 + 5}
			if _, lines := lst.EditorOf(it.id).PaintedRows(); pt.X-body.Min.X >= lines[0].RowH/2 {
				t.Fatalf("premise: %v not inside left half-cell", pt)
			}

			move(s, pt)
			hints := w.Hints()
			hotHint := len(hints) > 0 && hints[0] == w.keyHint(CmdExcerptAbove)+" "+commandTitle(CmdExcerptAbove)+" · "+itoa(it.first)+" more"
			shape := w.shapeAt(pt)

			click(s, pt)
			s.frame()
			after, _ := shown()

			if after >= before {
				t.Fatalf("click at %v (left half-cell, body.Min.X+2; hotHint=%v, hints=%q, cursor=%v) did not expand (line %d -> %d)",
					pt, hotHint, hints, shape, before, after)
			}
			if shape != port.CursorPointer {
				t.Fatalf("cursor at %v on ▲ is %v, want CursorPointer", pt, shape)
			}
		})
	}

	check(t, "review", func() (*Loop, *surface, *view.List, port.Rect) {
		l, s := xcLoop(t, 40, 20)
		return l, s, l.W.ReviewList(), reviewBody(l.W)
	})

	check(t, "results", func() (*Loop, *surface, *view.List, port.Rect) {
		base, _ := xcFile(60, 0)
		l, s := chgLoop(t, map[string]string{"demo.go": base}, map[string]string{"demo.go": base}, "demo.go")
		if err := l.W.OpenMultibuffer(s.h, []string{"demo.go:25-27"}); err != nil {
			t.Fatal(err)
		}
		s.settle()
		return l, s, l.W.MultibufferList(), l.W.bodyOf(l.W.listSide())
	})
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var buf [16]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	return string(buf[i:])
}
