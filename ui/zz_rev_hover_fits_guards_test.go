package ui

// Passing reviewer guards for hover fits (86fc43657 over origin/editor):
//   - Rows 1..8 with NO sticky band (0, 0, 1..6 lines), no "…" added for room,
//     own "…" from hoverCut / hoverLines preserved, hover kept, drawn & frames
//     accurate, dropped lines never shaped.
//   - Exact fit and fractional scroll with NO sticky band across Scale 1, 2, 3,
//     zoomed 20px, and Compact density (including partly scrolled top row top < 0
//     and 1/3-px short at Scale 3).
//   - Blank-last-line trimming with NO sticky band (single blank, multi-blank,
//     3-line sig + blank + doc, and unshortened middle blank kept).
//   - Width and shaping of shown lines only with NO sticky band (wide dropped
//     line does not widen box or push it left; hidden hover shapes 0 hover lines).
//   - Non-zero body.Min.Y with NO sticky band (bottom split CmdSplitTurn and
//     pane under tab strip + breadcrumbs).
//   - Soft-wrapped continuation row with NO sticky band, folded region above
//     with NO sticky band, 2-row-tall pane (sticky band suppressed by short()),
//     review pane & multibuffer unreachable by hover, and CharInView !ok safety.

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/view"
)

// hfTopSrc builds a Go file with a hoverable identifier Name00..Name15 on
// lines 1..16 (line 0 is `package a`, line 1 is `var Name01 = 1`, etc.),
// with no sticky band at scroll 0.
func hfTopSrc() string {
	var sb strings.Builder
	sb.WriteString("package a\n")
	for i := 1; i <= 15; i++ {
		fmt.Fprintf(&sb, "var Name%02d = 1\n", i)
	}
	return sb.String()
}

