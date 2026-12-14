package ui

// Reviewer findings for hover paint (0b1f26ef2 over 8fcc95ff4).
// Every test in this file fails on the branch and names the broken promise.

import (
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/view"
)

// paintBoxAt runs one Frame at the given scale and returns the painted hover
// box (matched by any glyph containing mark, or any Floating fill added over
// the baseline when mark == ""), plus all glyph runs and Floating fills.
func paintBoxAt(r *hovRig, scale float32, mark string) (hpBox, *hpCanvas) {
	c := &hpCanvas{}
	r.w.Frame(r.ch, port.FrameInfo{Now: time.Now(), Size: r.size, Scale: scale}, c, testShaper{W: 8})
	var b hpBox
	for _, f := range c.fills {
		if f.col == r.w.th.Floating {
			b.float++
		}
	}
	for _, g := range c.glyphs {
		if mark != "" && strings.Contains(g.text, mark) {
			b.marks++
		}
	}
	from := 0
	for _, g := range c.glyphs {
		if mark == "" || !strings.Contains(g.text, mark) {
			continue
		}
		for i := len(c.fills) - 1; i > 0; i-- {
			f := c.fills[i]
			if f.col == r.w.th.Floating && in(f.r, port.Point{X: g.at.X, Y: g.at.Y - 1}) && c.fills[i-1].col == r.w.th.ControlBorder {
				b.box, b.first, b.ok, from = c.fills[i-1].r, g.at, true, c.fillG[i]
				break
			}
		}
		break
	}
	if b.ok {
		for _, g := range c.glyphs[from:] {
			if in(b.box, port.Point{X: g.at.X, Y: g.at.Y - 1}) && g.at.X == b.first.X {
				b.lines = append(b.lines, g.text)
			}
		}
	}
	return b, c
}

