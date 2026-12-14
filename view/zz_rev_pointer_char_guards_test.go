package view

import (
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/view/decor"
)

// zwShaper shapes ZWSP (\u200B) and combining acute (\u0301) with Adv=0
// (like HarfBuzz/CoreText) and "fi" / "->" as two-cell ligatures.
type zwLigShaper struct{ fakeShaper }

func (s zwLigShaper) ShapeLine(text string, runs []port.FontRun) *port.ShapedLine {
	l := s.fakeShaper.ShapeLine(text, runs)
	// First zero-out ZWSP and combining marks and shift subsequent clusters left.
	out := l.Clusters[:0]
	var x float32
	for _, c := range l.Clusters {
		seg := text[c.Byte : c.Byte+c.Len]
		c.X = x
		if seg == "\u200b" || seg == "\u0301" || seg == "\u200d" {
			c.Adv = 0
		} else {
			x += c.Adv
		}
		out = append(out, c)
	}
	l.Clusters = out
	l.Width = x
	// Merge "fi" and "->" into 2-cell ligatures.
	for i := 0; i+1 < len(l.Clusters); i++ {
		a, b := l.Clusters[i], l.Clusters[i+1]
		pair := text[a.Byte : b.Byte+b.Len]
		if pair == "fi" || pair == "->" {
			l.Clusters[i].Len = a.Len + b.Len
			l.Clusters[i].Adv = a.Adv + b.Adv
			l.Clusters = append(l.Clusters[:i+1], l.Clusters[i+2:]...)
		}
	}
	return l
}

// bidiNumShaper simulates an RTL base paragraph where a Hebrew run is RTL and
// an ASCII digit run inside Hebrew is LTR at the visual left, with an optional
// left blank offset (leftPad) before the first visual glyph.
type bidiNumShaper struct {
	W       float32
	leftPad float32
}

func (f bidiNumShaper) FontMetrics(port.FontSpec) port.Metrics {
	return port.Metrics{Ascent: 10, Descent: 3}
}

func (f bidiNumShaper) ShapeLine(s string, _ []port.FontRun) *port.ShapedLine {
	type item struct {
		b, l int
		kind int // 0=other, 1=rtl, 2=digit
	}
	var items []item
	for i, r := range s {
		k := 0
		switch {
		case r >= 0x0590 && r <= 0x05ff:
			k = 1
		case r >= '0' && r <= '9':
			k = 2
		}
		items = append(items, item{b: i, l: len(string(r)), kind: k})
	}
	// Group runs, then place runs visually right-to-left (as in an RTL paragraph),
	// reversing characters inside RTL runs and keeping digits LTR.
	type run struct{ i, j, kind int }
	var runs []run
	for i := 0; i < len(items); {
		j := i + 1
		for j < len(items) && items[j].kind == items[i].kind {
			j++
		}
		runs = append(runs, run{i, j, items[i].kind})
		i = j
	}
	cl := make([]port.Cluster, len(items))
	x := f.leftPad
	for ri := len(runs) - 1; ri >= 0; ri-- {
		rn := runs[ri]
		if rn.kind == 1 {
			for k := rn.j - 1; k >= rn.i; k-- {
				cl[k] = port.Cluster{Byte: int32(items[k].b), Len: int32(items[k].l), X: x, Adv: f.W, RTL: true}
				x += f.W
			}
		} else {
			for k := rn.i; k < rn.j; k++ {
				cl[k] = port.Cluster{Byte: int32(items[k].b), Len: int32(items[k].l), X: x, Adv: f.W}
				x += f.W
			}
		}
	}
	return &port.ShapedLine{Text: s, Metrics: f.FontMetrics(port.FontSpec{}), Clusters: cl, Width: x}
}

