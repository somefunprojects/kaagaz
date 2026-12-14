package ui

// Round-3 reviewer passing guards for the hover look (2af5c3fba over origin/editor).
// Every boundary is checked via GutterAt, InLane, and StickyBand — never TextSpan
// as an oracle for paintHover itself.

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/view"
)

// countingShaper wraps testShaper and records every shaped string.
type countingShaper struct {
	testShaper
	seen map[string]int
}

func (s *countingShaper) ShapeLine(text string, runs []port.FontRun) *port.ShapedLine {
	if s.seen != nil {
		s.seen[text]++
	}
	return s.testShaper.ShapeLine(text, runs)
}

// Guard (restated hoverpaint_test.go cases, stronger and non-tautological):
// far-right clamp and narrow-pane cut checked against GutterAt and InLane,
// verifying both Min.X and Max.X (not merely Dx() against TextSpan).
func TestZZRev3HoverLookGuardRestatedHoverPaintIndependent(t *testing.T) {
	t.Run("far_right_clamped_to_lane_not_body", func(t *testing.T) {
		src := "package a\n\nvar (\n\t_ = 1\n\t_ = 2\n)\n\nvar " + strings.Repeat("Z", 45) + ", Name = 1, 2\n"
		r := newHovRig(t, map[string]string{"a.go": src})
		p := r.on("Name =", 1)
		body := r.w.fileRect()
		text := "func Name() HVSIG and a few more words"
		r.shownAt(p, text)
		b := r.paint()
		top, _ := r.rowOf(r.w.cur.ed, body, strings.Index(src, "Name ="))
		r.wantBox(b, body, top, -1, []string{text}, p)
		left, right := revTextLeft(r.w.cur.ed, body, p.Y), revLaneLeft(r.w.cur.ed, body, p.Y)
		if left <= body.Min.X || right >= body.Max.X {
			t.Fatalf("premise: expected gutter and lane inside body %v, got [%v, %v]", body, left, right)
		}
		if b.box.Min.X < left || b.box.Max.X != right {
			t.Fatalf("box %v not clamped to lane left %v inside [%v, %v]", b.box, right, left, right)
		}
	})

	t.Run("narrow_pane_cut_pins_both_edges_independently", func(t *testing.T) {
		r := newHovRig(t, hpFiles())
		p := r.on("Helper()", 1)
		long := "HVLONG " + strings.Repeat("word ", 300)
		r.shownAt(p, long)
		b := r.paint()
		body := r.w.fileRect()
		left, right := revTextLeft(r.w.cur.ed, body, p.Y), revLaneLeft(r.w.cur.ed, body, p.Y)
		if left <= body.Min.X || right >= body.Max.X {
			t.Fatalf("premise: expected gutter and lane inside body %v, got [%v, %v]", body, left, right)
		}
		if !b.ok || b.box.Min.X != left || b.box.Max.X != right || len(b.lines) != 1 || !strings.HasSuffix(b.lines[0], "…") {
			t.Fatalf("box %v want exact text area [%v, %v] with cut line, got lines %q", b.box, left, right, b.lines)
		}
	})
}

