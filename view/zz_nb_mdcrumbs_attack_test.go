package view

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/selection"
)

// Attacks on nb-mdcrumbs' promises (click aim, strike, grouped
// declarations, narrow header). The oracle for a press aimed at an older
// frame is the same press made on that frame itself: it must land on the
// same byte, shifted by the edit above.

type aimCase struct {
	name   string
	md     bool
	line   string
	sz     port.Point
	caret  func(src string) int // where the caret is when the frames are painted
	edit   string               // inserted at 0 by an agent
	shaper port.Shaper
}

func nbFrame(x *harness, sz port.Point, s port.Shaper) {
	x.ed.Frame(x.host, port.FrameInfo{Now: time.Now(), Size: sz, Scale: 2}, &recCanvas{}, s)
}

func nbHarness(t *testing.T, c aimCase, src string) *harness {
	if c.md {
		return mdHarness(t, src)
	}
	x := newHarnessDoc(t, func(o buffer.Options) *Document {
		d := NewDocument(src, o)
		d.Path = "a.go"
		return d
	})
	x.ed.Wrap = true
	return x
}

func TestNbMdcrumbsAimAttack(t *testing.T) {
	end := func(src string) int { return len(src) - 1 }
	zero := func(string) int { return 0 }
	cases := []aimCase{
		{name: "cut at the bottom", md: true, line: "> > > - [x] " + strings.Repeat("aa ", 12) + "OFFSCREEN_LONG_WORD_12345 " + strings.Repeat("tail ", 20), sz: port.Point{X: 300, Y: 5*21 + statusH}, caret: zero, edit: "```\n"},
		{name: "cut at the top", md: true, line: "> - " + strings.Repeat("word ", 120), sz: port.Point{X: 300, Y: 6*21 + statusH}, caret: end, edit: "```\n"},
		{name: "rtl wrapped", md: true, line: "- שלום " + strings.Repeat("abcdef ", 25) + "end", sz: port.Point{X: 300, Y: 300}, caret: zero, edit: "```\n", shaper: rtlTestShaper{W: testCW}},
		{name: "mixed in a row", md: true, line: "> - abc שלום עולם def " + strings.Repeat("גדה xyz ", 20), sz: port.Point{X: 300, Y: 300}, caret: zero, edit: "```\n", shaper: rtlTestShaper{W: testCW}},
		{name: "combining marks", md: true, line: "- " + strings.Repeat("éẍ ", 40), sz: port.Point{X: 300, Y: 300}, caret: zero, edit: "```\n"},
		{name: "wide", md: true, line: "> " + strings.Repeat("漢字テスト ", 25), sz: port.Point{X: 300, Y: 300}, caret: zero, edit: "```\n"},
		{name: "styled span across a wrap", md: true, line: "- " + strings.Repeat("aa ", 10) + "**bold text that crosses the wrap edge here** and ~~struck too across~~ " + strings.Repeat("z ", 30), sz: port.Point{X: 300, Y: 300}, caret: zero, edit: "```\n"},
		{name: "go file", md: false, line: "var s = \"" + strings.Repeat("word ", 60) + "\"", sz: port.Point{X: 300, Y: 300}, caret: zero, edit: "// c\n"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if c.shaper == nil {
				c.shaper = fakeShaper{W: testCW}
			}
			src := "intro\n\n" + c.line + "\n"
			x := nbHarness(t, c, src)
			x.goTo(c.caret(src))
			nbFrame(x, c.sz, c.shaper)
			nbFrame(x, c.sz, c.shaper)
			_, painted := x.ed.PaintedRows()
			var pl PaintedLine
			found := false
			for _, p := range painted {
				if p.Line == 2 {
					pl, found = p, true
				}
			}
			if !found || pl.R0 > pl.R1 || pl.Rows < 2 {
				t.Fatalf("setup: line 2 painted %+v (found %v)", pl, found)
			}
			cells := []float32{0.5, 2.5, 7.5, 15.5, 25.5}
			var pts []port.Point
			for r := pl.R0; r <= pl.R1; r++ {
				y := x.ed.rowTop(2, r) + x.ed.lineH/2
				for _, cl := range cells {
					pts = append(pts, port.Point{X: x.ed.textX() + cl*testCW, Y: y})
				}
				pts = append(pts, port.Point{X: x.ed.textX() + x.ed.wrapW - 4, Y: y})
			}
			okN := 0
			for _, p := range pts {
				y := nbHarness(t, c, src)
				y.goTo(c.caret(src))
				nbFrame(y, c.sz, c.shaper)
				nbFrame(y, c.sz, c.shaper)
				y.ed.Event(y.host, port.PointerEvent{Kind: port.PointerPress, Pos: p, Clicks: 1})
				y.release()
				want := y.ed.sel.Main().Head // bytes (Selection is the platform's UTF-16)
				nbFrame(y, c.sz, c.shaper)   // the frame the person sees
				if _, err := y.ed.AgentReplace(0, 0, c.edit); err != nil {
					t.Fatal(err)
				}
				to, ok := y.ed.Aim(p)
				if !ok {
					continue // scrolled out since: press again (R84), not a wrong place
				}
				okN++
				y.ed.Event(y.host, port.PointerEvent{Kind: port.PointerPress, Pos: to, Clicks: 1})
				y.release()
				got := y.ed.sel.Main().Head
				if got-len(c.edit) != want {
					s := y.text()
					t.Errorf("press at %v: landed at %d (%q), on the painted frame at %d (%q)", p,
						got-len(c.edit), s[got:min(len(s), got+10)], want, src[want:min(len(src), want+10)])
				}
			}
			if okN < len(pts)/2 {
				t.Fatalf("only %d of %d presses resolved", okN, len(pts))
			}
		})
	}
}

