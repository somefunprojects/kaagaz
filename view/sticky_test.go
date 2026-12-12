package view

import (
	"fmt"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/internal/godecl"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/rope"
	"github.com/somefunprojects/kaagaz/text/selection"
)

func init() { stickyOn = func(x *harness) { x.ed.Sticky = true } }

// stickySrc: package and import (lines 0-2), a doc comment (4-5), func F
// (6-47), type T with a long struct body (49-90), a method (92-133).
func stickySrc() string {
	var b strings.Builder
	b.WriteString("package p\n\nimport \"fmt\"\n\n// F does things.\n// More doc.\nfunc F(a int) int {\n")
	for i := range 40 {
		fmt.Fprintf(&b, "\tfmt.Println(a, %d)\n", i)
	}
	b.WriteString("}\n\ntype T struct {\n")
	for i := range 40 {
		fmt.Fprintf(&b, "\tA%d int\n", i)
	}
	b.WriteString("}\n\nfunc (t *T) M() {\n")
	for i := range 40 {
		fmt.Fprintf(&b, "\tfmt.Println(t.A%d)\n", i)
	}
	b.WriteString("}\n")
	return b.String()
}

const (
	lnF, lnT, lnM = 6, 49, 92
	headF         = "func F(a int) int {"
)

func newSticky(t *testing.T, src string) *harness {
	t.Helper()
	x := newHarness(t, src)
	x.doc.Path = "p.go"
	x.ed.Sticky = true
	x.frame()
	return x
}

// top scrolls the view so that line is the top row, dy px into it, and paints.
func (x *harness) top(line int, dy float32) *recCanvas {
	x.ed.setScrollU(x.ed.heights().RowTop(line, 0) + ToUnits(float64(dy)))
	return x.frame()
}

// bandAt is the point in the middle of the band, at cell of the text.
func (x *harness) bandAt(cell float32) port.Point {
	return port.Point{X: x.ed.textLeft() + cell*testCW, Y: x.ed.lineH / 2}
}

// wantBand checks the band the latest frame painted against a parse of the
// text as it is now (an oracle apart from the memo): pinned exactly when
// the top row is in a declaration whose first row is not whole in view, and
// then that line's current text.
func (x *harness) wantBand(want int) {
	x.t.Helper()
	e := x.ed
	got := -1
	if e.band.ok {
		got = e.band.line
		if e.band.text != e.line(got) {
			x.t.Fatalf("band reads %q, line %d is %q", e.band.text, got, e.line(got))
		}
	}
	oracle := -1
	hs, y := e.heights(), e.scrollYU()
	top, _ := hs.RowAt(y)
	if d, ok := godecl.Enclosing(godecl.Parse([]byte(e.Text())), top); ok && d.Line < top {
		oracle = d.Line
	}
	if got != want || got != oracle {
		x.t.Fatalf("band on line %d, want %d (a fresh parse says %d; top row on line %d)", got, want, oracle, top)
	}
}

// glyphsAt reports whether some glyphs of text were drawn with their
// baseline in the band's row.
func bandGlyphs(c *recCanvas, x *harness, text string) bool {
	for _, g := range c.glyphs {
		if g.origin.Y < x.ed.lineH && strings.Contains(text, g.text[g.from:g.to]) && g.to > g.from+3 {
			return true
		}
	}
	return false
}

// Promise 1: when the band is pinned and when it is not.
func TestStickyWhenPinned(t *testing.T) {
	x := newSticky(t, stickySrc())
	for _, tc := range []struct {
		line int
		dy   float32
		want int
	}{
		{0, 0, -1}, {2, 0, -1}, {4, 0, -1}, {5, 0, -1}, // package, import, doc comment of F
		{lnF, 0, -1},       // the func line itself is the top row: visible
		{lnF, 5, -1},       // scrolled 5 px into it: the line is not wholly above, nothing pinned
		{lnF + 1, 0, lnF},  // body
		{lnF + 41, 0, lnF}, // the closing brace
		{lnF + 42, 0, -1},  // the blank line between
		{lnT + 20, 0, lnT}, // a long struct body
		{lnM + 3, 0, lnM},  // a method
	} {
		c := x.top(tc.line, tc.dy)
		x.wantBand(tc.want)
		if tc.want >= 0 && !bandGlyphs(c, x, x.ed.line(tc.want)) {
			t.Errorf("top %d: the band's text was not painted", tc.line)
		}
	}
	// a band at row height, shaded, with a rule under it
	x.top(lnF+5, 0)
	if r := x.ed.band.r; r.Min.Y != 0 || r.Max.Y != x.ed.lineH || r.Max.X != testW {
		t.Fatalf("band %+v, row %v", r, x.ed.lineH)
	}
}

