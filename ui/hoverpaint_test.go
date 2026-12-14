package ui

// Hover on rest, B2 (the paint; hoverpop.go paintHover, hoverLines): the
// hover shown is painted as a box above its name's row, inside the pane's
// body, and nothing else changes. Every rig waits for the file's colouring
// (hovRig.tokens) before a painted frame is read.

import (
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/view"
)

// hpText: a hover as stored (hoverText already dropped its link lines),
// marked so its painted lines are found among the file's.
const hpText = "```go\nfunc Helper() HVSIG\n```\n\nHVDOC one\nHVDOC two"

var hpLines = []string{"func Helper() HVSIG", "", "HVDOC one", "HVDOC two"}

type hpGlyph struct {
	text string
	at   port.Point // the origin, in window coordinates
}

// hpCanvas records fills and glyph runs in window coordinates.
type hpCanvas struct {
	recCanvas
	glyphs []hpGlyph
	fillG  []int // per fill: the glyph runs painted before it
}

func (c *hpCanvas) Fill(r port.Rect, col port.Color) {
	c.recCanvas.Fill(r, col)
	c.fillG = append(c.fillG, len(c.glyphs))
}

func (c *hpCanvas) Glyphs(l *port.ShapedLine, from, to int, at port.Point, _ port.Color) {
	if from >= 0 && to <= len(l.Text) && from <= to {
		c.glyphs = append(c.glyphs, hpGlyph{l.Text[from:to], port.Point{X: at.X + c.cur.X, Y: at.Y + c.cur.Y}})
	}
}

// hpBox is what one frame painted of the hover: its box (border included),
// the lines in it top down, and the first line's origin.
type hpBox struct {
	box   port.Rect
	lines []string
	first port.Point
	ok    bool
	marks int // glyph runs anywhere with the hover's marks
	float int // Floating fills anywhere
}

