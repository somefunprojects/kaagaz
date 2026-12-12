package view

import (
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/selection"
)

func neonFrameAt(x *harness, sz port.Point) *recCanvas {
	c := &recCanvas{}
	x.ed.Frame(x.host, port.FrameInfo{Now: time.Now(), Size: sz, Scale: 2}, c, fakeShaper{W: testCW})
	return c
}

// Finding 1: seenRange (view/painted.go) compares the current revision's row
// numbers against the painted frame's R0..R1 instead of its painted byte span
// (From..To). When an agent opens a code fence above a partially-visible
// wrapped markdown line, its hanging indent drops to 0 and off-screen tail
// bytes move up into rows R0..R1. SeenRange and SeenAsIs(..., true) then
// report bytes as seen that were never painted on screen.
// Control: the same steps with Markdown off return false.
func TestZZNeonMdFenceAboveMarksUnpaintedTailAsSeen(t *testing.T) {
	run := func(markdown bool) (seenRange, seenAsIs bool, paintedTo, tailStart int) {
		// Deeply nested list item so markdown hang is wide (up to wrapW/2):
		// with hang it takes 4 rows (rows 0..2 visible, row 3 off-screen);
		// inside a fence hang drops to 0 and it fits in 3 rows (rows 0..2).
		line := "> > > - [x] " + strings.Repeat("word ", 11) + "TAIL_UNSEEN"
		src := "intro\n\n" + line + "\n"
		x := newHarnessDoc(t, func(o buffer.Options) *Document {
			d := NewDocument(src, o)
			d.Path = "notes.md"
			return d
		})
		x.ed.Markdown, x.ed.Wrap = markdown, true
		// Narrow, short pane: line 0 ("intro"), line 1 (""), and rows 0..2 of
		// line 2 fit; row 3 holding "TAIL_UNSEEN" is below the viewport.
		neonFrameAt(x, port.Point{X: 320, Y: 136})

		_, painted := x.ed.PaintedRows()
		var pl PaintedLine
		found := false
		for _, p := range painted {
			if p.Line == 2 {
				pl, found = p, true
			}
		}
		if !found || pl.R0 > pl.R1 {
			t.Fatalf("markdown=%v: line 3 not partially painted: %+v", markdown, painted)
		}
		ls := x.ed.text.LineStart(2)
		tailStart = strings.Index(src, "TAIL_UNSEEN")
		if markdown && tailStart-ls < pl.SeenTo {
			t.Fatalf("markdown=%v: setup error: TAIL_UNSEEN (col %d) was already painted (To=%d, R0=%d R1=%d Rows=%d)",
				markdown, tailStart-ls, pl.SeenTo, pl.R0, pl.R1, pl.Rows)
		}

		// Agent opens a fence above line 2; line 2's bytes do not change.
		if _, err := x.ed.AgentReplace(0, 0, "```\n"); err != nil {
			t.Fatal(err)
		}
		x.ed.sync()
		// Host/jump selection on the unpainted tail (as Jump / HostSelected sets).
		a, b := tailStart+4, tailStart+4+len("TAIL_UNSEEN")
		x.ed.setSel(0, selection.Range{Anchor: a, Head: b})
		x.ed.HostSelected()
		return x.ed.SeenRange(a, b), x.ed.SeenAsIs(a, b, true), pl.SeenTo, tailStart - ls
	}

	// Control: with markdown styling off, a line whose tail is off-screen stays unseen.
	// (Use enough text so row 3 is off-screen without hang too.)
	{
		line := "> > > - [x] " + strings.Repeat("word ", 18) + "TAIL_UNSEEN"
		src := "intro\n\n" + line + "\n"
		x := newHarnessDoc(t, func(o buffer.Options) *Document {
			d := NewDocument(src, o)
			d.Path = "notes.md"
			return d
		})
		x.ed.Markdown, x.ed.Wrap = false, true
		neonFrameAt(x, port.Point{X: 320, Y: 136})
		tailStart := strings.Index(src, "TAIL_UNSEEN")
		if _, err := x.ed.AgentReplace(0, 0, "```\n"); err != nil {
			t.Fatal(err)
		}
		x.ed.sync()
		a, b := tailStart+4, tailStart+4+len("TAIL_UNSEEN")
		x.ed.setSel(0, selection.Range{Anchor: a, Head: b})
		x.ed.HostSelected()
		if sr, sa := x.ed.SeenRange(a, b), x.ed.SeenAsIs(a, b, true); sr || sa {
			t.Fatalf("control (Markdown=false): unpainted tail reported seen (SeenRange=%v SeenAsIs=%v)", sr, sa)
		}
	}
	// With markdown styling on, the editor must not claim unpainted bytes were seen.
	if sr, sa, paintedTo, tailCol := run(true); sr || sa {
		t.Errorf("Markdown=true: fence above made unpainted tail (col %d, painted To=%d) report SeenRange=%v SeenAsIs=%v",
			tailCol, paintedTo, sr, sa)
	}
}