// Guard (promise, rows 1..8 with no sticky band):
//   - Row 1 and row 2: nothing painted, drawn false, hover kept (all 6 lines),
//     0 hover frames asked, 0 hover lines shaped, moving off asks 0 frames.
//   - Rows 3..7: first 1..5 lines painted, no "…" added, inside body & text area,
//     bottom on row top, dropped lines never shaped, moving off asks 1 frame.
//   - Row 8: all 6 kept lines painted, line 6 keeps its own "…", 7th never painted.
//   - Cut line 2 (>400 bytes) keeps its own "…" when lines 3..6 are dropped on row 4.
func TestZZRevHoverFitsGuardRows1To8NoBand(t *testing.T) {
	src := hfTopSrc()
	r := newHovRig(t, map[string]string{"a.go": src})
	r.size = port.Point{X: 900, Y: 500}
	r.hframe()
	ed, body := r.w.cur.ed, r.w.fileRect()
	if _, _, on := ed.StickyBand(); on {
		t.Fatal("premise: unexpected sticky band at file top")
	}

	// Row 1 (package a) + Rows 2..8 (Name01..Name07).
	needles := []string{"a\n", "Name01", "Name02", "Name03", "Name04", "Name05", "Name06", "Name07"}
	wants := []int{0, 0, 1, 2, 3, 4, 5, 6}
	offName := port.Point{X: body.Min.X + 2, Y: body.Min.Y + 4} // gutter: no name

	for idx, needle := range needles {
		want := wants[idx]
		t.Run(fmt.Sprintf("row_%d_want_%d", idx+1, want), func(t *testing.T) {
			r.w.hoverEnd()
			r.hframe()
			off := strings.Index(src, needle)
			x, top, ok := ed.CharInView(off)
			if !ok {
				t.Fatalf("premise: %q not in view", needle)
			}
			lh := r.w.th.RowHeight(r.w.th.Code)
			p := port.Point{X: body.Min.X + x + 1, Y: body.Min.Y + top + lh/2}
			r.shownAt(p, hlText)
			r.ch.inval, r.ch.byHover = 0, 0

			sh := &countingShaper{testShaper: testShaper{W: 8}, seen: map[string]int{}}
			c := &hpCanvas{}
			r.w.Frame(r.ch, port.FrameInfo{Now: time.Now(), Size: r.size, Scale: 2}, c, sh)
			b, _ := paintBoxAt(r, 2, "HV")

			if want == 0 {
				if b.ok || b.marks != 0 || r.w.hov.drawn {
					t.Fatalf("row %d: painted with no room: %+v (drawn=%v)", idx+1, b, r.w.hov.drawn)
				}
				if r.ch.byHover != 0 {
					t.Fatalf("row %d: unpainted hover asked %d frames", idx+1, r.ch.byHover)
				}
				if r.w.hov.text != strings.Join(hlShown, "\n") || r.w.hoverShown() == "" {
					t.Fatalf("row %d: hover not kept (text=%q)", idx+1, r.w.hov.text)
				}
				for _, ln := range hlShown {
					if n := sh.seen[ln]; n != 0 {
						t.Fatalf("row %d: hidden hover shaped %q %d times", idx+1, ln, n)
					}
				}
				r.move(offName)
				if r.ch.byHover != 0 {
					t.Fatalf("row %d: moving off unpainted hover asked %d frames", idx+1, r.ch.byHover)
				}
				return
			}

			if !b.ok || !r.w.hov.drawn {
				t.Fatalf("row %d: expected %d-line box, got ok=%v drawn=%v", idx+1, want, b.ok, r.w.hov.drawn)
			}
			if b.box.Min.Y < body.Min.Y || b.box.Max.Y != body.Min.Y+top {
				t.Fatalf("row %d: box %v want inside body %v with Max.Y=%v", idx+1, b.box, body, body.Min.Y+top)
			}
			if got := r.hlBoxLines(b); got != want {
				t.Fatalf("row %d: %d rows in box, want %d", idx+1, got, want)
			}
			if strings.Join(b.lines, "|") != strings.Join(hlShown[:want], "|") {
				t.Fatalf("row %d: lines %q, want %q", idx+1, b.lines, hlShown[:want])
			}
			if want < 6 && strings.HasSuffix(b.lines[want-1], "…") {
				t.Fatalf("row %d: room drop added ellipsis to %q", idx+1, b.lines[want-1])
			}
			if r.w.hov.text != strings.Join(hlShown, "\n") {
				t.Fatalf("row %d: stored text altered to %q", idx+1, r.w.hov.text)
			}
			for _, ln := range hlShown[want:] {
				if n := sh.seen[ln]; n != 0 {
					t.Fatalf("row %d: dropped line %q was shaped %d times", idx+1, ln, n)
				}
			}
			revInsideText(t, ed, body, p.Y, b)
			r.ch.inval, r.ch.byHover = 0, 0
			r.move(offName)
			if r.ch.byHover != 1 {
				t.Fatalf("row %d: moving off drawn box asked %d hover frames, want 1", idx+1, r.ch.byHover)
			}
		})
	}

	t.Run("cut_line_2_keeps_own_ellipsis_when_line_3_dropped_no_band", func(t *testing.T) {
		r.w.hoverEnd()
		r.size = port.Point{X: 4000, Y: 500}
		r.hframe()
		off := strings.Index(src, "Name03") // row 4: room for 2 lines
		x, top, _ := ed.CharInView(off)
		lh := r.w.th.RowHeight(r.w.th.Code)
		body := r.w.fileRect()
		p := port.Point{X: body.Min.X + x + 1, Y: body.Min.Y + top + lh/2}
		long := "HVL" + strings.Repeat("x", 500) + " tail"
		r.shownAt(p, "func Helper() HVSIG\n"+long+"\nHV3_DROPPED")
		b, c := paintBoxAt(r, 2, "HV")
		if !b.ok || r.hlBoxLines(b) != 2 || len(b.lines) != 2 {
			t.Fatalf("box=%+v, want 2 lines", b)
		}
		if !strings.HasPrefix(b.lines[1], "HVL") || !strings.HasSuffix(b.lines[1], "…") {
			t.Fatalf("cut line 2 lost its own ellipsis: %q", b.lines[1])
		}
		for _, g := range c.glyphs {
			if strings.Contains(g.text, "HV3_DROPPED") {
				t.Fatal("dropped line 3 was painted")
			}
		}
	})
}