// Guard (no extra shaping beyond the lines shown): when the sticky band drops
// lines (or hides the whole box), dropped hover lines are never passed to the
// shaper.
func TestZZRev3HoverLookGuardNoExtraShapingWhenShortenedOrHidden(t *testing.T) {
	r, src, band := hlSticky(t)
	lines := []string{
		"func Helper() HVSIG1",
		"HVLINE2_KEPT",
		"HVLINE3_DROPPED_NEVER_SHAPED",
		"HVLINE4_DROPPED_NEVER_SHAPED",
		"HVLINE5_DROPPED_NEVER_SHAPED",
		"HVLINE6_DROPPED_NEVER_SHAPED",
	}
	text := strings.Join(lines, "\n")

	t.Run("hidden_by_band_shapes_zero_hover_lines", func(t *testing.T) {
		r.w.hoverEnd()
		r.hframe()
		name, _ := revUnder(t, r, src, band, 1) // 2nd line under band: 0 lines fit
		r.shownAt(r.hlAt(src, name), text)
		sh := &countingShaper{testShaper: testShaper{W: 8}, seen: map[string]int{}}
		c := &hpCanvas{}
		r.w.Frame(r.ch, port.FrameInfo{Now: time.Now(), Size: r.size, Scale: 2}, c, sh)
		if r.w.hov.drawn {
			t.Fatal("premise: expected hidden hover")
		}
		for _, ln := range lines {
			if n := sh.seen[ln]; n != 0 {
				t.Fatalf("hidden hover shaped %q %d times", ln, n)
			}
		}
	})

	t.Run("shortened_to_two_lines_never_shapes_lines_3_to_6", func(t *testing.T) {
		r.w.hoverEnd()
		r.hframe()
		name, _ := revUnder(t, r, src, band, 3) // 4th line under band: 2 lines fit
		r.shownAt(r.hlAt(src, name), text)
		sh := &countingShaper{testShaper: testShaper{W: 8}, seen: map[string]int{}}
		c := &hpCanvas{}
		r.w.Frame(r.ch, port.FrameInfo{Now: time.Now(), Size: r.size, Scale: 2}, c, sh)
		if !r.w.hov.drawn {
			t.Fatal("premise: expected shortened box painted")
		}
		if sh.seen[lines[0]] == 0 || sh.seen[lines[1]] == 0 {
			t.Fatalf("premise: kept lines not shaped (%v)", sh.seen)
		}
		for _, ln := range lines[2:] {
			if n := sh.seen[ln]; n != 0 {
				t.Fatalf("dropped line %q was shaped %d times", ln, n)
			}
		}
	})
}