// paint runs one frame (the rig's host, a recording canvas) and finds the box.
func (r *hovRig) paint() hpBox {
	c := &hpCanvas{}
	r.w.Frame(r.ch, port.FrameInfo{Now: time.Now(), Size: r.size, Scale: 2}, c, testShaper{W: 8})
	var b hpBox
	for _, f := range c.fills {
		if f.col == r.w.th.Floating {
			b.float++
		}
	}
	for _, g := range c.glyphs {
		if strings.Contains(g.text, "HV") {
			b.marks++
		}
	}
	from := 0
	for _, g := range c.glyphs {
		if !strings.HasPrefix(g.text, "func Helper() HV") && !strings.HasPrefix(g.text, "HVLONG") && !strings.HasPrefix(g.text, "func Name() HV") {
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
	return b
}

// hpFiles: hovSrc with room for the box above Helper's row.
func hpFiles() map[string]string {
	return map[string]string{"a.go": hpSrc, "b.go": "package a\n\nfunc Helper() {}\n", "c.go": "package a\n\nvar Other = 1\n", "notes.txt": "x\n"}
}

var hpSrc = strings.Replace(hovSrc, "package a\n", "package a\n\n\n\n\n", 1)

// shownAt rests on p and answers text, and checks it is the hover shown.
func (r *hovRig) shownAt(p port.Point, text string) {
	r.t.Helper()
	r.move(p)
	r.fire()
	a := r.asked()
	a.reply <- hovReply{text: text}
	r.w.loaders.Wait()
	if r.w.hov.text == "" && r.jobs() == 0 {
		r.t.Fatal("no answer posted")
	}
}

// rowOf is where the key's name is: its row's top and its left, window
// coordinates, by the caret's geometry (not the paint's own XInView).
func (r *hovRig) rowOf(ed *view.Editor, body port.Rect, off int) (top, x float32) {
	r.t.Helper()
	m := ed.Selections().Main()
	ed.SelectRange(r.h, off, off)
	r.hframe()
	g, ok := ed.CaretGeom()
	t, _, _, ok2 := ed.RowInView(off)
	if !ok || !ok2 {
		r.t.Fatalf("no geometry at %d", off)
	}
	ed.SelectRange(r.h, m.Anchor, m.Head)
	r.hframe()
	return body.Min.Y + t, body.Min.X + g.X
}

func (r *hovRig) wantBox(b hpBox, body port.Rect, rowTop, nameX float32, lines []string, p port.Point) {
	r.t.Helper()
	if !b.ok {
		r.t.Fatalf("no box painted (marks %d)", b.marks)
	}
	if b.box.Max.Y != rowTop {
		r.t.Fatalf("box bottom %v, the name's row top %v", b.box.Max.Y, rowTop)
	}
	if b.box.Min.X < body.Min.X || b.box.Max.X > body.Max.X || b.box.Min.Y < body.Min.Y {
		r.t.Fatalf("box %v not in the pane's body %v", b.box, body)
	}
	if b.box.Max.Y > p.Y {
		r.t.Fatalf("box %v covers the pointer %v", b.box, p)
	}
	var painted []string // a blank line is a row with no glyphs
	for _, l := range lines {
		if l != "" {
			painted = append(painted, l)
		}
	}
	if strings.Join(b.lines, "|") != strings.Join(painted, "|") {
		r.t.Fatalf("lines %q, want %q", b.lines, lines)
	}
	if nameX >= 0 && b.first.X != nameX {
		r.t.Fatalf("text at x %v, the name at %v", b.first.X, nameX)
	}
}

// 1: painted above the name's row, inside the pane's body.
func TestHoverPaintAboveTheRow(t *testing.T) {
	t.Run("mid-file", func(t *testing.T) {
		r := newHovRig(t, hpFiles())
		p := r.on("Helper()", 1)
		r.shownAt(p, hpText)
		b := r.paint() // the answer's own frame paints it
		top, x := r.rowOf(r.w.cur.ed, r.w.fileRect(), strings.Index(hpSrc, "Helper()"))
		r.wantBox(b, r.w.fileRect(), top, x, hpLines, p)
		if r.w.hoverShown() == "" {
			t.Fatal("the paint ended the hover")
		}
	})
	t.Run("far right, clamped", func(t *testing.T) {
		src := "package a\n\nvar (\n\t_ = 1\n\t_ = 2\n)\n\nvar " + strings.Repeat("Z", 45) + ", Name = 1, 2\n"
		r := newHovRig(t, map[string]string{"a.go": src})
		p := r.on("Name =", 1)
		body := r.w.fileRect()
		text := "func Name() HVSIG and a few more words"
		if p.X+r.w.width(text) < body.Max.X {
			t.Fatalf("premise: the box would fit at %v in %v", p.X, body)
		}
		r.shownAt(p, text)
		b := r.paint()
		top, _ := r.rowOf(r.w.cur.ed, body, strings.Index(src, "Name ="))
		r.wantBox(b, body, top, -1, []string{text}, p)
		if _, tr := r.w.cur.ed.TextSpan(); b.box.Max.X != body.Min.X+tr { // restated (hover look): the text area's right, short of the lane
			t.Fatalf("box %v not clamped to the text area's right %v", b.box, body.Min.X+tr)
		}
	})
	t.Run("pane narrower than the line, cut", func(t *testing.T) {
		r := newHovRig(t, nil)
		p := r.on("Helper()", 1)
		long := "HVLONG " + strings.Repeat("word ", 300)
		r.shownAt(p, long)
		b := r.paint()
		body := r.w.fileRect()
		tl, tr := r.w.cur.ed.TextSpan() // restated (hover look): as wide as the text area, not the body
		if !b.ok || b.box.Dx() != tr-tl || len(b.lines) != 1 || !strings.HasSuffix(b.lines[0], "…") {
			t.Fatalf("box %v (body %v) lines %q", b.box, body, b.lines)
		}
	})
	t.Run("right pane of a split", func(t *testing.T) {
		r := newHovRig(t, hpFiles())
		r.w.Run(r.h, CmdTabSplit)
		r.hframe()
		edR := r.w.sides[paneRight].cur.ed
		if r.w.sides[paneLeft].cur.ed == edR {
			t.Fatal("premise: one editor")
		}
		off := strings.Index(hpSrc, "Helper()")
		bodyR := r.w.bodyOf(paneRight)
		top, x := r.rowOf(edR, bodyR, off)
		edR.SelectRange(r.h, off+1, off+1)
		r.hframe()
		g, _ := edR.CaretGeom()
		edR.SelectRange(r.h, 0, 0)
		r.hframe()
		p := port.Point{X: bodyR.Min.X + g.X + 1, Y: bodyR.Min.Y + g.Baseline - 2}
		r.shownAt(p, hpText)
		b := r.paint()
		r.wantBox(b, bodyR, top, x, hpLines, p)
		if r.w.hov.key.side != paneRight {
			t.Fatalf("side %v", r.w.hov.key.side)
		}
	})
	t.Run("wrapped row: the name's own row", func(t *testing.T) {
		const src = "package a\n\nfunc A() {\n\t_ = 1 + VeryLongIdentifierNameThatForcesSoftWrapOntoTheNextVisualRow\n}\n"
		r := newHovRig(t, map[string]string{"a.go": src})
		r.size = port.Point{X: 900, Y: 400}
		r.w.cur.ed.Wrap = true
		r.hframe()
		plus, p := r.on("+ VeryLong", 0), r.on("VeryLongIdentifier", 3)
		if p.Y <= plus.Y+4 {
			t.Fatalf("premise: not wrapped (%v %v)", plus, p)
		}
		r.shownAt(p, "func Helper() HVSIG")
		b := r.paint()
		top, x := r.rowOf(r.w.cur.ed, r.w.fileRect(), strings.Index(src, "VeryLong"))
		r.wantBox(b, r.w.fileRect(), top, x, []string{"func Helper() HVSIG"}, p)
		if b.box.Max.Y <= plus.Y {
			t.Fatalf("box bottom %v at or above the line's first row (%v)", b.box.Max.Y, plus.Y)
		}
	})
}

// 1: no room above the row: nothing, never a part, never below.
func TestHoverPaintSilentWithNoRoom(t *testing.T) {
	t.Run("first row", func(t *testing.T) {
		r := newHovRig(t, nil)
		r.shownAt(r.on("a\n", 0), "func Helper() HVSIG")
		if b := r.paint(); b.marks != 0 || r.w.hoverShown() == "" {
			t.Fatalf("painted %d (shown %q)", b.marks, r.w.hoverShown())
		}
	})
	t.Run("row 4: two lines fit, six do not", func(t *testing.T) {
		r := newHovRig(t, nil)
		p := r.on("A()", 0)
		r.shownAt(p, "func Helper() HVSIG\nHV2")
		if b := r.paint(); !b.ok || len(b.lines) != 2 {
			t.Fatalf("two lines: %+v", b)
		}
		r.move(r.on(":= Other", 2))
		six := "func Helper() HVSIG\nHV2\nHV3\nHV4\nHV5\nHV6"
		r.shownAt(p, six)
		// restated (hover fits): with no sticky row, a hover taller than the room above
		// shows the whole lines that fit (first 2 on row 4), with no "…" added, keeping all 6.
		b := r.paint()
		body := r.w.fileRect()
		top, x := r.rowOf(r.w.cur.ed, body, strings.Index(hovSrc, "A()"))
		r.wantBox(b, body, top, x, []string{"func Helper() HVSIG", "HV2"}, p)
		if b.marks != 2 || r.hlBoxLines(b) != 2 || r.w.hoverShown() != six {
			t.Fatalf("six lines on row 4: marks=%d rows=%d shown=%q box=%+v", b.marks, r.hlBoxLines(b), r.w.hoverShown(), b)
		}
	})
}

// 1: the paint's own check, made on this frame's layout before it paints:
// with the text still held when the frame starts, a popup or a change makes
// it paint nothing in that very frame.
func TestHoverPaintChecksInTheFrame(t *testing.T) {
	for _, c := range []struct {
		name string
		do   func(r *hovRig)
	}{
		{"close prompt up", func(r *hovRig) {
			r.w.OpenCloseModal(r.h, CloseQuit, nil, func(Outcome) {})
			if r.w.modal == nil {
				r.t.Fatal("no prompt")
			}
		}},
		{"dropdown up", func(r *hovRig) {
			r.w.openDrop(r.h, ".")
			if !r.w.dropdown.open() {
				r.t.Fatal("no dropdown")
			}
		}},
		{"an agent's edit (revision moved)", func(r *hovRig) {
			b := r.w.cur.doc.Buf
			s := b.Snapshot()
			cs, err := change.New(s.Text().Len(), change.Replace{Start: s.Text().Len(), End: s.Text().Len(), Text: "//\n"})
			if err != nil {
				r.t.Fatal(err)
			}
			if _, err := b.Apply(buffer.Tx{Actor: view.Agent, Base: s.Rev(), Changes: cs}); err != nil {
				r.t.Fatal(err)
			}
		}},
		{"focus flag lost", func(r *hovRig) { r.w.winFocused = false }},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := newHovRig(t, hpFiles())
			if c.name == "close prompt up" {
				r.openTabKeep("notes.txt", "unsaved") // the prompt's document; a.go stays clean and shown
				r.tokens()
			}
			p := r.on("Helper()", 1)
			r.shownAt(p, hpText)
			if b := r.paint(); !b.ok {
				t.Fatal("premise: no box")
			}
			c.do(r)
			if r.w.hov.text == "" {
				t.Fatal("premise: ended before the frame")
			}
			if b := r.paint(); b.marks != 0 {
				t.Fatalf("painted %d runs", b.marks)
			}
		})
	}
}

