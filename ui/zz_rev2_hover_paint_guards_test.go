package ui

// Round-2 reviewer guards for hover paint (6306859ba over 0b1f26ef2).
// Passing tests covering the round-2 new surfaces:
//  - Surface (i): shaped hov.text stored once, empty-after-shaping == refusal,
//    middle blank lines, spaces-only, blank counter near hoverMax cap.
//  - Surface (ii): hov.drawn accuracy across normal move-off, hidden-next-frame,
//    no-room-next-frame, same-Frame hoverCheck dismissal.
//  - Surface (iv): refused MayClose and gate.Reset leave hoverEnd able to ask frames.
//  - Surface (v): 397/398/399/400/401 byte cuts, UTF-8 straddling, tab expansion
//    past 400 bytes, 6th line ending in single ellipsis from gopls.
//  - Surface (vi): empty-box guard when 0 < bw-2*pad < glyph width, Scale 1 & 2.

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
)

// Guard (Surfaces i & v): shaped text storage, empty-after-shaping matches
// refusal everywhere, blank-line handling near hoverMax, and hoverCut byte/UTF-8/tab bounds.
func TestZZRev2HoverPaintGuardShapedTextAndBounds(t *testing.T) {
	t.Run("non_empty_shaped_to_empty_behaves_as_refusal", func(t *testing.T) {
		for _, tc := range []struct{ name, text string }{
			{"fences_only", "```go\n```\n"},
			{"crlf_fences_only", "```go\r\n\r\n```\r\n"},
			{"spaces_only", "     "},
			{"link_only_crlf", "[G]: file:///tmp/a.go\r\n"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				r := newHovRig(t, hpFiles())
				p := r.on("Helper()", 1)
				p2 := r.on("Helper()", 3)
				off := r.on(":= Other", 2)
				r.move(p)
				r.fire()
				r.asked().reply <- hovReply{text: tc.text}
				r.settled()
				if r.w.hov.text != "" || r.w.hoverShown() != "" {
					t.Fatalf("stored=%q shown=%q, want empty", r.w.hov.text, r.w.hoverShown())
				}
				if r.w.hov.key == (hoverKey{}) {
					t.Fatal("key dropped: would re-ask on same token")
				}
				// Moving within the same token must NOT ask a second time.
				r.move(p2)
				r.fire()
				r.noAsk("same token after empty-after-shaping")
				// Moving off must ask ZERO frames.
				r.ch.inval, r.ch.byHover = 0, 0
				r.move(off)
				if r.ch.byHover != 0 {
					t.Fatalf("move off asked %d hover frames, want 0", r.ch.byHover)
				}
			})
		}
	})

	t.Run("blank_lines_and_cap_counts", func(t *testing.T) {
		for _, tc := range []struct {
			name, in string
			want     []string
		}{
			{"5_lines_blank_7th_text", "1\n2\n3\n4\n5\n\n7", []string{"1", "2", "3", "4", "5", "…"}},
			{"4_lines_blank_6th_text", "1\n2\n3\n4\n\n6", []string{"1", "2", "3", "4", "", "6"}},
			{"4_lines_2blanks_7th_text", "1\n2\n3\n4\n\n\n7", []string{"1", "2", "3", "4", "", "…"}},
			{"6_lines_trailing_blanks", "1\n2\n3\n4\n5\n6\n\n\n", []string{"1", "2", "3", "4", "5", "6"}},
			{"6_lines_blank_7th_text", "1\n2\n3\n4\n5\n6\n\n7", []string{"1", "2", "3", "4", "5", "6…"}},
			{"5_lines_many_blanks_then_text", "1\n2\n3\n4\n5\n\n\n\n\n7", []string{"1", "2", "3", "4", "5", "…"}},
			{"sixth_line_single_ellipsis_from_gopls", "1\n2\n3\n4\n5\nfoo…\n7", []string{"1", "2", "3", "4", "5", "foo…"}},
		} {
			t.Run(tc.name, func(t *testing.T) {
				got := hoverLines(tc.in)
				if len(got) > hoverMax {
					t.Fatalf("len=%d > hoverMax=%d (%q)", len(got), hoverMax, got)
				}
				if strings.Join(got, "|") != strings.Join(tc.want, "|") || len(got) != len(tc.want) {
					t.Fatalf("got %q, want %q", got, tc.want)
				}
			})
		}
	})

	t.Run("byte_boundaries_utf8_straddle_and_tab_expansion", func(t *testing.T) {
		for _, n := range []int{397, 398, 399, 400} {
			s := strings.Repeat("a", n)
			got := hoverLines(s)
			if len(got) != 1 || got[0] != s {
				t.Fatalf("len %d: got len=%d suffix=%q", n, len(got[0]), got[0][max(0, len(got[0])-6):])
			}
		}
		// 401 bytes -> cut to 397 + "…" (400 bytes).
		if got := hoverLines(strings.Repeat("a", 401)); len(got) != 1 || got[0] != strings.Repeat("a", 397)+"…" || len(got[0]) != 400 {
			t.Fatalf("len 401: got len=%d", len(got[0]))
		}
		// 400 bytes + CR -> 400 bytes uncut.
		if got := hoverLines(strings.Repeat("a", 400) + "\r"); len(got) != 1 || got[0] != strings.Repeat("a", 400) {
			t.Fatalf("400+CR: got len=%d", len(got[0]))
		}
		// Multi-byte rune straddling 400/401: 396 + 4-byte emoji = 400 (uncut); +1 byte = 401 -> 396 + "…" (399 bytes).
		s400 := strings.Repeat("a", 396) + "😀"
		if got := hoverLines(s400); len(got) != 1 || got[0] != s400 {
			t.Fatalf("396+emoji: got %q", got)
		}
		s401 := s400 + "z"
		if got := hoverLines(s401); len(got) != 1 || got[0] != strings.Repeat("a", 396)+"…" || len(got[0]) != 399 {
			t.Fatalf("396+emoji+z: got len=%d suffix=%q", len(got[0]), got[0][len(got[0])-8:])
		}
		// 399 + emoji = 403 -> cutAt(401) backs up to 399, long=true, hoverCut -> 397 + "…" (400 bytes).
		s403 := strings.Repeat("a", 399) + "😀"
		if got := hoverLines(s403); len(got) != 1 || got[0] != strings.Repeat("a", 397)+"…" || len(got[0]) != 400 {
			t.Fatalf("399+emoji: got len=%d", len(got[0]))
		}
		// 100 tabs + "x" (101 bytes raw, 401 bytes after tab expansion): cut to <= 400 bytes with "…",
		// and painted without labelIn stripping the ellipsis.
		tabs := strings.Repeat("\t", 100) + "x"
		got := hoverLines(tabs)
		if len(got) != 1 || len(got[0]) > 400 || !strings.HasSuffix(got[0], "…") {
			t.Fatalf("100 tabs + x: len=%d suffix=%q", len(got[0]), got[0][max(0, len(got[0])-6):])
		}
		r := newHovRig(t, hpFiles())
		r.size = port.Point{X: 3500, Y: 400}
		r.hframe()
		r.shownAt(r.on("Helper()", 1), "HV"+tabs)
		b, _ := paintBoxAt(r, 2, "HV")
		if !b.ok || len(b.lines) != 1 || !strings.HasSuffix(b.lines[0], "…") {
			t.Fatalf("painted tab-expanded cut line lost ellipsis: lines=%q (ok=%v)", b.lines, b.ok)
		}
	})

	t.Run("middle_blank_line_leaves_vertical_gap_when_painted", func(t *testing.T) {
		r := newHovRig(t, hpFiles())
		r.shownAt(r.on("Helper()", 1), "func Helper() HVSIG\n\nHVDOC")
		b := r.paint()
		lh := r.w.th.RowHeight(r.w.th.Code)
		line := max(float32(1), r.w.th.Space.Divider)
		if !b.ok || len(b.lines) != 2 || b.box.Dy() != 3*lh+2*line {
			t.Fatalf("middle blank line: box=%v dy=%v want=%v lines=%q", b.box, b.box.Dy(), 3*lh+2*line, b.lines)
		}
	})
}