// Guard (promise 1 & 2, splits):
//   - A sticky band in one pane of a side-by-side split never affects a hover in
//     the other pane (even when keyboard focus is on the opposite pane).
//   - In a bottom split (CmdSplitTurn, body.Min.Y > 0), the sticky band check
//     uses view coordinates and keeps the box under the band and inside the text area.
func TestZZRev3HoverLookGuardSplitOppositeBandAndBottomSplit(t *testing.T) {
	t.Run("band_in_left_pane_hover_in_right_pane_and_vice_versa", func(t *testing.T) {
		src := hlStickySrc()
		r := newHovRig(t, map[string]string{"a.go": src})
		r.size = port.Point{X: 1600, Y: 500}
		r.hframe()
		r.w.Run(r.h, CmdTabSplit)
		r.hframe()
		edL, edR := r.w.sides[paneLeft].cur.ed, r.w.sides[paneRight].cur.ed
		lh := r.w.th.RowHeight(r.w.th.Code)

		// Scroll ONLY left pane into StickyOwner so left has a band and right does not.
		edL.Event(r.h, port.ScrollEvent{Pos: port.Point{X: 100, Y: 100}, Delta: port.Point{Y: 12 * lh}, Precise: true})
		r.until("left sticky band", func() bool {
			r.hframe()
			_, _, ok := edL.StickyBand()
			return ok
		})
		_, bandL, okL := edL.StickyBand()
		_, _, okR := edR.StickyBand()
		if !okL || okR {
			t.Fatalf("premise: want band only in left pane (L=%v R=%v)", okL, okR)
		}

		// Right pane has NO sticky band (and CmdTabSplit left focus on right pane).
		// Hover on Name00 (line 3 of file, top == 3*lh) with a 2-line box: fits above
		// Name00 in body (2*lh+2 <= 3*lh); would NOT fit if left's band leaked over.
		bodyR := r.w.bodyOf(paneRight)
		off0 := strings.Index(src, "Name00")
		xR, topR, ok := edR.CharInView(off0 + 2)
		if !ok || topR < 2.5*lh || topR > 3.5*lh {
			t.Fatalf("premise: right pane Name00 top=%v ok=%v", topR, ok)
		}
		pR := port.Point{X: bodyR.Min.X + xR + 1, Y: bodyR.Min.Y + topR + lh/2}
		r.shownAt(pR, "func Helper() HVSIG\nHV2")
		bR, _ := paintBoxAt(r, 2, "HV")
		if !bR.ok || len(bR.lines) != 2 {
			t.Fatalf("right pane (no band) shortened by left's band: %+v", bR)
		}
		revInsideText(t, edR, bodyR, pR.Y, bR)

		// Now hover in LEFT pane (HAS band, while keyboard focus is still on RIGHT pane)
		// on the 3rd line under left's band (room for 1 line only): must shorten to 1 line.
		r.w.hoverEnd()
		r.hframe()
		bodyL := r.w.bodyOf(paneLeft)
		var nameL string
		var topL float32
		for i := range 60 {
			cand := fmt.Sprintf("Name%02d", i)
			if tp, _, _, ok := edL.RowInView(strings.Index(src, cand)); ok && tp-bandL.Max.Y-2*lh > -0.5 && tp-bandL.Max.Y-2*lh < 0.5 {
				nameL, topL = cand, tp
				break
			}
		}
		if nameL == "" {
			t.Fatal("premise: no name 2 rows below left band")
		}
		xL, _, _ := edL.CharInView(strings.Index(src, nameL) + 2)
		pL := port.Point{X: bodyL.Min.X + xL + 1, Y: bodyL.Min.Y + topL + lh/2}
		r.shownAt(pL, hlText)
		bL, _ := paintBoxAt(r, 2, "HV")
		if !bL.ok || len(bL.lines) != 1 || bL.box.Min.Y < bodyL.Min.Y+bandL.Max.Y {
			t.Fatalf("left pane (with band, unfocused) failed to shorten under band: box=%+v bandBot=%v", bL, bodyL.Min.Y+bandL.Max.Y)
		}
		revInsideText(t, edL, bodyL, pL.Y, bL)
	})

	t.Run("bottom_split_sticky_band_view_coords", func(t *testing.T) {
		src := hlStickySrc()
		r := newHovRig(t, map[string]string{"a.go": src})
		r.size = port.Point{X: 900, Y: 800}
		r.hframe()
		r.w.Run(r.h, CmdTabSplit)
		r.w.Run(r.h, CmdSplitTurn)
		r.hframe()
		bodyR := r.w.bodyOf(paneRight)
		if bodyR.Min.Y < 200 || bodyR.Dy() < 150 {
			t.Fatalf("premise: expected bottom split paneRight below y=200, got %v", bodyR)
		}
		edR := r.w.sides[paneRight].cur.ed
		lh := r.w.th.RowHeight(r.w.th.Code)
		edR.Event(r.h, port.ScrollEvent{Pos: port.Point{X: 100, Y: 100}, Delta: port.Point{Y: 12 * lh}, Precise: true})
		r.until("bottom sticky band", func() bool {
			r.hframe()
			_, _, ok := edR.StickyBand()
			return ok
		})
		_, bandR, _ := edR.StickyBand()
		var name string
		var top float32
		for i := range 60 {
			cand := fmt.Sprintf("Name%02d", i)
			if tp, _, _, ok := edR.RowInView(strings.Index(src, cand)); ok && tp-bandR.Max.Y-3*lh > -0.5 && tp-bandR.Max.Y-3*lh < 0.5 {
				name, top = cand, tp
				break
			}
		}
		if name == "" {
			t.Fatal("premise: no name 3 rows below bottom pane's band")
		}
		x, _, _ := edR.CharInView(strings.Index(src, name) + 2)
		p := port.Point{X: bodyR.Min.X + x + 1, Y: bodyR.Min.Y + top + lh/2}
		r.shownAt(p, hlText)
		b, _ := paintBoxAt(r, 2, "HV")
		if !b.ok || len(b.lines) != 2 || b.box.Min.Y < bodyR.Min.Y+bandR.Max.Y || b.box.Max.Y != bodyR.Min.Y+top {
			t.Fatalf("bottom split box=%+v want 2 lines in [%v, %v]", b, bodyR.Min.Y+bandR.Max.Y, bodyR.Min.Y+top)
		}
		revInsideText(t, edR, bodyR, p.Y, b)
	})
}