// FINDING 1 (BIG, own — Attack B: WRONG PLACE on wrapped continuation row).
// Promise broken: "a box with that text, at most 6 lines, ABOVE the row the
// name is on, inside the file pane's body" (and painted whenever there is room
// above the name's row).
//
// paintHover locates the name's row and x using RowInView(k.from) and
// XInView(k.from), both of which call e.caretPos(off) -> e.isUp(off). When a
// soft-wrapped line wraps immediately before an identifier (so k.from is the
// boundary between visual row 0 and visual row 1) and the caret rests at the
// end of visual row 0 (e.g. a click past the end of row 0 sets e.up = [k.from]),
// hovering over the identifier on visual row 1 places the box above visual
// row 0 at the right edge of the pane instead of above visual row 1 at the
// identifier's left x — or paints nothing at all when row 1 has room above it
// and row 0 does not.
func TestZZRevHoverPaintWrappedCaretUpWrongRowAndX(t *testing.T) {
	t.Run("box_lands_above_previous_row_at_right_edge", func(t *testing.T) {
		const src = "package a\n\n\n\n\nfunc A() {\n\t_ = 1 + VeryLongIdentifierNameThatForcesSoftWrapOntoTheNextVisualRow\n}\n"
		r := newHovRig(t, map[string]string{"a.go": src})
		r.size = port.Point{X: 900, Y: 400}
		r.w.cur.ed.Wrap = true
		r.hframe()

		plus := r.on("+ VeryLong", 0)
		p := r.on("VeryLongIdentifier", 3)
		if p.Y <= plus.Y+4 {
			t.Fatalf("premise: not wrapped (plus=%v, name=%v)", plus, p)
		}
		off := strings.Index(src, "VeryLong")
		body := r.w.fileRect()

		// Record true position of VeryLong on row 1 while caret is elsewhere (offset 0).
		row1Top, row1X := r.rowOf(r.w.cur.ed, body, off)

		// Click past the right end of visual row 0 so the caret rests at off with up=true.
		endRow0 := port.Point{X: body.Max.X - 20, Y: plus.Y}
		r.ev(port.PointerEvent{Kind: port.PointerPress, Pos: endRow0, Clicks: 1})
		r.ev(port.PointerEvent{Kind: port.PointerRelease, Pos: endRow0})
		r.hframe()
		if got := r.w.cur.ed.Selections().Main().Head; got != off {
			t.Fatalf("premise: click at end of row 0 put caret at %d, want %d", got, off)
		}
		cg, ok := r.w.cur.ed.CaretGeom()
		if !ok || body.Min.Y+cg.Baseline >= row1Top {
			t.Fatalf("premise: caret not on row 0 (caret baseline=%v, row1Top=%v)", body.Min.Y+cg.Baseline, row1Top)
		}

		// Now rest on VeryLong (which is drawn on visual row 1).
		r.shownAt(p, "func Helper() HVSIG")
		b := r.paint()
		r.wantBox(b, body, row1Top, row1X, []string{"func Helper() HVSIG"}, p)
	})

	t.Run("box_missing_when_row1_has_room_but_row0_does_not", func(t *testing.T) {
		// Row 0 is the 2nd visual row (1 row above it: not enough for 1-line box + 2px border);
		// Row 1 is the 3rd visual row (2 rows above it: plenty of room for a 1-line box).
		const src = "package a\nvar x = 1 + VeryLongIdentifierNameThatForcesSoftWrapOntoTheNextVisualRow\n"
		r := newHovRig(t, map[string]string{"a.go": src})
		r.size = port.Point{X: 900, Y: 400}
		r.w.cur.ed.Wrap = true
		r.hframe()

		plus := r.on("+ VeryLong", 0)
		p := r.on("VeryLongIdentifier", 3)
		if p.Y <= plus.Y+4 {
			t.Fatalf("premise: not wrapped (plus=%v, name=%v)", plus, p)
		}
		off := strings.Index(src, "VeryLong")
		body := r.w.fileRect()

		// Confirm a 1-line box fits above row 1 when caret is NOT up at off.
		row1Top, row1X := r.rowOf(r.w.cur.ed, body, off)
		r.shownAt(p, "func Helper() HVSIG")
		b0 := r.paint()
		r.revWantBoxAtLeft(b0, body, row1Top, row1X, // restated (hover look, rev-hover-look): the name at the text's left edge; the box cannot reach over the gutter, so its text is one pad right of the name
			[]string{"func Helper() HVSIG"}, p)

		// Click past the right end of visual row 0 (sets up=true at off).
		endRow0 := port.Point{X: body.Max.X - 20, Y: plus.Y}
		r.ev(port.PointerEvent{Kind: port.PointerPress, Pos: endRow0, Clicks: 1})
		r.ev(port.PointerEvent{Kind: port.PointerRelease, Pos: endRow0})
		r.hframe()
		if got := r.w.cur.ed.Selections().Main().Head; got != off {
			t.Fatalf("premise: caret at %d, want %d", got, off)
		}

		// Rest on VeryLong on row 1 again: there is still room above row 1, so the box must paint.
		r.shownAt(p, "func Helper() HVSIG")
		b := r.paint()
		r.revWantBoxAtLeft(b, body, row1Top, row1X, // restated (hover look, rev-hover-look): as above
			[]string{"func Helper() HVSIG"}, p)
	})
}