// hookCanvas invokes onGlyph once when a glyph containing watch is drawn, to
// exercise state changes between paintHover and post-frame hoverCheck in one Frame.
type hookCanvas struct {
	hpCanvas
	watch string
	hook  func()
	fired bool
}

func (c *hookCanvas) Glyphs(l *port.ShapedLine, from, to int, at port.Point, col port.Color) {
	c.hpCanvas.Glyphs(l, from, to, at, col)
	if !c.fired && c.hook != nil && from >= 0 && to <= len(l.Text) && strings.Contains(l.Text[from:to], c.watch) {
		c.fired = true
		c.hook()
	}
}

// Guard (Surface ii): hov.drawn tracks whether the last frame actually painted
// a box, asking exactly one frame when a painted box comes off and zero frames
// when nothing was painted.
func TestZZRev2HoverPaintGuardDrawnFlagAndFrames(t *testing.T) {
	t.Run("drawn_box_move_off_asks_exactly_one_frame_and_clears", func(t *testing.T) {
		r := newHovRig(t, hpFiles())
		p := r.on("Helper()", 1)
		offSameLine := r.on("Helper()", 6) // '(' on the same line: moves off name without changing editor hover row
		r.shownAt(p, hpText)
		if b := r.paint(); !b.ok || !r.w.hov.drawn {
			t.Fatalf("premise: ok=%v drawn=%v", b.ok, r.w.hov.drawn)
		}
		r.ch.inval, r.ch.byHover = 0, 0
		r.move(offSameLine)
		if r.ch.inval != 1 || r.ch.byHover != 1 {
			t.Fatalf("move off drawn box: inval=%d byHover=%d, want 1/1", r.ch.inval, r.ch.byHover)
		}
		if r.w.hov.drawn {
			t.Fatal("hov.drawn still true after hoverEnd")
		}
		if b := r.paint(); b.ok || b.marks != 0 {
			t.Fatalf("next frame still painted box: %+v", b)
		}
	})

	t.Run("no_room_on_next_frame_clears_drawn_so_move_off_asks_zero", func(t *testing.T) {
		r := newHovRig(t, hpFiles())
		p := r.on("Helper()", 1)
		off := r.on(":= Other", 2)
		r.shownAt(p, hpText)
		if b := r.paint(); !b.ok || !r.w.hov.drawn {
			t.Fatalf("premise: ok=%v drawn=%v", b.ok, r.w.hov.drawn)
		}
		// Enlarge code font size so the 4-line box no longer fits above Helper()'s row
		// while the pointer stays on Helper() (hoverHolds stays true, box not painted).
		// Easier: shrink box room by increasing Divider/RowHeight via theme on a copy.
		th := r.w.th
		th.Space.Divider = 500 // bh = 4*lh + 2*500 > top => by < body.Min.Y
		r.w.SetTheme(th)
		if b := r.paint(); b.ok || b.marks != 0 {
			t.Fatalf("premise: expected no room, got %+v", b)
		}
		if r.w.hov.drawn {
			t.Fatal("hov.drawn stayed true after frame painted nothing")
		}
		r.ch.inval, r.ch.byHover = 0, 0
		r.move(off)
		if r.ch.byHover != 0 {
			t.Fatalf("move off after unpainted frame asked %d hover frames, want 0", r.ch.byHover)
		}
	})

	t.Run("no_room_initial_move_off_asks_zero", func(t *testing.T) {
		r := newHovRig(t, nil)
		r.shownAt(r.on("a\n", 0), "func Helper() HVSIG")
		if b := r.paint(); b.ok || b.marks != 0 || r.w.hov.drawn {
			t.Fatalf("first row painted %+v drawn=%v", b, r.w.hov.drawn)
		}
		r.ch.inval, r.ch.byHover = 0, 0
		r.move(r.on(":= Other", 2))
		if r.ch.byHover != 0 {
			t.Fatalf("move off unpainted first-row hover asked %d frames, want 0", r.ch.byHover)
		}
	})

	t.Run("same_frame_hoverCheck_after_paintHover_asks_frame_so_box_comes_off", func(t *testing.T) {
		r := newHovRig(t, hpFiles())
		r.shownAt(r.on("Helper()", 1), "func Helper() HVSIG")
		r.ch.inval, r.ch.byHover = 0, 0
		hc := &hookCanvas{
			watch: "HVSIG",
			hook:  func() { r.w.SetHover(nil) }, // invalidates hoverHolds before post-frame hoverCheck
		}
		r.w.Frame(r.ch, port.FrameInfo{Now: time.Now(), Size: r.size, Scale: 2}, hc, testShaper{W: 8})
		if !hc.fired {
			t.Fatal("premise: box was not painted in this frame")
		}
		if r.ch.byHover != 1 {
			t.Fatalf("same-frame hoverCheck after paintHover asked %d hover frames, want 1", r.ch.byHover)
		}
		if r.w.hov.text != "" || r.w.hov.drawn {
			t.Fatalf("rest not cleared after hoverCheck: text=%q drawn=%v", r.w.hov.text, r.w.hov.drawn)
		}
		if b := r.paint(); b.ok || b.marks != 0 {
			t.Fatalf("next frame still painted box: %+v", b)
		}
	})
}