// Guard (promise 1 & 2, soft wrap): with soft wrap on and a sticky band shown,
// a name on a wrapped continuation row shortens under the band (or stays silent
// when no line fits) and never overhangs the gutter.
func TestZZRev3HoverLookGuardSoftWrapContinuationUnderBand(t *testing.T) {
	var sb strings.Builder
	sb.WriteString("package a\n\nfunc StickyWrapOwner() {\n")
	for i := range 15 {
		fmt.Fprintf(&sb, "\t_ = Pad%02d\n", i)
	}
	sb.WriteString("\t_ = 1 + " + strings.Repeat("Z", 55) + " + ContName\n")
	for i := range 30 {
		fmt.Fprintf(&sb, "\t_ = Tail%02d\n", i)
	}
	sb.WriteString("}\n")
	src := sb.String()

	r := newHovRig(t, map[string]string{"a.go": src})
	r.size = port.Point{X: 520, Y: 500}
	r.w.cur.ed.Wrap = true
	r.hframe()

	ed := r.w.cur.ed
	lh := r.w.th.RowHeight(r.w.th.Code)
	// Scroll so StickyWrapOwner's band is up and ContName's continuation row is 2 rows below band (room for 1 line).
	ed.Event(r.h, port.ScrollEvent{Pos: port.Point{X: 100, Y: 100}, Delta: port.Point{Y: 16 * lh}, Precise: true})
	r.until("sticky band", func() bool {
		r.hframe()
		_, _, ok := ed.StickyBand()
		return ok
	})
	_, band, _ := ed.StickyBand()
	offLine := strings.Index(src, "_ = 1 +")
	offName := strings.Index(src, "ContName")
	_, topLine, ok1 := ed.CharInView(offLine)
	_, topName, ok2 := ed.CharInView(offName)
	if !ok1 || !ok2 || topName <= topLine+0.5 {
		t.Fatalf("premise: ContName not on a wrapped continuation row (lineTop=%v nameTop=%v)", topLine, topName)
	}
	// Adjust scroll so topName == band.Max.Y + 2*lh (room for exactly 1 line).
	ed.Event(r.h, port.ScrollEvent{Pos: port.Point{X: 100, Y: 100}, Delta: port.Point{Y: topName - (band.Max.Y + 2*lh)}, Precise: true})
	r.hframe()
	_, band, okB := ed.StickyBand()
	xName, topName, okN := ed.CharInView(offName)
	if !okB || !okN || topName < band.Max.Y+2*lh-0.5 || topName > band.Max.Y+2*lh+0.5 {
		t.Fatalf("premise: topName=%v want %v (band=%v)", topName, band.Max.Y+2*lh, band)
	}
	body := r.w.fileRect()
	p := port.Point{X: body.Min.X + xName + 8, Y: body.Min.Y + topName + lh/2}
	r.shownAt(p, hlText)
	b, _ := paintBoxAt(r, 2, "HV")
	if !b.ok || len(b.lines) != 1 || b.box.Min.Y < body.Min.Y+band.Max.Y || b.box.Max.Y != body.Min.Y+topName {
		t.Fatalf("wrapped continuation row under band: box=%+v want 1 line in [%v, %v]", b, body.Min.Y+band.Max.Y, body.Min.Y+topName)
	}
	revInsideText(t, ed, body, p.Y, b)

	// Scroll down 1 more row so topName == band.Max.Y + lh (0 lines fit): silent.
	r.w.hoverEnd()
	ed.Event(r.h, port.ScrollEvent{Pos: port.Point{X: 100, Y: 100}, Delta: port.Point{Y: lh}, Precise: true})
	r.hframe()
	xName, topName, _ = ed.CharInView(offName)
	p = port.Point{X: body.Min.X + xName + 8, Y: body.Min.Y + topName + lh/2}
	r.shownAt(p, hlText)
	r.ch.byHover = 0
	b0, _ := paintBoxAt(r, 2, "HV")
	if b0.ok || b0.marks != 0 || r.w.hov.drawn || r.ch.byHover != 0 {
		t.Fatalf("wrapped continuation row with no room painted %+v (drawn=%v frames=%d)", b0, r.w.hov.drawn, r.ch.byHover)
	}
}

