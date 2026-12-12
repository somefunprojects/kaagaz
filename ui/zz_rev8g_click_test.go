package ui

// rev8-fl12-g (eighth fresh reviewer of job G, R84): a click resolves
// against the rows as painted and is refused only if its row's own text
// changed or its view was never painted; with an agent streaming edits on
// other lines every frame, a click places the caret on the first press
// (R60a). The aim record holds only the rows painted whole, so a click on
// anything else (a row the pane's edge cuts, the blank below a short file)
// is refused while the text moves: every frame, so every press.

import (
	"strconv"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/view"
)

// rev8gAgent has the agent rewrite line 1's text in place (no line break
// added or removed): an edit on another line than the person's.
func rev8gAgent(t *testing.T, w *Workspace, n int) {
	t.Helper()
	b := w.cur.doc.Buf
	cur := b.Snapshot()
	end := strings.IndexByte(cur.Text().String(), '\n')
	cs, err := change.New(cur.Text().Len(), change.Replace{Start: 0, End: end, Text: "package a // agent " + strconv.Itoa(n)})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := b.Apply(buffer.Tx{Actor: view.Agent, Base: cur.Rev(), Changes: cs}); err != nil {
		t.Fatal(err)
	}
}

// rev8gStreamClicks clicks at p up to five times, a frame and an agent edit
// between each, and reports the caret's line after the first click that
// was not refused (-1: all were).
func rev8gStreamClicks(t *testing.T, w *Workspace, s *surface, p port.Point) (int, int) {
	t.Helper()
	for i := range 5 {
		s.frame()
		rev8gAgent(t, w, i)
		before := w.cur.ed.Selections().Main().Head
		s.driver().Click(p, 1)
		if h := w.cur.ed.Selections().Main().Head; h != before || !strings.Contains(w.Message(), "press again") {
			return w.cur.doc.Buf.Snapshot().Text().OffsetToPoint(h).Line, i + 1
		}
	}
	return -1, 5
}

// A short file: the person clicks in the blank below its last line to put
// the caret at the end, as in any editor, while the agent rewrites line 1.
func TestZZRev8gClickBelowTheTextUnderAStream(t *testing.T) {
	text := "package a\n\nfunc A() {}\n\n// the end"
	w, _, s := gatedWorkspace(t, map[string]string{"a.go": text})
	w.Event(s.h, port.FocusEvent{Focused: true})
	s.settle()
	w.cur.ed.SelectRange(s.h, 0, 0)
	s.settle()
	f := w.fileRect()
	p := port.Point{X: f.Min.X + 200, Y: f.Min.Y + f.Dy()/2} // far below line 5
	// with no stream the click goes to the end
	s.driver().Click(p, 1)
	if l := w.cur.doc.Buf.Snapshot().Text().OffsetToPoint(w.cur.ed.Selections().Main().Head).Line; l != 4 {
		t.Fatalf("control: the click below the text put the caret on line %d (%q)", l+1, w.Message())
	}
	w.cur.ed.SelectRange(s.h, 0, 0)
	line, n := rev8gStreamClicks(t, w, s, p)
	if line != 4 || n != 1 {
		t.Errorf("BIG: under an agent's stream on line 1, a click below the text: caret on line %d after %d press(es), all refused %v (%q)",
			line+1, n, line < 0, w.Message())
	}
}

// A long file: the pane's bottom edge cuts the last row shown. The person
// clicks that row (the next line to read), while the agent rewrites line 1.
func TestZZRev8gClickOnTheCutBottomRowUnderAStream(t *testing.T) {
	w, _, s := gatedWorkspace(t, rev3gFiles())
	w.Event(s.h, port.FocusEvent{Focused: true})
	s.settle()
	w.cur.ed.SelectRange(s.h, 0, 0)
	s.settle()
	ed := w.cur.ed
	_, lines := ed.PaintedRows()
	var cut *view.PaintedLine
	for i := range lines {
		if lines[i].R0 > lines[i].R1 {
			cut = &lines[i]
		}
	}
	if cut == nil {
		// make one: a size that ends mid-row
		s.size.Y -= ed.LineHeight() / 2
		s.settle()
		_, lines = ed.PaintedRows()
		for i := range lines {
			if lines[i].R0 > lines[i].R1 {
				cut = &lines[i]
			}
		}
	}
	if cut == nil {
		t.Skip("no row is cut at this size")
	}
	want := cut.Line
	f := w.fileRect()
	p := port.Point{X: f.Min.X + 200, Y: f.Min.Y + cut.Y + 2}
	if p.Y >= f.Max.Y {
		t.Skipf("the cut row is outside the pane: %v %v", p, f)
	}
	s.driver().Click(p, 1)
	if l := w.cur.doc.Buf.Snapshot().Text().OffsetToPoint(ed.Selections().Main().Head).Line; l != want {
		t.Fatalf("control: the click on the cut row put the caret on line %d, want %d (%q)", l+1, want+1, w.Message())
	}
	ed.SelectRange(s.h, 0, 0)
	line, n := rev8gStreamClicks(t, w, s, p)
	if line != want || n != 1 {
		t.Errorf("BIG: under an agent's stream on line 1, a click on the cut bottom row (line %d): caret on line %d after %d press(es) (%q)",
			want+1, line+1, n, w.Message())
	}
}