func TestStickyFuncOnFirstLine(t *testing.T) {
	x := newSticky(t, "package p; func F() {\n"+strings.Repeat("\tx()\n", 50)+"}\n")
	x.top(10, 0)
	x.wantBand(0)
	x.top(0, 0)
	x.wantBand(-1)
}

// Nothing pinned off the file pane's Go editor, and nothing parsed.
func TestStickyOnlyGoFilePane(t *testing.T) {
	for _, tc := range []struct {
		path   string
		sticky bool
	}{{"p.txt", true}, {"p.md", true}, {"p.go", false}, {"", true}} {
		x := newHarness(t, stickySrc())
		x.doc.Path, x.ed.Sticky = tc.path, tc.sticky
		x.top(lnF+5, 0)
		if x.ed.band.ok {
			t.Errorf("%+v: pinned", tc)
		}
		if _, ok := x.doc.decls.Held(); ok {
			t.Errorf("%+v: parsed", tc)
		}
	}
}

// Promise 2: the row under the band is not painted, and no reader of a
// point finds text on the band.
func TestStickyBandIsNoText(t *testing.T) {
	x := newSticky(t, stickySrc())
	x.top(lnF+10, 0)
	x.wantBand(lnF)
	_, lines := x.ed.PaintedRows()
	if lines[0].Line != lnF+10 || lines[0].R0 <= lines[0].R1 || lines[1].R0 > lines[1].R1 {
		t.Fatalf("the covered row counts as painted: %+v %+v", lines[0], lines[1])
	}
	if x.ed.SeenAsIs(x.ed.text.LineStart(lnF+10), x.ed.text.LineStart(lnF+10), false) {
		t.Fatal("a comment key would aim at the covered row")
	}
	if !x.ed.SeenAsIs(x.ed.text.LineStart(lnF+11), x.ed.text.LineStart(lnF+11), false) {
		t.Fatal("the row under the band is not seen")
	}
	for _, p := range []port.Point{x.bandAt(3), {X: 1, Y: 1}, {X: x.ed.gutterW() - 1, Y: x.ed.lineH - 1}, {X: testW - 1, Y: 0}} {
		if _, ok := x.ed.OffsetAt(p); ok {
			t.Errorf("OffsetAt %v", p)
		}
		if _, ok := x.ed.GutterAt(p); ok {
			t.Errorf("GutterAt %v", p)
		}
		if _, ok := x.ed.MarkAt(p); ok {
			t.Errorf("MarkAt %v", p)
		}
		if _, _, ok := x.ed.BoxAt(p); ok {
			t.Errorf("BoxAt %v", p)
		}
		if _, ok := x.ed.CommentButtonAt(p); ok {
			t.Errorf("CommentButtonAt %v", p)
		}
		if _, _, ok := x.ed.BlockRowAt(p); ok {
			t.Errorf("BlockRowAt %v", p)
		}
		if _, ok := x.ed.lineAt(p, false); ok {
			t.Errorf("lineAt %v", p)
		}
		if at, ok := x.ed.Aim(p); !ok || at != p {
			t.Errorf("Aim %v moved it to %v", p, at)
		}
	}
	// just below the band is text
	if off, ok := x.ed.OffsetAt(port.Point{X: x.ed.textLeft() + 1, Y: x.ed.lineH + 2}); !ok || x.ed.pt(off).Line != lnF+11 {
		t.Fatalf("below the band: %v %v", off, ok)
	}
}

// Promises 2 and 3: every kind of press on the band lands nothing but the
// click's jump.
func TestStickyPressesOnBand(t *testing.T) {
	src := stickySrc()
	jump := strings.Index(src, headF)
	for _, tc := range []struct {
		name   string
		clicks int
		mods   port.Mods
	}{
		{"click", 1, 0}, {"double", 2, 0}, {"triple", 3, 0}, {"shift", 1, port.ModShift},
		{"alt", 1, port.ModAlt}, {"cmd", 1, port.ModCmd},
	} {
		t.Run(tc.name, func(t *testing.T) {
			x := newSticky(t, src)
			x.setSel(0, selection.Range{Anchor: 900, Head: 905})
			x.top(lnF+10, 0)
			p := x.bandAt(4)
			x.ed.Event(x.host, port.PointerEvent{Kind: port.PointerPress, Pos: p, Clicks: tc.clicks, Mods: tc.mods})
			if x.sel() != "900>905" {
				t.Fatalf("the press changed the selection: %s", x.sel())
			}
			x.ed.Event(x.host, port.PointerEvent{Kind: port.PointerRelease, Pos: p})
			x.wantSel(fmt.Sprint(jump))
			x.wantText(src)
			x.frame()
			x.landed(jump)
		})
	}
}