// Guard (exact fit, negative top, fractional scroll, scales 1/2/3, zoomed, compact):
// with NO sticky band, verifies top < 0 (partly scrolled row 0), exact 1-line and
// 2-line fit, 1-px short (and 1/3-px short at Scale 3) across scales and densities.
func TestZZRevHoverFitsGuardExactFitFractionalScrollAndScales(t *testing.T) {
	src := hfTopSrc()
	configs := []struct {
		name    string
		scale   float32
		size    float32
		compact bool
	}{
		{"scale_1_default", 1, 0, false},
		{"scale_2_default", 2, 0, false},
		{"scale_3_default", 3, 0, false},
		{"scale_1_zoom_20", 1, 20, false},
		{"scale_2_zoom_20", 2, 20, false},
		{"scale_2_compact", 2, 0, true},
	}

	for _, cfg := range configs {
		t.Run(cfg.name, func(t *testing.T) {
			r := newHovRig(t, map[string]string{"a.go": src})
			if cfg.size > 0 || cfg.compact {
				th := r.w.th
				if cfg.size > 0 {
					th.Code.Size = cfg.size
				}
				if cfg.compact {
					th.Density = view.DensityCompact
				}
				r.w.SetTheme(th)
			}
			r.size = port.Point{X: 900, Y: 500}
			paintBoxAt(r, cfg.scale, "")
			ed := r.w.cur.ed
			lh := r.w.th.RowHeight(r.w.th.Code)
			line := max(1, r.w.th.Space.Divider)

			// 1. Row 0 partly scrolled above pane top (top < 0): silent, no panic, hover kept.
			ed.Event(r.h, port.ScrollEvent{Pos: port.Point{X: 100, Y: 100}, Delta: port.Point{Y: lh / 2}, Precise: true})
			paintBoxAt(r, cfg.scale, "")
			off0 := strings.Index(src, "a\n")
			x0, top0, ok0 := ed.CharInView(off0)
			if !ok0 || top0 >= 0 || top0+lh <= 2 {
				t.Fatalf("premise: row 0 not partly above pane top (top=%v lh=%v ok=%v)", top0, lh, ok0)
			}
			body := r.w.fileRect()
			p0 := port.Point{X: body.Min.X + x0 + 1, Y: body.Min.Y + (top0+lh)/2}
			r.shownAt(p0, hlText)
			r.ch.byHover = 0
			if b, _ := paintBoxAt(r, cfg.scale, "HV"); b.ok || b.marks != 0 || r.w.hov.drawn || r.ch.byHover != 0 || r.w.hoverShown() == "" {
				t.Fatalf("negative top (%v): painted %+v drawn=%v frames=%d shown=%q", top0, b, r.w.hov.drawn, r.ch.byHover, r.w.hoverShown())
			}

			// 2. Exact fit & 1-px short for 1 line and 2 lines (plus 1/3-px short at Scale 3).
			type step struct {
				name  string
				delta float32 // target top = k*lh + 2*line + delta
				k     int
				want  int
			}
			steps := []step{
				{"exact_1_line", 0, 1, 1},
				{"1px_short_of_1", -1, 1, 0},
				{"exact_2_lines", 0, 2, 2},
				{"1px_short_of_2", -1, 2, 1},
			}
			if cfg.scale == 3 {
				steps = append(steps, step{"third_px_short_of_2", -1.0 / 3.0, 2, 1})
			}

			offName := strings.Index(src, "Name04")
			for _, st := range steps {
				t.Run(st.name, func(t *testing.T) {
					r.w.hoverEnd()
					paintBoxAt(r, cfg.scale, "")
					wantTop := float32(st.k)*lh + 2*line + st.delta
					for range 2 { // align from any prior fractional scroll (scrollY vs snapPx)
						_, curTop, _ := ed.CharInView(offName)
						if curTop-wantTop < 0.01 && wantTop-curTop < 0.01 {
							break
						}
						ed.Event(r.h, port.ScrollEvent{Pos: port.Point{X: 100, Y: 100}, Delta: port.Point{Y: curTop - wantTop}, Precise: true})
						paintBoxAt(r, cfg.scale, "")
					}
					if _, _, on := ed.StickyBand(); on {
						t.Fatal("premise: unexpected sticky band")
					}
					x, gotTop, ok := ed.CharInView(offName)
					if !ok || gotTop-wantTop > 0.01 || wantTop-gotTop > 0.01 {
						t.Fatalf("premise: gotTop=%v want=%v ok=%v", gotTop, wantTop, ok)
					}
					body := r.w.fileRect()
					p := port.Point{X: body.Min.X + x + 2, Y: body.Min.Y + gotTop + lh/2}
					r.shownAt(p, hlText)
					r.ch.byHover = 0
					b, _ := paintBoxAt(r, cfg.scale, "HV")
					if st.want == 0 {
						if b.ok || b.marks != 0 || r.w.hov.drawn || r.ch.byHover != 0 || r.w.hoverShown() == "" {
							t.Fatalf("short of 1 line (top=%v): painted %+v drawn=%v frames=%d", gotTop, b, r.w.hov.drawn, r.ch.byHover)
						}
						return
					}
					if !b.ok || len(b.lines) != st.want || r.hlBoxLines(b) != st.want {
						t.Fatalf("top=%v: box=%+v want %d lines", gotTop, b, st.want)
					}
					if b.box.Min.Y < body.Min.Y || b.box.Max.Y != body.Min.Y+gotTop {
						t.Fatalf("top=%v: box=%v outside body=%v or bottom != %v", gotTop, b.box, body, body.Min.Y+gotTop)
					}
					if st.delta == 0 && b.box.Min.Y != body.Min.Y {
						t.Fatalf("exact fit: box.Min.Y=%v want body.Min.Y=%v", b.box.Min.Y, body.Min.Y)
					}
					revInsideText(t, ed, body, p.Y, b)
				})
			}
		})
	}
}