// FINDING 2 (BIG, own — Attack D: Invalidate after Close / R98 close decided).
// Promise broken: R98 ("after a close has decided nothing changes; and the host
// may be gone"). hoverEnd() calls w.host.Invalidate() unconditionally whenever
// hp.text != "" && w.host != nil. Workspace.Close() sets w.closed = true and
// then calls w.hoverEnd(), calling Invalidate() on w.host after MayClose() has
// shut the close gate and after Close() has marked the workspace closed.
func TestZZRevHoverPaintCloseInvalidatesAfterClose(t *testing.T) {
	t.Run("MayClose_then_Close_with_box_shown", func(t *testing.T) {
		r := newHovRig(t, hpFiles())
		r.shownAt(r.on("Helper()", 1), hpText)
		if b := r.paint(); !b.ok {
			t.Fatal("premise: no box painted")
		}
		if !r.w.MayClose() {
			t.Fatal("premise: clean workspace refused MayClose")
		}
		if !r.w.gate.Decided() {
			t.Fatal("premise: close gate not decided")
		}
		r.ch.inval, r.ch.byHover = 0, 0
		r.w.Close()
		if r.ch.inval != 0 || r.ch.byHover != 0 {
			t.Fatalf("Close() invalidated host after close decided: inval=%d byHover=%d", r.ch.inval, r.ch.byHover)
		}
	})

	t.Run("Close_with_box_shown_never_invalidates_closed_host", func(t *testing.T) {
		r := newHovRig(t, hpFiles())
		r.shownAt(r.on("Helper()", 1), hpText)
		if b := r.paint(); !b.ok {
			t.Fatal("premise: no box painted")
		}
		r.ch.inval, r.ch.byHover = 0, 0
		r.w.Close()
		if r.ch.inval != 0 || r.ch.byHover != 0 {
			t.Fatalf("Close() invalidated host after w.closed=true: inval=%d byHover=%d", r.ch.inval, r.ch.byHover)
		}
	})
}

// FINDING 3 (BIG, own — Attack E: 400-byte cut and 6th-line ellipsis stripped
// by labelIn, and double ellipsis in hoverLines).
// Promise broken: "a 7th line and later dropped with an ellipsis on the 6th;
// a line too wide cut with an ellipsis, not wrapped" (and hoverLines's own
// 400-byte cut with ellipsis).
//
// hoverLines cuts lines > 400 bytes to cutAt(ln, 400) + "…" (up to 403 bytes),
// and for >6 lines appends "…" to line 6 (up to 403 bytes if line 6 was
// 398-400 bytes, or 406 bytes with "……" if line 6 was >400 bytes). paintHover
// passes each line to labelIn, which truncates len(text) > 400 with
// text[:cutAt(text, 400)] WITHOUT an ellipsis — stripping the "…" whenever the
// 400-byte prefix fits within the box's width (e.g. 100 4-byte UTF-8 runes =
// 400 bytes, 800px wide at W=8 inside a 1000px pane).
func TestZZRevHoverPaintLongOrSeventhLineLosesEllipsis(t *testing.T) {
	t.Run("long_multibyte_line_cut_at_400_bytes_loses_ellipsis_when_painted", func(t *testing.T) {
		r := newHovRig(t, hpFiles())
		// testShaper measures by byte length (W=8 => 400 bytes = 3200px); on a real
		// rune-width font 100 4-byte runes are ~800px and fit in a normal 900px pane.
		r.size = port.Point{X: 3500, Y: 400}
		r.hframe()
		long := "HV" + strings.Repeat("😀", 105) // 422 bytes => hoverLines makes 402 bytes ("…")
		r.shownAt(r.on("Helper()", 1), long)
		b, _ := paintBoxAt(r, 2, "HV")
		if !b.ok || len(b.lines) != 1 {
			t.Fatalf("premise: painted box=%+v", b)
		}
		if !strings.HasSuffix(b.lines[0], "…") {
			t.Fatalf("cut >400-byte line painted without ellipsis: len=%d suffix=%q", len(b.lines[0]), b.lines[0][max(0, len(b.lines[0])-16):])
		}
	})

	t.Run("seventh_line_dropped_when_sixth_is_400_bytes_loses_ellipsis_when_painted", func(t *testing.T) {
		line6 := "H6" + strings.Repeat("😀", 99) + "ab" // 2 + 396 + 2 = 400 bytes
		if len(line6) != 400 {
			t.Fatalf("premise: len(line6)=%d", len(line6))
		}
		text := "HV1\nHV2\nHV3\nHV4\nHV5\n" + line6 + "\nHV7"
		// Make room above Helper() for a 6-line box (6*20 + 2 = 122px => 7+ lines above).
		files := map[string]string{"a.go": "package a\n\n\n\n\n\n\n\nfunc A() {\n\tHelper()\n}\n"}
		r := newHovRig(t, files)
		r.size = port.Point{X: 3500, Y: 500}
		r.hframe()
		r.shownAt(r.on("Helper()", 1), text)
		b, _ := paintBoxAt(r, 2, "HV1")
		if !b.ok || len(b.lines) != 6 {
			t.Fatalf("premise: painted %d lines (ok=%v)", len(b.lines), b.ok)
		}
		if !strings.HasSuffix(b.lines[5], "…") {
			t.Fatalf("6th line of 7-line hover painted without ellipsis: len=%d suffix=%q", len(b.lines[5]), b.lines[5][max(0, len(b.lines[5])-16):])
		}
	})

	t.Run("seventh_line_with_over_400_byte_sixth_gets_double_ellipsis", func(t *testing.T) {
		text := "1\n2\n3\n4\n5\n" + strings.Repeat("x", 450) + "\n7"
		got := hoverLines(text)
		if len(got) != 6 {
			t.Fatalf("len=%d", len(got))
		}
		if strings.HasSuffix(got[5], "……") {
			t.Fatalf("6th line got double ellipsis: %q", got[5][len(got[5])-10:])
		}
	})
}