// A drag that begins on the band selects nothing and jumps nowhere; one
// that ends on it is no click.
func TestStickyDragFromBand(t *testing.T) {
	src := stickySrc()
	x := newSticky(t, src)
	x.setSel(0, selection.Caret(900))
	x.top(lnF+10, 0)
	x.ed.Event(x.host, port.PointerEvent{Kind: port.PointerPress, Pos: x.bandAt(2), Clicks: 1})
	x.ed.Event(x.host, port.PointerEvent{Kind: port.PointerDrag, Pos: x.at(lnF+15, 3)})
	x.frame()
	x.ed.Event(x.host, port.PointerEvent{Kind: port.PointerRelease, Pos: x.at(lnF+15, 3)})
	x.wantSel("900")
	x.wantText(src)
	// a drag from the text up onto the band takes the row below the band,
	// never the covered one
	x.top(lnF+10, 0)
	x.ed.Event(x.host, port.PointerEvent{Kind: port.PointerPress, Pos: x.at(lnF+14, 2), Clicks: 1})
	x.ed.Event(x.host, port.PointerEvent{Kind: port.PointerDrag, Pos: x.bandAt(2)})
	if h := x.ed.sel.Main().Head; x.ed.pt(h).Line != lnF+11 {
		t.Fatalf("a drag onto the band reached line %d", x.ed.pt(h).Line)
	}
	x.ed.Event(x.host, port.PointerEvent{Kind: port.PointerRelease, Pos: x.bandAt(2)})
	if x.ed.pt(x.ed.sel.Main().Head).Line == lnF {
		t.Fatal("a drag that ended on the band jumped")
	}
}

// Promise 3 against R84: a press between an edit and the next frame goes to
// the line the band showed, where it is now; if someone else changed that
// line, nothing is done.
func TestStickyPressBeforeNextFrame(t *testing.T) {
	src := stickySrc()
	x := newSticky(t, src)
	x.top(lnF+10, 0)
	if _, err := x.ed.AgentReplace(0, 0, "// one\n// two\n// three\n"); err != nil {
		t.Fatal(err)
	}
	x.click2(x.bandAt(1))
	x.wantSel(fmt.Sprint(len("// one\n// two\n// three\n") + strings.Index(src, headF)))
	x.frame()
	x.landed(x.ed.text.LineStart(lnF + 3))

	x = newSticky(t, src)
	x.setSel(0, selection.Caret(900))
	x.top(lnF+10, 0)
	at := strings.Index(src, headF)
	if _, err := x.ed.AgentReplace(at+5, at+6, "G"); err != nil { // func G(...
		t.Fatal(err)
	}
	x.click2(x.bandAt(1))
	x.wantSel("900")
	if !strings.Contains(x.ed.Message(), "try again") {
		t.Fatalf("said %q", x.ed.Message())
	}
}

func (x *harness) click2(p port.Point) {
	x.ed.Event(x.host, port.PointerEvent{Kind: port.PointerPress, Pos: p, Clicks: 1})
	x.ed.Event(x.host, port.PointerEvent{Kind: port.PointerRelease, Pos: p})
}