// 1: gone after any input, the tab unsaved, the seen bytes changed, focus
// lost, the menu opened; and a frame is asked when the box goes.
func TestHoverPaintGone(t *testing.T) {
	for _, c := range []struct {
		name string
		do   func(r *hovRig, p, off port.Point)
	}{
		{"key", func(r *hovRig, _, off port.Point) { r.ev(port.Stroke{Key: port.KeyDown}) }},
		{"press", func(r *hovRig, p, off port.Point) {
			r.ev(port.PointerEvent{Kind: port.PointerPress, Pos: p, Clicks: 1})
			r.ev(port.PointerEvent{Kind: port.PointerRelease, Pos: p})
		}},
		{"wheel", func(r *hovRig, p, off port.Point) { r.ev(port.ScrollEvent{Delta: port.Point{Y: 40}, Pos: p}) }},
		{"command", func(r *hovRig, _, off port.Point) { r.w.Run(r.ch, CmdFind) }},
		{"focus lost", func(r *hovRig, _, off port.Point) { r.ev(port.FocusEvent{Focused: false}) }},
		{"moved off the name", func(r *hovRig, _, off port.Point) { r.move(off) }},
		{"menu", func(r *hovRig, p, off port.Point) {
			r.ev(port.PointerEvent{Kind: port.PointerPress, Pos: p, Clicks: 1, Button: port.ButtonSecondary})
			r.ev(port.PointerEvent{Kind: port.PointerRelease, Pos: p, Button: port.ButtonSecondary})
			if r.menu() == nil {
				r.t.Fatal("no menu")
			}
		}},
		{"unsaved", func(r *hovRig, _, off port.Point) {
			r.w.cur.ed.ReplaceText(0, 0, "//\n")
			if !r.w.cur.doc.Modified() {
				r.t.Fatal("not unsaved")
			}
		}},
		{"seen bytes changed", func(r *hovRig, _, off port.Point) {
			crlf := strings.ReplaceAll(hpSrc, "\n", "\r\n")
			r.diskWrite("a.go", crlf)
			d := r.w.cur.doc
			d.CheckDisk()
			r.until("the new bytes seen", func() bool {
				r.hframe()
				h, _, _ := d.SeenAs()
				return h != r.w.hov.key.seen && !d.Busy()
			})
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := newHovRig(t, hpFiles())
			p := r.on("Helper()", 1)
			off := r.on(":= Other", 2)
			r.shownAt(p, hpText)
			if b := r.paint(); !b.ok { // the window's host is r.ch from here
				t.Fatal("premise: no box")
			}
			r.ch.inval, r.ch.byHover = 0, 0
			c.do(r, p, off)
			if r.w.hov.text == "" && r.ch.inval == 0 {
				t.Fatal("the box went and no frame was asked")
			}
			if c.name == "moved off the name" && r.ch.byHover == 0 {
				t.Fatal("a move asks no frame of its own: hover's code must ask it")
			}
			if b := r.paint(); b.marks != 0 {
				t.Fatalf("painted %d runs", b.marks)
			}
		})
	}
}