// Guard (Surface iv): a refused MayClose (unsaved doc) or gate.Reset never
// leaves the gate decided, so dismissing a hover box later still asks a frame.
func TestZZRev2HoverPaintGuardRefusedCloseAndGateReset(t *testing.T) {
	t.Run("refused_MayClose_then_cancel_still_invalidates_on_hover_dismiss", func(t *testing.T) {
		r := newHovRig(t, hpFiles())
		r.openTabKeep("notes.txt", "unsaved")
		r.tokens()
		p := r.on("Helper()", 1)
		off := r.on(":= Other", 2)

		if r.w.MayClose() {
			t.Fatal("premise: MayClose succeeded with unsaved notes.txt")
		}
		if r.w.gate.Decided() {
			t.Fatal("refused MayClose left gate decided")
		}
		// Cancel close modal.
		r.ev(port.Stroke{Key: port.KeyEscape})
		r.hframe()
		if r.w.modal != nil {
			t.Fatal("premise: modal still open after Esc")
		}
		// Show hover box, then move off: must ask 1 frame.
		r.shownAt(p, hpText)
		if b := r.paint(); !b.ok || !r.w.hov.drawn {
			t.Fatalf("premise: box not painted (ok=%v drawn=%v)", b.ok, r.w.hov.drawn)
		}
		r.ch.inval, r.ch.byHover = 0, 0
		r.move(off)
		if r.ch.byHover != 1 {
			t.Fatalf("after refused close, move off asked %d hover frames, want 1", r.ch.byHover)
		}
	})

	t.Run("decided_gate_reset_restores_invalidation", func(t *testing.T) {
		r := newHovRig(t, hpFiles())
		p := r.on("Helper()", 1)
		off := r.on(":= Other", 2)
		if !r.w.MayClose() || !r.w.gate.Decided() {
			t.Fatal("premise: clean MayClose did not decide gate")
		}
		r.w.gate.Reset()
		r.shownAt(p, hpText)
		if b := r.paint(); !b.ok || !r.w.hov.drawn {
			t.Fatalf("premise: box not painted")
		}
		r.ch.inval, r.ch.byHover = 0, 0
		r.move(off)
		if r.ch.byHover != 1 {
			t.Fatalf("after gate.Reset, move off asked %d hover frames, want 1", r.ch.byHover)
		}
	})
}