// Promise 4: never a header of another revision.
func TestStickyNeverStale(t *testing.T) {
	src := stickySrc()
	at := strings.Index(src, headF)
	x := newSticky(t, src)
	x.top(lnF+10, 0)
	x.wantBand(lnF)
	steps := []struct {
		name string
		do   func()
		want int // the band with the body of F at the top
	}{
		{"agent removes the func line", func() { x.ed.AgentReplace(at, at+len(headF)+1, "") }, -1},
		{"undo", func() { x.do("agent.undoTurn") }, lnF},
		{"unparsable above", func() { x.ed.AgentReplace(at-1, at-1, "\nfunc (") }, -1},
		{"undo again", func() { x.do("agent.undoTurn") }, lnF},
		{"agent edit above the view", func() { x.ed.AgentReplace(0, 0, "// x\n// y\n") }, lnF + 2},
		{"renamed by the person", func() {
			o := x.ed.text.LineStart(lnF+2) + 5
			x.setSel(0, selection.Caret(o))
			x.ed.ReplaceText(o, o+1, "H")
		}, lnF + 2},
		{"unclosed raw string in the body", func() {
			o := x.ed.text.LineStart(lnF + 30)
			x.ed.AgentReplace(o, o, "`")
		}, -1},
		{"reload: the whole text replaced", func() {
			x.ed.AgentReplace(0, x.ed.text.Len(), strings.Replace(src, "func F(", "func Other(", 1))
		}, lnF},
	}
	for _, s := range steps {
		s.do()
		x.frame() // the frame right after the change, wherever the view went
		x.wantBand(func() int {
			if x.ed.band.ok {
				return x.ed.band.line
			}
			return -1
		}())
		body := x.ed.pt(strings.Index(x.ed.Text(), "fmt.Println(a, 10)")).Line
		c := x.top(body, 0)
		x.wantBand(s.want)
		if s.want >= 0 && !bandGlyphs(c, x, x.ed.line(s.want)) {
			t.Fatalf("%s: band text not painted", s.name)
		}
	}
	if x.ed.band.text != "func Other(a int) int {" {
		t.Fatalf("after the reload the band reads %q", x.ed.band.text)
	}
}

// Two documents at the same revision number each have their own band.
func TestStickyPerDocument(t *testing.T) {
	a := newSticky(t, stickySrc())
	b := newSticky(t, strings.Replace(stickySrc(), "func F(a int) int {", "func Zed(a int) int {", 1))
	a.top(lnF+10, 0)
	b.top(lnF+10, 0)
	if a.ed.band.text != headF || b.ed.band.text != "func Zed(a int) int {" {
		t.Fatalf("%q %q", a.ed.band.text, b.ed.band.text)
	}
}

// Landings (find, go to line, a definition) never leave their line under
// the band.
func TestStickyLandingsNotHidden(t *testing.T) {
	x := newSticky(t, stickySrc())
	visible := func(name string, off int) {
		t.Helper()
		x.frame()
		l, r, _ := x.ed.caretPos(off)
		if top := x.ed.rowTop(l, r); top < x.ed.bandBottom()-0.5 || top+x.ed.lineH > x.ed.viewH()+0.5 {
			t.Fatalf("%s: line %d at %v, under the band (%v)", name, l, top, x.ed.bandBottom())
		}
	}
	for _, target := range []int{lnF + 30, lnF + 1, lnT + 1, lnM + 39} {
		x.top(lnF+12, 0)
		off := x.ed.text.LineStart(target)
		x.ed.SelectRange(x.host, off, off)
		visible("SelectRange", off)

		x.top(target, 0) // the target the covered top row
		x.ed.SelectRange(x.host, off, off+2)
		visible("SelectRange on the top row", off)

		x.top(target, 0)
		x.ed.RevealOffset(x.host, off)
		visible("RevealOffset", off)

		x.top(target, 0) // a jump to the covered row: not in view, so centred
		x.ed.Jump(x.host, off, off)
		visible("Jump to the covered row", off)
		if top, _, H, _ := x.ed.RowInView(off); x.ed.ScrollY() > 0 && (top < H/2-x.ed.lineH || top > H/2+x.ed.lineH) { // clamped at the file's top
			t.Fatalf("Jump to the covered row: not centred (row at %v of %v)", top, H)
		}

		x.top(target, 0)
		x.setSel(0, selection.Caret(off))
		x.ed.RevealBelow(x.host, 3)
		visible("RevealBelow", off)

	}
	// the caret moved up onto the covered row by a key
	x.top(lnF+12, 0)
	x.setSel(0, selection.Caret(x.ed.text.LineStart(lnF+13)))
	x.do("cursor.lineUp")
	visible("line up", x.ed.sel.Main().Head)
}