// 1 and 4: no text, or a text with nothing left to show: nothing painted.
func TestHoverPaintNoText(t *testing.T) {
	for _, c := range []struct{ name, text, why string }{
		{"refused", "", "unsaved buffer"},
		{"only fences", "```go\n```", ""},
		{"only blanks after the fences", "```go\n\n  \n```\n", ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := newHovRig(t, nil)
			p := r.on("Helper()", 1)
			base := r.paint().float
			r.move(p)
			r.fire()
			r.asked().reply <- hovReply{text: c.text, why: c.why}
			r.settled()
			if b := r.paint(); b.float != base || b.marks != 0 {
				t.Fatalf("floating fills %d, without a hover %d", b.float, base)
			}
		})
	}
}

// 4: the text as the box shows it.
func TestHoverPaintLines(t *testing.T) {
	long := strings.Repeat("x", 500)
	for _, c := range []struct {
		name, in string
		want     []string
	}{
		{"gopls's form", "```go\nfunc F(a int) error\n```\n\nF does it.\n\nSee [G].\n", []string{"func F(a int) error", "", "F does it.", "", "See [G]."}},
		{"tabs and fences indented", "```go\ntype T struct {\n\tA int\n}\n  ```", []string{"type T struct {", "    A int", "}"}},
		{"seven lines are six", "1\n2\n3\n4\n5\n6\n7", []string{"1", "2", "3", "4", "5", "6…"}},
		{"many lines are six", strings.Repeat("l\n", 40), []string{"l", "l", "l", "l", "l", "l…"}},
		{"six stay six", "1\n2\n3\n4\n5\n6", []string{"1", "2", "3", "4", "5", "6"}},
		{"a long line cut, its mark inside labelIn's 400-byte cap", long, []string{strings.Repeat("x", 397) + "…"}},
		{"empty", "", nil},
		{"all dropped", "```go\n```\n\n", nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			got := hoverLines(hoverText(c.in))
			if strings.Join(got, "|") != strings.Join(c.want, "|") || len(got) != len(c.want) {
				t.Fatalf("got %q, want %q", got, c.want)
			}
		})
	}
	t.Run("link targets dropped (stored form)", func(t *testing.T) {
		in := "```go\nfunc F()\n```\n\nF uses [G].\n\n[G]: file:///home/x/g.go#L3\n[F]: file:///home/x/f.go"
		got := hoverLines(hoverText(in))
		if strings.Join(got, "|") != "func F()||F uses [G]." {
			t.Fatalf("got %q", got)
		}
	})
}