// Guard (promise 2, live resize while hover is already up): narrowing the
// window without any pointer move updates the box on the very first resized
// frame — clamping to the new lane, tracking the disappearing fold column, and
// hiding cleanly when the text area collapses (right < left).
func TestZZRev3HoverLookGuardLiveResizeWhileHoverShown(t *testing.T) {
	t.Run("narrow_clamps_live_box_to_new_lane", func(t *testing.T) {
		r := newHovRig(t, map[string]string{"a.go": revFarSrc})
		r.size = port.Point{X: 1800, Y: 400}
		r.hframe()
		p := r.on("Name =", 1)
		r.shownAt(p, revWideText)
		b1, _ := paintBoxAt(r, 2, "HV")
		body1 := r.w.fileRect()
		revInsideText(t, r.w.cur.ed, body1, p.Y, b1)

		// Resize narrower without moving pointer (Name is still under p, and the
		// box must pull left to stay short of the new lane).
		r.size = port.Point{X: 1320, Y: 400}
		b2, _ := paintBoxAt(r, 2, "HV")
		body2 := r.w.fileRect()
		if !in(body2, p) {
			t.Fatalf("premise: pointer %v fell outside narrowed body %v", p, body2)
		}
		_, right2 := revInsideText(t, r.w.cur.ed, body2, p.Y, b2)
		if b2.box.Max.X != right2 || b2.box.Max.X >= b1.box.Max.X {
			t.Fatalf("live resize did not pull box left to new lane %v: before=%v after=%v", right2, b1.box, b2.box)
		}
	})

	t.Run("narrow_across_fold_column_threshold_tracks_gutter", func(t *testing.T) {
		src := "package a\n\n\n\n\nvar (\nVeryLongHelperIdentifier = 1\n)\n"
		r := newHovRig(t, map[string]string{"a.go": src})
		r.size = port.Point{X: 900, Y: 400} // file pane ~450px >= 48*8 (fold column ON)
		r.hframe()
		// Point near the middle of VeryLongHelperIdentifier so it stays on the
		// identifier even after the fold column disappears and text shifts left.
		p := r.on("VeryLongHelperIdentifier", 10)
		r.shownAt(p, "HVSIG func VeryLongHelperIdentifier()")
		b1, _ := paintBoxAt(r, 2, "HV")
		body1 := r.w.fileRect()
		left1, _ := revInsideText(t, r.w.cur.ed, body1, p.Y, b1)
		if b1.box.Min.X != left1 {
			t.Fatalf("wide: box %v not at gutter edge %v", b1.box, left1)
		}

		// Narrow so file pane is ~300px < 48*charW (384px) without moving pointer:
		// fold column disappears and gutter shrinks.
		r.size = port.Point{X: 600, Y: 400}
		b2, _ := paintBoxAt(r, 2, "HV")
		body2 := r.w.fileRect()
		left2, _ := revInsideText(t, r.w.cur.ed, body2, p.Y, b2)
		if left2 >= left1 {
			t.Fatalf("premise: gutter did not shrink when fold column disappeared (%v -> %v)", left1, left2)
		}
		if b2.box.Min.X != left2 {
			t.Fatalf("narrowed: box %v not at new gutter edge %v", b2.box, left2)
		}
	})

	t.Run("collapsed_window_right_less_than_left_paints_nothing", func(t *testing.T) {
		// 10,000-line file has a 5-digit gutter (~72px); at a visible 64px pane
		// (>= minPane), gutter + lane > body.Dx() so TextSpan returns left > right.
		big := revFarSrc + strings.Repeat("\n", 10000)
		r := newHovRig(t, map[string]string{"a.go": big})
		r.size = port.Point{X: 500, Y: 400}
		r.hframe()
		p := r.on("Helper = 1", 1)
		r.shownAt(p, "HVSIG func Helper()")
		if b1, _ := paintBoxAt(r, 2, "HV"); !b1.ok {
			t.Fatal("premise: box not painted before collapse")
		}
		r.size = port.Point{X: 64, Y: 400}
		r.ch.byHover = 0
		b2, _ := paintBoxAt(r, 2, "HV")
		tl, tr := r.w.cur.ed.TextSpan()
		if tl <= tr {
			t.Fatalf("premise: expected collapsed span (tl > tr) at width 64, got [%v, %v]", tl, tr)
		}
		if b2.ok || b2.marks != 0 || r.w.hov.drawn {
			t.Fatalf("collapsed text area painted %+v (drawn=%v)", b2, r.w.hov.drawn)
		}
	})
}

