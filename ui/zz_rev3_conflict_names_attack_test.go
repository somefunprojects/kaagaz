package ui

import (
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
)

type cnDotCanvas struct {
	fcCanvas
	dots []port.Point
}

func (c *cnDotCanvas) FillPath(pts []port.Point, col port.Color) {
	c.fcCanvas.FillPath(pts, col)
	if len(pts) > 0 {
		minX, maxX, minY, maxY := pts[0].X, pts[0].X, pts[0].Y, pts[0].Y
		for _, p := range pts[1:] {
			minX, maxX = min(minX, p.X), max(maxX, p.X)
			minY, maxY = min(minY, p.Y), max(maxY, p.Y)
		}
		c.dots = append(c.dots, port.Point{X: (minX+maxX)/2 + c.tx.X, Y: (minY+maxY)/2 + c.tx.Y})
	}
}

// TestZZRev3CNRefusalOrderClipsNameOffLeftEdge attacks (2): in paintHint,
// room subtracts tw+HeaderGap without Gap+Mark for each drawn dot, so when
// a carried refusal msg precedes nk ([msg, nk]) under refusal (room = limit-x),
// room holds a (Gap+Mark) surplus over limit-x. need+width(named) <= room passes
// even though named + dot exceeds limit-x, drawing nk into the left margin
// and nk's dot at negative X (off the left edge of the window).
func TestZZRev3CNRefusalOrderClipsNameOffLeftEdge(t *testing.T) {
	longName := "long_file_name_xx.go"
	w, s := revCNWorkspace(t, map[string]string{
		"a.go":   searchA,
		"b.go":   "beta one\n",
		longName: "package p\nvar x = 1\n",
	}, longName)
	w.toReview(s.h)
	s.settle()
	// Move Review to paneLeft and longName to paneRight so msgSide = fs = paneRight -> carry = [msg, nk].
	w.moveTab(s.h, paneLeft)
	w.switchTo(s.h, paneLeft, w.fileTab(w.tabs[longName]))
	w.moveTab(s.h, paneRight)
	w.switchTo(s.h, paneLeft, w.reviewTab())
	w.focusSide(s.h, paneLeft)
	s.settle()
	cnConflict(t, w, s, longName)
	if w.sides[paneLeft].cur != w.reviewTab() || w.sides[paneRight].cur.file != w.tabs[longName] {
		t.Fatalf("premise: left=%v right=%v", w.sides[paneLeft].cur, w.sides[paneRight].cur)
	}

	w.cfg.Layout = LayoutFile
	w.focusSide(s.h, paneLeft)

	sp := &w.th.Space
	dotW := sp.Gap + sp.Mark
	itemD := sp.HeaderGap + dotW
	msgShort := "3 not shown: outside"
	now := time.Now()

	// Pick W so room after msg == w(longName+": CONFLICT"), while limit-x after msg is dotW smaller.
	targetLimitMinusX := w.width(msgShort) + itemD + w.width(longName+": CONFLICT") - dotW
	W := targetLimitMinusX + 2*sp.Side

	w.msg, w.msgAt, w.msgForms = "3 not shown: outside the workspace", now, nil
	c := &cnDotCanvas{}
	c.keep = true
	w.Frame(s.h, port.FrameInfo{Now: now, Size: port.Point{X: W, Y: 900}, Scale: 2}, c, testShaper{W: 8})

	hint := strings.Join(fcIn(&c.fcCanvas, w.lay.hint), "")
	for _, dr := range c.draws {
		if dr.pt.Y >= w.lay.hint.Min.Y && dr.pt.Y < w.lay.hint.Max.Y {
			if dr.pt.X < sp.Side {
				t.Fatalf("W=%v (Side=%v): key-line text %q drawn at X=%v inside/past left margin; hint=%q", W, sp.Side, dr.text, dr.pt.X, hint)
			}
		}
	}
	for _, dp := range c.dots {
		if dp.Y >= w.lay.hint.Min.Y && dp.Y < w.lay.hint.Max.Y {
			if dp.X < 0 {
				t.Fatalf("W=%v: key-line dot drawn at negative X=%v (off left edge of window); hint=%q", W, dp.X, hint)
			}
		}
	}
	if !strings.Contains(hint, "CONFLICT") {
		t.Fatalf("W=%v: CONFLICT missing from key line: hint=%q", W, hint)
	}
}