// strikeFills are the strikethrough lines a frame painted: the text's
// colour, a hairline high.
func strikeFills(x *harness, c *recCanvas) []port.Rect {
	var out []port.Rect
	for _, f := range c.fills {
		if f.c == x.ed.Theme.Text && f.r.Max.Y-f.r.Min.Y <= 2 && f.r.Max.X > f.r.Min.X {
			out = append(out, f.r)
		}
	}
	return out
}

func TestNbMdcrumbsStrikeAttack(t *testing.T) {
	for _, c := range []struct {
		name, src string
		struck    int // cells the struck text covers
		wrap      bool
	}{
		{"mixed directions", "~~abc שלום def~~\n", len([]rune("abc שלום def")), false},
		{"inside emphasis", "*a ~~struck~~ b*\n", len("struck"), false},
		{"emphasis inside", "~~a **bold** b~~\n", len("a bold b") + 4, false},
		{"rtl across a wrap", "- ~~" + strings.Repeat("שלום עולם ", 12) + "סוף~~\n", len([]rune(strings.Repeat("שלום עולם ", 12))) + 3, true},
		{"ltr across a wrap", "- ~~" + strings.Repeat("hello world ", 12) + "end~~\n", len(strings.Repeat("hello world ", 12)) + 3, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			x := mdHarness(t, c.src)
			x.ed.Wrap = c.wrap
			cv := &recCanvas{}
			x.ed.Frame(x.host, port.FrameInfo{Now: time.Now(), Size: port.Point{X: 300, Y: 300}, Scale: 2}, cv, rtlTestShaper{W: testCW})
			fs := strikeFills(x, cv)
			var sum float32
			rows := map[float32]bool{}
			for _, r := range fs {
				sum += r.Max.X - r.Min.X
				rows[r.Min.Y] = true
			}
			// the markers of a nested span ("**") are not struck text but
			// sit inside it: allow them, and a hanging blank at a break
			lo, hi := float32(c.struck-4)*testCW, float32(c.struck+4)*testCW
			if !strings.Contains(c.name, "emphasis inside") {
				lo = float32(c.struck-len(rows))*testCW - 0.5
				hi = float32(c.struck)*testCW + 0.5
			}
			if sum < lo || sum > hi {
				t.Errorf("strike %v wide over %d rows (%d pieces), want %v..%v", sum, len(rows), len(fs), lo, hi)
			}
			if c.wrap && len(rows) < 2 {
				t.Errorf("a wrapped struck line struck %d rows", len(rows))
			}
		})
	}
}