// Guard (blank-last-line trimming with NO sticky band):
// shortening never leaves a trailing blank row (single blank, multi-blank,
// 3-line sig + blank + doc), while unshortened middle blanks are preserved.
func TestZZRevHoverFitsGuardBlankLastLineNoBand(t *testing.T) {
	src := hfTopSrc()
	r := newHovRig(t, map[string]string{"a.go": src})
	r.size = port.Point{X: 900, Y: 500}
	r.hframe()
	ed, body := r.w.cur.ed, r.w.fileRect()
	lh := r.w.th.RowHeight(r.w.th.Code)
	pad := r.w.th.Space.BoxPad + max(1, r.w.th.Space.Divider)

	pointOn := func(name string) port.Point {
		x, top, ok := ed.CharInView(strings.Index(src, name))
		if !ok {
			t.Fatalf("premise: %q not in view", name)
		}
		return port.Point{X: body.Min.X + x + 2, Y: body.Min.Y + top + lh/2}
	}

	t.Run("row_4_sig_blank_doc_shows_1_row_not_2", func(t *testing.T) {
		r.w.hoverEnd()
		r.hframe()
		r.shownAt(pointOn("Name03"), "func Helper() HVSIG\n\nHVDOC_WIDE_"+strings.Repeat("w", 40))
		sh := &countingShaper{testShaper: testShaper{W: 8}, seen: map[string]int{}}
		c := &hpCanvas{}
		r.w.Frame(r.ch, port.FrameInfo{Now: time.Now(), Size: r.size, Scale: 2}, c, sh)
		b, _ := paintBoxAt(r, 2, "HV")
		if !b.ok || len(b.lines) != 1 || b.lines[0] != "func Helper() HVSIG" || r.hlBoxLines(b) != 1 {
			t.Fatalf("row 4 sig/blank/doc: rows=%d lines=%q box=%+v", r.hlBoxLines(b), b.lines, b)
		}
		if wantW := r.w.width("func Helper() HVSIG") + 2*pad; b.box.Dx() != wantW {
			t.Fatalf("box width %v, want %v (signature only)", b.box.Dx(), wantW)
		}
		for s := range sh.seen {
			if strings.HasPrefix(s, "HVDOC_WIDE_") {
				t.Fatalf("dropped doc line %q was shaped", s)
			}
		}
	})

	t.Run("row_5_double_blank_trims_both_blanks", func(t *testing.T) {
		r.w.hoverEnd()
		r.hframe()
		// 4 lines: ["func Helper() HVSIG", "", "", "HVDOC"]; row 5 has room for 3 -> trims both blanks to 1.
		r.shownAt(pointOn("Name04"), "func Helper() HVSIG\n\n\nHVDOC")
		b, _ := paintBoxAt(r, 2, "HV")
		if !b.ok || len(b.lines) != 1 || r.hlBoxLines(b) != 1 {
			t.Fatalf("row 5 double blank: rows=%d lines=%q box=%+v", r.hlBoxLines(b), b.lines, b)
		}
	})

	t.Run("row_6_three_line_sig_blank_doc_shows_3_rows", func(t *testing.T) {
		r.w.hoverEnd()
		r.hframe()
		text := "```go\nfunc Helper(\n\tx int,\n) HVSIG\n```\n\nHVDOC one"
		r.shownAt(pointOn("Name05"), text) // row 6: room for 4, 4th line is blank -> 3 rows
		b, _ := paintBoxAt(r, 2, "HV")
		if !b.ok || len(b.lines) != 3 || r.hlBoxLines(b) != 3 {
			t.Fatalf("row 6 3-line sig/blank/doc: rows=%d lines=%q box=%+v", r.hlBoxLines(b), b.lines, b)
		}
	})

	t.Run("row_5_unshortened_keeps_middle_blank_row", func(t *testing.T) {
		r.w.hoverEnd()
		r.hframe()
		r.shownAt(pointOn("Name04"), "func Helper() HVSIG\n\nHVDOC one") // 3 lines fit in room 3
		b, _ := paintBoxAt(r, 2, "HV")
		if !b.ok || len(b.lines) != 2 || r.hlBoxLines(b) != 3 {
			t.Fatalf("row 5 unshortened middle blank: rows=%d lines=%q box=%+v", r.hlBoxLines(b), b.lines, b)
		}
	})
}