// TestZZRev3CNSplitSameFileDifferentStripPerSide attacks (3): stripName loops
// over all strips starting at paneLeft without taking the carried side p.
// When dir/a.go is split onto both sides, paneLeft calls it "a.go" while
// paneRight (which also holds other/a.go) calls it "dir/a.go". When paneRight
// is off-screen (body.Dy < minPane) in a short split window, carryFileCounters
// passes paneRight's dir/a.go to stripName, which returns paneLeft's "a.go".
func TestZZRev3CNSplitSameFileDifferentStripPerSide(t *testing.T) {
	w, s := revCNWorkspace(t, map[string]string{
		"a.go":       searchA,
		"b.go":       "beta one\n",
		"dir/a.go":   "package dir\nfunc A() {}\n",
		"other/a.go": "package other\nfunc A() {}\n",
	}, "b.go", "dir/a.go", "other/a.go")

	// paneLeft: [b.go, dir/a.go] (calls dir/a.go "a.go")
	// paneRight: [other/a.go, dir/a.go] (calls dir/a.go "dir/a.go")
	w.closeTab(s.h, "a.go")
	s.settle()
	w.switchTo(s.h, paneLeft, w.fileTab(w.tabs["other/a.go"]))
	w.moveTab(s.h, paneRight)
	w.switchTo(s.h, paneLeft, w.fileTab(w.tabs["dir/a.go"]))
	w.splitTab(s.h) // second view of dir/a.go on paneRight
	w.switchTo(s.h, paneLeft, w.fileTab(w.tabs["b.go"]))
	s.settle()

	cnConflict(t, w, s, "dir/a.go")
	w.cfg.Layout = LayoutSplit
	w.bottom = false
	w.split = 0.68
	w.focusSide(s.h, paneRight)

	// W=450, H=115: sx=306 >= 120, paneRight=143 >= 120 (onePane == false),
	// paneRight header (143px) too narrow for CONFLICT, body[paneRight].Dy < 60 (!visible),
	// while key line has 0.55*(450-40) = 225px >= 144px for "dir/a.go: CONFLICT".
	w.msg = ""
	c := fcFrame(w, s.h, time.Now(), port.Point{X: 450, Y: 115})
	if w.lay.onePane || visible(w.lay.body[paneRight]) {
		t.Fatalf("premise: onePane=%v bodyR=%v", w.lay.onePane, w.lay.body[paneRight])
	}
	hint := strings.Join(fcIn(c, w.lay.hint), "")
	// Check what paneRight's painted strip calls dir/a.go
	var rightName string
	for i, v := range w.lay.strips[paneRight].tabsOf {
		if v.kind == kindFile && v.file.path == "dir/a.go" {
			rightName = w.lay.strips[paneRight].tabSpecs[i].Name
			break
		}
	}
	if rightName != "dir/a.go" {
		t.Fatalf("premise: right strip name = %q, want dir/a.go", rightName)
	}
	if !strings.Contains(hint, "dir/a.go: CONFLICT") {
		t.Fatalf("paneRight's painted strip calls file %q, yet key line says %q", rightName, hint)
	}
}

// TestZZRev3CNHiddenSingleTabShortSplitPane attacks (3): when a side has only
// 1 tab (no tab strip, n < 2) and onePane == false (horizontal split in a short
// window where outer >= minPane but body < minPane), stripName returns "" so
// the hidden side's conflict is carried bare without a file name.
func TestZZRev3CNHiddenSingleTabShortSplitPane(t *testing.T) {
	w, s := cnSetup(t, "a.go")
	w.cfg.Layout = LayoutSplit
	w.bottom = false
	w.focusSide(s.h, paneLeft)

	// W=300, H=115: sx=150 >= 120, bottom=89 >= 60 -> onePane=false;
	// paneLeft has 1 tab (a.go) -> no strip (tabsOf empty);
	// body[paneLeft].Dy() = 89 - 32 = 57 < 60 (!visible);
	// head[paneLeft] (150px) too narrow for CONFLICT; key line fits "a.go: CONFLICT".
	w.msg = ""
	c := fcFrame(w, s.h, time.Now(), port.Point{X: 300, Y: 115})
	if w.lay.onePane || visible(w.lay.body[paneLeft]) {
		t.Fatalf("premise: onePane=%v bodyL=%v", w.lay.onePane, w.lay.body[paneLeft])
	}
	hint := strings.Join(fcIn(c, w.lay.hint), "")
	if !strings.Contains(hint, "a.go: CONFLICT") {
		t.Fatalf("single-tab side not on screen carried conflict without its file name: %q", hint)
	}
}