// 2: passive. Each act runs on two like rigs, one with the box up and one
// with no hover: the caret, the scroll, the text and the pointer's shape
// come out the same.
func TestHoverPaintPassive(t *testing.T) {
	type state struct {
		head      int
		top       float32
		text      string
		cursor    port.Cursor
		focus     paneID
		modalOpen bool
	}
	src := hpSrc + strings.Repeat("// filler\n", 80)
	files := map[string]string{"a.go": src, "b.go": "package a\n\nfunc Helper() {}\n", "c.go": "package a\n\nvar Other = 1\n"}
	// the box's place, from a probe rig: the same point is used with and without the box
	var q port.Point
	{
		r := newHovRig(t, files)
		r.shownAt(r.on("Helper()", 1), hpText)
		b := r.paint()
		if !b.ok {
			t.Fatal("premise: no box")
		}
		q = port.Point{X: b.box.Min.X + 30, Y: (b.box.Min.Y + b.box.Max.Y) / 2}
	}
	run := func(t *testing.T, box bool, act func(r *hovRig, q port.Point)) state {
		r := newHovRig(t, files)
		p := r.on("Helper()", 1)
		r.move(p)
		if box {
			r.shownAt(p, hpText)
			if b := r.paint(); !b.ok || !in(b.box, q) {
				t.Fatalf("premise: box %v does not hold %v", b.box, q)
			}
		}
		r.hframe()
		cursor := r.ch.testHost.cursor
		top0, _, _, _ := r.w.cur.ed.RowInView(0)
		head0, text0 := r.w.cur.ed.Selections().Main().Head, r.text()
		act(r, q)
		r.hframe()
		top, _, _, _ := r.w.cur.ed.RowInView(0)
		st := state{r.w.cur.ed.Selections().Main().Head, top, r.text(), cursor, r.w.kside, r.w.modal != nil}
		if st.head == head0 && st.top == top0 && st.text == text0 {
			t.Fatal("premise: the act changed nothing")
		}
		return st
	}
	for _, c := range []struct {
		name string
		act  func(r *hovRig, q port.Point)
	}{
		{"press on the box", func(r *hovRig, q port.Point) {
			r.ev(port.PointerEvent{Kind: port.PointerMove, Pos: q})
			r.ev(port.PointerEvent{Kind: port.PointerPress, Pos: q, Clicks: 1})
			r.ev(port.PointerEvent{Kind: port.PointerRelease, Pos: q})
		}},
		{"wheel on the box", func(r *hovRig, q port.Point) {
			r.ev(port.ScrollEvent{Delta: port.Point{Y: 60}, Pos: q})
		}},
		{"a key", func(r *hovRig, _ port.Point) {
			(&Driver{W: r.w, H: r.ch}).Type("q")
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			with, without := run(t, true, c.act), run(t, false, c.act)
			if with != without {
				t.Fatalf("with the box %+v, without %+v", with, without)
			}
		})
	}
}

