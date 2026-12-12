package ui

import (
	"testing"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/view"
	"github.com/somefunprojects/kaagaz/wire"
)

// A press ends where its jump lands, and where its file leaves the pane:
// what the hand does next never extends a selection from it.
func TestJumpEndsThePress(t *testing.T) {
	drag := func(r *defRig) {
		f := r.w.fileRect()
		p := port.Point{X: f.Min.X + 140, Y: f.Min.Y + 150}
		r.w.Event(r.h, port.PointerEvent{Kind: port.PointerDrag, Pos: p})
		r.w.Event(r.h, port.PointerEvent{Kind: port.PointerRelease, Pos: p})
		r.frame()
	}
	t.Run("a jump in its own file", func(t *testing.T) {
		r := newDefRig(t)
		p := r.point("Helper")
		r.w.Event(r.h, port.PointerEvent{Kind: port.PointerPress, Pos: p, Mods: port.ModCmd, Clicks: 1})
		(<-r.asked).answer <- defAt("a.go")
		r.settle()
		drag(r)
		if got := r.selected(); got != "A" {
			t.Fatalf("the press dragged %q after the jump", got)
		}
	})
	t.Run("the comment button's press, the file switched", func(t *testing.T) {
		r := newDefRig(t)
		f, at := r.w.fileRect(), r.point("Helper")
		a := r.w.cur.ed
		commented, on := 0, a.OnComment // a box opened for a file that is leaving is parked at once: count the calls
		a.OnComment = func(h port.Host, tv view.TextView, from, to int) {
			commented++
			on(h, tv, from, to)
		}
		r.w.Event(r.h, port.PointerEvent{Kind: port.PointerMove, Pos: at})
		r.frame()
		_, btn, _, ok := a.CommentButton()
		if !ok {
			t.Fatal("setup: no comment button under the pointer")
		}
		r.w.Event(r.h, port.PointerEvent{Kind: port.PointerPress, Pos: port.Point{X: f.Min.X + btn.X, Y: f.Min.Y + btn.Y}, Clicks: 1})
		if err := r.w.Open(r.h, "d.go", nil); err != nil {
			t.Fatal(err)
		}
		r.until("d.go", func() bool { r.frame(); return r.w.cur.path == "d.go" })
		drag(r)
		if r.w.comp != nil || r.w.cur.ed.Selections().Main().Head != r.w.cur.ed.Selections().Main().Anchor {
			t.Fatal("a press on another file's comment button did something in this one")
		}
		r.w.show(r.w.tabs["a.go"])
		r.frame()
		before := a.Selections().Main()
		r.w.Event(r.h, port.ScrollEvent{Pos: at, Delta: port.Point{Y: 300}})
		r.frame()
		r.frame()
		if commented != 0 || r.w.comp != nil || a.Selections().Main() != before {
			t.Fatal("the button's press outlived its file's time in the pane")
		}
	})
	t.Run("several, pressed in a multibuffer", func(t *testing.T) {
		r := newDefRig(t)
		if err := r.w.OpenMultibuffer(r.h, []string{"a.go:1-40"}); err != nil {
			t.Fatal(err)
		}
		r.settle()
		if err := r.w.MultibufferGoTo(r.h, "Helper"); err != nil {
			t.Fatal(err)
		}
		r.frame()
		g, ok := r.w.MultibufferList().TextInput().CaretGeom()
		if !ok {
			t.Fatal("no caret")
		}
		p := port.Point{X: r.w.reviewRect().Min.X + g.X + 9, Y: r.w.reviewRect().Min.Y + g.Baseline - 2}
		r.w.Event(r.h, port.PointerEvent{Kind: port.PointerPress, Pos: p, Mods: port.ModCmd, Clicks: 1})
		(<-r.asked).answer <- wire.LookupResult{Layer: wire.LayerGopls, Groups: defAt("b.go", "c.go").Groups}
		r.settle()
		r.w.Event(r.h, port.PointerEvent{Kind: port.PointerRelease, Pos: p})
		r.frame()
		if !r.w.navStep(r.h, false) {
			t.Fatal("no back")
		}
		r.settle()
		r.w.Event(r.h, port.ScrollEvent{Pos: p, Delta: port.Point{Y: 90}})
		r.frame()
		r.frame()
		if _, ed := r.w.MultibufferList().Focused(); ed != nil && !ed.Selections().Main().Empty() {
			t.Fatal("the wheel selects after back")
		}
	})
}