// FINDING 4 (SMALL, own in hoverLines / older in hoverText — Attack E: CRLF).
// Promise broken: "Text form: plain lines; code-fence marker lines dropped; ...
// No text: nothing."
//
// hoverLines splits on "\n" and trims only " ", leaving raw "\r" at the end of
// every line and turning CRLF-only text into non-empty lines. Through hoverText,
// display.Safe escapes "\r" to literal "\x0d", so a CRLF hover paints "\x0d" at
// the end of every line and turns blank CRLF lines into painted "\x0d" rows.
func TestZZRevHoverPaintCRLFLineEnds(t *testing.T) {
	t.Run("hoverLines_leaves_CR_and_nonempty_blank_CRLF", func(t *testing.T) {
		if got := hoverLines("\r\n\r\n"); len(got) != 0 {
			t.Fatalf("hoverLines(CRLF-only) = %q, want nil", got)
		}
		got := hoverLines("```go\r\nfunc F()\r\n```\r\n\r\ndoc\r\n")
		want := []string{"func F()", "", "doc"}
		if strings.Join(got, "|") != strings.Join(want, "|") {
			t.Fatalf("hoverLines(CRLF) = %q, want %q", got, want)
		}
	})

	t.Run("painted_CRLF_hover_shows_escaped_x0d_and_fences_only_paints_box", func(t *testing.T) {
		r := newHovRig(t, hpFiles())
		p := r.on("Helper()", 1)
		base := r.paint().float
		// Only fences + CRLF blank line: should paint nothing.
		r.move(p)
		r.fire()
		r.asked().reply <- hovReply{text: "```go\r\n\r\n```\r\n"}
		r.settled()
		if b := r.paint(); b.float != base {
			t.Fatalf("CRLF fences-only painted a box: Floating fills %d (baseline %d), text=%q", b.float, base, r.w.hov.text)
		}
	})
}