// 3: the answer's frame paints it; then a minute at rest asks no frame
// (frames attributed by stack, as TestHoverP3AMinuteAtRestAsksNothing) and
// the box is painted in every frame.
func TestHoverPaintFrames(t *testing.T) {
	r := newHovRig(t, hpFiles())
	wakes := 0
	r.w.SetWake(func() { wakes++ })
	p := r.on("Helper()", 1)
	r.move(p)
	r.fire()
	a := r.asked()
	wakes = 0
	a.reply <- hovReply{text: hpText}
	r.w.loaders.Wait()
	if wakes == 0 {
		t.Fatal("the answer asked no frame")
	}
	if b := r.paint(); !b.ok {
		t.Fatal("the answer's frame painted no box")
	}
	minute := func(wantBox bool) int {
		r.ch.inval = 0
		base := time.Now()
		for i := range 60 {
			if f := r.ft.expire(r.w); f != nil {
				t.Fatal("the timer runs during the rest")
			}
			c := &hpCanvas{}
			r.w.Frame(r.ch, port.FrameInfo{Now: base.Add(time.Duration(i) * time.Second), Size: r.size, Scale: 2}, c, testShaper{W: 8})
			n := 0
			for _, g := range c.glyphs {
				if strings.Contains(g.text, "HVSIG") {
					n++
				}
			}
			if (n == 1) != wantBox {
				t.Fatalf("frame %d: %d boxes", i, n)
			}
		}
		return r.ch.inval
	}
	minute(true) // blame's caret rest comes due in the first
	r.ch.byHover = 0
	with := minute(true)
	if r.ch.byHover != 0 {
		t.Fatalf("%d frames asked from hover's code", r.ch.byHover)
	}
	r.w.hoverEnd()
	if without := minute(false); with != without {
		t.Fatalf("frames asked in a minute: %d with the box, %d without", with, without)
	}
}

// 3: no allocation from the paint when no hover is shown.
func TestHoverPaintIdleAllocs(t *testing.T) {
	r := newHovRig(t, nil)
	r.move(r.on("Helper()", 1)) // armed, no text
	c := &testCanvas{}
	if n := testing.AllocsPerRun(100, func() { r.w.paintHover(c) }); n != 0 {
		t.Fatalf("%v allocations a frame with no hover shown", n)
	}
}