// Guards for starting points 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 16, 17 and Attack C.
func TestZZRevPointerCharViewGuardsGeometry(t *testing.T) {
	t.Run("p1_punct_and_blanks_each_half", func(t *testing.T) {
		const src = "Foo(bar) a.b x := Helper\n"
		x := charAtRig(t, src, 600, false, fakeShaper{W: testCW})
		for off := 0; off < len(src)-1; off++ {
			for _, frac := range []float32{0.15, 0.85} {
				wantChar(t, x, x.charPt(off, frac), off, off+1)
			}
		}
	})

	t.Run("p2_row_boundaries_in_y", func(t *testing.T) {
		src := "alpha\n" + strings.Repeat("word ", 25) + "\nomega\n"
		x := charAtRig(t, src, 260, true, fakeShaper{W: testCW})
		l1 := x.ed.ln(1)
		if l1.rows() < 2 {
			t.Fatalf("premise: line 1 rows=%d", l1.rows())
		}
		// Exact boundary between line 0 and line 1 -> line 1 row 0.
		cx0 := x.ed.contentLeft() + testCW*0.5
		ls1 := x.ed.text.LineStart(1)
		wantChar(t, x, port.Point{X: cx0, Y: x.ed.lineTop(1)}, ls1, ls1+1)
		// Exact boundary between wrapped row 0 and row 1 of line 1 -> row 1.
		r1Start := ls1 + l1.row(1).c0()
		wantChar(t, x, port.Point{X: x.charPt(r1Start, 0.5).X, Y: x.ed.rowTop(1, 1)}, r1Start, r1Start+1)
		// Exact top of line 0 -> line 0.
		wantChar(t, x, port.Point{X: cx0, Y: x.ed.lineTop(0)}, 0, 1)
		// Exact bottom of last line -> no char.
		lastLine := x.ed.text.LineCount() - 1 // trailing empty line
		bot := x.ed.lineTop(lastLine) + x.ed.lineH
		wantNoChar(t, x, port.Point{X: cx0, Y: bot}, "exact bottom of last line")
	})

	t.Run("p3_wrapped_last_row_blank_right_and_trailing_blank", func(t *testing.T) {
		src := "alpha beta gamma delta epsilon zeta Helper   \n"
		x := charAtRig(t, src, 240, true, fakeShaper{W: testCW})
		l := x.ed.ln(0)
		if l.rows() < 2 {
			t.Fatalf("premise: rows=%d", l.rows())
		}
		lastRow := l.rows() - 1
		yLast := x.ed.rowTop(0, lastRow) + x.ed.lineH/2
		// Both halves of 'r' of Helper on last row.
		rOff := strings.Index(src, "Helper") + len("Helper") - 1
		wantChar(t, x, x.charPt(rOff, 0.2), rOff, rOff+1)
		wantChar(t, x, x.charPt(rOff, 0.85), rOff, rOff+1)
		// Trailing space at line end is a space character, not 'r'.
		spOff := rOff + 1
		wantChar(t, x, x.charPt(spOff, 0.2), spOff, spOff+1)
		wantChar(t, x, x.charPt(spOff, 0.85), spOff, spOff+1)
		// Blank right of the last trailing space -> no char.
		endX := x.ed.viewXLine(0, l.endX())
		wantNoChar(t, x, port.Point{X: endX + 2, Y: yLast}, "just right of trailing spaces on last wrapped row")
		wantNoChar(t, x, port.Point{X: endX + 60, Y: yLast}, "far right of last wrapped row")
	})

	t.Run("p4_line_exactly_wrap_width", func(t *testing.T) {
		x := charAtRig(t, "x\n", 300, true, fakeShaper{W: testCW})
		nChars := int(x.ed.wrapW / testCW)
		if nChars < 4 {
			t.Fatalf("premise: nChars=%d wrapW=%v", nChars, x.ed.wrapW)
		}
		exact := strings.Repeat("a", nChars) + "\n"
		x = charAtRig(t, exact, 300, true, fakeShaper{W: testCW})
		if x.ed.ln(0).rows() != 1 {
			t.Fatalf("premise: exact wrapW line took %d rows (wrapW=%v)", x.ed.ln(0).rows(), x.ed.wrapW)
		}
		// Both halves of last char fit; just past it is no char.
		wantChar(t, x, x.charPt(nChars-1, 0.2), nChars-1, nChars)
		wantChar(t, x, x.charPt(nChars-1, 0.9), nChars-1, nChars)
		wantNoChar(t, x, x.charPt(nChars-1, 1.05), "just right of exact wrapW line")
	})

	t.Run("p5_hanging_tab_and_tab_on_continuation_row", func(t *testing.T) {
		// Hanging tab: narrow wrapW (4*charW=32) with TabWidth=8 (tabAdv=64 > wrapW).
		x := &harness{t: t, host: &nopHost{}}
		x.doc = NewDocument("\tFoo\n", buffer.Options{})
		x.ed = NewEditor(x.doc, port.FontSpec{Family: "Mono", Size: 14})
		x.ed.Wrap = true
		x.ed.TabWidth = 8
		for range 2 {
			x.ed.Frame(x.host, port.FrameInfo{Now: time.Now(), Size: port.Point{X: 120, Y: testH}, Scale: 2}, &recCanvas{}, fakeShaper{W: testCW})
		}
		if x.ed.ln(0).rows() < 2 {
			t.Fatalf("premise: hanging tab line rows=%d wrapW=%v", x.ed.ln(0).rows(), x.ed.wrapW)
		}
		y0 := x.ed.rowTop(0, 0) + x.ed.lineH/2
		// Inside the tab's cell (well into it, past wrapW if room before lane).
		wantChar(t, x, port.Point{X: x.ed.contentLeft() + 10, Y: y0}, 0, 1)
		// Continuation row holds "Foo".
		wantChar(t, x, x.charPt(1, 0.5), 1, 2)

		// Tab on a continuation row.
		src := "aaaaaaaaaa bbb\tFoo\n"
		x2 := charAtRig(t, src, 180, true, fakeShaper{W: testCW})
		if x2.ed.ln(0).rows() < 2 {
			t.Fatalf("premise: cont tab line rows=%d wrapW=%v", x2.ed.ln(0).rows(), x2.ed.wrapW)
		}
		tabOff := strings.IndexByte(src, '\t')
		fooOff := strings.Index(src, "Foo")
		wantChar(t, x2, x2.charPt(tabOff, 0.3), tabOff, tabOff+1)
		wantChar(t, x2, x2.charPt(fooOff, 0.5), fooOff, fooOff+1)
		wantChar(t, x2, x2.charPt(fooOff+2, 0.9), fooOff+2, fooOff+3)
	})

	t.Run("p6_zero_width_combining_mark_and_ligatures", func(t *testing.T) {
		// ZWSP between Foo and bar, ZWJ emoji, combining acute on last char of cafe, ligatures fi and ->.
		emoji := "👨\u200d👩\u200d👧"
		src := "Foo\u200bbar " + emoji + " cafe\u0301 file a->b\n"
		x := charAtRig(t, src, 800, false, zwLigShaper{fakeShaper{W: testCW}})

		// Right half of 'o' before ZWSP -> 'o'; left half of 'b' after ZWSP -> 'b'.
		wantChar(t, x, x.charPt(2, 0.9), 2, 3)
		bOff := strings.Index(src, "bar")
		wantChar(t, x, x.charPt(bOff, 0.1), bOff, bOff+1)

		// ZWJ emoji snaps to whole grapheme cluster.
		emOff := strings.Index(src, emoji)
		wantChar(t, x, x.charPt(emOff, 0.5), emOff, emOff+len(emoji))

		// Combining acute on 'e' of cafe\u0301 snaps to whole grapheme [e, e+3).
		eOff := strings.Index(src, "e\u0301")
		wantChar(t, x, x.charPt(eOff, 0.2), eOff, eOff+len("e\u0301"))
		wantChar(t, x, x.charPt(eOff, 0.9), eOff, eOff+len("e\u0301"))

		// Ligature "fi" in "file": both first and second cells resolve [f, f+2).
		fiOff := strings.Index(src, "file")
		wantChar(t, x, x.charPt(fiOff, 0.3), fiOff, fiOff+2)
		wantChar(t, x, x.charPt(fiOff, 1.7), fiOff, fiOff+2)

		// Ligature "->" in "a->b": both cells resolve [->]; 'a' right half is 'a'; 'b' left half is 'b'.
		arrOff := strings.Index(src, "->")
		wantChar(t, x, x.charPt(arrOff-1, 0.9), arrOff-1, arrOff)
		wantChar(t, x, x.charPt(arrOff, 0.3), arrOff, arrOff+2)
		wantChar(t, x, x.charPt(arrOff, 1.7), arrOff, arrOff+2)
		wantChar(t, x, x.charPt(arrOff+2, 0.1), arrOff+2, arrOff+3)
	})

	t.Run("p7_bidi_number_run_and_rtl_left_blank", func(t *testing.T) {
		const src = "שלום 123 ברכה\n"
		sh := bidiNumShaper{W: 10, leftPad: 40}
		x := charAtRig(t, src, 500, false, sh)
		y := x.ed.lineTop(0) + x.ed.lineH/2
		// Left blank [0..40) before first visual glyph -> no char.
		wantNoChar(t, x, port.Point{X: x.ed.contentLeft() + 10, Y: y}, "RTL row left blank")
		wantNoChar(t, x, port.Point{X: x.ed.contentLeft() + 39, Y: y}, "just left of first visual RTL glyph")
		// First visual glyph is last logical char of "ברכה" ('ה') at [40..50).
		heEnd := strings.Index(src, "ברכה") + len("ברכ")
		wantChar(t, x, port.Point{X: x.ed.contentLeft() + 42, Y: y}, heEnd, heEnd+len("ה"))
		// Number run "123": each digit resolves its own byte.
		numOff := strings.Index(src, "123")
		ll := x.ed.ln(0).lay()
		for _, cl := range ll.Clusters {
			if int(cl.Byte) >= numOff && int(cl.Byte) < numOff+3 {
				wantChar(t, x, port.Point{X: x.ed.contentLeft() + cl.X + 5, Y: y}, int(cl.Byte), int(cl.Byte+cl.Len))
			}
		}
		// Blank right of last visual glyph -> no char.
		wantNoChar(t, x, port.Point{X: x.ed.contentLeft() + ll.Width + 20, Y: y}, "blank right of bidi line")
	})

	t.Run("p8_above_first_below_last_and_sticky_band", func(t *testing.T) {
		x := newSticky(t, stickySrc())
		// Scroll down so sticky band is active over the top row.
		x.top(lnF+3, 0)
		if !x.ed.band.ok || x.ed.bandBottom() <= 0 {
			t.Fatalf("premise: sticky band not active (ok=%v bot=%v)", x.ed.band.ok, x.ed.bandBottom())
		}
		// Under sticky band -> no char.
		wantNoChar(t, x, port.Point{X: x.ed.contentLeft() + testCW, Y: x.ed.bandBottom() / 2}, "on sticky band")
		// Just below sticky band -> valid char on visible line (if non-empty).
		yBelow := x.ed.bandBottom() + 2
		line, _ := x.ed.rowAtY(yBelow)
		if x.ed.text.LineEnd(line) > x.ed.text.LineStart(line) {
			if _, _, ok := x.ed.CharAt(port.Point{X: x.ed.contentLeft() + 2, Y: yBelow}); !ok {
				t.Fatalf("just below sticky band (y=%v, line=%d) refused char", yBelow, line)
			}
		}
	})

	t.Run("p9_horizontal_scroll_gutter_and_lane", func(t *testing.T) {
		src := "package a; func VeryLongFunctionName() { _ = AnotherLongName() }\n"
		x := charAtRig(t, src, 300, false, fakeShaper{W: testCW})
		x.ed.scrollX = 80
		x.frame()
		y := x.ed.lineTop(0) + x.ed.lineH/2
		// Pointer in gutter over scrolled-under text -> no char.
		wantNoChar(t, x, port.Point{X: x.ed.gutterW() - 4, Y: y}, "in gutter over scrolled-under text")
		// Pointer in scrollbar lane over text -> no char (when lane is present).
		if x.ed.hasLane() {
			wantNoChar(t, x, port.Point{X: x.ed.size.X - 2, Y: y}, "in scrollbar lane over text")
		}
		// Pointer in text area over scrolled text -> exact character at scrollX + dx.
		col := int(x.ed.scrollX/testCW) + 2
		wantChar(t, x, port.Point{X: x.ed.contentLeft() + 2*testCW + 3, Y: y}, col, col+1)
	})

	t.Run("p10_outdented_heading_hash_wrapped_last_char_and_prose_margins", func(t *testing.T) {
		src := "# " + strings.Repeat("Heading ", 30) + "\n\nNormal prose paragraph here.\n"
		rig := newProse1bRig(t, src, 900, 400)
		rig.settle()
		ed := rig.ed
		out := ed.lineOutdent(0, nil)
		ml, _ := ed.proseMargins(ed.size.X)
		if out <= 0 || ml <= out {
			t.Fatalf("premise: out=%v ml=%v", out, ml)
		}
		y0 := ed.lineTop(0) + ed.lineMetrics(0).rowH/2
		// Outdented '#' -> byte 0.
		if a, b, ok := ed.CharAt(port.Point{X: ed.contentLeft() - out + 2, Y: y0}); !ok || a != 0 || b != 1 {
			t.Fatalf("CharAt on outdented '#': [%d,%d) ok=%v, want [0,1)", a, b, ok)
		}
		// Left prose margin left of '#' -> no char.
		if _, _, ok := ed.CharAt(port.Point{X: ed.gutterW() + 1, Y: y0}); ok {
			t.Fatal("CharAt in left prose margin left of '#' returned true")
		}
		// Continuation row of wrapped heading: left area [contentLeft-out, contentLeft) is blank indent -> no char.
		if ed.ln(0).rows() >= 2 {
			y1 := ed.rowTop(0, 1) + ed.lineMetrics(0).rowH/2
			if _, _, ok := ed.CharAt(port.Point{X: ed.contentLeft() - out/2, Y: y1}); ok {
				t.Fatal("CharAt in outdent margin of heading row 1 returned true")
			}
		}
		// Normal prose line: left margin [gutterW, contentLeft) and right margin -> no char.
		y2 := ed.lineTop(2) + ed.lineMetrics(2).rowH/2
		if _, _, ok := ed.CharAt(port.Point{X: ed.gutterW() + ml/2, Y: y2}); ok {
			t.Fatal("CharAt in left prose margin of normal line returned true")
		}
		if _, _, ok := ed.CharAt(port.Point{X: ed.size.X - 20, Y: y2}); ok {
			t.Fatal("CharAt in right prose margin returned true")
		}
	})

	t.Run("p11_long_line_pieces_wrapped_and_unwrapped", func(t *testing.T) {
		// > longLineBytes (4096): multiple pieces, with a wrapped row spanning two pieces (more).
		var sb strings.Builder
		for i := 0; i < 1600; i++ {
			sb.WriteString("ident123 ")
		}
		src := sb.String() + "\n"
		if len(src) <= 2*longLineBytes {
			t.Fatalf("premise: len=%d <= %d", len(src), 2*longLineBytes)
		}
		// Wrapped long line: walk pieces to find a row with len(rr.more) > 0.
		xw := charAtRig(t, src, 400, true, fakeShaper{W: testCW})
		l := xw.ed.ln(0)
		foundMore := false
		for r := 0; r < l.rows() && r < 400; r++ {
			rr := l.row(r)
			if len(rr.more) == 0 {
				continue
			}
			// Scroll so row r is visible.
			off := rr.more[0].c0()
			xw.ed.Jump(xw.host, off, off)
			xw.frame()
			// Char in part 0 (just before seam) and char in part 1 (rr.more[0]).
			part0Col := rr.base + rr.to - 1
			part1Col := rr.more[0].c0()
			wantChar(t, xw, xw.charPt(part0Col, 0.5), part0Col, part0Col+1)
			wantChar(t, xw, xw.charPt(part1Col, 0.5), part1Col, part1Col+1)
			// Blank right of the row -> no char.
			endX := xw.ed.viewXLine(0, rr.caretX(rr.c1()))
			y := xw.ed.rowTop(0, r) + xw.ed.lineH/2
			if endX+30 < xw.ed.size.X-30 {
				wantNoChar(t, xw, port.Point{X: endX + 30, Y: y}, "blank right of long wrapped row")
			}
			foundMore = true
			break
		}
		if !foundMore {
			t.Fatal("premise: found no wrapped row spanning two pieces (more)")
		}

		// Unwrapped long line: jump to the end of the long line and verify char + past line end.
		xu := charAtRig(t, src, 400, false, fakeShaper{W: testCW})
		endOff := len(src) - 2 // last char before \n
		xu.ed.Jump(xu.host, endOff, endOff)
		xu.ed.Frame(xu.host, port.FrameInfo{Now: time.Now(), Size: port.Point{X: 400, Y: testH}, Scale: 2}, &recCanvas{}, fakeShaper{W: testCW})
		wantChar(t, xu, xu.charPt(endOff-5, 0.5), endOff-5, endOff-4)
		wantChar(t, xu, xu.charPt(endOff, 0.9), endOff, endOff+1)
		wantNoChar(t, xu, xu.charPt(endOff, 1.5), "past end of unwrapped long line")
	})

	t.Run("p12_blame_tail_and_fold_pill", func(t *testing.T) {
		x := charAtRig(t, "func Helper() {\n\treturn\n}\n", 600, false, fakeShaper{W: testCW})
		x.ed.Decor = func(snap *buffer.Snapshot, from, to int) []decor.Span {
			return []decor.Span{{From: 0, To: 1, Tail: "Alice, 2 days ago"}}
		}
		x.frame()
		end := x.ed.text.LineEnd(0)
		wantChar(t, x, x.charPt(end-1, 0.9), end-1, end)
		wantNoChar(t, x, x.charPt(end-1, 4.0), "on blame tail")
	})

	t.Run("p13_windowed_editor_and_block_row", func(t *testing.T) {
		src := "line0\nline1\nline2\nline3\nline4\n"
		x := &harness{t: t, host: &nopHost{}}
		x.doc = NewDocument(src, buffer.Options{})
		x.ed = NewEditor(x.doc, port.FontSpec{Family: "Mono", Size: 14})
		x.ed.Window = func(*buffer.Snapshot) (Window, bool) {
			return Window{
				First:  1,
				Last:   3,
				Blocks: []RowBlock{{Key: 42, Line: 1, Below: true, Lines: []string{"removed1", "removed2"}}},
			}, true
		}
		for range 2 {
			x.ed.Frame(x.host, port.FrameInfo{Now: time.Now(), Size: port.Point{X: 400, Y: testH}, Scale: 2}, &recCanvas{}, fakeShaper{W: testCW})
		}
		// Line 1 inside window -> valid char.
		ls1 := x.ed.text.LineStart(1)
		wantChar(t, x, x.charPt(ls1, 0.5), ls1, ls1+1)
		// Removed-line block row below line 1 -> no char (verify BlockRowAt first!).
		blockY := x.ed.lineTop(1) + x.ed.lineH*1.5
		if _, _, ok := x.ed.BlockRowAt(port.Point{X: x.ed.contentLeft() + testCW, Y: blockY}); !ok {
			t.Fatalf("premise: expected BlockRowAt at y=%v (line1Top=%v line2Top=%v)", blockY, x.ed.lineTop(1), x.ed.lineTop(2))
		}
		wantNoChar(t, x, port.Point{X: x.ed.contentLeft() + testCW, Y: blockY}, "on removed-line block row")
		// Below window (after line 3) -> no char.
		belowY := x.ed.lineTop(3) + x.ed.lineH*1.5
		wantNoChar(t, x, port.Point{X: x.ed.contentLeft() + testCW, Y: belowY}, "below windowed last line")
	})

	t.Run("p16_rtl_wrapped_continuation_row_base", func(t *testing.T) {
		// Wrapped RTL line: row 1 is laid out as its own layout with base = a > 0.
		src := "  שלוםשלוםשלוםשלוםשלוםשלוםשלוםשלום\n"
		x := charAtRig(t, src, 220, true, rtlTestShaper{W: 10})
		l := x.ed.ln(0)
		if l.rows() < 2 {
			t.Fatalf("premise: RTL wrapped rows=%d", l.rows())
		}
		rr1 := l.row(1)
		if rr1.base == 0 || len(rr1.ll.Clusters) == 0 {
			t.Fatalf("premise: expected row 1 own layout with base>0, got base=%d clusters=%d", rr1.base, len(rr1.ll.Clusters))
		}
		y1 := x.ed.rowTop(0, 1) + x.ed.lineH/2
		// Left blank continuation indent on row 1 -> no char.
		if rr1.px > 4 {
			wantNoChar(t, x, port.Point{X: x.ed.contentLeft() + float32(rr1.px)/2, Y: y1}, "RTL row 1 continuation indent")
		}
		// First and last clusters on row 1 resolve their exact line byte offsets (base + c.Byte).
		for _, cl := range []port.Cluster{rr1.ll.Clusters[0], rr1.ll.Clusters[len(rr1.ll.Clusters)-1]} {
			px := x.ed.contentLeft() + float32(rr1.px) + cl.X
			wantChar(t, x, port.Point{X: px + cl.Adv*0.25, Y: y1}, rr1.base+int(cl.Byte), rr1.base+int(cl.Byte+cl.Len))
			wantChar(t, x, port.Point{X: px + cl.Adv*0.75, Y: y1}, rr1.base+int(cl.Byte), rr1.base+int(cl.Byte+cl.Len))
		}
		// Blank right of row 1 -> no char.
		wantNoChar(t, x, port.Point{X: x.ed.contentLeft() + float32(rr1.px) + rr1.ll.Width + 20, Y: y1}, "blank right of RTL row 1")
	})

	t.Run("p17_inframe_and_no_shaper", func(t *testing.T) {
		x := charAtRig(t, "Helper()\n", 400, false, fakeShaper{W: testCW})
		pt := x.charPt(1, 0.5)
		called := false
		var inFrameOK bool
		x.ed.Decor = func(*buffer.Snapshot, int, int) []decor.Span {
			called = true
			_, _, inFrameOK = x.ed.CharAt(pt)
			return nil
		}
		x.frame()
		if !called {
			t.Fatal("premise: Decor not called during Frame")
		}
		if inFrameOK {
			t.Fatal("CharAt returned true while e.inFrame")
		}
		// After Frame returns, CharAt succeeds again.
		wantChar(t, x, pt, 1, 2)
	})

	t.Run("attack_c_caret_selection_drag_unchanged", func(t *testing.T) {
		const src = "Helper(arg) + Other\n"
		x := charAtRig(t, src, 500, false, fakeShaper{W: testCW})
		// Click on left half of '(' still places caret at end of Helper (len("Helper")).
		pParen := x.charPt(len("Helper"), 0.2)
		x.ed.Event(x.host, port.PointerEvent{Kind: port.PointerPress, Pos: pParen, Button: port.ButtonPrimary, Clicks: 1})
		x.ed.Event(x.host, port.PointerEvent{Kind: port.PointerRelease, Pos: pParen, Button: port.ButtonPrimary})
		if got := x.ed.Selections().Main(); got.Anchor != len("Helper") || got.Head != len("Helper") {
			t.Fatalf("click on left half of '(': sel=%+v, want caret at %d", got, len("Helper"))
		}
		// Drag from 'H' to past line end selects the whole line.
		pStart := x.charPt(0, 0.2)
		pPast := port.Point{X: x.charPt(len(src)-2, 0.5).X + 100, Y: pStart.Y}
		x.ed.Event(x.host, port.PointerEvent{Kind: port.PointerPress, Pos: pStart, Button: port.ButtonPrimary, Clicks: 1})
		x.ed.Event(x.host, port.PointerEvent{Kind: port.PointerDrag, Pos: pPast, Button: port.ButtonPrimary})
		x.ed.Event(x.host, port.PointerEvent{Kind: port.PointerRelease, Pos: pPast, Button: port.ButtonPrimary})
		if got := x.ed.Selections().Main(); got.From() != 0 || got.To() != len(src)-1 {
			t.Fatalf("drag from start to past line end: sel=%+v, want [0,%d)", got, len(src)-1)
		}
	})
}