// Guard (promise 2, gutter digit transitions & Editor.TextSpan modes & scales/zoom):
//   - Gutter transitions at 9, 10, 99, 100, 999, 1000, 9999, 10000 lines.
//   - TextSpan before layout, with NoGutter, embedded (no lane), and narrow pane.
//   - Scale 1, Scale 2, Scale 3, and zoomed code size (20px) exact-fit under band.
func TestZZRev3HoverLookGuardGutterDigitsTextSpanAndScales(t *testing.T) {
	t.Run("gutter_digit_transitions", func(t *testing.T) {
		head := "package a\n\n\n\n\nvar (\nHelper = 1\n)\n"
		lefts := map[int]float32{}
		for _, lines := range []int{9, 10, 99, 100, 999, 1000, 9999, 10000} {
			src := head + strings.Repeat("\n", lines-strings.Count(head, "\n")-1)
			r := newHovRig(t, map[string]string{"a.go": src})
			r.size = port.Point{X: 900, Y: 400}
			r.hframe()
			p := r.on("Helper = 1", 1)
			r.shownAt(p, "HVSIG func Helper()")
			b, _ := paintBoxAt(r, 2, "HV")
			body := r.w.fileRect()
			left, _ := revInsideText(t, r.w.cur.ed, body, p.Y, b)
			if b.box.Min.X != left {
				t.Fatalf("%d lines: box %v not at gutter edge %v", lines, b.box, left)
			}
			lefts[lines] = left
		}
		if lefts[9] != lefts[10] || lefts[99] != lefts[100] || lefts[100] != lefts[999] {
			t.Fatalf("3-digit floor changed unexpectedly: %v", lefts)
		}
		if !(lefts[999] < lefts[1000] && lefts[1000] == lefts[9999] && lefts[9999] < lefts[10000]) {
			t.Fatalf("4/5-digit gutter transitions unexpected: %v", lefts)
		}
	})

	t.Run("textspan_modes", func(t *testing.T) {
		r := newHovRig(t, map[string]string{"a.go": revFarSrc})
		// Before first frame: (0, 0).
		ed := view.NewEditor(r.w.cur.doc, r.w.th.Code)
		defer ed.Close()
		if l, rt := ed.TextSpan(); l != 0 || rt != 0 {
			t.Fatalf("before layout: TextSpan() = (%v, %v), want (0, 0)", l, rt)
		}
		// Normal file editor vs NoGutter vs narrow (< laneZone).
		r.size = port.Point{X: 600, Y: 400}
		r.hframe()
		body := r.w.fileRect()
		p := r.on("Helper = 1", 1)
		l, rt := r.w.cur.ed.TextSpan()
		wantL := revTextLeft(r.w.cur.ed, body, p.Y) - body.Min.X
		wantR := revLaneLeft(r.w.cur.ed, body, p.Y) - body.Min.X
		if l != wantL || rt != wantR {
			t.Fatalf("normal TextSpan = (%v, %v), want (%v, %v)", l, rt, wantL, wantR)
		}

		// NoGutter: (0, body.Dx()).
		r.w.cur.ed.NoGutter = true
		r.hframe()
		if l2, rt2 := r.w.cur.ed.TextSpan(); l2 != 0 || rt2 != body.Dx() {
			t.Fatalf("NoGutter TextSpan = (%v, %v), want (0, %v)", l2, rt2, body.Dx())
		}
		r.w.cur.ed.NoGutter = false

		// Very narrow (< laneZone) directly on Editor: right < 0 < left.
		ed.Frame(r.h, port.FrameInfo{Now: time.Now(), Size: port.Point{X: 10, Y: 400}, Scale: 2}, &recCanvas{}, testShaper{W: 8})
		if l3, rt3 := ed.TextSpan(); !(rt3 < 0 && l3 > rt3) {
			t.Fatalf("10px wide TextSpan = (%v, %v), expected right < 0 < left", l3, rt3)
		}
	})

	t.Run("scale_3_and_zoomed_20px_exact_fit_under_band", func(t *testing.T) {
		for _, tc := range []struct {
			name  string
			scale float32
			size  float32
		}{
			{"scale_3_default", 3, 0},
			{"scale_1_zoom_20", 1, 20},
			{"scale_2_zoom_20", 2, 20},
		} {
			t.Run(tc.name, func(t *testing.T) {
				src := hlStickySrc()
				r := newHovRig(t, map[string]string{"a.go": src})
				if tc.size > 0 {
					th := r.w.th
					th.Code.Size = tc.size
					r.w.SetTheme(th)
				}
				r.size = port.Point{X: 900, Y: 600}
				paintBoxAt(r, tc.scale, "")
				ed := r.w.cur.ed
				lh := r.w.th.RowHeight(r.w.th.Code)
				line := max(1, r.w.th.Space.Divider)
				ed.Event(r.h, port.ScrollEvent{Pos: port.Point{X: 100, Y: 100}, Delta: port.Point{Y: 12 * lh}, Precise: true})
				r.until("sticky band", func() bool {
					paintBoxAt(r, tc.scale, "")
					_, _, ok := ed.StickyBand()
					return ok
				})
				_, band, _ := ed.StickyBand()
				name, top := revUnder(t, r, src, band, 3)
				wantTop := band.Max.Y + 2*lh + 2*line // exact fit for 2 lines
				ed.Event(r.h, port.ScrollEvent{Pos: port.Point{X: 100, Y: 100}, Delta: port.Point{Y: top - wantTop}, Precise: true})
				paintBoxAt(r, tc.scale, "")
				gotTop, _, _, _ := ed.RowInView(strings.Index(src, name))
				if gotTop != wantTop {
					t.Fatalf("premise: gotTop=%v want=%v", gotTop, wantTop)
				}
				body := r.w.fileRect()
				p := r.hlAt(src, name)
				r.shownAt(p, hlText)
				b, _ := paintBoxAt(r, tc.scale, "HV")
				if !b.ok || len(b.lines) != 2 || b.box.Min.Y != body.Min.Y+band.Max.Y || b.box.Max.Y != body.Min.Y+gotTop {
					t.Fatalf("exact 2-line fit: box=%+v want [%v, %v]", b, body.Min.Y+band.Max.Y, body.Min.Y+gotTop)
				}
				revInsideText(t, ed, body, p.Y, b)
			})
		}
	})
}
