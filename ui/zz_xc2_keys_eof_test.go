package ui

import (
	"testing"

	"github.com/somefunprojects/kaagaz/port"
)

// For a file ending with '\n' (trailing empty line at LineCount-1), when an
// excerpt ends at the last real line (LineCount-2), expandCounts omits the
// empty line so ▼ is not shown (ExpandCount == 0). Yet CmdExcerptBelow
// (ctrl-alt-down) still grows the excerpt onto that trailing empty line in
// both review and results.
func TestZZXC2KeysVsControlAtTrailingEmptyLine(t *testing.T) {
	t.Run("results", func(t *testing.T) {
		base, _ := xcFile(10, 0) // 12 real lines (package + blank + 10 vars) + trailing empty line 12
		l, s := chgLoop(t, map[string]string{"demo.go": base}, map[string]string{"demo.go": base}, "demo.go")
		w := l.W
		if err := w.OpenMultibuffer(s.h, []string{"demo.go:10-12"}); err != nil {
			t.Fatal(err)
		}
		s.settle()
		ml, body := w.MultibufferList(), w.bodyOf(w.listSide())
		it := xcItemOf(t, ml, body)

		if _, hasDown := xcAt(ml, body, it.id, false); hasDown {
			t.Fatal("premise: ▼ should be hidden at last real line before trailing newline")
		}
		if cnt := ml.EditorOf(it.id).ExpandCount(false); cnt != 0 {
			t.Fatalf("premise: ExpandCount(false)=%d, want 0", cnt)
		}

		_, beforeLast, _ := ml.EditorOf(it.id).Shown()
		click(s, port.Point{X: body.Min.X + body.Dx()*0.6, Y: it.y0 + 2})
		w.Run(s.h, CmdExcerptBelow)
		s.frame()
		s.frame()
		_, afterLast, _ := ml.EditorOf(it.id).Shown()
		if afterLast > beforeLast {
			t.Fatalf("▼ was absent (0 more), yet CmdExcerptBelow grew excerpt from line %d to %d (trailing empty line)", beforeLast+1, afterLast+1)
		}
	})

	t.Run("review", func(t *testing.T) {
		l, s := xcLoop(t, 10, 7) // context=3 reaches last real line (LineCount-2); trailing empty line follows
		w := l.W
		rl, body := w.ReviewList(), reviewBody(w)
		it := xcItemOf(t, rl, body)
		if _, hasDown := xcAt(rl, body, it.id, false); hasDown {
			t.Fatal("premise: ▼ should be hidden at last real line before trailing newline")
		}
		_, beforeLast, _ := rl.EditorOf(it.id).Shown()
		if beforeLast != 11 {
			t.Fatalf("premise: want last shown line 11 (LineCount-2), got %d", beforeLast)
		}
		click(s, port.Point{X: body.Min.X + body.Dx()*0.6, Y: it.y0 + 2})
		w.Run(s.h, CmdExcerptBelow)
		s.frame()
		s.frame()
		_, afterLast, _ := rl.EditorOf(it.id).Shown()
		if afterLast > beforeLast {
			t.Fatalf("▼ was absent (0 more), yet CmdExcerptBelow grew review excerpt from line %d to %d (trailing empty line)", beforeLast+1, afterLast+1)
		}
	})
}