// The crumb and outline through the editor, for grouped declarations.
func TestNbMdcrumbsGroupedOutlineAttack(t *testing.T) {
	src := `package a

type (
	First struct {
		a int
	}
	Second struct {
		b int
	}
)

var (
	x, y = 1, 2
	z    int
)

const Pi = 3
`
	x := outlineAt(t, src)
	want := map[int]string{2: "", 3: "type First", 4: "type First", 6: "type Second", 7: "type Second", 9: "",
		11: "", 12: "var x, y", 13: "var z", 14: "", 16: "const Pi"}
	for line, w := range want {
		x.caretOn(line)
		got, ok := x.ed.DeclAtCaret()
		if got != w || ok != (w != "") {
			t.Errorf("line %d: %q %v, want %q", line, got, ok, w)
		}
	}
	x.caretOn(7)
	es, _, at, _, ok := x.ed.Outline()
	var labels []string
	for _, e := range es {
		labels = append(labels, e.Label)
	}
	if !ok || at != 1 || strings.Join(labels, "|") != "type First|type Second|var x, y|var z|const Pi" {
		t.Fatalf("outline %q at %d", labels, at)
	}
	if off := es[1].Off; off != x.ed.text.LineStart(6) {
		t.Fatalf("Second jumps to %d, want its own line", off)
	}
	// the caret moves into a grouped spec: an edit that breaks the group
	// takes the crumb away, never names a neighbour
	x.ed.setSel(0, selection.Caret(x.ed.text.LineStart(7)))
	x.typ("}")
	x.frame()
	if got, ok := x.ed.DeclAtCaret(); ok {
		t.Fatalf("a broken group still names %q", got)
	}
}

// Narrow headers: at every width, with long and non-ASCII names, the
// declaration's crumb is after the name, and the directory never shows
// without it while it would show with the Yield counters gone.
func TestNbMdcrumbsNarrowHeaderAttack(t *testing.T) {
	th := Theme{}.Resolve()
	for _, h := range []HeaderSpec{
		{Help: true, Crumbs: []string{"root", "ui"}, Name: "a.go", Decl: "func VeryLongDeclarationName",
			Counters: []Counter{{Text: "saved", Yield: true}, {Text: "Ln 3, Col 4", Quiet: true, Yield: true}}},
		{Help: true, Crumbs: []string{"wurzel", "größe", "ü"}, Name: "größenänderung_日本語.go", Decl: "func (Größe) Höhenänderung",
			Counters: []Counter{{Text: "3 files open", Yield: true}, {Text: "saved", Yield: true}, {Text: "Ln 30, Col 4", Quiet: true, Yield: true}}},
		{Help: true, Crumbs: []string{"a", "b"}, Name: "x.go", Decl: "type T",
			Counters: []Counter{{Text: "conflict on disk", Warn: true}, {Text: "saved", Yield: true}}},
		{Help: true, Crumbs: []string{"root", "averyveryverylongdirectoryname"}, Name: "averyveryverylongfilename_test.go", Decl: "func TestSomethingQuiteLong",
			Counters: []Counter{{Text: "claude · working"}, {Text: "saved", Yield: true}}},
	} {
		for w := float32(60); w <= 900; w++ {
			l := LayoutHeader(&th, w, h, mono)
			if l.Decl.W > 0 && (l.Name.W <= 0 || l.Decl.X < l.Name.X+l.Name.W) {
				t.Fatalf("%q at %v: the declaration %+v is not after the name %+v", h.Name, w, l.Decl, l.Name)
			}
			if len(l.Crumbs) > 0 && l.Decl.W == 0 {
				bare := h
				bare.Counters = nil
				for _, c := range h.Counters {
					if !c.Yield {
						bare.Counters = append(bare.Counters, c)
					}
				}
				if LayoutHeader(&th, w, bare, mono).Decl.W > 0 {
					t.Fatalf("%q at %v: directory %q without the declaration, which fits with the Yield counters gone",
						h.Name, w, l.Crumbs[0].Text)
				}
			}
			// a Yield counter goes uncounted (no words, no "+N") only for
			// the declaration's crumb, never for a directory's
			plus := false
			for _, pc := range l.Counters {
				plus = plus || pc.Of == -1
			}
			for i, c := range h.Counters {
				placed := false
				for _, pc := range l.Counters {
					placed = placed || pc.Of == i
				}
				if c.Yield && !c.Quiet && !placed && !plus && l.Decl.W == 0 && len(l.Crumbs) > 0 {
					t.Fatalf("%q at %v: %q went uncounted for a directory crumb", h.Name, w, c.Text)
				}
			}
			// the declaration's crumb never costs a warning its words
			nod := h
			nod.Decl = ""
			if warnsShown(h.Counters, LayoutHeader(&th, w, nod, mono).Counters) && !warnsShown(h.Counters, l.Counters) {
				t.Fatalf("%q at %v: the declaration took a warning's place", h.Name, w)
			}
		}
	}
}

