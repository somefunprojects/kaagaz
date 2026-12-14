package view

import (
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
)

// Finding 3 (Attack 2, BIG, older on unwrapped lines and carried onto the new
// wrapped-row path in view/decor.go PastLineEnd):
// PastLineEnd tests (up || off == LineEnd) && contentX > caretRX(pt.Col, up).
// On a line or soft-wrapped row ending with RTL text (e.g. Hebrew Go identifier
// "שלום"):
//  1. Clicking on the LEFT half of the last logical RTL character ('ם') hits
//     col == end (LineEnd or rr.c1() with up=true), while CaretX(end) returns
//     the LEFT edge of 'ם' (cl[n-1].X). Because contentX > cl[n-1].X,
//     PastLineEnd returns true while the pointer is directly ON 'ם'.
//  2. Clicking far into the blank space to the RIGHT of the RTL row hits the
//     leading edge of the first RTL character ('ש', visual right edge), whose
//     byte offset is the start of the RTL run (neither LineEnd nor up).
//     PastLineEnd therefore returns false 60-120 px into empty blank space.
func TestZZRev2PastLineEndRTLRowEdges(t *testing.T) {
	sh := rtlTestShaper{W: 10}

	t.Run("unwrapped_on_last_rtl_char", func(t *testing.T) {
		const text = "var שלום\n"
		z := zzr3NewWrap(t, text, 500, 200, sh)
		z.x.ed.Wrap = false
		z.frame()
		ed := z.x.ed

		y := ed.lineTop(0) + ed.lineH/2
		// "var " is 4 chars [0..40), "שלום" is 4 RTL chars laid out left-to-right
		// as ם [40..50), ו [50..60), ל [60..70), ש [70..80).
		// Left half of 'ם' is at contentX = 42 (directly ON 'ם').
		onLastRTLChar := port.Point{X: ed.contentLeft() + 42, Y: y}
		if _, _, ok := ed.CharAt(onLastRTLChar); !ok {
			t.Fatalf("PastLineEnd returned true directly ON the last RTL character 'ם' (contentX=42, lineWidth=80)")
		}
	})

	t.Run("unwrapped_blank_right_of_rtl_line", func(t *testing.T) {
		const text = "var שלום\n"
		z := zzr3NewWrap(t, text, 500, 200, sh)
		z.x.ed.Wrap = false
		z.frame()
		ed := z.x.ed

		y := ed.lineTop(0) + ed.lineH/2
		farBlank := port.Point{X: ed.contentLeft() + 200, Y: y}
		if _, _, ok := ed.CharAt(farBlank); ok {
			t.Fatalf("PastLineEnd returned false 120 px into blank space right of RTL line (contentX=200, lineWidth=80)")
		}
	})

	// A single long RTL word wraps mid-word with no trailing blank, so row 0
	// ends directly on an RTL character (up=true at its end).
	const wrappedRTL = "שלוםשלוםשלוםשלוםשלוםשלוםשלום\n"
	setupWrappedRTL := func(t *testing.T) (*Editor, rowRef, float32) {
		t.Helper()
		z := zzr3NewWrap(t, wrappedRTL, 260, 200, sh)
		z.x.ed.Wrap = true
		z.frame()
		ed := z.x.ed
		l := ed.ln(0)
		if l.rows() < 2 {
			t.Fatalf("premise: expected wrapped RTL line to take >=2 rows, got %d (wrapW=%v)", l.rows(), ed.wrapW)
		}
		rr0 := l.row(0)
		if len(rr0.ll.Clusters) == 0 || !rr0.ll.Clusters[len(rr0.ll.Clusters)-1].RTL {
			t.Fatalf("premise: expected RTL clusters on row 0, got %+v", rr0.ll.Clusters)
		}
		return ed, rr0, ed.lineTop(0) + ed.lineH/2
	}

	t.Run("wrapped_rtl_upper_row_on_last_char", func(t *testing.T) {
		ed, rr0, y0 := setupWrappedRTL(t)
		lastCl := rr0.ll.Clusters[len(rr0.ll.Clusters)-1]
		// Left half of the last logical RTL cluster on wrapped row 0 (directly ON the glyph).
		onCharX := ed.contentLeft() + float32(rr0.px) + lastCl.X + lastCl.Adv*0.25
		if _, _, ok := ed.CharAt(port.Point{X: onCharX, Y: y0}); !ok {
			t.Fatalf("PastLineEnd returned true directly ON the last RTL character of wrapped row 0 (x=%v, clX=%v, clAdv=%v)",
				onCharX, lastCl.X, lastCl.Adv)
		}
	})

	t.Run("wrapped_rtl_upper_row_blank_right", func(t *testing.T) {
		ed, rr0, y0 := setupWrappedRTL(t)
		// 60 px past the visual right edge of wrapped row 0.
		farBlankX := ed.contentLeft() + float32(rr0.px) + rr0.ll.Width + 60
		if _, _, ok := ed.CharAt(port.Point{X: farBlankX, Y: y0}); ok {
			t.Fatalf("PastLineEnd returned false 60 px into blank space right of wrapped RTL row 0 (x=%v, rowWidth=%v)",
				farBlankX, rr0.ll.Width)
		}
	})
}