// A narrow wrapped pane: the band is one row, the first line clipped; tabs
// and wide characters; sizes 9 and 32.
func TestStickyWrapSizes(t *testing.T) {
	src := strings.Replace(stickySrc(), headF, "func F(a int, \tβ string, 世界 float64, b, c, d, e, f, g, h, i, j, k, l, m, n int) int {", 1)
	for _, size := range []float32{9, 14, 32} {
		x := newSticky(t, src)
		th := x.ed.Theme
		th.Code.Size = size
		x.ed.setTheme(th, port.FontSpec{Family: "Mono", Size: size})
		x.ed.Wrap = true
		frame := func(w float32) *recCanvas {
			c := &recCanvas{}
			x.ed.Frame(x.host, port.FrameInfo{Size: port.Point{X: w, Y: testH}, Scale: 2}, c, fakeShaper{W: testCW})
			return c
		}
		frame(300)
		x.ed.setScrollU(x.ed.heights().RowTop(lnF, 1)) // the func line's second row at the top: partly in view
		frame(300)
		if x.ed.band.ok {
			t.Fatalf("size %v: pinned while the first line is partly in view", size)
		}
		x.ed.setScrollU(x.ed.heights().RowTop(lnF+1, 0)) // wholly above
		frame(300)
		if !x.ed.band.ok || x.ed.band.line != lnF || x.ed.band.r.Dy() != x.ed.lineH {
			t.Fatalf("size %v: band %+v, row %v", size, x.ed.band, x.ed.lineH)
		}
		x.click2(port.Point{X: 200, Y: x.ed.lineH / 2})
		frame(300)
		if x.ed.pt(x.ed.sel.Main().Head) != (rope.Point{Line: lnF, Col: 0}) || x.ed.band.ok {
			t.Fatalf("size %v: after the click caret %v band %v", size, x.ed.pt(x.ed.sel.Main().Head), x.ed.band.ok)
		}
	}
}

// Parsed once per revision, not per frame.
func TestStickyParsesOncePerRevision(t *testing.T) {
	x := newSticky(t, stickySrc())
	x.top(lnF+10, 0)
	rev, ok := x.doc.decls.Held()
	if !ok {
		t.Fatal("not parsed")
	}
	again := func(rev uint64) {
		t.Helper()
		x.doc.decls.Enclosing(rev, func() []byte { t.Fatal("the text read again at one revision"); return nil }, lnF+10, x.ed.text.LineEnd(lnF+10))
	}
	again(rev)
	for range 5 {
		x.frame()
		x.ed.Event(x.host, port.ScrollEvent{Delta: port.Point{Y: 3}})
		again(rev)
	}
	x.setSel(0, selection.Caret(x.ed.text.LineStart(lnF+12)))
	x.typ(" ") // still Go
	x.frame()
	if r2, _ := x.doc.decls.Held(); r2 == rev || !x.ed.band.ok {
		t.Fatalf("not parsed at the new revision: %d %d band %v top %d", rev, r2, x.ed.band.ok, x.ed.TopLine())
	}
	x.doc.Close()
	if _, ok := x.doc.decls.Held(); ok {
		t.Fatal("kept after Close")
	}
}

type cursorHost struct {
	nopHost
	cur port.Cursor
}

func (h *cursorHost) SetCursor(c port.Cursor) { h.cur = c }

// The pointer over the band is a hand, over the text below it an I-beam.
func TestStickyHoverShape(t *testing.T) {
	x := newSticky(t, stickySrc())
	x.top(lnF+10, 0)
	h := &cursorHost{cur: port.CursorText}
	x.ed.Event(h, port.PointerEvent{Kind: port.PointerMove, Pos: x.bandAt(3)})
	if h.cur != port.CursorPointer {
		t.Fatalf("over the band: %v", h.cur)
	}
	x.ed.Event(h, port.PointerEvent{Kind: port.PointerMove, Pos: x.at(lnF+14, 3)})
	if h.cur != port.CursorText {
		t.Fatalf("over the text: %v", h.cur)
	}
}

// A pane narrower than the gutter: the band paints no text and no fade
// wider than nothing, and still jumps.
func TestStickyNarrowerThanGutter(t *testing.T) {
	x := newSticky(t, stickySrc())
	x.top(lnF+10, 0)
	c := &recCanvas{}
	x.ed.Frame(x.host, port.FrameInfo{Size: port.Point{X: 20, Y: testH}, Scale: 2}, c, fakeShaper{W: testCW})
	for _, f := range c.fills {
		if f.r.Max.X < f.r.Min.X {
			t.Fatalf("a fill of negative width %+v", f.r)
		}
	}
	if !x.ed.band.ok {
		t.Fatal("no band")
	}
	x.click2(port.Point{X: 10, Y: 3})
	x.wantSel(fmt.Sprint(strings.Index(stickySrc(), headF)))
}

// landed fails unless the row of off is wholly in view and below the band
// the latest frame painted (a band click is a Jump: view/DECISIONS.md "One
// reveal rule for every jump").
func (x *harness) landed(off int) {
	x.t.Helper()
	top, bot, H, ok := x.ed.RowInView(off)
	if !ok || top < x.ed.bandBottom()-0.5 || bot > H+0.5 {
		x.t.Fatalf("the jump's row is at %v..%v of %v, the band to %v", top, bot, H, x.ed.bandBottom())
	}
}