// Guard (width and shaping of shown lines only, no sticky band):
// a wide line dropped for room never widens the box or gets shaped; the same
// line kept on the next row widens the box.
func TestZZRevHoverFitsGuardWidthAndShapingNoBand(t *testing.T) {
	src := hfTopSrc()
	r := newHovRig(t, map[string]string{"a.go": src})
	r.size = port.Point{X: 900, Y: 500}
	r.hframe()
	ed, body := r.w.cur.ed, r.w.fileRect()
	lh := r.w.th.RowHeight(r.w.th.Code)
	pad := r.w.th.Space.BoxPad + max(1, r.w.th.Space.Divider)

	wideLine := "HVLONG " + strings.Repeat("w", 30)
	text := "func Helper() HVSIG\n" + wideLine

	// Row 3 (Name02): room for 1 line only.
	x3, top3, _ := ed.CharInView(strings.Index(src, "Name02"))
	p3 := port.Point{X: body.Min.X + x3 + 2, Y: body.Min.Y + top3 + lh/2}
	r.shownAt(p3, text)
	sh := &countingShaper{testShaper: testShaper{W: 8}, seen: map[string]int{}}
	r.w.Frame(r.ch, port.FrameInfo{Now: time.Now(), Size: r.size, Scale: 2}, &hpCanvas{}, sh)
	b1, _ := paintBoxAt(r, 2, "HV")
	if !b1.ok || len(b1.lines) != 1 {
		t.Fatalf("row 3: expected 1 line, got %+v", b1)
	}
	if want := r.w.width("func Helper() HVSIG") + 2*pad; b1.box.Dx() != want {
		t.Fatalf("row 3: width=%v want=%v (dropped line widened box)", b1.box.Dx(), want)
	}
	if sh.seen[wideLine] != 0 {
		t.Fatalf("row 3: dropped wide line was shaped %d times", sh.seen[wideLine])
	}

	// Row 4 (Name03): room for both lines -> widens to wideLine.
	r.w.hoverEnd()
	r.hframe()
	x4, top4, _ := ed.CharInView(strings.Index(src, "Name03"))
	p4 := port.Point{X: body.Min.X + x4 + 2, Y: body.Min.Y + top4 + lh/2}
	r.shownAt(p4, text)
	b2, _ := paintBoxAt(r, 2, "HV")
	if !b2.ok || len(b2.lines) != 2 {
		t.Fatalf("row 4: expected 2 lines, got %+v", b2)
	}
	if want := r.w.width(wideLine) + 2*pad; b2.box.Dx() != want {
		t.Fatalf("row 4: width=%v want=%v", b2.box.Dx(), want)
	}
}

// Guard (non-zero body.Min.Y with NO sticky band):
// verifies bottom split (CmdSplitTurn, body.Min.Y > 200) and a pane under a
// tab strip + breadcrumbs (2 tabs open) compute top/usable in view coordinates
// and keep the box strictly inside body and the text area.
func TestZZRevHoverFitsGuardNonZeroBodyTopNoBand(t *testing.T) {
	t.Run("bottom_split_lower_pane_no_band", func(t *testing.T) {
		src := hfTopSrc()
		r := newHovRig(t, map[string]string{"a.go": src})
		r.size = port.Point{X: 900, Y: 800}
		r.hframe()
		r.w.Run(r.h, CmdTabSplit)
		r.w.Run(r.h, CmdSplitTurn)
		r.hframe()

		bodyR := r.w.bodyOf(paneRight)
		edR := r.w.sides[paneRight].cur.ed
		if bodyR.Min.Y < 200 || bodyR.Dy() < 200 {
			t.Fatalf("premise: expected bottom split lower pane below y=200, got %v", bodyR)
		}
		if _, _, on := edR.StickyBand(); on {
			t.Fatal("premise: unexpected sticky band in lower pane")
		}
		lh := r.w.th.RowHeight(r.w.th.Code)

		for _, tc := range []struct {
			needle string
			want   int
		}{{"a\n", 0}, {"Name01", 0}, {"Name02", 1}, {"Name03", 2}} {
			r.w.hoverEnd()
			r.hframe()
			x, top, ok := edR.CharInView(strings.Index(src, tc.needle))
			if !ok {
				t.Fatalf("premise: %q not in view", tc.needle)
			}
			p := port.Point{X: bodyR.Min.X + x + 1, Y: bodyR.Min.Y + top + lh/2}
			r.shownAt(p, hlText)
			r.ch.byHover = 0
			b, _ := paintBoxAt(r, 2, "HV")
			if tc.want == 0 {
				if b.ok || b.marks != 0 || r.w.hov.drawn || r.ch.byHover != 0 {
					t.Fatalf("%q in bottom split: painted %+v drawn=%v frames=%d", tc.needle, b, r.w.hov.drawn, r.ch.byHover)
				}
				continue
			}
			if !b.ok || len(b.lines) != tc.want || r.hlBoxLines(b) != tc.want {
				t.Fatalf("%q in bottom split: box=%+v want %d lines", tc.needle, b, tc.want)
			}
			if b.box.Min.Y < bodyR.Min.Y || b.box.Max.Y != bodyR.Min.Y+top {
				t.Fatalf("%q in bottom split: box=%v escaped bodyR=%v (want Max.Y=%v)", tc.needle, b.box, bodyR, bodyR.Min.Y+top)
			}
			revInsideText(t, edR, bodyR, p.Y, b)
		}
	})

	t.Run("under_tab_strip_and_breadcrumbs_no_band", func(t *testing.T) {
		src := hfTopSrc()
		r := newHovRig(t, map[string]string{"a.go": src, "b.go": "package a\n"})
		r.showTab("b.go")
		r.showTab("a.go") // tab strip + breadcrumbs header both present
		r.hframe()
		body := r.w.fileRect()
		head := r.w.headOf(paneLeft)
		if body.Min.Y < head.Max.Y || body.Min.Y < 50 {
			t.Fatalf("premise: expected tab strip + header above body (head=%v body=%v)", head, body)
		}
		ed := r.w.cur.ed
		lh := r.w.th.RowHeight(r.w.th.Code)

		for _, tc := range []struct {
			needle string
			want   int
		}{{"Name02", 1}, {"Name03", 2}} {
			r.w.hoverEnd()
			r.hframe()
			x, top, _ := ed.CharInView(strings.Index(src, tc.needle))
			p := port.Point{X: body.Min.X + x + 1, Y: body.Min.Y + top + lh/2}
			r.shownAt(p, hlText)
			b, _ := paintBoxAt(r, 2, "HV")
			if !b.ok || len(b.lines) != tc.want || b.box.Min.Y < body.Min.Y || b.box.Min.Y < head.Max.Y || b.box.Max.Y != body.Min.Y+top {
				t.Fatalf("%q under tab strip: box=%+v body=%v head=%v", tc.needle, b, body, head)
			}
			revInsideText(t, ed, body, p.Y, b)
		}
	})
}

