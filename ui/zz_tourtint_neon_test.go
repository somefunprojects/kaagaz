package ui

import (
	"context"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/view"
	"github.com/somefunprojects/kaagaz/wire"
)

func openTourTextNeon(t *testing.T, l *Loop, s *surface, text string) *mbPane {
	t.Helper()
	w := l.W
	req := ttReq(t, w, text)
	_, xs, err := NewControl(w, wire.NewHub(nil)).checks().showTour(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	if err := w.openTour(s.h, req.Title, req.Tour, xs, true); err != nil {
		t.Fatal(err)
	}
	s.settle()
	p := w.listResults()
	if p == nil || p.by != byTour {
		t.Fatalf("premise: tour %q not shown", req.Title)
	}
	return p
}

// recFill records filled rects in window coordinates to inspect actual LineBg
// and Bar painting on each line.
type recFill struct {
	r   port.Rect
	col port.Color
}

type recCanvas struct {
	fills []recFill
	tx    []port.Point
	cur   port.Point
}

func (c *recCanvas) Fill(r port.Rect, col port.Color) {
	c.fills = append(c.fills, recFill{
		r:   port.R(r.Min.X+c.cur.X, r.Min.Y+c.cur.Y, r.Max.X+c.cur.X, r.Max.Y+c.cur.Y),
		col: col,
	})
}
func (c *recCanvas) FillPath([]port.Point, port.Color)                         {}
func (c *recCanvas) Glyphs(*port.ShapedLine, int, int, port.Point, port.Color) {}
func (c *recCanvas) PushClip(port.Rect)                                        { c.tx = append(c.tx, c.cur) }
func (c *recCanvas) PushTransform(a port.Affine) {
	c.tx = append(c.tx, c.cur)
	c.cur = port.Point{X: c.cur.X + a.C, Y: c.cur.Y + a.F}
}
func (c *recCanvas) Pop() {
	c.cur = c.tx[len(c.tx)-1]
	c.tx = c.tx[:len(c.tx)-1]
}

// lineHasFill reports whether any fill of color col covers the vertical centre
// of 0-based line in ed (painted inside bodyOff).
func lineHasFill(ed *view.Editor, fills []recFill, col port.Color, line int, bodyOff port.Point) bool {
	snap := ed.Doc.Buf.Snapshot()
	top, bot, _, ok := ed.RowInView(snap.Text().LineStart(line))
	if !ok {
		return false
	}
	cy := bodyOff.Y + (top+bot)/2
	for _, f := range fills {
		if f.col == col && f.r.Min.Y <= cy && cy <= f.r.Max.Y {
			return true
		}
	}
	return false
}

// SMALL: tourChanges clamps s.To to text.LineEnd(win.Last), which excludes the
// line terminator. When a multi-line changed hunk includes a blank line ("\n"
// or "\r\n") at win.Last, LineEnd(win.Last) == LineStart(win.Last), so the
// clamped span has s.From < s.To == ls; view.meets(d, ls, le) evaluates d.To > ls
// as false and drops both the green wash and the gutter bar on that line in
// the tour stop, whereas the file tab paints both.
func TestZZTourTintNeonBlankLastLineOfStop(t *testing.T) {
	for _, tc := range []struct {
		name string
		eol  string
	}{
		{name: "LF", eol: "\n"},
		{name: "CRLF", eol: "\r\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			eol := tc.eol
			base := map[string]string{
				"a.go":     "package a\n",
				"pkg/c.go": "line 1" + eol + "line 2" + eol + "line 3" + eol + "line 4" + eol,
			}
			// Lines 2 and 3 are replaced: line 2 has new text, line 3 is a blank line.
			disk := map[string]string{
				"pkg/c.go": "line 1" + eol + "line 2 changed" + eol + eol + "line 4" + eol,
			}
			l, s := chgLoop(t, base, disk, "a.go")
			w := l.W
			tour := "# Blank\n\nStop on lines 1-3.\npkg/c.go:1-3\n"
			p := openTourTextNeon(t, l, s, tour)
			s.until("tour marks settled", func() bool { return ttStop(t, p, 0) != "" && !w.Busy() })

			// Open pkg/c.go as a file tab on the other side to compare directly.
			if err := w.Open(s.h, "pkg/c.go", nil); err != nil {
				t.Fatal(err)
			}
			s.settle()
			tb := w.tabs["pkg/c.go"]
			ft := w.fileTab(tb)
			if ft == nil {
				t.Fatal("premise: pkg/c.go file tab not open")
			}
			if got := tabMarks(w, "pkg/c.go"); got != "L2-L3" {
				t.Fatalf("premise: file tab marks = %q, want L2-L3", got)
			}

			// Paint a real frame to verify both the file tab and the tour stop.
			rc := &recCanvas{}
			w.Frame(s.h, port.FrameInfo{Now: time.Now(), Size: s.size, Scale: 2}, rc, testShaper{W: 8})
			fileBody := w.bodyOf(w.whereIs(ft)).Min
			tourBody := w.bodyOf(w.whereIs(w.resultsTab(p))).Min
			codeID, ok := p.m.ID(p.stops[0].code)
			if !ok {
				t.Fatal("premise: no code item id")
			}
			tourEd := p.list.EditorOf(codeID)
			vt, ok := p.list.TextOrigin(codeID)
			if !ok || tourEd == nil {
				t.Fatal("premise: tour stop editor not painted")
			}
			stopOff := port.Point{X: tourBody.X, Y: tourBody.Y + vt}

			// File tab paints both green wash and change bar on blank line 3 (0-based 2).
			if !lineHasFill(ft.ed, rc.fills, w.th.Tints.AddedTint, 2, fileBody) {
				t.Fatal("premise: file tab did not paint green wash on blank line 3")
			}
			if !lineHasFill(ft.ed, rc.fills, w.th.Added, 2, fileBody) {
				t.Fatal("premise: file tab did not paint change bar on blank line 3")
			}

			// Tour stop must also mark and paint blank line 3 (L2-L3).
			if got := ttStop(t, p, 0); got != "L2-L3" {
				t.Errorf("tour stop spans = %q, want L2-L3 (blank line 3 dropped)", got)
			}
			if !lineHasFill(tourEd, rc.fills, w.th.Tints.AddedTint, 2, stopOff) {
				t.Errorf("tour stop did not paint green wash on blank last line 3")
			}
			if !lineHasFill(tourEd, rc.fills, w.th.Added, 2, stopOff) {
				t.Errorf("tour stop did not paint change bar on blank last line 3")
			}
		})
	}
}