// FINDING 5 (SMALL, own — Attack B & E: narrow body narrower than padding paints
// an empty box with border and Floating fill and zero text).
// Promise broken: "a box with that text ... clamped left and right to the body"
// and nothing painted when there is no room (no empty box).
//
// paintHover computes bw = min(wide+2*pad, body.Dx()) without checking
// bw <= 2*pad (unlike ui/boxes.go:699). In a visible 60px pane (minPane = 60)
// whose theme has Space.BoxPad = 30 (2*pad = 62 > 60), paintHover fills
// ControlBorder and Floating with maxW = bw-2*pad <= 0, so labelIn draws zero
// glyphs — painting an empty box.
func TestZZRevHoverPaintNarrowBodyEmptyBox(t *testing.T) {
	src := "package a\n\n\n\n\nvar (\nHelper = 1\n)\n"
	r := newHovRig(t, map[string]string{"a.go": src})
	th := r.w.th
	th.Space.BoxPad = 45 // 2*pad = 2*(45+1) = 92 > body.Dx() (88)
	r.w.SetTheme(th)
	r.size = port.Point{X: 88, Y: 400}
	r.hframe()

	body := r.w.fileRect()
	if !visible(body) || body.Dx() != 88 {
		t.Fatalf("premise: body=%v", body)
	}
	// Helper starts right after the gutter, clear of the scrollbar lane, inside the 88px body.
	p := r.on("Helper = 1", 0)
	if !in(body, p) {
		t.Fatalf("premise: Helper point %v not in body %v", p, body)
	}
	base := r.paint().float
	r.shownAt(p, "func Helper() HVSIG")
	b, _ := paintBoxAt(r, 2, "HV")
	if b.float > base && b.marks == 0 {
		t.Fatalf("narrow body (%v) narrower than 2*pad painted an empty box: Floating fills %d (baseline %d), marks %d", body, b.float, base, b.marks)
	}
}

// FINDING 6 (SMALL, own — Attack E & D: 10 MB single line of tabs allocates ~40 MB
// per call/frame in hoverLines before the 400-byte cut).
// Promise broken: bounded per-frame work and 400-byte cut in hoverLines.
//
// hoverLines calls strings.ReplaceAll(ln, "\t", "    ") across the entire line
// BEFORE truncating to 400 bytes, and scans all lines without stopping after
// hoverMax+1. On a 10 MB line of tabs, each frame allocates >40 MB just to
// keep 400 bytes.
func TestZZRevHoverLinesTenMegabyteTabLineAllocs(t *testing.T) {
	big := "x" + strings.Repeat("\t", 10<<20) + "y"
	var m0, m1 runtime.MemStats
	runtime.ReadMemStats(&m0)
	lines := hoverLines(big)
	runtime.ReadMemStats(&m1)
	if len(lines) != 1 || !strings.HasSuffix(lines[0], "…") {
		t.Fatalf("unexpected lines: len=%d", len(lines))
	}
	const limit = 1 << 20 // 1 MB is already generous for a 400-byte line
	if alloc := m1.TotalAlloc - m0.TotalAlloc; alloc > limit {
		t.Fatalf("hoverLines on 10 MB tab line allocated %d bytes (limit %d) before 400-byte cut", alloc, limit)
	}
}

// FINDING 7 (SMALL, own — Attack D & E: fences-only answer stores non-empty
// w.hov.text even though nothing is painted, so moving off asks a frame).
// Promise broken: "No text: nothing" and hoverEnd asks a frame only when a
// shown box goes (a move asks none of its own).
func TestZZRevHoverPaintFencesOnlyMoveOffAsksFrame(t *testing.T) {
	r := newHovRig(t, hpFiles())
	p := r.on("Helper()", 1)
	off := r.on(":= Other", 2)
	r.move(p)
	r.fire()
	r.asked().reply <- hovReply{text: "```go\n```\n"}
	r.settled()
	if b := r.paint(); b.marks != 0 || b.ok {
		t.Fatalf("premise: fences-only painted %+v", b)
	}
	r.ch.inval, r.ch.byHover = 0, 0
	r.move(off)
	if r.ch.byHover != 0 {
		t.Fatalf("moving off a fences-only hover (which painted no box) asked %d frames from hover code", r.ch.byHover)
	}
}

// keep view import referenced cleanly if needed
var _ = view.Theme{}