// Finding 4 (Attack 2, SMALL, older caretRX wrapW clamp + expanded to upper
// wrapped rows by this fix in view/decor.go PastLineEnd):
// A top-level ATX heading in prose mode wraps to width e.wrapW + outdent
// (view/lines.go:1111), and PastLineEnd computes contentX relative to
// e.contentLeft() - outdent, so characters on a wrapped row extend up to
// e.wrapW + outdent. However caretRX (view/wrap.go:1111) clamps x to e.wrapW
// without adding outdent. When a wrapped heading row's last visible character
// sits in (e.wrapW, e.wrapW + outdent], clicking the right half of that
// character has contentX > e.wrapW == caretRX, so PastLineEnd returns true
// while the pointer is directly ON the character.
func TestZZRev2PastLineEndWrappedOutdentedHeadingLastChar(t *testing.T) {
	// A long word after "# " wraps onto row 1 and breaks mid-word at
	// wrapW + outdent with no trailing blank, so row 1's last visible character
	// ends inside (wrapW, wrapW + outdent] with up=true.
	src := "# " + strings.Repeat("a", 200) + "\n\nbody\n"
	rig := newProse1bRig(t, src, 900, 400)
	rig.settle()
	ed := rig.ed

	out0 := ed.lineOutdent(0, nil)
	if out0 <= 0 {
		t.Fatalf("premise: expected H1 heading to outdent, got out0=%v", out0)
	}
	l := ed.ln(0)
	if l.rows() < 3 {
		t.Fatalf("premise: expected wrapped H1 heading to take >=3 rows, got %d", l.rows())
	}
	// Find a wrapped upper row with NO trailing blank whose end exceeds ed.wrapW.
	var targetRow int
	var endX float64
	found := false
	for r := 0; r < l.rows()-1; r++ {
		rr := l.row(r)
		txt := src[rr.c0():rr.c1()]
		if len(txt) == 0 || txt[len(txt)-1] == ' ' {
			continue
		}
		if end := rr.caretX(rr.c1()); end > float64(ed.wrapW)+2 {
			targetRow = r
			endX = end
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("premise: no wrapped upper row without trailing blank exceeded wrapW (%v); out0=%v rows=%d",
			ed.wrapW, out0, l.rows())
	}
	// Right half of the last visible 'a' on targetRow (strictly inside the
	// last cluster, yet contentX > wrapW so caretRX clamps it to wrapW).
	contentX := endX - 2
	p := port.Point{
		X: ed.contentLeft() - out0 + float32(contentX),
		Y: ed.lineTop(0) + (float32(targetRow)+0.5)*ed.lineMetrics(0).rowH,
	}
	if _, _, ok := ed.CharAt(p); !ok {
		t.Fatalf("PastLineEnd returned true directly ON the last character of wrapped outdented heading row %d (contentX=%v, rowEnd=%v, wrapW=%v, outdent=%v)",
			targetRow, contentX, endX, ed.wrapW, out0)
	}
}