// SMALL: In LayoutFile (one-pane mode, embed's default, R113), switching from
// a tour tab (on paneRight) to a file tab (on paneLeft) hides the tour
// completely off-screen, yet chgShown loops over both sides without checking
// LayoutFile/kside (unlike reviewShown). The hidden tour's files keep their
// base text in memory and continue running diffs on every edit.
func TestZZTourTintNeonHiddenTourInLayoutFile(t *testing.T) {
	l, s := ttRig(t)
	w := l.W
	w.cfg.Layout = LayoutFile
	s.settle()

	p, _ := ttOpen(t, l, s)
	tb := w.tabs["pkg/c.go"]
	if !w.chgShown(tb) {
		t.Fatal("premise: shown tour in LayoutFile should report chgShown=true")
	}

	// Switch to a.go (another tab in the single strip).
	aTab := w.tabs["a.go"]
	if !w.switchTab(s.h, aTab) {
		t.Fatal("premise: could not switch to a.go")
	}
	s.settle()

	tourSide := w.whereIs(w.resultsTab(p))
	if !w.lay.onePane || w.kside == tourSide || visible(w.bodyOf(tourSide)) {
		t.Fatalf("premise: tour not hidden in LayoutFile (onePane=%v kside=%v tourSide=%v body=%v)",
			w.lay.onePane, w.kside, tourSide, w.bodyOf(tourSide))
	}

	if w.chgShown(tb) {
		t.Errorf("chgShown(pkg/c.go) = true while tour is hidden off-screen in LayoutFile")
	}
	if tb.chg.base != nil {
		t.Errorf("pkg/c.go kept chg.base (%d bytes) while tour is hidden off-screen in LayoutFile", len(tb.chg.base))
	}
	landed := tb.chg.landed
	ttType(t, tb, 12, "typed while hidden in LayoutFile\n")
	s.settle()
	if tb.chg.landed != landed {
		t.Errorf("hidden tour in LayoutFile ran diff on edit (landed %d -> %d)", landed, tb.chg.landed)
	}
}