// Round 1: rows cut at the top and at the bottom, at several visible
// heights, of every row kind: a press on the visible strip after an agent
// edit that rewraps the line lands as on the painted frame, and Aim's point
// is on the visible part of the row. A press in the gutter keeps its x.
func TestNbMdcrumbsAimCutFractions(t *testing.T) {
	for _, k := range []struct {
		name   string
		md     bool
		line   string
		edit   string
		shaper port.Shaper
	}{
		{"md ltr", true, "> - " + strings.Repeat("word ", 40), "```\n", fakeShaper{W: testCW}},
		{"md rtl", true, "- " + strings.Repeat("שלום abc ", 25), "```\n", rtlTestShaper{W: testCW}},
		{"md mixed", true, "> abc שלום def " + strings.Repeat("גדה xyz ", 20), "```\n", rtlTestShaper{W: testCW}},
		{"go", false, "var s = \"" + strings.Repeat("word ", 50) + "\"", "// c\n", fakeShaper{W: testCW}},
	} {
		for _, top := range []bool{true, false} {
			for _, vis := range []float32{1, 3, 6, 10, 15, 20} {
				name := fmt.Sprintf("%s top=%v vis=%v", k.name, top, vis)
				c := aimCase{md: k.md}
				src := "intro\n\n" + k.line + "\nend\n"
				sz := port.Point{X: 300, Y: 100 + statusH}
				setup := func() (*harness, float32) {
					x := nbHarness(t, c, src)
					if top {
						x.goTo(len(src) - 1)
					}
					nbFrame(x, sz, k.shaper)
					var dy float32
					if top {
						dy = x.ed.rowTop(2, 0) + x.ed.lineH - vis
					} else {
						last := x.ed.ln(2).rows() - 1
						dy = x.ed.rowTop(2, last) - (x.ed.viewH() - vis)
					}
					x.ed.scrollBy(ToUnits(float64(dy)))
					nbFrame(x, sz, k.shaper)
					y := x.ed.viewH() - vis/2
					if top {
						y = vis / 2
					}
					return x, y
				}
				resolved := 0
				for _, cell := range []float32{0.5, 6.5, 19.5, 26.5} {
					o, py := setup()
					p := port.Point{X: o.ed.textX() + cell*testCW, Y: py}
					o.ed.Event(o.host, port.PointerEvent{Kind: port.PointerPress, Pos: p, Clicks: 1})
					o.release()
					want := o.ed.sel.Main().Head
					x, _ := setup()
					if _, err := x.ed.AgentReplace(0, 0, k.edit); err != nil {
						t.Fatal(err)
					}
					to, ok := x.ed.Aim(p)
					if !ok {
						continue // the row went out of the view: press again (R84)
					}
					resolved++
					if to.Y < 0 || to.Y >= x.ed.viewH() {
						t.Errorf("%s cell %v: Aim's point %v is off the view", name, cell, to)
					}
					x.ed.Event(x.host, port.PointerEvent{Kind: port.PointerPress, Pos: to, Clicks: 1})
					x.release()
					if got := x.ed.sel.Main().Head - len(k.edit); got != want {
						t.Errorf("%s cell %v: landed at %d, on the painted frame at %d", name, cell, got, want)
					}
				}
				if resolved == 0 {
					t.Errorf("%s: no press resolved", name)
				}
				// the gutter: its x stands
				x, py := setup()
				x.ed.AgentReplace(0, 0, k.edit)
				g := port.Point{X: x.ed.textLeft() / 2, Y: py}
				if to, ok := x.ed.Aim(g); ok && to.X != g.X {
					t.Errorf("%s: a gutter press moved to x %v", name, to.X)
				}
			}
		}
	}
}