// Guard (Surface vi): empty-box guard when bw > 2*pad yet bw-2*pad is too
// narrow for even one glyph (or "…"), at Scale 1 and Scale 2; and first line
// unfit while a second short line would fit paints nothing.
func TestZZRev2HoverPaintGuardNarrowFitAndScale1(t *testing.T) {
	src := "package a\n\n\n\n\nvar (\nHelper = 1\n)\n"
	for _, scale := range []float32{1, 2} {
		t.Run(fmt.Sprintf("scale_%v", scale), func(t *testing.T) {
			r := newHovRig(t, map[string]string{"a.go": src})
			th := r.w.th
			// restated (hover look, rev-hover-look): the widths are of the TEXT AREA (the
			// gutter's edge to the lane's left), no longer of the body: a body 88px wide
			// has no text area left after its gutter and lane. The window is made so the
			// text area is 88px; line == 1; BoxPad == 42 => pad == 43, 2*pad == 86.
			// bw == 88 > 2*pad (86), leaving 2px inner width: narrower than any 8px glyph!
			th.Space.Divider = 1
			r.w.SetTheme(th)
			r.size = port.Point{X: 300, Y: 400}
			paintBoxAt(r, scale, "")
			p := r.on("Helper = 1", 0)
			for try := 0; try < 6; try++ { // the gutter's fold column comes and goes with the width
				body := r.w.fileRect()
				tl, tr := revTextLeft(r.w.cur.ed, body, p.Y), revLaneLeft(r.w.cur.ed, body, p.Y)
				if tr-tl == 88 {
					break
				}
				r.size.X += 88 - (tr - tl)
				paintBoxAt(r, scale, "")
				p = r.on("Helper = 1", 0)
			}
			th.Space.BoxPad = 42
			r.w.SetTheme(th)
			paintBoxAt(r, scale, "")
			p = r.on("Helper = 1", 0)
			if body := r.w.fileRect(); revLaneLeft(r.w.cur.ed, body, p.Y)-revTextLeft(r.w.cur.ed, body, p.Y) != 88 {
				t.Fatalf("premise: text area [%v, %v] not 88px", revTextLeft(r.w.cur.ed, body, p.Y), revLaneLeft(r.w.cur.ed, body, p.Y))
			}
			off := r.on("package", 1)
			baseBox, _ := paintBoxAt(r, scale, "")
			base := baseBox.float
			// First line wide (doesn't fit 2px), second line short "x" (also >2px; tests Fit guard).
			r.shownAt(p, "func Helper() HVSIG\nx")
			b, _ := paintBoxAt(r, scale, "HV")
			if b.float != base || b.marks != 0 || r.w.hov.drawn {
				t.Fatalf("scale %v: 2px inner width painted box (float %d vs base %d, marks %d, drawn %v)",
					scale, b.float, base, b.marks, r.w.hov.drawn)
			}
			// Moving off an unpainted narrow box must ask 0 frames.
			r.ch.inval, r.ch.byHover = 0, 0
			r.move(off)
			if r.ch.byHover != 0 {
				t.Fatalf("scale %v: move off unpainted narrow box asked %d frames, want 0", scale, r.ch.byHover)
			}

			// restated (hover look, rev-hover-look): the box's width is the text area's
			// (gutter's edge to the lane's left), no longer the body's 88px. Inner width 10px
			// of the TEXT AREA: with testShaper (1-cell ellipsis = 8px <= 10px), view.Fit
			// returns "…", so a non-empty box with "…" on row 1 and "x" on row 2 IS painted
			// (not an empty box), as wide as the text area and inside it. Before, the 10px
			// were of the body, which against the text area leaves no glyph and nothing painted.
			body := r.w.fileRect()
			tl, tr := revTextLeft(r.w.cur.ed, body, p.Y), revLaneLeft(r.w.cur.ed, body, p.Y)
			th.Space.BoxPad = 38 // pad=39, 2*pad=78 => inner width = 88 - 78 = 10px of the text area
			r.w.SetTheme(th)
			paintBoxAt(r, scale, "")
			if tl2, tr2 := revTextLeft(r.w.cur.ed, body, p.Y), revLaneLeft(r.w.cur.ed, body, p.Y); tl2 != tl || tr2 != tr {
				t.Fatalf("premise: text area moved with the pad: [%v, %v] -> [%v, %v]", tl, tr, tl2, tr2)
			}
			r.shownAt(p, "func Helper() HVSIG\nx")
			// mark "x" (the box's second line): the wider window shows the review pane, whose
			// "Review unavailab…" is painted before the box and would be taken for it
			b2, _ := paintBoxAt(r, scale, "x")
			if !b2.ok || len(b2.lines) != 2 || b2.lines[0] != "…" || b2.lines[1] != "x" {
				t.Fatalf("scale %v: 10px inner width box=%+v, want [\"…\", \"x\"]", scale, b2)
			}
			if b2.box.Min.X != tl || b2.box.Max.X != tr {
				t.Fatalf("scale %v: box %v not the text area [%v, %v]", scale, b2.box, tl, tr)
			}
		})
	}
}