// Guard (soft-wrap continuation row, folded region above, 2-row-tall pane,
// review pane & multibuffer unreachable, and CharInView !ok safety):
// all with NO sticky band.
func TestZZRevHoverFitsGuardWrapFoldTwoRowPaneAndNonFilePanes(t *testing.T) {
	t.Run("soft_wrap_continuation_row_no_band", func(t *testing.T) {
		// Line 1 wraps across multiple visual rows right at the top of the file (no sticky band).
		src := "package a\nvar _ = " + strings.Repeat("Z", 55) + " + WrapRow2Name + " + strings.Repeat("Y", 55) + " + WrapRow3Name\n"
		r := newHovRig(t, map[string]string{"a.go": src})
		r.size = port.Point{X: 520, Y: 400}
		r.w.cur.ed.Wrap = true
		r.hframe()
		ed, body := r.w.cur.ed, r.w.fileRect()
		lh := r.w.th.RowHeight(r.w.th.Code)

		for _, name := range []string{"WrapRow2Name", "WrapRow3Name"} {
			r.w.hoverEnd()
			r.hframe()
			off := strings.Index(src, name)
			x, top, ok := ed.CharInView(off)
			if !ok {
				t.Fatalf("premise: %q not in view", name)
			}
			// Verify it's actually on a continuation visual row (top >= 2*lh).
			if top < 2*lh-0.5 {
				t.Fatalf("premise: %q top=%v expected >= 2*lh (%v)", name, top, 2*lh)
			}
			want := min(len(hlShown), r.hlFits(top))
			p := port.Point{X: body.Min.X + x + 4, Y: body.Min.Y + top + lh/2}
			r.shownAt(p, hlText)
			b, _ := paintBoxAt(r, 2, "HV")
			if !b.ok || len(b.lines) != want || b.box.Min.Y < body.Min.Y || b.box.Max.Y != body.Min.Y+top {
				t.Fatalf("%q (top=%v, want=%d): box=%+v body=%v", name, top, want, b, body)
			}
			revInsideText(t, ed, body, p.Y, b)
		}
	})

	t.Run("folded_region_above_shortens_instead_of_silent", func(t *testing.T) {
		src := "package a\nfunc FoldMe() {\n\t_ = 1\n\t_ = 2\n\t_ = 3\n\t_ = 4\n\t_ = 5\n\t_ = 6\n\t_ = 7\n}\nvar AfterFold = 1\n"
		r := newHovRig(t, map[string]string{"a.go": src})
		r.size = port.Point{X: 900, Y: 400}
		r.hframe()
		ed := r.w.cur.ed
		foldOff := strings.Index(src, "func FoldMe")
		ed.SelectRange(r.h, foldOff, foldOff)
		r.hframe()
		if !ed.Fold() {
			t.Fatal("premise: Fold() failed")
		}
		r.hframe()
		if ed.Folded(1) == 0 {
			t.Fatal("premise: line 1 not folded")
		}
		// After folding lines 1..9, AfterFold sits at visual row 2 (top == 2*lh): room for 1 line.
		off := strings.Index(src, "AfterFold")
		x, top, ok := ed.CharInView(off)
		lh := r.w.th.RowHeight(r.w.th.Code)
		if !ok || top < 2*lh-0.5 || top > 2*lh+0.5 {
			t.Fatalf("premise: AfterFold top=%v want 2*lh (%v)", top, 2*lh)
		}
		body := r.w.fileRect()
		p := port.Point{X: body.Min.X + x + 2, Y: body.Min.Y + top + lh/2}
		r.shownAt(p, hlText)
		b, _ := paintBoxAt(r, 2, "HV")
		if !b.ok || len(b.lines) != 1 || b.lines[0] != "func Helper() HVSIG" || b.box.Min.Y < body.Min.Y || b.box.Max.Y != body.Min.Y+top {
			t.Fatalf("folded above: box=%+v want 1 line above top=%v in body=%v", b, top, body)
		}
		revInsideText(t, ed, body, p.Y, b)
	})

	t.Run("pane_two_rows_tall_suppresses_band_and_shortens_cleanly", func(t *testing.T) {
		src := hlStickySrc()
		r := newHovRig(t, map[string]string{"a.go": src})
		th := r.w.th
		th.Code.Size = 24 // lh = 36 -> 2 rows = 72px (>= minPane=60, < 3*36-0.5=107.5 so sticky band off)
		r.w.SetTheme(th)
		lh := r.w.th.RowHeight(r.w.th.Code)
		line := max(1, r.w.th.Space.Divider)
		// Single tab: PaneHeader + KeyStrip + 2*lh.
		r.size = port.Point{X: 900, Y: r.w.th.Space.PaneHeader + r.w.th.Space.KeyStrip + 2*lh}
		r.hframe()
		ed, body := r.w.cur.ed, r.w.fileRect()
		if body.Dy() < 60 || body.Dy() >= 3*lh-0.5 {
			t.Fatalf("premise: body.Dy()=%v want in [60, %v)", body.Dy(), 3*lh-0.5)
		}
		// Scroll deep into StickyOwner; short() must suppress the sticky band.
		ed.Event(r.h, port.ScrollEvent{Pos: port.Point{X: 100, Y: 10}, Delta: port.Point{Y: 12 * lh}, Precise: true})
		r.hframe()
		if _, _, on := ed.StickyBand(); on {
			t.Fatal("premise: sticky band should be suppressed in 2-row pane")
		}
		// Find a name near the top of the 2-row pane, scroll it to top == lh (silent),
		// then top == lh + 2*line (exact 1-line fit with bottom still inside body!).
		off := strings.Index(src, "Name12")
		_, curTop, _ := ed.CharInView(off)
		ed.Event(r.h, port.ScrollEvent{Pos: port.Point{X: 100, Y: 10}, Delta: port.Point{Y: curTop - lh}, Precise: true})
		r.hframe()
		x, top, _ := ed.CharInView(off)
		p := port.Point{X: body.Min.X + x + 2, Y: body.Min.Y + top + lh/2}
		r.shownAt(p, hlText)
		if b, _ := paintBoxAt(r, 2, "HV"); b.ok || b.marks != 0 || r.w.hov.drawn {
			t.Fatalf("2-row pane row 2 (top=%v): painted %+v", top, b)
		}
		// Scroll up by 2*line so top == lh + 2*line: 1 line fits, and Name12 still has lh-2*line visible inside body!
		r.w.hoverEnd()
		ed.Event(r.h, port.ScrollEvent{Pos: port.Point{X: 100, Y: 10}, Delta: port.Point{Y: -2 * line}, Precise: true})
		r.hframe()
		x, top, _ = ed.CharInView(off)
		p = port.Point{X: body.Min.X + x + 2, Y: body.Min.Y + top + 4}
		if !in(body, p) || top != lh+2*line {
			t.Fatalf("premise: top=%v want %v, p=%v body=%v", top, lh+2*line, p, body)
		}
		r.shownAt(p, hlText)
		b, _ := paintBoxAt(r, 2, "HV")
		if !b.ok || len(b.lines) != 1 || b.box.Min.Y != body.Min.Y || b.box.Max.Y != body.Min.Y+top {
			t.Fatalf("2-row pane exact 1-line fit: box=%+v want [%v, %v]", b, body.Min.Y, body.Min.Y+top)
		}
		revInsideText(t, ed, body, p.Y, b)
	})

	t.Run("review_pane_and_multibuffer_never_arm_hover", func(t *testing.T) {
		// 1. Review pane: hover over Go code in review list must not arm or ask.
		l, _, s := foldSurface(t, 0)
		w := l.W
		w.Event(s.h, port.FocusEvent{Focused: true})
		ft := &hovTimer{}
		w.hov.timer = ft
		asked := 0
		w.SetHover(func(context.Context, DefRequest) (string, string, error) {
			asked++
			return "func Helper() HVSIG", "", nil
		})
		_, _, textID := onlyItem(t, w)
		tr, ok := w.ReviewList().ItemRect(textID)
		if !ok {
			t.Fatal("premise: review code item not painted")
		}
		rvPt := reviewPoint(w, port.Point{X: tr.Min.X + 40, Y: tr.Min.Y + w.th.RowHeight(w.th.Code)/2})
		w.Event(s.h, port.PointerEvent{Kind: port.PointerMove, Pos: rvPt})
		if w.hov.armed || ft.resets != 0 {
			t.Fatalf("review pane armed hover (armed=%v resets=%d)", w.hov.armed, ft.resets)
		}
		if cb := ft.expire(w); cb != nil {
			cb()
		}
		s.frame()
		if asked != 0 || w.hov.drawn {
			t.Fatalf("review pane asked=%d drawn=%v", asked, w.hov.drawn)
		}

		// 2. Multibuffer (search results): hover over Go excerpt must not arm or ask.
		mw, ms := shapeWorkspace(t, map[string]string{"a.go": hfTopSrc(), "c.go": hfTopSrc()}, "a.go")
		mw.Event(ms.h, port.FocusEvent{Focused: true})
		mft := &hovTimer{}
		mw.hov.timer = mft
		mAsked := 0
		mw.SetHover(func(context.Context, DefRequest) (string, string, error) {
			mAsked++
			return "func Helper() HVSIG", "", nil
		})
		if err := mw.OpenMultibuffer(ms.h, []string{"c.go:1-10"}); err != nil {
			t.Fatal(err)
		}
		ms.settle()
		ml := mw.listResults().list
		var exID view.ItemID
		for _, it := range ml.PaintedItems() {
			if !it.Head {
				exID = it.ID
				break
			}
		}
		if exID == 0 {
			t.Fatal("premise: no multibuffer excerpt painted")
		}
		exTop, _ := ml.TextOrigin(exID)
		exEd := ml.EditorOf(exID)
		exX, exRowTop, exOK := exEd.CharInView(strings.Index(hfTopSrc(), "Name03"))
		if !exOK {
			t.Fatal("premise: Name03 not in multibuffer view")
		}
		mbPt := reviewPoint(mw, port.Point{X: exX + 4, Y: exTop + exRowTop + mw.th.RowHeight(mw.th.Code)/2})
		mw.Event(ms.h, port.PointerEvent{Kind: port.PointerMove, Pos: mbPt})
		if mw.hov.armed || mft.resets != 0 {
			t.Fatalf("multibuffer armed hover (armed=%v resets=%d)", mw.hov.armed, mft.resets)
		}
		if cb := mft.expire(mw); cb != nil {
			cb()
		}
		ms.frame()
		if mAsked != 0 || mw.hov.drawn {
			t.Fatalf("multibuffer asked=%d drawn=%v", mAsked, mw.hov.drawn)
		}
	})

	t.Run("charInView_not_ok_returns_cleanly_without_panic", func(t *testing.T) {
		r := newHovRig(t, hpFiles())
		p := r.on("Helper()", 1)
		r.shownAt(p, hlText)
		if b := r.paint(); !b.ok || !r.w.hov.drawn {
			t.Fatal("premise: expected box painted before reshape")
		}
		// Trigger SetTheme with a new font size so ed.reshape() zeros ed.lineH before the next ed.Frame.
		// Calling paintHover directly now hits CharInView -> !ok (0, 0, false) if hoverShown passes,
		// or returns cleanly if hoverShown rejects. Either way: no panic, drawn=false, nothing painted.
		th := r.w.th
		th.Code.Size = 18
		r.w.SetTheme(th)
		if _, _, ok := r.w.cur.ed.CharInView(r.w.hov.key.from); ok {
			t.Fatal("premise: expected CharInView !ok right after SetTheme size change")
		}
		c := &hpCanvas{}
		r.w.paintHover(c)
		if r.w.hov.drawn || len(c.fills) != 0 || len(c.glyphs) != 0 {
			t.Fatalf("CharInView !ok painted fills=%d glyphs=%d drawn=%v", len(c.fills), len(c.glyphs), r.w.hov.drawn)
		}
	})
}
